package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/evalkit"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// summarizer sends one checkpoint summary request.
type summarizer interface {
	Name() string
	Summarize(ctx context.Context, req provider.UtilityRequest) (evalkit.Reply, error)
}

// newSummarizer picks the client for api. effort is the role's reasoning effort (evalkit.Render).
func newSummarizer(api, model, baseURL, keyEnv string, effort models.ReasoningEffort) (summarizer, error) {
	if api == "mock" {
		return mockSummarizer{}, nil
	}
	a, err := evalkit.ParseAPI(api)
	if err != nil {
		return nil, fmt.Errorf("-api: %w, or mock", err)
	}
	if model == "" {
		return nil, fmt.Errorf("-model is required for -api %s", api)
	}
	s, err := evalkit.NewSender(a, baseURL, keyEnv)
	if err != nil {
		return nil, err
	}
	return apiSummarizer{sender: s, api: a, model: model, effort: effort}, nil
}

type apiSummarizer struct {
	sender evalkit.Sender
	api    evalkit.API
	model  string
	effort models.ReasoningEffort
}

func (s apiSummarizer) Name() string { return string(s.api) + ":" + s.model }

func (s apiSummarizer) Summarize(ctx context.Context, req provider.UtilityRequest) (evalkit.Reply, error) {
	body, err := evalkit.Render(s.api, s.model, req, s.effort)
	if err != nil {
		return evalkit.Reply{}, err
	}
	return s.sender.Send(ctx, body)
}

// mockSummarizer answers without a network call: the last user message of the conversation and
// the instruction's first line. It exists to exercise the harness end to end.
type mockSummarizer struct{}

func (mockSummarizer) Name() string { return "mock" }

func (mockSummarizer) Summarize(_ context.Context, req provider.UtilityRequest) (evalkit.Reply, error) {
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
	return evalkit.Reply{Text: text, InputTokens: int64(len(req.Input) / 4), OutputTokens: int64(len(text) / 4)}, nil
}
