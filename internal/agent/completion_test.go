package agent

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// completionMessages is a multi-turn completion input: two system messages, an earlier exchange
// and the ask.
var completionMessages = []models.CompletionMessage{
	{Role: models.CompletionRoleSystem, Text: "Extract memories."},
	{Role: models.CompletionRoleUser, Text: "earlier"},
	{Role: models.CompletionRoleAssistant, Text: "noted"},
	{Role: models.CompletionRoleSystem, Text: "Answer in JSON."},
	{Role: models.CompletionRoleUser, Text: "I like tea"},
}

// A connection model goes through its connection's Chat Completions API with the request's
// messages, cap, stop sequences and JSON mode, and nothing sampling-related; the call is gated
// and recorded as the caller's chat usage, tagged with its source.
func TestComplete_ConnectionModelSendsTheRequestAndMetersIt(t *testing.T) {
	f := newConnectionFixture(t)
	rec := newChatCompletionsRecorder(t, http.StatusOK, chatCompletionTextBody(`{\"m\":1}`))
	f.serve(f.aliceModel, ConnectionEndpoint{Preset: "custom", Flavor: ConnectionFlavorOpenAI, BaseURL: rec.srv.URL + "/v1", Key: "connection-key"})
	meter := &recordingMeter{allow: true}
	f.a.meter = meter

	out, err := f.a.Complete(context.Background(), models.CompletionRequest{
		UserID: f.alice, ModelID: f.aliceModel.ID, Messages: completionMessages,
		MaxOutputTokens: 4000, JSONObject: true, Stop: []string{"END"}, Source: "gateway",
	})
	require.NoError(t, err)
	require.Equal(t, `{"m":1}`, out.Text)
	require.Equal(t, f.aliceModel.Name, out.Model)
	require.Equal(t, models.CompletionFinishStop, out.FinishReason)
	require.EqualValues(t, 11, out.InputTokens)
	require.EqualValues(t, 3, out.OutputTokens)

	require.Equal(t, []string{"/v1/chat/completions"}, rec.paths)
	body := rec.bodies[0]
	require.Equal(t, f.aliceModel.Name, body["model"])
	msgs := body["messages"].([]any)
	require.Len(t, msgs, 4)
	require.Equal(t, map[string]any{"role": "system", "content": "Extract memories.\n\nAnswer in JSON."}, msgs[0])
	require.Equal(t, "assistant", msgs[2].(map[string]any)["role"])
	require.Equal(t, "I like tea", msgs[3].(map[string]any)["content"])
	require.Equal(t, []any{"END"}, body["stop"])
	require.Equal(t, map[string]any{"type": "json_object"}, body["response_format"])
	require.Contains(t, body, "max_completion_tokens")
	for _, k := range []string{"temperature", "top_p", "tools"} {
		require.NotContains(t, body, k)
	}

	require.Equal(t, []string{models.ActionTypeChatMessage}, meter.checks)
	require.Len(t, meter.records, 1)
	u := meter.records[0]
	require.Equal(t, f.alice, u.UserID)
	require.Equal(t, "gateway", u.Source)
	require.True(t, u.OwnKey)
	require.True(t, u.CallsReported)
	require.Equal(t, []metering.CallUsage{{Model: f.aliceModel.Name, InputTokens: 11, OutputTokens: 3}}, u.Calls)
}

// Another account's connection model, an unknown id and a refused quota all fail before anything
// is sent; a refused quota records nothing.
func TestComplete_RefusesBeforeSending(t *testing.T) {
	f := newConnectionFixture(t)
	rec := newChatCompletionsRecorder(t, http.StatusOK, chatCompletionTextBody("x"))
	f.serve(f.aliceModel, ConnectionEndpoint{Preset: "custom", Flavor: ConnectionFlavorOpenAI, BaseURL: rec.srv.URL + "/v1"})
	f.serve(f.bobModel, ConnectionEndpoint{Preset: "custom", Flavor: ConnectionFlavorOpenAI, BaseURL: rec.srv.URL + "/v1"})
	meter := &recordingMeter{allow: false}
	f.a.meter = meter
	ask := []models.CompletionMessage{{Role: models.CompletionRoleUser, Text: "hi"}}
	ctx := context.Background()

	_, err := f.a.Complete(ctx, models.CompletionRequest{UserID: f.alice, ModelID: f.bobModel.ID, Messages: ask})
	require.ErrorIs(t, err, ErrTurnModelUnavailable)
	_, err = f.a.Complete(ctx, models.CompletionRequest{UserID: f.alice, ModelID: uuid.New(), Messages: ask})
	require.ErrorIs(t, err, ErrTurnModelUnavailable)
	_, err = f.a.Complete(ctx, models.CompletionRequest{UserID: f.alice, ModelID: f.aliceModel.ID, Messages: ask})
	require.ErrorIs(t, err, ErrQuotaExceeded)
	_, err = f.a.Complete(ctx, models.CompletionRequest{UserID: f.alice, ModelID: f.aliceModel.ID})
	require.ErrorIs(t, err, models.ErrInvalidCompletionRequest)

	require.Zero(t, rec.requests())
	require.Empty(t, meter.records)
}

// A provider's refusal comes back as a CompletionCallError with its status and its own message,
// never with the connection's key in it, and is not recorded.
func TestComplete_ProviderErrorKeepsStatusAndHidesTheKey(t *testing.T) {
	f := newConnectionFixture(t)
	rec := newChatCompletionsRecorder(t, http.StatusBadRequest, `{"error":{"message":"response_format is not supported for key sk-secret-connection-key","type":"invalid_request_error"}}`)
	f.serve(f.aliceModel, ConnectionEndpoint{Preset: "custom", Flavor: ConnectionFlavorOpenAI, BaseURL: rec.srv.URL + "/v1", Key: "sk-secret-connection-key"})
	meter := &recordingMeter{allow: true}
	f.a.meter = meter

	_, err := f.a.Complete(context.Background(), models.CompletionRequest{
		UserID: f.alice, ModelID: f.aliceModel.ID, JSONObject: true,
		Messages: []models.CompletionMessage{{Role: models.CompletionRoleUser, Text: "hi"}},
	})
	var callErr *CompletionCallError
	require.ErrorAs(t, err, &callErr)
	require.Equal(t, http.StatusBadRequest, callErr.Status)
	require.Contains(t, callErr.ProviderMessage(), "response_format is not supported")
	require.NotContains(t, callErr.ProviderMessage(), "sk-secret-connection-key")
	require.NotContains(t, callErr.Error(), "sk-secret-connection-key")
	require.Empty(t, meter.records)
}

// A connection that is gone is unreachable, not a provider failure.
func TestComplete_UnreachableConnection(t *testing.T) {
	f := newConnectionFixture(t)
	f.a.connections = ConnectionResolverFunc(func(context.Context, uuid.UUID, uuid.UUID) (ConnectionEndpoint, error) {
		return ConnectionEndpoint{}, errors.New("gone")
	})
	_, err := f.a.Complete(context.Background(), models.CompletionRequest{
		UserID: f.alice, ModelID: f.aliceModel.ID,
		Messages: []models.CompletionMessage{{Role: models.CompletionRoleUser, Text: "hi"}},
	})
	require.ErrorIs(t, err, ErrCompletionModelUnreachable)
}

// An Anthropic-compatible model gets the system text, a JSON instruction (the Messages API has
// no JSON mode) and the stop sequences.
func TestCompleteOn_AnthropicMessages(t *testing.T) {
	t.Parallel()
	srv, path, req := recordingServer(t, `{"id":"m","type":"message","role":"assistant","model":"claude-haiku-4-5","content":[{"type":"text","text":"{}"}],"stop_reason":"max_tokens","usage":{"input_tokens":4,"cache_read_input_tokens":6,"output_tokens":2}}`)
	a := &Agent{ClaudeProvider: provider.NewClaudeProviderWithBaseURL("k", srv.URL, nil, nil)}

	out, err := a.completeOn(context.Background(), utilityTarget{name: "claude-haiku-4-5"}, models.CompletionRequest{
		Messages: completionMessages, JSONObject: true, Stop: []string{"END"}, MaxOutputTokens: 50,
	})
	require.NoError(t, err)
	require.Equal(t, "/v1/messages", *path)
	require.Equal(t, "{}", out.Text)
	require.Equal(t, models.CompletionFinishLength, out.FinishReason)
	require.EqualValues(t, 10, out.InputTokens)
	require.EqualValues(t, 6, out.CachedInputTokens)
	system := (*req)["system"].([]any)
	require.Len(t, system, 2)
	require.Equal(t, provider.CompletionJSONInstruction, system[1].(map[string]any)["text"])
	require.Equal(t, []any{"END"}, (*req)["stop_sequences"])
	require.EqualValues(t, 50, (*req)["max_tokens"])
	require.Len(t, (*req)["messages"].([]any), 3)
	require.NotContains(t, *req, "temperature")
}

// OpenAI's own models go through the Responses API, unstored, with JSON mode; it takes no stop
// sequences, so the reply is cut at the first one.
func TestCompleteOn_ResponsesCutsAtStop(t *testing.T) {
	t.Parallel()
	srv, _, req := recordingServer(t, `{"id":"r","object":"response","status":"completed","output":[{"type":"message","id":"m","role":"assistant","status":"completed","content":[{"type":"output_text","text":"one END two","annotations":[]}]}],"usage":{"input_tokens":9,"input_tokens_details":{"cached_tokens":4},"output_tokens":5,"output_tokens_details":{"reasoning_tokens":2},"total_tokens":14}}`)
	client := openai.NewClient(option.WithAPIKey("k"), option.WithBaseURL(srv.URL))
	a := &Agent{OpenAIProvider: provider.NewOpenAIProvider(nil, &client, nil, nil)}

	out, err := a.completeOn(context.Background(), utilityTarget{name: "gpt-5.4-mini", provider: string(models.ModelProviderOpenAI)}, models.CompletionRequest{
		Messages: completionMessages, JSONObject: true, Stop: []string{"END"},
	})
	require.NoError(t, err)
	require.Equal(t, "one ", out.Text)
	require.Equal(t, models.CompletionFinishStop, out.FinishReason)
	require.EqualValues(t, 4, out.CachedInputTokens)
	require.EqualValues(t, 2, out.ReasoningTokens)
	got := *req
	require.Equal(t, false, got["store"])
	require.Equal(t, "Extract memories.\n\nAnswer in JSON.", got["instructions"])
	require.Equal(t, "json_object", got["text"].(map[string]any)["format"].(map[string]any)["type"])
	require.NotContains(t, got, "stop")
	require.Len(t, got["input"].([]any), 3)
}

// A completion is metered with every count its provider reported: cached input, reasoning, a
// cut-off call that was made again, and the OpenAI-style names an Anthropic-compatible API may use.
func TestCompleteOn_ReportsAllUsage(t *testing.T) {
	t.Parallel()
	chatBody := func(content, finish string) string {
		return `{"id":"c","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"` + content + `"},"finish_reason":"` + finish + `"}],` +
			`"usage":{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120,"prompt_tokens_details":{"cached_tokens":60},"completion_tokens_details":{"reasoning_tokens":15}}}`
	}
	for _, tc := range []struct {
		name   string
		target utilityTarget
		bodies []string
		want   models.Completion
	}{
		{
			name:   "gemini",
			target: utilityTarget{name: "gemini-test", provider: string(models.ModelProviderGoogle)},
			bodies: []string{chatBody("hi", "stop")},
			want:   models.Completion{InputTokens: 100, CachedInputTokens: 60, OutputTokens: 20, ReasoningTokens: 15},
		},
		{
			name:   "xiaomi retries a cut-off call",
			target: utilityTarget{name: "mimo-test", provider: string(models.ModelProviderXiaomi)},
			bodies: []string{chatBody("", "length"), chatBody("hi", "stop")},
			want:   models.Completion{InputTokens: 200, CachedInputTokens: 120, OutputTokens: 40, ReasoningTokens: 30},
		},
		{
			name:   "zai with OpenAI-style names",
			target: utilityTarget{name: "glm-test", provider: string(models.ModelProviderZAI)},
			bodies: []string{`{"id":"m","type":"message","role":"assistant","model":"glm-test","content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn","usage":{"prompt_tokens":100,"completion_tokens":7}}`},
			want:   models.Completion{InputTokens: 100, OutputTokens: 7},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var requests atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.bodies[int(requests.Add(1))-1]))
			}))
			t.Cleanup(srv.Close)
			a := &Agent{
				logger:         zap.NewNop(),
				GeminiProvider: provider.NewGeminiProvider("k", srv.URL, nil, nil),
				XiaomiProvider: provider.NewXiaomiProvider("k", srv.URL, nil, nil),
				ZAIProvider:    provider.NewClaudeProviderWithBaseURL("k", srv.URL, nil, nil),
			}

			out, err := a.completeOn(context.Background(), tc.target, models.CompletionRequest{
				Messages: []models.CompletionMessage{{Role: models.CompletionRoleUser, Text: "hello"}},
			})
			require.NoError(t, err)
			tc.want.Text, tc.want.FinishReason = "hi", models.CompletionFinishStop
			require.Equal(t, tc.want, *out)
		})
	}
}

// A built-in provider this deployment has no client for is unreachable.
func TestCompleteOn_MissingProviderIsUnreachable(t *testing.T) {
	t.Parallel()
	a := &Agent{}
	_, err := a.completeOn(context.Background(), utilityTarget{name: "mistral-small-latest", provider: string(models.ModelProviderMistral)}, models.CompletionRequest{
		Messages: []models.CompletionMessage{{Role: models.CompletionRoleUser, Text: "hi"}},
	})
	require.ErrorIs(t, err, ErrCompletionModelUnreachable)
	require.True(t, strings.Contains(err.Error(), "MISTRAL_API_KEY"))
}
