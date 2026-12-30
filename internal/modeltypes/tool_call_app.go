package modeltypes

import (
	"encoding/json"

	"github.com/google/uuid"
)

// ToolCallApp marks a tool call whose MCP tool has an MCP App (ADR 0x042): an HTML view the chat
// renders in a sandboxed frame. It names where the view comes from and keeps the tool's raw result,
// which the view is sent when it starts. Once the view has called its own tool successfully, Input
// and Result are that call's, so a view reopened later shows what it did (issue #761).
type ToolCallApp struct {
	// ServerID is the connector the tool and its view belong to.
	ServerID uuid.UUID `json:"server_id"`
	// ResourceURI is the view's ui:// resource on that connector.
	ResourceURI string `json:"resource_uri"`
	// ToolName is the tool's own name on the connector (not the mcp__ name the model used).
	ToolName string `json:"tool_name"`
	// Unattended is set when the call ran on a turn nobody was watching (a job, a relay). Its view
	// shows a result, and may call only read-only tools (CallMCPAppTool).
	Unattended bool `json:"unattended,omitempty"`
	// Input is the arguments of the view's first successful call of its own tool after the model's
	// call failed, sent to the view in place of the model's input; empty until it makes one. The
	// tool call's own input is the model's and does not change.
	Input json.RawMessage `json:"input,omitempty"`
	// Result is the tool's CallToolResult as the server sent it (content, structuredContent),
	// capped; empty when it was too large to keep. After the view's own successful call, it is that
	// call's result.
	Result json.RawMessage `json:"result,omitempty"`
	// ModelContext is what the view last told the model through ui/update-model-context:
	// {"content": [...], "structuredContent": {...}} as the view sent it. Each update replaces the
	// last; later turns carry it as context (mcpAppModelContexts).
	ModelContext json.RawMessage `json:"model_context,omitempty"`
}
