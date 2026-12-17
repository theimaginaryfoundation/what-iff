package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	aoption "github.com/anthropics/anthropic-sdk-go/option"
	"github.com/openai/openai-go/v3"
	ooption "github.com/openai/openai-go/v3/option"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// summarizer sends one checkpoint summary request.
type summarizer interface {
	Name() string
	Summarize(ctx context.Context, req provider.UtilityRequest) (reply, error)
}

type reply struct {
	Text         string
	InputTokens  int64
	OutputTokens int64
}

// newSummarizer picks the client for api. Each one renders the request with the same
// provider.Utility*Params helper a live utility call uses, so the eval sends what production sends
// (the role's reasoning effort is a deployment setting: -effort sets it; empty sends none, which
// is what a role with no effort chosen sends).
func newSummarizer(api, model, baseURL, keyEnv string, effort models.ReasoningEffort) (summarizer, error) {
	if api == "mock" {
		return mockSummarizer{}, nil
	}
	defaultKeyEnv, known := map[string]string{"anthropic": "ANTHROPIC_API_KEY", "responses": "OPENAI_API_KEY", "chat": "OPENAI_API_KEY"}[api]
	if !known {
		return nil, fmt.Errorf("unknown -api %q (anthropic, responses, chat, mock)", api)
	}
	if model == "" {
		return nil, fmt.Errorf("-model is required for -api %s", api)
	}
	if keyEnv == "" {
		keyEnv = defaultKeyEnv
	}
	key := strings.TrimSpace(os.Getenv(keyEnv))
	if key == "" {
		return nil, fmt.Errorf("set %s (or pick another variable with -key-env)", keyEnv)
	}
	switch api {
	case "anthropic":
		if baseURL == "" {
			// Set explicitly: the SDK otherwise honours ANTHROPIC_BASE_URL, which a dev shell may
			// point at a local proxy.
			baseURL = "https://api.anthropic.com"
		}
		c := anthropic.NewClient(aoption.WithAPIKey(key), aoption.WithBaseURL(baseURL))
		return anthropicSummarizer{c: c, model: model, effort: effort}, nil
	case "responses", "chat":
		opts := []ooption.RequestOption{ooption.WithAPIKey(key)}
		if baseURL != "" {
			opts = append(opts, ooption.WithBaseURL(baseURL))
		}
		c := openai.NewClient(opts...)
		if api == "responses" {
			return responsesSummarizer{c: c, model: model, effort: effort}, nil
		}
		return chatSummarizer{c: c, model: model}, nil
	}
	return nil, fmt.Errorf("unknown -api %q (anthropic, responses, chat, mock)", api)
}

type anthropicSummarizer struct {
	c      anthropic.Client
	model  string
	effort models.ReasoningEffort
}

func (s anthropicSummarizer) Name() string { return "anthropic:" + s.model }

func (s anthropicSummarizer) Summarize(ctx context.Context, req provider.UtilityRequest) (reply, error) {
	params := provider.UtilityClaudeParams(s.model, req)
	provider.ApplyClaudeReasoning(&params, s.effort)
	msg, err := s.c.Messages.New(ctx, params)
	if err != nil {
		return reply{}, err
	}
	if msg == nil {
		return reply{}, fmt.Errorf("no response")
	}
	// Usage is a value struct in the SDK, so a missing usage block reads as zero tokens.
	in := msg.Usage.InputTokens + msg.Usage.CacheReadInputTokens + msg.Usage.CacheCreationInputTokens
	return reply{Text: provider.ExtractClaudeText(msg), InputTokens: in, OutputTokens: msg.Usage.OutputTokens}, nil
}

type responsesSummarizer struct {
	c      openai.Client
	model  string
	effort models.ReasoningEffort
}

func (s responsesSummarizer) Name() string { return "responses:" + s.model }

func (s responsesSummarizer) Summarize(ctx context.Context, req provider.UtilityRequest) (reply, error) {
	params := provider.UtilityResponsesParams(s.model, req)
	provider.ApplyOpenAIReasoning(&params, s.effort)
	resp, err := s.c.Responses.New(ctx, params)
	if err != nil {
		return reply{}, err
	}
	if resp == nil {
		return reply{}, fmt.Errorf("no response")
	}
	// Usage is a value struct in the SDK, so a missing usage block reads as zero tokens.
	return reply{Text: resp.OutputText(), InputTokens: resp.Usage.InputTokens, OutputTokens: resp.Usage.OutputTokens}, nil
}

type chatSummarizer struct {
	c     openai.Client
	model string
}

func (s chatSummarizer) Name() string { return "chat:" + s.model }

func (s chatSummarizer) Summarize(ctx context.Context, req provider.UtilityRequest) (reply, error) {
	resp, err := s.c.Chat.Completions.New(ctx, provider.UtilityChatCompletionParams(s.model, req))
	if err != nil {
		return reply{}, err
	}
	if resp == nil || len(resp.Choices) == 0 {
		return reply{}, fmt.Errorf("no choices")
	}
	return reply{Text: resp.Choices[0].Message.Content, InputTokens: resp.Usage.PromptTokens, OutputTokens: resp.Usage.CompletionTokens}, nil
}

// mockSummarizer answers without a network call: the last user message of the conversation and
// the instruction's first line. It exists to exercise the harness end to end.
type mockSummarizer struct{}

func (mockSummarizer) Name() string { return "mock" }

func (mockSummarizer) Summarize(_ context.Context, req provider.UtilityRequest) (reply, error) {
	var lastUser string
	if req.Context != nil {
		for _, seg := range req.Context.Segments {
			if seg.Role == provider.RoleUser {
				lastUser = seg.Content
			}
		}
	}
	first, _, _ := strings.Cut(req.Instructions, "\n")
	text := fmt.Sprintf("[mock] %s | last user: %s", first, lastUser)
	return reply{Text: text, InputTokens: int64(len(req.Input) / 4), OutputTokens: int64(len(text) / 4)}, nil
}
