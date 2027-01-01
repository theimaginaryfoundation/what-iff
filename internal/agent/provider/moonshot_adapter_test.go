package provider

import (
	"encoding/json"
	"testing"

	"github.com/openai/openai-go/v3"
	"github.com/stretchr/testify/require"
)

// Moonshot is strict about a tool's schema unless told otherwise, so every tool says otherwise,
// one added mid-turn included. The caller's tools are left as they were.
func TestMoonshotAdapter_ToolsAreNotStrict(t *testing.T) {
	tool := func(name string) openai.ChatCompletionToolUnionParam {
		return OpenAIChatCompletionFunctionTool(name, "d", map[string]any{"at": map[string]any{"type": "string", "format": "date"}}, nil)
	}
	mine := []openai.ChatCompletionToolUnionParam{tool("a")}
	a := NewMoonshotAdapter(NewMoonshotProvider("k", "http://unused.invalid", nil, nil), openai.ChatCompletionNewParams{Model: "kimi-k3"}, mine, nil)
	require.True(t, a.AddChatCompletionTools([]openai.ChatCompletionToolUnionParam{tool("b")}))
	a.ScopeTools(nil)

	require.Len(t, a.params.Tools, 2)
	for _, tl := range a.params.Tools {
		require.True(t, tl.OfFunction.Function.Strict.Valid())
		require.False(t, tl.OfFunction.Function.Strict.Value)
	}
	require.False(t, mine[0].OfFunction.Function.Strict.Valid())
}

func TestDropLongMoonshotStops(t *testing.T) {
	const long = "a stop sequence that is over 32 bytes"
	for _, tc := range []struct {
		name        string
		stops, kept []string
		dropped     bool
	}{
		{"none", nil, nil, false},
		{"short", []string{"END"}, []string{"END"}, false},
		{"one long", []string{"END", long}, []string{"END"}, true},
		{"only long", []string{long}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := openai.ChatCompletionNewParams{Model: "kimi-k3", Stop: openai.ChatCompletionNewParamsStopUnion{OfStringArray: tc.stops}}
			require.Equal(t, tc.dropped, DropLongMoonshotStops(&p))
			require.Equal(t, tc.kept, p.Stop.OfStringArray)
			if tc.kept == nil {
				require.NotContains(t, chatParamsJSON(t, p), "stop")
			}
		})
	}
}

// Moonshot documents cache hits both under prompt_tokens_details and at the top level.
func TestChatCompletionUsage_MoonshotCachedTokens(t *testing.T) {
	for name, usage := range map[string]string{
		"details":   `{"prompt_tokens":100,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":80}}`,
		"top level": `{"prompt_tokens":100,"completion_tokens":5,"cached_tokens":80}`,
	} {
		t.Run(name, func(t *testing.T) {
			var resp openai.ChatCompletion
			require.NoError(t, json.Unmarshal([]byte(`{"choices":[],"usage":`+usage+`}`), &resp))
			got := chatCompletionUsage(&resp)
			require.EqualValues(t, 100, got.Input)
			require.EqualValues(t, 80, got.CachedInput)
		})
	}
}
