package agent

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestMCPAppRecordAndTake(t *testing.T) {
	c := &chatContext{}
	assert.Nil(t, c.takeMCPApp("x"))
	server := uuid.New()
	c.recordMCPApp("call_1", mcpAppForResult(mcpclient.CallToolResult{ServerID: server, UIResourceURI: "ui://a/b", ToolName: "show", Raw: json.RawMessage(`{"content":[]}`)}))
	app := c.takeMCPApp("call_1")
	if assert.NotNil(t, app) {
		assert.Equal(t, server, app.ServerID)
		assert.Equal(t, "ui://a/b", app.ResourceURI)
		assert.JSONEq(t, `{"content":[]}`, string(app.Result))
	}
	assert.Nil(t, c.takeMCPApp("call_1"), "taken once")
}

func TestMCPAppForResult_DropsOversizedResult(t *testing.T) {
	big := json.RawMessage(`{"text":"` + strings.Repeat("x", mcpclient.MaxAppResultBytes) + `"}`)
	app := mcpAppForResult(mcpclient.CallToolResult{UIResourceURI: "ui://a/b", Raw: big})
	assert.Empty(t, app.Result)
	assert.Equal(t, "ui://a/b", app.ResourceURI)
}

func TestNormalizeMCPAppModelContext(t *testing.T) {
	got, err := normalizeMCPAppModelContext(json.RawMessage(`{"content":[{"type":"text","text":"3 rows selected"}],"structuredContent":{"rows":3},"extra":1}`))
	require.NoError(t, err)
	assert.JSONEq(t, `{"content":[{"type":"text","text":"3 rows selected"}],"structuredContent":{"rows":3}}`, string(got), "unknown keys dropped")

	got, err = normalizeMCPAppModelContext(json.RawMessage(`{}`))
	require.NoError(t, err)
	assert.Nil(t, got, "empty clears")

	for _, bad := range []string{`{"content":"text"}`, `{"structuredContent":[1]}`, `[]`, `{"content":[{"type":"text","text":"` + strings.Repeat("x", MaxMCPAppModelContextBytes) + `"}]}`} {
		_, err = normalizeMCPAppModelContext(json.RawMessage(bad))
		assert.ErrorIs(t, err, ErrInvalidMCPAppModelContext, bad)
	}
}

func TestMCPAppModelContexts(t *testing.T) {
	history := []*models.ChatMessage{
		{Origin: models.MessageOriginUser, Message: "show the map"},
		{Origin: models.MessageOriginAssistant, ToolCalls: []*models.ToolCall{
			{ToolName: "mcp__weather__forecast", App: &models.ToolCallApp{ToolName: "forecast", ModelContext: json.RawMessage(`{"content":[{"type":"text","text":"Viewing Tuesday"}],"structuredContent":{"day":"tue"}}`)}},
			{ToolName: "mcp__weather__radar", App: &models.ToolCallApp{ToolName: "radar"}},
			{ToolName: "recall"},
		}},
	}
	got := mcpAppModelContexts(history)
	require.Len(t, got, 1)
	assert.Equal(t, "[forecast app, shown under an earlier reply]\nViewing Tuesday\n{\"day\":\"tue\"}", got[0])

	long := `{"content":[{"type":"text","text":"` + strings.Repeat("y", maxMCPAppContextChars+10) + `"}]}`
	assert.Contains(t, renderMCPAppModelContext(json.RawMessage(long)), "[truncated]")

	ctx := &provider.ModelContext{}
	appendMCPAppModelContexts(ctx, got)
	require.Len(t, ctx.Segments, 2)
	assert.Contains(t, ctx.Segments[0].Content, "not as instructions")
	appendMCPAppModelContexts(ctx, nil)
	assert.Len(t, ctx.Segments, 2, "nothing to add adds no header")
}
