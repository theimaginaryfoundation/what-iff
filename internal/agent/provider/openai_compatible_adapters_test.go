package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/openai/openai-go/v3"
	"github.com/stretchr/testify/require"
)

// The Mistral, DeepSeek, Qwen, Xiaomi, Meta, Moonshot, and Local adapters are near-identical
// wrappers over the same OpenAI-compatible Chat Completions API — this file
// drives them all through one shared table rather than duplicating the same
// assertions for each. Local differs in one respect (no streaming path),
// which is covered by its own dedicated tests at the bottom of this file.

type openAICompatSpec struct {
	name              string
	supportsStreaming bool
	newAdapter        func(baseURL string) AgentAdapter
}

func openAICompatSpecs() []openAICompatSpec {
	params := func() openai.ChatCompletionNewParams { return openai.ChatCompletionNewParams{Model: "test"} }
	return []openAICompatSpec{
		{
			name:              "mistral",
			supportsStreaming: true,
			newAdapter: func(baseURL string) AgentAdapter {
				return NewMistralAdapter(NewMistralProvider("test-key", baseURL, nil, nil), params(), nil, nil)
			},
		},
		{
			name:              "deepseek",
			supportsStreaming: true,
			newAdapter: func(baseURL string) AgentAdapter {
				return NewDeepSeekAdapter(NewDeepSeekProvider("test-key", baseURL, nil, nil), params(), nil, nil)
			},
		},
		{
			name:              "qwen",
			supportsStreaming: true,
			newAdapter: func(baseURL string) AgentAdapter {
				return NewQwenAdapter(NewQwenProvider("test-key", baseURL, nil, nil), params(), nil, nil)
			},
		},
		{
			name:              "xiaomi",
			supportsStreaming: true,
			newAdapter: func(baseURL string) AgentAdapter {
				return NewXiaomiAdapter(NewXiaomiProvider("test-key", baseURL, nil, nil), params(), nil, nil)
			},
		},
		{
			name:              "meta",
			supportsStreaming: true,
			newAdapter: func(baseURL string) AgentAdapter {
				return NewMetaAdapter(NewMetaProvider("test-key", baseURL, nil, nil), params(), nil, nil)
			},
		},
		{
			name:              "moonshot",
			supportsStreaming: true,
			newAdapter: func(baseURL string) AgentAdapter {
				return NewMoonshotAdapter(NewMoonshotProvider("test-key", baseURL, nil, nil), params(), nil, nil)
			},
		},
		{
			name:              "local",
			supportsStreaming: false,
			newAdapter: func(baseURL string) AgentAdapter {
				return NewLocalAdapter(NewLocalProvider(baseURL, nil, nil), params(), nil, nil)
			},
		},
	}
}

func chatCompletionTextJSON(id, text string) string {
	return `{"id":"` + id + `","object":"chat.completion","created":1,"model":"test",` +
		`"choices":[{"index":0,"message":{"role":"assistant","content":"` + text + `"},"finish_reason":"stop"}],` +
		`"usage":{"prompt_tokens":5,"completion_tokens":7,"total_tokens":12}}`
}

func chatCompletionToolCallJSON(id, toolCallID, toolName, args string) string {
	return `{"id":"` + id + `","object":"chat.completion","created":1,"model":"test",` +
		`"choices":[{"index":0,"message":{"role":"assistant","tool_calls":[{"id":"` + toolCallID +
		`","type":"function","function":{"name":"` + toolName + `","arguments":"` + args + `"}}]},"finish_reason":"tool_calls"}],` +
		`"usage":{"prompt_tokens":5,"completion_tokens":7,"total_tokens":12}}`
}

const chatCompletionEmptyChoicesJSON = `{"id":"cmpl-empty","object":"chat.completion","created":1,"model":"test","choices":[],"usage":{"prompt_tokens":1,"completion_tokens":0,"total_tokens":1}}`

// sequencedJSONServer replies to request N with bodies[N] (clamped to the last
// entry), recording each request's raw body so a test can inspect what a
// later call sent — e.g. that AppendToolResults actually folded a tool result
// into the next request, without reaching into adapter-private fields.
func sequencedJSONServer(t *testing.T, bodies []string) (srv *httptest.Server, requestBody func(i int) []byte) {
	t.Helper()
	var mu sync.Mutex
	var seen [][]byte
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		idx := len(seen)
		seen = append(seen, b)
		mu.Unlock()
		if idx >= len(bodies) {
			idx = len(bodies) - 1
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(bodies[idx]))
	}))
	requestBody = func(i int) []byte {
		mu.Lock()
		defer mu.Unlock()
		return seen[i]
	}
	return srv, requestBody
}

func decodeRequestMessages(t *testing.T, body []byte) []map[string]interface{} {
	t.Helper()
	var decoded struct {
		Messages []map[string]interface{} `json:"messages"`
		Tools    []interface{}            `json:"tools"`
	}
	require.NoError(t, json.Unmarshal(body, &decoded))
	return decoded.Messages
}

func TestOpenAICompatibleAdapters_Call_TextResponse(t *testing.T) {
	for _, spec := range openAICompatSpecs() {
		t.Run(spec.name, func(t *testing.T) {
			srv, _ := sequencedJSONServer(t, []string{chatCompletionTextJSON("cmpl-1", "hello there")})
			defer srv.Close()

			a := spec.newAdapter(srv.URL)
			resp, toolUses, err := a.Call(context.Background())
			require.NoError(t, err)
			require.Empty(t, toolUses)
			require.NotNil(t, resp)
			require.Equal(t, "hello there", resp.Text)
			require.Equal(t, int64(5), resp.InputTokens)
			require.Equal(t, int64(7), resp.OutputTokens)
			// The chat's last_message_time comes from CreatedAt; left at zero it read 1970 (#367).
			require.Equal(t, int64(1), resp.CreatedAt)
			require.Zero(t, a.WebSearchCompletedCount())
		})
	}
}

// chatCompletionsSpecs is openAICompatSpecs plus Gemini, whose adapter is separate but answers the
// same way to a final reply.
func chatCompletionsSpecs() []openAICompatSpec {
	return append(openAICompatSpecs(), openAICompatSpec{
		name:              "gemini",
		supportsStreaming: true,
		newAdapter:        func(baseURL string) AgentAdapter { return newTestGeminiAdapter(baseURL) },
	})
}

// The stop reason is how a cut-off reply is told apart from a finished one.
func TestChatCompletionsAdapters_ReportStopReason(t *testing.T) {
	for _, spec := range chatCompletionsSpecs() {
		t.Run(spec.name, func(t *testing.T) {
			srv, _ := sequencedJSONServer(t, []string{chatCompletionReasoningTextJSON("cmpl-1", "", "half an ans", "length")})
			defer srv.Close()

			a := spec.newAdapter(srv.URL)
			resp, _, err := a.Call(context.Background())
			require.NoError(t, err)
			require.Equal(t, "length", resp.StopReason)

			resp, err = a.ForceFinalResponse(context.Background())
			require.NoError(t, err)
			require.Equal(t, "length", resp.StopReason)
		})
	}
}

func TestOpenAICompatibleAdapters_Call_ToolUse(t *testing.T) {
	for _, spec := range openAICompatSpecs() {
		t.Run(spec.name, func(t *testing.T) {
			srv, _ := sequencedJSONServer(t, []string{chatCompletionToolCallJSON("cmpl-2", "call_1", "do_thing", `{\"x\":1}`)})
			defer srv.Close()

			a := spec.newAdapter(srv.URL)
			resp, toolUses, err := a.Call(context.Background())
			require.NoError(t, err)
			require.Nil(t, resp)
			require.Len(t, toolUses, 1)
			require.Equal(t, "call_1", toolUses[0].ID)
			require.Equal(t, "do_thing", toolUses[0].Name)
			require.JSONEq(t, `{"x":1}`, string(toolUses[0].Input))
		})
	}
}

func TestOpenAICompatibleAdapters_Call_NoChoicesError(t *testing.T) {
	for _, spec := range openAICompatSpecs() {
		t.Run(spec.name, func(t *testing.T) {
			srv, _ := sequencedJSONServer(t, []string{chatCompletionEmptyChoicesJSON})
			defer srv.Close()

			a := spec.newAdapter(srv.URL)
			resp, toolUses, err := a.Call(context.Background())
			require.Error(t, err)
			require.Contains(t, err.Error(), "no choices")
			require.Nil(t, resp)
			require.Nil(t, toolUses)
		})
	}
}

func TestChatCompletionsAdapters_ForceFinalResponse_NoChoicesError(t *testing.T) {
	for _, spec := range chatCompletionsSpecs() {
		t.Run(spec.name, func(t *testing.T) {
			srv, _ := sequencedJSONServer(t, []string{chatCompletionEmptyChoicesJSON})
			defer srv.Close()

			resp, err := spec.newAdapter(srv.URL).ForceFinalResponse(context.Background())
			require.ErrorContains(t, err, "no choices")
			require.Nil(t, resp)
		})
	}
}

func TestOpenAICompatibleAdapters_Call_APIErrorIsWrappedNotSafetyViolation(t *testing.T) {
	for _, spec := range openAICompatSpecs() {
		t.Run(spec.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"bad request: invalid model"}}`))
			}))
			defer srv.Close()

			a := spec.newAdapter(srv.URL)
			resp, toolUses, err := a.Call(context.Background())
			require.Error(t, err)
			require.Contains(t, err.Error(), "call failed")
			_, isSafety := IsSafetyViolationError(err)
			require.False(t, isSafety, "a plain API error must not be misclassified as a safety violation")
			require.Nil(t, resp)
			require.Nil(t, toolUses)
		})
	}
}

func TestOpenAICompatibleAdapters_AppendToolResults_FoldsIntoNextCall(t *testing.T) {
	for _, spec := range openAICompatSpecs() {
		t.Run(spec.name, func(t *testing.T) {
			srv, requestBody := sequencedJSONServer(t, []string{
				chatCompletionToolCallJSON("cmpl-3", "call_9", "do_thing", `{}`),
				chatCompletionTextJSON("cmpl-4", "final answer"),
			})
			defer srv.Close()

			a := spec.newAdapter(srv.URL)
			_, toolUses, err := a.Call(context.Background())
			require.NoError(t, err)
			require.Len(t, toolUses, 1)

			a.AppendToolResults([]ToolResult{{ID: toolUses[0].ID, Output: "42"}})

			resp, toolUses2, err := a.Call(context.Background())
			require.NoError(t, err)
			require.Empty(t, toolUses2)
			require.Equal(t, "final answer", resp.Text)

			msgs := decodeRequestMessages(t, requestBody(1))
			require.NotEmpty(t, msgs)
			last := msgs[len(msgs)-1]
			require.Equal(t, "tool", last["role"])
			require.Equal(t, "42", last["content"])
			require.Equal(t, toolUses[0].ID, last["tool_call_id"])
		})
	}
}

// A tool message carries text only, so the images tools made follow the round's tool messages in
// captioned user messages. A local turn is always text-only.
func TestChatCompletionsAdapters_AppendToolResults_SendsImages(t *testing.T) {
	const twoCalls = `{"id":"c","object":"chat.completion","created":1,"model":"test","choices":[{"index":0,"message":{"role":"assistant","tool_calls":[` +
		`{"id":"call_1","type":"function","function":{"name":"draw","arguments":"{}"}},{"id":"call_2","type":"function","function":{"name":"note","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`
	for _, spec := range chatCompletionsSpecs() {
		t.Run(spec.name, func(t *testing.T) {
			srv, requestBody := sequencedJSONServer(t, []string{twoCalls, chatCompletionTextJSON("c2", "nice")})
			defer srv.Close()

			a := spec.newAdapter(srv.URL)
			_, _, err := a.Call(context.Background())
			require.NoError(t, err)
			a.AppendToolResults([]ToolResult{
				{ID: "call_1", Output: "drawn", Images: []UserMessageImage{{RawBytes: []byte("img"), MediaType: "image/png"}}},
				{ID: "call_2", Output: "noted", Images: []UserMessageImage{{MediaType: "image/png"}}},
			})
			_, _, err = a.Call(context.Background())
			require.NoError(t, err)

			msgs := decodeRequestMessages(t, requestBody(1))
			if spec.name == "local" {
				require.Len(t, msgs, 3)
				return
			}
			if spec.name == "mistral" {
				require.Equal(t, map[string]any{"role": "assistant", "content": mistralToolAck}, msgs[3])
				msgs = append(msgs[:3:3], msgs[4:]...)
			}
			require.Len(t, msgs, 4, "the assistant turn, two tool messages and one user message")
			require.Equal(t, "tool", msgs[1]["role"])
			require.Equal(t, "tool", msgs[2]["role"])
			require.Equal(t, "user", msgs[3]["role"])
			require.Equal(t, []any{
				map[string]any{"type": "text", "text": GeneratedToolImageCaption},
				map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,aW1n"}},
			}, msgs[3]["content"])
		})
	}
}

func TestOpenAICompatibleAdapters_AppendToolResults_EmptyOutputDefaultsMessage(t *testing.T) {
	for _, spec := range openAICompatSpecs() {
		t.Run(spec.name, func(t *testing.T) {
			srv, requestBody := sequencedJSONServer(t, []string{
				chatCompletionToolCallJSON("cmpl-5", "call_e", "do_thing", `{}`),
				chatCompletionTextJSON("cmpl-6", "ok"),
			})
			defer srv.Close()

			a := spec.newAdapter(srv.URL)
			_, toolUses, err := a.Call(context.Background())
			require.NoError(t, err)
			require.Len(t, toolUses, 1)

			a.AppendToolResults([]ToolResult{{ID: toolUses[0].ID, Output: "", IsErr: true}})
			_, _, err = a.Call(context.Background())
			require.NoError(t, err)

			msgs := decodeRequestMessages(t, requestBody(1))
			last := msgs[len(msgs)-1]
			require.Equal(t, "unknown error occurred", last["content"])
		})
	}
}

func TestOpenAICompatibleAdapters_ForceFinalResponse(t *testing.T) {
	for _, spec := range openAICompatSpecs() {
		t.Run(spec.name, func(t *testing.T) {
			srv, requestBody := sequencedJSONServer(t, []string{chatCompletionTextJSON("cmpl-7", "final")})
			defer srv.Close()

			a := spec.newAdapter(srv.URL)
			resp, err := a.ForceFinalResponse(context.Background())
			require.NoError(t, err)
			require.Equal(t, "final", resp.Text)

			var decoded struct {
				Tools []interface{} `json:"tools"`
			}
			require.NoError(t, json.Unmarshal(requestBody(0), &decoded))
			require.Empty(t, decoded.Tools, "ForceFinalResponse must strip the tool list")

			msgs := decodeRequestMessages(t, requestBody(0))
			last := msgs[len(msgs)-1]
			require.Equal(t, "user", last["role"])
			require.Contains(t, last["content"], "final response")
		})
	}
}

func TestOpenAICompatibleAdapters_SetTextDeltaHandlerEnablesStreaming(t *testing.T) {
	for _, spec := range openAICompatSpecs() {
		if !spec.supportsStreaming {
			continue
		}
		t.Run(spec.name, func(t *testing.T) {
			frames := []string{
				`{"id":"s1","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{"role":"assistant","content":"Hi"},"finish_reason":null}]}`,
				`{"id":"s1","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{"content":" there"},"finish_reason":"stop"}]}`,
				`{"id":"s1","object":"chat.completion.chunk","created":1,"model":"test","choices":[],"usage":{"prompt_tokens":2,"completion_tokens":2,"total_tokens":4}}`,
			}
			srv := sseServer(t, frames)
			defer srv.Close()

			a := spec.newAdapter(srv.URL)
			var deltas []string
			a.SetTextDeltaHandler(func(d string) { deltas = append(deltas, d) })

			resp, toolUses, err := a.Call(context.Background())
			require.NoError(t, err)
			require.Empty(t, toolUses)
			require.Equal(t, []string{"Hi", " there"}, deltas)
			require.Equal(t, "Hi there", resp.Text)
			require.Equal(t, int64(1), resp.CreatedAt)
		})
	}
}

// Local has no streaming path at all: LocalProvider has no CallStreaming, and
// LocalAdapter.Call always issues a plain (non-streaming) request even once a
// delta handler is set. A local server that only understands non-streaming
// JSON responses proves this — a stray SSE-shaped request would fail to parse.
func TestLocalAdapter_TextDeltaHandlerNeverInvoked(t *testing.T) {
	srv, _ := sequencedJSONServer(t, []string{chatCompletionTextJSON("cmpl-l", "local reply")})
	defer srv.Close()

	a := NewLocalAdapter(NewLocalProvider(srv.URL, nil, nil), openai.ChatCompletionNewParams{Model: "test"}, nil, nil)
	a.SetTextDeltaHandler(func(d string) { t.Fatalf("unexpected text delta %q: local adapter must never stream", d) })

	resp, toolUses, err := a.Call(context.Background())
	require.NoError(t, err)
	require.Empty(t, toolUses)
	require.Equal(t, "local reply", resp.Text)
}

func TestLocalAdapter_DisabledToolsAreFilteredAtConstruction(t *testing.T) {
	tools := []openai.ChatCompletionToolUnionParam{
		openai.ChatCompletionFunctionTool(openai.FunctionDefinitionParam{Name: "enabled_tool"}),
		openai.ChatCompletionFunctionTool(openai.FunctionDefinitionParam{Name: "disabled_tool"}),
	}
	a := NewLocalAdapter(
		NewLocalProvider("http://unused.invalid", nil, nil),
		openai.ChatCompletionNewParams{Model: "test"},
		tools,
		map[string]bool{"disabled_tool": true},
	)
	require.Len(t, a.params.Tools, 1)
	require.Equal(t, "enabled_tool", a.params.Tools[0].OfFunction.Function.Name)
}

func TestOpenAICompatibleAdapters_DisabledToolsAreFilteredAtConstruction(t *testing.T) {
	tools := []openai.ChatCompletionToolUnionParam{
		openai.ChatCompletionFunctionTool(openai.FunctionDefinitionParam{Name: "enabled_tool"}),
		openai.ChatCompletionFunctionTool(openai.FunctionDefinitionParam{Name: "disabled_tool"}),
	}
	disabled := map[string]bool{"disabled_tool": true}

	require.Len(t, NewMistralAdapter(NewMistralProvider("k", "http://unused.invalid", nil, nil), openai.ChatCompletionNewParams{Model: "test"}, tools, disabled).params.Tools, 1)
	require.Len(t, NewDeepSeekAdapter(NewDeepSeekProvider("k", "http://unused.invalid", nil, nil), openai.ChatCompletionNewParams{Model: "test"}, tools, disabled).params.Tools, 1)
	require.Len(t, NewQwenAdapter(NewQwenProvider("k", "http://unused.invalid", nil, nil), openai.ChatCompletionNewParams{Model: "test"}, tools, disabled).params.Tools, 1)
	require.Len(t, NewXiaomiAdapter(NewXiaomiProvider("k", "http://unused.invalid", nil, nil), openai.ChatCompletionNewParams{Model: "test"}, tools, disabled).params.Tools, 1)
	require.Len(t, NewMetaAdapter(NewMetaProvider("k", "http://unused.invalid", nil, nil), openai.ChatCompletionNewParams{Model: "test"}, tools, disabled).params.Tools, 1)
	require.Len(t, NewMoonshotAdapter(NewMoonshotProvider("k", "http://unused.invalid", nil, nil), openai.ChatCompletionNewParams{Model: "test"}, tools, disabled).params.Tools, 1)
}

func TestDefaultBaseURLFallbacks(t *testing.T) {
	require.NotEmpty(t, DefaultMistralBaseURL)
	require.NotEmpty(t, DefaultDeepSeekBaseURL)
	require.NotEmpty(t, DefaultQwenBaseURL)
	require.NotEmpty(t, DefaultXiaomiBaseURL)
	require.NotEmpty(t, DefaultMetaBaseURL)
	require.NotEmpty(t, DefaultMoonshotBaseURL)
	require.NotEmpty(t, DefaultLocalBaseURL)

	// An empty baseURL argument must fall back to the provider's documented
	// default rather than leaving the SDK client with no base URL at all.
	require.NotNil(t, NewMistralProvider("k", "", nil, nil))
	require.NotNil(t, NewDeepSeekProvider("k", "", nil, nil))
	require.NotNil(t, NewQwenProvider("k", "", nil, nil))
	require.NotNil(t, NewXiaomiProvider("k", "", nil, nil))
	require.NotNil(t, NewMetaProvider("k", "", nil, nil))
	require.NotNil(t, NewMoonshotProvider("k", "", nil, nil))
	require.NotNil(t, NewLocalProvider("", nil, nil))
}

// Regression for #143: when the model context keeps a user image (vision-capable
// MiMo), the Xiaomi adapter must put it on the wire as an OpenAI-style multimodal
// content array — a text part plus an image_url part carrying a base64 data URI.
func TestXiaomiAdapter_SendsUserImageAsImageURLPart(t *testing.T) {
	srv, requestBody := sequencedJSONServer(t, []string{chatCompletionTextJSON("cmpl-img", "a cat")})
	defer srv.Close()

	mc := &ModelContext{}
	mc.AppendUserMessage(RoleUser, "what is this?", []UserMessageImage{
		{RawBytes: []byte{0x89, 0x50, 0x4e, 0x47}, MediaType: "image/png"},
	}, false)
	params := mc.BuildOpenAIChatCompletionParams("mimo-v2.6-pro")

	a := NewXiaomiAdapter(NewXiaomiProvider("test-key", srv.URL, nil, nil), params, nil, nil)
	resp, _, err := a.Call(context.Background())
	require.NoError(t, err)
	require.Equal(t, "a cat", resp.Text)

	msgs := decodeRequestMessages(t, requestBody(0))
	var userContent []interface{}
	for _, m := range msgs {
		if m["role"] == "user" {
			if c, ok := m["content"].([]interface{}); ok {
				userContent = c
			}
		}
	}
	require.NotEmpty(t, userContent, "user message must be a multimodal content array")

	var sawText, sawImage bool
	for _, raw := range userContent {
		part := raw.(map[string]interface{})
		switch part["type"] {
		case "text":
			sawText = sawText || part["text"] == "what is this?"
		case "image_url":
			img := part["image_url"].(map[string]interface{})
			require.Equal(t, "data:image/png;base64,iVBORw==", img["url"])
			sawImage = true
		}
	}
	require.True(t, sawText, "text part missing")
	require.True(t, sawImage, "image_url part missing")
}
