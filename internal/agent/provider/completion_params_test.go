package provider

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestCutAtStop(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		text  string
		stops []string
		want  string
		cut   bool
	}{
		{"abc", nil, "abc", false},
		{"abc", []string{"x"}, "abc", false},
		{"a\n\nb END c", []string{"END", "\n\n"}, "a", true},
		{"ENDabc", []string{"END"}, "", true},
		{"abc", []string{""}, "abc", false},
	} {
		got, cut := CutAtStop(tc.text, tc.stops)
		require.Equal(t, tc.want, got, tc.text)
		require.Equal(t, tc.cut, cut, tc.text)
	}
}

func TestCompletionFinishReason(t *testing.T) {
	t.Parallel()
	for reason, want := range map[string]string{
		"":                  models.CompletionFinishStop,
		"end_turn":          models.CompletionFinishStop,
		"stop_sequence":     models.CompletionFinishStop,
		"stop":              models.CompletionFinishStop,
		"max_tokens":        models.CompletionFinishLength,
		"length":            models.CompletionFinishLength,
		"max_output_tokens": models.CompletionFinishLength,
		"refusal":           models.CompletionFinishContentFilter,
		"content_filter":    models.CompletionFinishContentFilter,
	} {
		require.Equal(t, want, CompletionFinishReason(reason), reason)
	}
}

// Without a cap, the Messages API still gets one; the Chat Completions API gets none.
func TestCompletionParams_DefaultCap(t *testing.T) {
	t.Parallel()
	req := models.CompletionRequest{Messages: []models.CompletionMessage{{Role: models.CompletionRoleUser, Text: "hi"}}}
	require.EqualValues(t, DefaultMaxContentLength, CompletionClaudeParams("m", req).MaxTokens)
	require.False(t, CompletionChatParams("m", req).MaxCompletionTokens.Valid())
	require.False(t, CompletionResponsesParams("m", req).MaxOutputTokens.Valid())
}

// A completion on the Responses API names the account it runs for.
func TestCompletionResponsesParams_NamesTheAccount(t *testing.T) {
	t.Parallel()
	account := uuid.New()
	require.Equal(t, account.String(), CompletionResponsesParams("m", models.CompletionRequest{UserID: account}).SafetyIdentifier.Value)
	require.False(t, CompletionResponsesParams("m", models.CompletionRequest{}).SafetyIdentifier.Valid())
}
