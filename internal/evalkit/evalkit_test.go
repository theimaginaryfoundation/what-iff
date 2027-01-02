package evalkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/openai/openai-go/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
)

func TestLoadEnvFileDoesNotOverride(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	require.NoError(t, os.WriteFile(path, []byte("# comment\nSUMEVAL_TEST_A=\"one\"\nexport SUMEVAL_TEST_B=two\n"), 0o600))
	t.Setenv("SUMEVAL_TEST_B", "kept")
	require.NoError(t, LoadEnvFile(path))
	t.Cleanup(func() { os.Unsetenv("SUMEVAL_TEST_A") })
	assert.Equal(t, "one", os.Getenv("SUMEVAL_TEST_A"))
	assert.Equal(t, "kept", os.Getenv("SUMEVAL_TEST_B"))
}

func TestParsePrices(t *testing.T) {
	p, err := ParsePrices([]string{"gpt-6-luna=0.1/0.8"})
	require.NoError(t, err)
	assert.Equal(t, Price{In: 0.1, Out: 0.8}, p["gpt-6-luna"])
	for _, bad := range []string{"bad", "m=1", "m=-1/2", "m=NaN/1", "m=1/nan", "m=Inf/1", "m=1/+Inf"} {
		_, err = ParsePrices([]string{bad})
		assert.Error(t, err, bad)
	}
}

func TestRetryable(t *testing.T) {
	wrap := func(err error) error { return fmt.Errorf("call: %w", err) }
	assert.False(t, Retryable(wrap(&openai.Error{StatusCode: 401})), "bad key")
	assert.False(t, Retryable(wrap(&openai.Error{StatusCode: 400})), "bad request")
	assert.False(t, Retryable(wrap(&anthropic.Error{StatusCode: 404})), "unknown model")
	assert.True(t, Retryable(wrap(&openai.Error{StatusCode: 429})), "rate limit")
	assert.True(t, Retryable(wrap(&anthropic.Error{StatusCode: 529})), "overloaded")
	assert.True(t, Retryable(wrap(&openai.Error{StatusCode: 408})), "timeout")
	assert.True(t, Retryable(context.DeadlineExceeded), "network/timeout")
}

func TestWithRetry(t *testing.T) {
	prev := retryBackoff
	retryBackoff = func(int) time.Duration { return 0 }
	t.Cleanup(func() { retryBackoff = prev })

	calls := 0
	r, err := WithRetry(context.Background(), func(context.Context) (Reply, error) {
		calls++
		if calls < 3 {
			return Reply{}, errors.New("connection reset")
		}
		return Reply{Text: "ok"}, nil
	})
	require.NoError(t, err)
	assert.Equal(t, "ok", r.Text)
	assert.Equal(t, 3, calls)

	calls = 0
	_, err = WithRetry(context.Background(), func(context.Context) (Reply, error) {
		calls++
		return Reply{}, &openai.Error{StatusCode: 401}
	})
	assert.True(t, Misconfigured(err))
	assert.Equal(t, 1, calls, "a refused key is not retried")

	calls = 0
	own := errors.New("over the cap")
	_, err = WithRetry(context.Background(), func(context.Context) (Reply, error) {
		calls++
		return Reply{}, NoRetry(own)
	})
	assert.ErrorIs(t, err, own)
	assert.Equal(t, 1, calls)
}

func TestUnanswered(t *testing.T) {
	assert.True(t, Unanswered(context.DeadlineExceeded))
	assert.True(t, Unanswered(&openai.Error{StatusCode: 504}))
	assert.False(t, Unanswered(&openai.Error{StatusCode: 429}))
	assert.False(t, Unanswered(&anthropic.Error{StatusCode: 529}))
}

// A retry inside the SDK would be a paid attempt that no caller sees.
func TestSendersDoNotRetry(t *testing.T) {
	t.Setenv("EVALKIT_TEST_KEY", "k")
	for _, api := range []API{APIResponses, APIChat, APIAnthropic} {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)
		s, err := NewSender(api, srv.URL, "EVALKIT_TEST_KEY")
		require.NoError(t, err)
		_, err = s.Send(context.Background(), json.RawMessage(`{}`))
		assert.True(t, Retryable(err))
		assert.EqualValues(t, 1, calls.Load(), string(api))
	}
}

// Each sender posts the rendered body unchanged to its API's path, and reads the reply.
func TestSendersPostTheRenderedBody(t *testing.T) {
	t.Setenv("EVALKIT_TEST_KEY", "k")
	replies := map[API]string{
		APIResponses: `{"id":"r1","object":"response","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[
			{"type":"message","id":"m","role":"assistant","status":"completed","content":[{"type":"output_text","text":"hi","annotations":[]}]},
			{"type":"function_call","id":"f","call_id":"c1","name":"create_memory","arguments":"{}","status":"completed"}],
			"usage":{"input_tokens":10,"input_tokens_details":{"cached_tokens":4},"output_tokens":2,"total_tokens":12}}`,
		APIChat:      `{"id":"c","object":"chat.completion","choices":[{"index":0,"finish_reason":"length","message":{"role":"assistant","content":"hi"}}],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12,"prompt_tokens_details":{"cached_tokens":4}}}`,
		APIAnthropic: `{"id":"a","type":"message","role":"assistant","model":"m","stop_reason":"max_tokens","content":[{"type":"text","text":"hi"}],"usage":{"input_tokens":6,"cache_read_input_tokens":4,"output_tokens":2}}`,
	}
	paths := map[API]string{APIResponses: "/responses", APIChat: "/chat/completions", APIAnthropic: "/v1/messages"}
	req := provider.UtilityRequest{Role: provider.UtilityRoleSimple, Instructions: "Name it <b>.", Input: "hello", MaxOutputTokens: 50}
	for api, reply := range replies {
		t.Run(string(api), func(t *testing.T) {
			var gotPath, gotBody string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				gotPath, gotBody = r.URL.Path, string(b)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, reply)
			}))
			defer srv.Close()
			s, err := NewSender(api, srv.URL, "EVALKIT_TEST_KEY")
			require.NoError(t, err)
			body, err := Render(api, "test-model", req, "")
			require.NoError(t, err)
			got, err := s.Send(context.Background(), body)
			require.NoError(t, err)
			assert.Equal(t, paths[api], gotPath)
			assert.Equal(t, string(body), gotBody)
			assert.Equal(t, "hi", got.Text)
			assert.Equal(t, int64(10), got.InputTokens)
			assert.Equal(t, int64(4), got.CachedTokens)
			assert.True(t, got.Truncated)
			if api == APIResponses {
				assert.Equal(t, []ToolCall{{ID: "c1", Name: "create_memory", Arguments: "{}"}}, got.ToolCalls)
			}
			var m map[string]any
			require.NoError(t, json.Unmarshal(body, &m))
			assert.Equal(t, "test-model", m["model"])
		})
	}
}

func TestNewSenderNeedsAKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	_, err := NewSender(APIResponses, "", "")
	assert.ErrorContains(t, err, "OPENAI_API_KEY")
}

func TestPatterns(t *testing.T) {
	p, err := CompilePatterns([]string{"sub[- ]?4", "miles"})
	require.NoError(t, err)
	ok, m := p.Find("Goal: SUB-4 marathon")
	assert.True(t, ok)
	assert.Equal(t, "SUB-4", m)
	_, err = CompilePatterns(nil)
	assert.Error(t, err)
	_, err = CompilePatterns([]string{"("})
	assert.Error(t, err)
}
