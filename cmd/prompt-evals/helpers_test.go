package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/evalkit"
)

// senderFunc is a fake API. It records what it was sent.
type senderFunc struct {
	reply func(ctx context.Context, body string) (evalkit.Reply, error)

	mu     sync.Mutex
	bodies []string
}

func (s *senderFunc) Send(ctx context.Context, body json.RawMessage) (evalkit.Reply, error) {
	s.mu.Lock()
	s.bodies = append(s.bodies, string(body))
	s.mu.Unlock()
	return s.reply(ctx, string(body))
}

func (s *senderFunc) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.bodies)
}

func says(text string) *senderFunc {
	return &senderFunc{reply: func(context.Context, string) (evalkit.Reply, error) {
		return evalkit.Reply{Text: text, InputTokens: 100, OutputTokens: 10}, nil
	}}
}

// testCase is a chat-name request with the given prompt.
func testCase(t *testing.T, name, prompt string, checks ...Check) Case {
	t.Helper()
	body, err := evalkit.Render(evalkit.APIResponses, "m", provider.UtilityRequest{Role: provider.UtilityRoleSimple, Instructions: prompt, Input: name, MaxOutputTokens: 50}, "")
	require.NoError(t, err)
	for i := range checks {
		require.NoError(t, checks[i].validate(nil))
	}
	return Case{Rig: "chat-name", Name: name, Body: body, Hash: evalkit.SHA256Hex(string(body)), Source: "source of " + name, Checks: checks}
}

func testFile(revision string, cases ...Case) *RequestFile {
	return &RequestFile{Revision: revision, API: evalkit.APIResponses, Model: "m", DefaultModel: "m", Cases: cases}
}

// testOptions compares two prompts over n cases, at $1 per million tokens.
func testOptions(t *testing.T, n int, basePrompt, headPrompt string, checks ...Check) runOptions {
	t.Helper()
	var base, head []Case
	for i := range n {
		base = append(base, testCase(t, fmt.Sprintf("case-%d", i), basePrompt, checks...))
		head = append(head, testCase(t, fmt.Sprintf("case-%d", i), headPrompt, checks...))
	}
	return runOptions{
		Base: testFile("b", base...), Head: testFile("h", head...), BaseModel: "m", HeadModel: "m", Runs: 3, Concurrency: 4,
		Prices: map[string]evalkit.Price{"m": {In: 1, Out: 1}, "judge": {In: 1, Out: 1}},
		Cache:  cache{dir: t.TempDir()},
	}
}
