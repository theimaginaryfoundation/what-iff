package provider

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openai/openai-go/v3"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
)

// sseTickServer sends headers, then one SSE comment every tick until total elapses, then
// either ends (stall=false) or holds the connection open silently until the client goes.
func sseTickServer(t *testing.T, tick, total time.Duration, stall bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		flusher := w.(http.Flusher)
		flusher.Flush()
		end := time.After(total)
		ticker := time.NewTicker(tick)
		defer ticker.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-end:
				if stall {
					<-r.Context().Done()
				}
				return
			case <-ticker.C:
				_, _ = w.Write([]byte(": ping\n\n"))
				flusher.Flush()
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func getBody(ctx context.Context, c *http.Client, url string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, err = io.Copy(io.Discard, res.Body)
	return err
}

func requireCallTimeout(t *testing.T, err error, kind string) {
	t.Helper()
	var te *CallTimeoutError
	require.ErrorAs(t, err, &te)
	require.Equal(t, kind, te.Kind)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NotErrorIs(t, err, context.Canceled, "a timeout must not look like the user cancelling")
	require.Equal(t, telemetry.ErrorTypeTimeout, telemetry.ClassifyError(err))
	_, retryable := retryReason(err)
	require.False(t, retryable)
}

func TestCallTimeouts_NonStreamedRequest(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	t.Cleanup(srv.Close)
	c := WithCallTimeouts(nil, CallTimeouts{Request: 50 * time.Millisecond, Stream: time.Minute, StreamIdle: time.Minute})

	requireCallTimeout(t, getBody(t.Context(), c, srv.URL), CallTimeoutRequest)
}

// A healthy stream outlives Request: once SSE headers arrive, Stream and StreamIdle apply.
// It also outlives StreamIdle, since every tick restarts it.
//
// The margins are wide because this test fails if any one delay runs long: the headers must
// arrive within Request, and no gap between ticks may reach StreamIdle. A loaded race-enabled
// run can pause a goroutine for 100ms or more, which a 100ms StreamIdle didn't survive.
func TestCallTimeouts_HealthyStreamOutlivesRequestLimit(t *testing.T) {
	t.Parallel()
	srv := sseTickServer(t, 10*time.Millisecond, time.Second, false)
	c := WithCallTimeouts(nil, CallTimeouts{Request: 100 * time.Millisecond, Stream: 10 * time.Second, StreamIdle: 400 * time.Millisecond})

	require.NoError(t, getBody(t.Context(), c, srv.URL))
}

func TestCallTimeouts_StalledStream(t *testing.T) {
	t.Parallel()
	srv := sseTickServer(t, 10*time.Millisecond, 50*time.Millisecond, true)
	c := WithCallTimeouts(nil, CallTimeouts{Request: time.Minute, Stream: time.Minute, StreamIdle: 100 * time.Millisecond})

	start := time.Now()
	requireCallTimeout(t, getBody(t.Context(), c, srv.URL), CallTimeoutStreamIdle)
	require.Less(t, time.Since(start), 5*time.Second)
}

func TestCallTimeouts_StreamTotal(t *testing.T) {
	t.Parallel()
	srv := sseTickServer(t, 10*time.Millisecond, time.Minute, false)
	c := WithCallTimeouts(nil, CallTimeouts{Request: time.Minute, Stream: 150 * time.Millisecond, StreamIdle: time.Minute})

	requireCallTimeout(t, getBody(t.Context(), c, srv.URL), CallTimeoutStream)
}

func TestCallTimeouts_ZeroDisables(t *testing.T) {
	t.Parallel()
	srv := sseTickServer(t, 10*time.Millisecond, 100*time.Millisecond, false)
	c := WithCallTimeouts(nil, CallTimeouts{})

	require.NoError(t, getBody(t.Context(), c, srv.URL))
}

// The caller cancelling still surfaces as context.Canceled (the user stopped the turn).
func TestCallTimeouts_CallerCancelStaysCanceled(t *testing.T) {
	t.Parallel()
	srv := sseTickServer(t, 10*time.Millisecond, time.Minute, true)
	c := WithCallTimeouts(nil, DefaultCallTimeouts())
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	err := getBody(ctx, c, srv.URL)
	require.Error(t, err)
	var te *CallTimeoutError
	require.False(t, errors.As(err, &te))
}

// End to end through the Anthropic SDK and retryLLMCall: a stream that stalls after
// message_start fails with a timeout after one attempt, and is not reported as a cancel.
func TestClaudeStreaming_StalledStreamTimesOutWithoutRetry(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: message_start\ndata: " +
			`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"test-model","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":0}}}` + "\n\n"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	httpClient := WithCallTimeouts(nil, CallTimeouts{Request: time.Minute, Stream: time.Minute, StreamIdle: 100 * time.Millisecond})
	p := NewClaudeProviderWithBaseURL("k", srv.URL, nil, httpClient)

	_, err := p.CallWithRetryStreaming(t.Context(), claudeTestParams(), func(string) {})
	requireCallTimeout(t, err, CallTimeoutStreamIdle)
	require.Equal(t, int32(1), requests.Load())
}

// A provider that never answers is asked once per call, whichever SDK and client the call goes
// through: the SDKs' own retries would hold the turn for several times the limit.
func TestProviderCalls_TimedOutRequestIsNotSentAgain(t *testing.T) {
	t.Parallel()
	limits := CallTimeouts{Request: 100 * time.Millisecond, Stream: time.Minute, StreamIdle: time.Minute}
	chatParams := openai.ChatCompletionNewParams{Model: "test"}
	claudeCall := func(p *ClaudeProvider) error {
		_, err := p.Call(t.Context(), claudeTestParams())
		return err
	}
	adapterCall := func(a AgentAdapter) error {
		_, _, err := a.Call(t.Context())
		return err
	}
	for name, call := range map[string]func(url string, c *http.Client) error{
		"claude": func(url string, c *http.Client) error {
			return claudeCall(NewClaudeProviderWithBaseURL("k", url, nil, c))
		},
		"claude connection": func(url string, c *http.Client) error {
			return claudeCall(NewConnectionClaudeProvider("k", url, "test", nil, c))
		},
		"chat connection": func(url string, c *http.Client) error {
			return adapterCall(NewConnectionChatAdapter(NewConnectionChatProvider("k", url, "test", "", nil, c), chatParams, nil, nil))
		},
		"gemini": func(url string, c *http.Client) error {
			return adapterCall(NewGeminiAdapter(NewGeminiProvider("k", url, nil, c), chatParams, nil, nil, nil))
		},
		"gemini streaming": func(url string, c *http.Client) error {
			a := NewGeminiAdapter(NewGeminiProvider("k", url, nil, c), chatParams, nil, nil, nil)
			a.SetTextDeltaHandler(func(string) {})
			return adapterCall(a)
		},
		"mistral": func(url string, c *http.Client) error {
			return adapterCall(NewMistralAdapter(NewMistralProvider("k", url, nil, c), chatParams, nil, nil))
		},
		"deepseek": func(url string, c *http.Client) error {
			return adapterCall(NewDeepSeekAdapter(NewDeepSeekProvider("k", url, nil, c), chatParams, nil, nil))
		},
		"qwen": func(url string, c *http.Client) error {
			return adapterCall(NewQwenAdapter(NewQwenProvider("k", url, nil, c), chatParams, nil, nil))
		},
		"meta": func(url string, c *http.Client) error {
			return adapterCall(NewMetaAdapter(NewMetaProvider("k", url, nil, c), chatParams, nil, nil))
		},
		"moonshot": func(url string, c *http.Client) error {
			return adapterCall(NewMoonshotAdapter(NewMoonshotProvider("k", url, nil, c), chatParams, nil, nil))
		},
		"xiaomi": func(url string, c *http.Client) error {
			return adapterCall(NewXiaomiAdapter(NewXiaomiProvider("k", url, nil, c), chatParams, nil, nil))
		},
		"local": func(url string, c *http.Client) error {
			return adapterCall(NewLocalAdapter(NewLocalProvider(url, nil, c), chatParams, nil, nil))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var requests atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				// The server only notices the client going away once the body is read.
				_, _ = io.Copy(io.Discard, r.Body)
				select {
				case <-r.Context().Done():
				case <-time.After(5 * time.Second):
				}
			}))
			t.Cleanup(srv.Close)

			requireCallTimeout(t, call(srv.URL, WithCallTimeouts(nil, limits)), CallTimeoutRequest)
			require.Equal(t, int32(1), requests.Load())
		})
	}
}

// Retries that can help are still made: a server error is tried again.
func TestStopFutileRetries_ServerErrorIsStillRetried(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if requests.Add(1) == 1 {
			w.Header().Set("Retry-After-Ms", "1")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(chatCompletionTextJSON("c1", "hello")))
	}))
	t.Cleanup(srv.Close)

	a := NewDeepSeekAdapter(NewDeepSeekProvider("k", srv.URL, nil, nil), openai.ChatCompletionNewParams{Model: "test"}, nil, nil)
	resp, _, err := a.Call(t.Context())
	require.NoError(t, err)
	require.Equal(t, "hello", resp.Text)
	require.Equal(t, int32(2), requests.Load())
}
