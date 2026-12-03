package provider

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// retryingClient is newTestClient with retries switched on, matching how the
// real providers build their clients (option.WithMaxRetries(2)).
func retryingClient(baseURL string) *openai.Client {
	c := openai.NewClient(
		option.WithAPIKey("test-key"),
		option.WithBaseURL(baseURL),
		option.WithMaxRetries(2),
	)
	return &c
}

func deltaFrame(content string) string {
	return `{"id":"cmpl-1","object":"chat.completion.chunk","created":1,"model":"test",` +
		`"choices":[{"index":0,"delta":{"content":"` + content + `"},"finish_reason":null}]}`
}

// sseServer returns a test server that streams the given SSE data frames as a
// Chat Completions stream, followed by the terminating [DONE] sentinel.
func sseServer(t *testing.T, frames []string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, ok := w.(http.Flusher)
		require.True(t, ok, "test server response writer must support flushing")
		for _, f := range frames {
			_, _ = w.Write([]byte("data: " + f + "\n\n"))
			flusher.Flush()
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
		flusher.Flush()
	}))
}

func newTestClient(baseURL string) *openai.Client {
	c := openai.NewClient(
		option.WithAPIKey("test-key"),
		option.WithBaseURL(baseURL),
	)
	return &c
}

func TestStreamChatCompletion_ForwardsTextDeltasAndAccumulates(t *testing.T) {
	t.Parallel()
	frames := []string{
		`{"id":"cmpl-1","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{"role":"assistant","content":"Hello"},"finish_reason":null}]}`,
		`{"id":"cmpl-1","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{"content":", world"},"finish_reason":null}]}`,
		`{"id":"cmpl-1","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		`{"id":"cmpl-1","object":"chat.completion.chunk","created":1,"model":"test","choices":[],"usage":{"prompt_tokens":12,"completion_tokens":34,"total_tokens":46}}`,
	}
	srv := sseServer(t, frames)
	defer srv.Close()

	var deltas []string
	resp, err := streamChatCompletion(
		t.Context(),
		newTestClient(srv.URL),
		openai.ChatCompletionNewParams{Model: "test"},
		func(d string) { deltas = append(deltas, d) },
	)
	require.NoError(t, err)
	require.Equal(t, []string{"Hello", ", world"}, deltas)
	require.NotNil(t, resp)
	require.Equal(t, "Hello, world", ExtractChatCompletionText(resp))
	inputTokens, outputTokens := chatCompletionTokenUsage(resp)
	require.Equal(t, int64(12), inputTokens)
	require.Equal(t, int64(34), outputTokens)
}

// TestStreamChatCompletion_DoesNotSumRepeatedUsage pins the fix for the Gemini
// token-inflation bug. Gemini's OpenAI-compatible streaming repeats a full,
// cumulative usage block on every SSE chunk (unlike OpenAI, which sends it only
// in the final chunk). The accumulator sums chunk.Usage, so without correction
// the reported prompt tokens would be multiplied by the number of usage-bearing
// chunks. streamChatCompletion must instead report the last chunk's usage as the
// authoritative total.
func TestStreamChatCompletion_DoesNotSumRepeatedUsage(t *testing.T) {
	t.Parallel()
	// Each content chunk carries the same cumulative usage, Gemini-style. Summing
	// would give prompt_tokens 80000*3 = 240000; the correct answer is 80000.
	frames := []string{
		`{"id":"cmpl-9","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{"role":"assistant","content":"Hel"},"finish_reason":null}],"usage":{"prompt_tokens":80000,"completion_tokens":1,"total_tokens":80001}}`,
		`{"id":"cmpl-9","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{"content":"lo"},"finish_reason":null}],"usage":{"prompt_tokens":80000,"completion_tokens":2,"total_tokens":80002}}`,
		`{"id":"cmpl-9","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":80000,"completion_tokens":3,"total_tokens":80003}}`,
	}
	srv := sseServer(t, frames)
	defer srv.Close()

	resp, err := streamChatCompletion(
		t.Context(),
		newTestClient(srv.URL),
		openai.ChatCompletionNewParams{Model: "test"},
		nil,
	)
	require.NoError(t, err)
	require.Equal(t, "Hello", ExtractChatCompletionText(resp))
	inputTokens, outputTokens := chatCompletionTokenUsage(resp)
	require.Equal(t, int64(80000), inputTokens, "prompt tokens must be the final chunk's value, not the per-chunk sum")
	require.Equal(t, int64(3), outputTokens, "completion tokens must be the final chunk's cumulative value, not the sum")
}

func TestStreamChatCompletion_AccumulatesToolCallsWithoutDeltas(t *testing.T) {
	t.Parallel()
	frames := []string{
		`{"id":"cmpl-2","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"do_thing","arguments":"{\"x\":1}"}}]},"finish_reason":null}]}`,
		`{"id":"cmpl-2","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
	}
	srv := sseServer(t, frames)
	defer srv.Close()

	resp, err := streamChatCompletion(
		t.Context(),
		newTestClient(srv.URL),
		openai.ChatCompletionNewParams{Model: "test"},
		func(d string) { t.Fatalf("unexpected text delta %q on tool-call turn", d) },
	)
	require.NoError(t, err)

	toolUses := extractChatCompletionToolUses(resp)
	require.Len(t, toolUses, 1)
	require.Equal(t, "do_thing", toolUses[0].Name)
	require.Equal(t, "call_1", toolUses[0].ID)
	require.Equal(t, `{"x":1}`, string(toolUses[0].Input))
}

func TestStreamChatCompletion_NilHandlerStillAccumulates(t *testing.T) {
	t.Parallel()
	frames := []string{
		`{"id":"cmpl-3","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`,
	}
	srv := sseServer(t, frames)
	defer srv.Close()

	resp, err := streamChatCompletion(
		t.Context(),
		newTestClient(srv.URL),
		openai.ChatCompletionNewParams{Model: "test"},
		nil,
	)
	require.NoError(t, err)
	require.Equal(t, "ok", ExtractChatCompletionText(resp))
}

func TestChatCompletionTokenUsage_MissingUsageReturnsZero(t *testing.T) {
	t.Parallel()
	in, out := chatCompletionTokenUsage(&openai.ChatCompletion{})
	require.Zero(t, in)
	require.Zero(t, out)

	in, out = chatCompletionTokenUsage(nil)
	require.Zero(t, in)
	require.Zero(t, out)
}

func TestStreamChatCompletion_EmptyStreamErrors(t *testing.T) {
	t.Parallel()
	srv := sseServer(t, nil)
	defer srv.Close()

	_, err := streamChatCompletion(
		t.Context(),
		newTestClient(srv.URL),
		openai.ChatCompletionNewParams{Model: "test"},
		nil,
	)
	require.Error(t, err)
	require.True(t, strings.Contains(err.Error(), "no chunks"))
}

// The invariant documented on streamChatCompletion: openai-go decides retries
// from the response status line and headers, before any SSE body is read, so a
// stream that has already delivered chunks can never be re-issued. That is why
// this path carries no "delta already emitted" guard while the Claude and OpenAI
// Responses paths — which wrap their calls in application-level retry loops — do.
//
// If an SDK upgrade ever made retries reach into a started stream, a retry would
// re-send text the user had already seen. This test fails if that happens.
func TestStreamChatCompletion_DoesNotRetryAfterDeltasDelivered(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, ok := w.(http.Flusher)
		require.True(t, ok, "test server response writer must support flushing")
		for _, content := range []string{"Hel", "lo"} {
			_, _ = w.Write([]byte("data: " + deltaFrame(content) + "\n\n"))
			flusher.Flush()
		}
		// Abort mid-stream, after real content and with no [DONE]. A transport
		// failure is the only retryable-looking error reachable at this point,
		// since the 200 status was already sent before the first chunk.
		panic(http.ErrAbortHandler)
	}))
	defer srv.Close()

	var deltas []string
	_, err := streamChatCompletion(
		t.Context(),
		retryingClient(srv.URL),
		openai.ChatCompletionNewParams{Model: "test"},
		func(d string) { deltas = append(deltas, d) },
	)

	require.Error(t, err, "an aborted stream must surface as an error, not a silent truncation")
	require.Equal(t, []string{"Hel", "lo"}, deltas, "content was delivered before the abort")
	require.EqualValues(t, 1, requests.Load(),
		"WithMaxRetries(2) must not re-issue a stream that already delivered chunks")
}

// Control for the test above. Without this, a request count of 1 there could
// mean the invariant holds or merely that retries never fire in this harness.
// Here the failure precedes the body, so the SDK does retry — proving the
// counter can observe a retry when one happens.
func TestStreamChatCompletion_DoesRetryWhenFailurePrecedesTheBody(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) == 1 {
			// 500 is retryable and arrives before any SSE body.
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"message":"transient"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, ok := w.(http.Flusher)
		require.True(t, ok, "test server response writer must support flushing")
		_, _ = w.Write([]byte("data: " + deltaFrame("recovered") + "\n\n"))
		flusher.Flush()
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
		flusher.Flush()
	}))
	defer srv.Close()

	var deltas []string
	resp, err := streamChatCompletion(
		t.Context(),
		retryingClient(srv.URL),
		openai.ChatCompletionNewParams{Model: "test"},
		func(d string) { deltas = append(deltas, d) },
	)

	require.NoError(t, err)
	require.Equal(t, []string{"recovered"}, deltas)
	require.NotNil(t, resp)
	require.EqualValues(t, 2, requests.Load(),
		"a pre-body 500 must be retried, or the sibling test proves nothing")
}

// toolCallFrame is one chunk carrying the given tool-call deltas (a JSON array body).
func toolCallFrame(deltas string) string {
	return `{"id":"cmpl-tc","object":"chat.completion.chunk","created":1,"model":"test",` +
		`"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[` + deltas + `]},"finish_reason":null}]}`
}

// Google's OpenAI-compatible endpoint sends parallel tool calls one complete call per chunk, with
// an id and no index (recorded from gemini-4-hydrogen, signature shortened). Each must stay its
// own call: before, both landed in slot 0 as "web_searchfetch_page" with arguments "{…}{…}".
func TestStreamChatCompletion_SplitsParallelToolCallsWithoutIndex(t *testing.T) {
	t.Parallel()
	frames := []string{
		toolCallFrame(`{"extra_content":{"google":{"thought_signature":"sig-1"}},"function":{"arguments":"{\"query\":\"andromeda galaxy distance\"}","name":"web_search"},"id":"call_9604021867884571247","type":"function"}`),
		toolCallFrame(`{"function":{"arguments":"{\"url\":\"https://example.com\"}","name":"fetch_page"},"id":"call_9604021867884569422","type":"function"}`),
		`{"id":"cmpl-tc","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{"role":"assistant"},"finish_reason":"stop"}]}`,
	}
	srv := sseServer(t, frames)
	defer srv.Close()

	signatures := map[int64]string{}
	resp, err := streamChatCompletionCapturing(t.Context(), newTestClient(srv.URL), openai.ChatCompletionNewParams{Model: "test"},
		chatCompletionStreamHooks{onToolCallDelta: func(index int64, raw string) {
			if sig := gjson.Get(raw, "extra_content.google.thought_signature").String(); sig != "" {
				signatures[index] = sig
			}
		}})
	require.NoError(t, err)

	toolUses := extractChatCompletionToolUses(resp)
	require.Len(t, toolUses, 2)
	require.Equal(t, "web_search", toolUses[0].Name)
	require.Equal(t, "call_9604021867884571247", toolUses[0].ID)
	require.JSONEq(t, `{"query":"andromeda galaxy distance"}`, string(toolUses[0].Input))
	require.Equal(t, "fetch_page", toolUses[1].Name)
	require.Equal(t, "call_9604021867884569422", toolUses[1].ID)
	require.JSONEq(t, `{"url":"https://example.com"}`, string(toolUses[1].Input))
	// The signature stays with the call that carried it (the replay re-attaches it by slot).
	require.Equal(t, map[int64]string{0: "sig-1"}, signatures)
}

// OpenAI's own shape: every delta has an index, the id only the first, and arguments arrive in
// pieces, here interleaved across two calls. Slots must match the indices, unchanged.
func TestStreamChatCompletion_KeepsIndexedToolCallFragmentsTogether(t *testing.T) {
	t.Parallel()
	frames := []string{
		toolCallFrame(`{"index":0,"id":"call_a","type":"function","function":{"name":"web_search","arguments":""}}`),
		toolCallFrame(`{"index":1,"id":"call_b","type":"function","function":{"name":"fetch_page","arguments":"{\"url\":"}}`),
		toolCallFrame(`{"index":0,"function":{"arguments":"{\"query\":\"m31\"}"}}`),
		toolCallFrame(`{"index":1,"function":{"arguments":"\"https://example.com\"}"}}`),
	}
	srv := sseServer(t, frames)
	defer srv.Close()

	resp, err := streamChatCompletion(t.Context(), newTestClient(srv.URL), openai.ChatCompletionNewParams{Model: "test"}, nil)
	require.NoError(t, err)

	toolUses := extractChatCompletionToolUses(resp)
	require.Len(t, toolUses, 2)
	require.Equal(t, "call_a", toolUses[0].ID)
	require.Equal(t, "web_search", toolUses[0].Name)
	require.JSONEq(t, `{"query":"m31"}`, string(toolUses[0].Input))
	require.Equal(t, "call_b", toolUses[1].ID)
	require.Equal(t, "fetch_page", toolUses[1].Name)
	require.JSONEq(t, `{"url":"https://example.com"}`, string(toolUses[1].Input))
}

// A delta with neither id nor index continues the call before it.
func TestStreamChatCompletion_ContinuesToolCallWithoutIDOrIndex(t *testing.T) {
	t.Parallel()
	frames := []string{
		toolCallFrame(`{"id":"call_a","type":"function","function":{"name":"web_search","arguments":"{\"query\":"}}`),
		toolCallFrame(`{"function":{"arguments":"\"m31\"}"}}`),
	}
	srv := sseServer(t, frames)
	defer srv.Close()

	resp, err := streamChatCompletion(t.Context(), newTestClient(srv.URL), openai.ChatCompletionNewParams{Model: "test"}, nil)
	require.NoError(t, err)

	toolUses := extractChatCompletionToolUses(resp)
	require.Len(t, toolUses, 1)
	require.Equal(t, "web_search", toolUses[0].Name)
	require.JSONEq(t, `{"query":"m31"}`, string(toolUses[0].Input))
}
