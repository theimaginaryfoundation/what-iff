// Package evalkit is what the offline prompt evals (cmd/prompt-evals, cmd/summarizer-eval) share:
// rendering a background call as a provider's request body, sending it, prices, the API key file and
// the planted-fact patterns. The server does not use it.
package evalkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	aoption "github.com/anthropics/anthropic-sdk-go/option"
	"github.com/openai/openai-go/v3"
	ooption "github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/responses"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// API is a provider API a request body is written for.
type API string

const (
	APIResponses API = "responses" // OpenAI Responses
	APIChat      API = "chat"      // OpenAI-compatible Chat Completions
	APIAnthropic API = "anthropic" // Anthropic Messages
)

// ParseAPI reads an API's name.
func ParseAPI(s string) (API, error) {
	switch a := API(s); a {
	case APIResponses, APIChat, APIAnthropic:
		return a, nil
	}
	return "", fmt.Errorf("unknown API %q (responses, chat, anthropic)", s)
}

// Render writes a background call as api's request body, with the same provider.Utility*Params
// helper a live call uses, so an eval sends what production sends. effort is the role's reasoning
// effort, a deployment setting: "" sends none, which is what a role with no effort chosen sends. Chat
// Completions has no shared effort setting, so it sends none either way.
func Render(api API, model string, req provider.UtilityRequest, effort models.ReasoningEffort) (json.RawMessage, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	switch api {
	case APIResponses:
		params := provider.UtilityResponsesParams(model, req)
		provider.ApplyOpenAIReasoning(&params, effort)
		return json.Marshal(params)
	case APIChat:
		return json.Marshal(provider.UtilityChatCompletionParams(model, req))
	case APIAnthropic:
		params := provider.UtilityClaudeParams(model, req)
		provider.ApplyClaudeReasoning(&params, effort)
		return json.Marshal(params)
	}
	return nil, fmt.Errorf("unknown API %q", api)
}

// Reply is a model's answer.
type Reply struct {
	Text      string     `json:"text"`
	ToolCalls []ToolCall `json:"tool_calls,omitempty"`
	// ResponseID continues the conversation on the Responses API.
	ResponseID   string `json:"response_id,omitempty"`
	InputTokens  int64  `json:"input_tokens"`
	CachedTokens int64  `json:"cached_tokens,omitempty"` // the part of InputTokens read from cache
	OutputTokens int64  `json:"output_tokens"`
	// Truncated is set when the reply was cut at the output token cap.
	Truncated bool `json:"truncated,omitempty"`
}

// ToolCall is a function the model asked for. Only the Responses API's are read.
type ToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// Sender sends one request body.
type Sender interface {
	Send(ctx context.Context, body json.RawMessage) (Reply, error)
}

// NewSender is api's client. The key comes from the environment variable keyEnv, or the vendor's
// usual one when it is "". baseURL "" is the vendor's own. The SDK retries nothing: WithRetry does, and
// a caller that counts the cost of attempts has to see each one.
func NewSender(api API, baseURL, keyEnv string) (Sender, error) {
	if _, err := ParseAPI(string(api)); err != nil {
		return nil, err
	}
	if keyEnv == "" {
		keyEnv = "OPENAI_API_KEY"
		if api == APIAnthropic {
			keyEnv = "ANTHROPIC_API_KEY"
		}
	}
	key := strings.TrimSpace(os.Getenv(keyEnv))
	if key == "" {
		return nil, fmt.Errorf("set %s (or pick another variable with -key-env)", keyEnv)
	}
	if api == APIAnthropic {
		if baseURL == "" {
			// Set explicitly: the SDK otherwise honours ANTHROPIC_BASE_URL, which a dev shell may
			// point at a local proxy.
			baseURL = "https://api.anthropic.com"
		}
		return anthropicSender{anthropic.NewClient(aoption.WithAPIKey(key), aoption.WithBaseURL(baseURL), aoption.WithMaxRetries(0))}, nil
	}
	opts := []ooption.RequestOption{ooption.WithAPIKey(key), ooption.WithMaxRetries(0)}
	if baseURL != "" {
		opts = append(opts, ooption.WithBaseURL(baseURL))
	}
	c := openai.NewClient(opts...)
	if api == APIChat {
		return chatSender{c}, nil
	}
	return responsesSender{c}, nil
}

// Usage is a value struct in both SDKs, so a missing usage block reads as zero tokens.

type anthropicSender struct{ c anthropic.Client }

func (s anthropicSender) Send(ctx context.Context, body json.RawMessage) (Reply, error) {
	var msg anthropic.Message
	if err := s.c.Post(ctx, "v1/messages", body, &msg); err != nil {
		return Reply{}, err
	}
	u := msg.Usage
	return Reply{
		Text:         provider.ExtractClaudeText(&msg),
		InputTokens:  u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens,
		CachedTokens: u.CacheReadInputTokens,
		OutputTokens: u.OutputTokens,
		Truncated:    msg.StopReason == anthropic.StopReasonMaxTokens,
	}, nil
}

type responsesSender struct{ c openai.Client }

func (s responsesSender) Send(ctx context.Context, body json.RawMessage) (Reply, error) {
	var resp responses.Response
	if err := s.c.Post(ctx, "responses", body, &resp); err != nil {
		return Reply{}, err
	}
	r := Reply{
		Text:         resp.OutputText(),
		ResponseID:   resp.ID,
		InputTokens:  resp.Usage.InputTokens,
		CachedTokens: resp.Usage.InputTokensDetails.CachedTokens,
		OutputTokens: resp.Usage.OutputTokens,
		Truncated:    resp.IncompleteDetails.Reason == "max_output_tokens",
	}
	for _, item := range resp.Output {
		if item.Type == "function_call" {
			call := item.AsFunctionCall()
			r.ToolCalls = append(r.ToolCalls, ToolCall{ID: call.CallID, Name: call.Name, Arguments: call.Arguments})
		}
	}
	return r, nil
}

type chatSender struct{ c openai.Client }

func (s chatSender) Send(ctx context.Context, body json.RawMessage) (Reply, error) {
	var resp openai.ChatCompletion
	if err := s.c.Post(ctx, "chat/completions", body, &resp); err != nil {
		return Reply{}, err
	}
	if len(resp.Choices) == 0 {
		return Reply{}, errors.New("no choices")
	}
	return Reply{
		Text:         resp.Choices[0].Message.Content,
		InputTokens:  resp.Usage.PromptTokens,
		CachedTokens: resp.Usage.PromptTokensDetails.CachedTokens,
		OutputTokens: resp.Usage.CompletionTokens,
		Truncated:    resp.Choices[0].FinishReason == "length",
	}, nil
}

const (
	retryAttempts  = 3
	attemptTimeout = 3 * time.Minute
)

// retryBackoff is how long to wait before the nth attempt (from 1, the second). Tests replace it.
var retryBackoff = func(n int) time.Duration { return time.Duration(n*n) * 5 * time.Second }

// WithRetry makes a call, retrying transient failures (Retryable) with backoff. An error another
// attempt cannot fix (a bad key, request or model) returns at once, so a misconfigured run fails fast
// instead of burning time and quota.
func WithRetry(ctx context.Context, call func(ctx context.Context) (Reply, error)) (Reply, error) {
	var lastErr error
	for attempt := 0; attempt < retryAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return Reply{}, ctx.Err()
			case <-time.After(retryBackoff(attempt)):
			}
		}
		cctx, cancel := context.WithTimeout(ctx, attemptTimeout)
		r, err := call(cctx)
		cancel()
		if err == nil {
			return r, nil
		}
		lastErr = err
		if !Retryable(err) {
			break
		}
	}
	return Reply{}, lastErr
}

// Retryable reports whether another attempt could succeed: network errors, timeouts, 408, 409, 429
// and 5xx. Both SDKs' API errors (openai.Error, anthropic.Error) carry the HTTP status; anything else
// is a network or timeout error.
func Retryable(err error) bool {
	if errors.As(err, &noRetry{}) {
		return false
	}
	code := statusCode(err)
	switch {
	case code == http.StatusRequestTimeout, code == http.StatusConflict, code == http.StatusTooManyRequests:
		return true
	case code >= 400 && code < 500:
		return false
	}
	return true
}

// noRetry is an error from NoRetry.
type noRetry struct{ error }

func (e noRetry) Unwrap() error { return e.error }

// NoRetry marks an error of a call's own that WithRetry must return at once.
func NoRetry(err error) error { return noRetry{err} }

// Unanswered reports whether a call failed without the API's own word on it (a timeout, a lost
// connection, a gateway's error, an answer that could not be read), so that it may have run, and been
// billed, all the same.
func Unanswered(err error) bool {
	switch statusCode(err) {
	case 0, http.StatusRequestTimeout, http.StatusBadGateway, http.StatusGatewayTimeout:
		return true
	}
	return false
}

// Misconfigured reports whether every other call of the run would fail the same way: the key was
// refused or the model does not exist.
func Misconfigured(err error) bool {
	switch statusCode(err) {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return true
	}
	return false
}

// statusCode is the HTTP status in a provider SDK's error, or 0.
func statusCode(err error) int {
	var oe *openai.Error
	if errors.As(err, &oe) {
		return oe.StatusCode
	}
	var ae *anthropic.Error
	if errors.As(err, &ae) {
		return ae.StatusCode
	}
	return 0
}
