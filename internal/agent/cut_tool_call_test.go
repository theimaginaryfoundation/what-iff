package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

// A Claude reply that writes a line, then is cut off inside a tool call, must fail the turn. Saved
// as a normal reply, "Writing the file." would hide that no file was written.
func TestRunGeneration_FailsTurnWhenToolCallIsCutOffAfterText(t *testing.T) {
	var sse strings.Builder
	for _, data := range []string{
		`{"type":"message_start","message":{"id":"m1","type":"message","role":"assistant","model":"claude-test","content":[],"usage":{"input_tokens":10,"output_tokens":0}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Writing the file."}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"t1","name":"write_file","input":{}}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"content\":\"half"}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"message_delta","delta":{"stop_reason":"max_tokens"},"usage":{"output_tokens":8192}}`,
		`{"type":"message_stop"}`,
	} {
		sse.WriteString("event: " + gjson.Get(data, "type").String() + "\ndata: " + data + "\n\n")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(sse.String()))
	}))
	defer srv.Close()
	adapter := provider.NewClaudeAdapter(
		provider.NewClaudeProviderWithBaseURL("test-key", srv.URL, nil, srv.Client()),
		anthropic.MessageNewParams{Model: "claude-test", MaxTokens: 8192, Messages: []anthropic.MessageParam{
			anthropic.NewUserMessage(anthropic.NewTextBlock("write it")),
		}}, nil, false, nil, nil)
	a := &Agent{logger: zap.NewNop()}
	chatCtx := &chatContext{chat: &models.Chat{ID: uuid.New(), UserID: uuid.New()}, model: "claude-test", modelProvider: "anthropic"}

	reply, _, err := a.runGeneration(context.Background(), chatCtx.chat.UserID, nil,
		&models.ChatMessage{ID: uuid.New(), ChatID: chatCtx.chat.ID}, chatCtx, adapter, generationOptions{provider: "Claude"})

	require.ErrorContains(t, err, "cut off at the length limit (8192 output tokens) while calling the tool write_file")
	require.Nil(t, reply)
	require.Equal(t, []provider.CallUsage{{Model: "claude-test", InputTokens: 10, OutputTokens: 8192}}, chatCtx.calls, "the call was made, so its usage is known")
}
