package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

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

func TestMCPAppForResult_KeepsAResultTheDatabaseTakes(t *testing.T) {
	app := mcpAppForResult(mcpclient.CallToolResult{UIResourceURI: "ui://a/b", Raw: json.RawMessage(`{"text":"a\u0000b"}`)})
	assert.Equal(t, `{"text":"ab"}`, string(app.Result))
}

func TestNormalizeMCPAppModelContext(t *testing.T) {
	got, err := normalizeMCPAppModelContext(json.RawMessage(`{"content":[{"type":"text","text":"3 rows selected"}],"structuredContent":{"rows":3},"extra":1}`))
	require.NoError(t, err)
	assert.JSONEq(t, `{"content":[{"type":"text","text":"3 rows selected"}],"structuredContent":{"rows":3}}`, string(got), "unknown keys dropped")

	// HTML characters are not escaped, so an update under the limit as sent stays under it.
	html := strings.Repeat("<b>&</b>", (MaxMCPAppModelContextBytes-100)/8)
	got, err = normalizeMCPAppModelContext(json.RawMessage(`{"structuredContent":{"html":"` + html + `"}}`))
	require.NoError(t, err)
	assert.Contains(t, string(got), "<b>&</b>")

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

	long := `{"content":[{"type":"text","text":"` + strings.Repeat("y", maxMCPAppContextBytes+10) + `"}]}`
	assert.Contains(t, renderMCPAppModelContext(json.RawMessage(long)), "[truncated]")

	// Oldest views drop out first once the total budget is spent.
	var many []*models.ChatMessage
	for i := 0; i < 6; i++ {
		text := fmt.Sprintf("view %d ", i) + strings.Repeat("z", 2900) // about 2950 with its header: four fit in the budget
		raw, _ := json.Marshal(map[string]any{"content": []map[string]string{{"type": "text", "text": text}}})
		many = append(many, &models.ChatMessage{ToolCalls: []*models.ToolCall{{App: &models.ToolCallApp{ToolName: "v", ModelContext: raw}}}})
	}
	kept := mcpAppModelContexts(many)
	require.Len(t, kept, 4)
	assert.Contains(t, kept[len(kept)-1], "view 5", "newest kept, last in order")
	assert.Contains(t, kept[0], "view 2", "oldest kept, first in order")
	assert.False(t, strings.Contains(strings.Join(kept, ""), "view 1 "), "older views dropped")

	// A cut never splits a character.
	multi := `{"content":[{"type":"text","text":"` + strings.Repeat("é", maxMCPAppContextBytes) + `"}]}`
	assert.True(t, utf8.ValidString(renderMCPAppModelContext(json.RawMessage(multi))))

	ctx := &provider.ModelContext{}
	appendMCPAppModelContexts(ctx, got)
	require.Len(t, ctx.Segments, 2)
	assert.Contains(t, ctx.Segments[0].Content, "not as instructions")
	appendMCPAppModelContexts(ctx, nil)
	assert.Len(t, ctx.Segments, 2, "nothing to add adds no header")
}
