package agent

// A completion (models.CompletionRequest) is one stateless model call on an account's behalf:
// messages in, text out, with no chat, memory, tools or stored reply. Plugins make them through
// plugins.Completer. It runs like a turn's model call would:
//
//  1. The model must be one the account may use (turnModel, the check a turn's own model gets);
//     a model on one of the account's provider connections goes through that connection.
//  2. The meter gates it as a chat call on that model, with the caller's source on the context
//     (metering.WithTurnSource), and records the call's usage once it has a reply.
//  3. It is rendered for the API the model speaks (provider/completion_params.go) and sent
//     through the same clients a chat turn on the model uses, with the model's default
//     reasoning and no sampling settings.

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/openai/openai-go/v3"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/openaierr"
	"github.com/theimaginaryfoundation/what-iff/internal/planlimits"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
)

// ErrCompletionModelUnreachable is a completion whose model the account may use but this
// deployment cannot reach right now: its provider is not set up here, its connection is gone or
// unreachable, or the account turned it off. Nothing was sent or metered.
var ErrCompletionModelUnreachable = errors.New("the model cannot be reached")

// CompletionCallError is a completion that reached its provider and failed there.
type CompletionCallError struct {
	// Provider names the provider: its display name, or a connection's preset.
	Provider string
	Model    string
	// Status is the provider's HTTP status, or 0 when the call failed without one (a timeout,
	// a dropped connection).
	Status int
	Err    error
	// text is the error's text with the provider's own fields and the connection key redacted.
	text string
}

func (e *CompletionCallError) Error() string {
	return e.Provider + " (" + e.Model + "): " + e.text
}

func (e *CompletionCallError) Unwrap() error { return e.Err }

// ProviderMessage is the provider's account of the failure, for the caller to see: the error
// text with the provider's own error fields, the connection's key never in it.
func (e *CompletionCallError) ProviderMessage() string { return e.text }

// Complete makes one completion and records its usage. Errors: models.ErrInvalidCompletionRequest,
// datastore.ErrAccountPendingDeletion (the account is scheduled for deletion),
// ErrTurnModelUnavailable (a model the account may not use, or not a chat model),
// ErrCompletionModelUnreachable, planlimits.ErrModelNotInPlan, ErrQuotaExceeded (the meter refused), *CompletionCallError (the
// provider failed), or an internal error.
func (a *Agent) Complete(ctx context.Context, req models.CompletionRequest) (*models.Completion, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	if err := a.refuseLockedAccount(ctx, req.UserID); err != nil {
		return nil, err
	}
	source := req.Source
	if source == "" {
		source = metering.TurnSourcePlugin
	}
	ctx = metering.WithTurnSource(ctx, source)
	ctx = telemetry.WithCallPath(ctx, telemetry.CallPathCompletion)

	m, err := a.turnModel(ctx, req.UserID, req.ModelID)
	if err != nil {
		return nil, err
	}
	if m.EffectiveKind() != models.ModelKindChat {
		return nil, fmt.Errorf("%w: %s is a %s model", ErrTurnModelUnavailable, m.Name, m.EffectiveKind())
	}
	if err := planlimits.CheckModel(ctx, req.UserID, m); err != nil {
		return nil, err
	}
	conn, err := a.connectionFor(ctx, req.UserID, m)
	if err != nil {
		if errors.Is(err, ErrModelDisabled) || errors.Is(err, ErrConnectionUnavailable) {
			return nil, fmt.Errorf("%w: %w", ErrCompletionModelUnreachable, err)
		}
		return nil, err
	}
	t := utilityTarget{name: m.Name, provider: m.Provider, connection: conn, reasoningSupport: m.ReasoningSupport, kind: m.EffectiveKind()}
	if conn != nil {
		t.provider = conn.Preset
	} else if t.provider == "" {
		t.provider = string(models.ProviderForModel("", t.name))
	}

	out, err := a.meteredCompleteOn(ctx, t, m.SubscriptionTier, source, req)
	if err != nil {
		return nil, err
	}
	out.Model = m.Name
	return out, nil
}

// meteredCompleteOn makes one completion on t for req.UserID between the meter's quota check and
// its record of the tokens used, under source: the metering every plugin completion gets
// (Complete, CallSimple). A refused quota is ErrQuotaExceeded and sends nothing.
func (a *Agent) meteredCompleteOn(ctx context.Context, t utilityTarget, tier, source string, req models.CompletionRequest) (*models.Completion, error) {
	var decision metering.Decision
	if a.meter != nil {
		decision = a.meter.Check(ctx, req.UserID, tier, models.ActionTypeChatMessage)
		if !decision.Allowed {
			if decision.Err != nil {
				return nil, fmt.Errorf("check quota: %w", decision.Err)
			}
			return nil, ErrQuotaExceeded
		}
	}
	out, err := a.completeOn(ctx, t, req)
	if err != nil {
		return nil, err
	}
	if a.meter != nil {
		a.meter.Record(context.WithoutCancel(ctx), decision, metering.Usage{
			UserID:     req.UserID,
			ActionType: models.ActionTypeChatMessage,
			Model:      t.name,
			Tokens:     out.InputTokens,
			Source:     source,
			OwnKey:     a.ownKey(t.connection),
			Calls: []metering.CallUsage{{
				Model:             t.name,
				InputTokens:       out.InputTokens,
				CachedInputTokens: out.CachedInputTokens,
				CacheWriteTokens:  out.CacheWriteTokens,
				OutputTokens:      out.OutputTokens,
				ReasoningTokens:   out.ReasoningTokens,
			}},
			CallsReported: true,
		})
	}
	return out, nil
}

// completeOn sends a completion to its model through the API the model speaks, as
// callUtilityOn routes a utility call.
func (a *Agent) completeOn(ctx context.Context, t utilityTarget, req models.CompletionRequest) (*models.Completion, error) {
	lite := t.chatContext()
	var out models.Completion
	switch {
	case t.connection != nil && t.connection.Flavor == ConnectionFlavorAnthropic,
		t.connection == nil && models.UsesAnthropicMessagesAPI(t.provider, t.name):
		prov, _, err := a.claudeProviderForModel(lite)
		if err != nil {
			return nil, t.completionClientError(err)
		}
		params := provider.CompletionClaudeParams(t.name, req)
		if t.connection == nil && models.IsZAIModel(t.provider, t.name) {
			provider.ApplyZAIReasoningEffort(&params, provider.ZAIReasoningEffortFor(lite.reasoningEffort))
		} else {
			provider.ApplyClaudeReasoning(&params, lite.reasoningEffort)
		}
		msg, err := prov.Call(ctx, params)
		if err != nil {
			return nil, t.completionCallError(err)
		}
		if msg == nil {
			return nil, errors.New("completion returned no response")
		}
		out = provider.CompletionFromClaude(msg)
	case t.connection != nil, models.UsesOpenAIChatCompletionsAPI(t.provider, t.name):
		params := provider.CompletionChatParams(t.name, req)
		// Meta refuses a request that sets stop, and Moonshot one with a long stop sequence, so the
		// reply is cut here instead.
		cutStops := false
		switch {
		case t.connection != nil:
		case models.IsMetaModel(t.provider, t.name):
			params.Stop, cutStops = openai.ChatCompletionNewParamsStopUnion{}, true
		case models.IsMoonshotModel(t.provider, t.name):
			cutStops = provider.DropLongMoonshotStops(&params)
		}
		var adapter provider.AgentAdapter
		if t.connection == nil && models.IsGeminiModel(t.provider, t.name) {
			if a.GeminiProvider == nil {
				return nil, t.completionClientError(providerNotConfigured("Gemini model %q requested but GEMINI_API_KEY is not configured", t.name))
			}
			provider.ApplyGeminiReasoning(&params, lite.reasoningEffort)
			adapter = provider.NewGeminiAdapter(a.GeminiProvider, params, nil, nil, a.logger)
		} else {
			var err error
			adapter, err = a.openAIChatCompletionsAdapter(lite, params, nil, nil)
			if err != nil {
				return nil, t.completionClientError(err)
			}
		}
		resp, _, err := adapter.Call(ctx)
		if err != nil {
			return nil, t.completionCallError(err)
		}
		if resp == nil {
			return nil, errors.New("completion returned no response")
		}
		out = provider.CompletionFromGenerate(adapter, resp)
		if cutStops {
			cutCompletionAtStop(&out, req.Stop)
		}
	case t.usesResponsesAPI():
		if a.OpenAIProvider == nil {
			return nil, t.completionClientError(providerNotConfigured("OpenAI model %q requested but no OpenAI provider is configured", t.name))
		}
		params := provider.CompletionResponsesParams(t.name, req)
		provider.ApplyOpenAIReasoning(&params, lite.reasoningEffort)
		resp, err := a.OpenAIProvider.CallWithRetry(ctx, params)
		if err != nil {
			return nil, t.completionCallError(err)
		}
		if resp == nil {
			return nil, errors.New("completion returned no response")
		}
		out = provider.CompletionFromResponses(resp)
		// The Responses API takes no stop sequences, so the reply is cut here.
		cutCompletionAtStop(&out, req.Stop)
	default:
		return nil, fmt.Errorf("%w: model %q has no API for completions", ErrCompletionModelUnreachable, t.name)
	}
	return &out, nil
}

// cutCompletionAtStop applies the stop sequences to a reply whose API was not sent them all.
func cutCompletionAtStop(out *models.Completion, stops []string) {
	if text, cut := provider.CutAtStop(out.Text, stops); cut {
		out.Text = text
		out.FinishReason = models.CompletionFinishStop
	}
}

// completionClientError is a failure to pick a completion's client: the provider not set up
// here is ErrCompletionModelUnreachable; anything else is a routing bug.
func (t utilityTarget) completionClientError(err error) error {
	var notConfigured *providerNotConfiguredError
	if errors.As(err, &notConfigured) {
		return fmt.Errorf("%w: %w", ErrCompletionModelUnreachable, err)
	}
	return fmt.Errorf("completion on %q: %w", t.name, err)
}

// completionCallError wraps a provider's failure with its status and a caller-safe text.
func (t utilityTarget) completionCallError(err error) error {
	name := models.ProviderForModel(t.provider, t.name).DisplayName()
	text := openaierr.Text(err)
	if t.connection != nil {
		name = connectionPresetName(t.connection.Preset)
		// A provider can echo the key it was sent; the caller never sees it.
		if k := t.connection.Key; len(k) >= 8 {
			text = strings.ReplaceAll(text, k, "[redacted]")
		}
	}
	return &CompletionCallError{Provider: name, Model: t.name, Status: upstreamStatus(err), Err: err, text: text}
}

// upstreamStatus is the HTTP status in a provider SDK's error, or 0.
func upstreamStatus(err error) int {
	var oe *openai.Error
	if errors.As(err, &oe) {
		return oe.StatusCode
	}
	var ae *anthropic.Error
	if errors.As(err, &ae) {
		return ae.StatusCode
	}
	var se interface{ HTTPStatusCode() int }
	if errors.As(err, &se) {
		return se.HTTPStatusCode()
	}
	return 0
}
