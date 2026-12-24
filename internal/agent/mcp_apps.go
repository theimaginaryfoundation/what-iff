package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/utils"
)

// MCP Apps (ADR 0x042): an MCP tool that names a ui:// view gets it rendered under the reply. The
// tool call saves where the view comes from and the tool's raw result (ToolCall.App); the chat
// loads the view through MCPAppView and the view's own tool calls go through CallMCPAppTool, both
// re-checked against the account's connector on every request.

// recordMCPApp remembers the MCP App of the tool call id until executeToolUses saves it.
func (c *chatContext) recordMCPApp(toolUseID string, app *models.ToolCallApp) {
	if c == nil || toolUseID == "" || app == nil {
		return
	}
	if c.mcpApps == nil {
		c.mcpApps = map[string]*models.ToolCallApp{}
	}
	c.mcpApps[toolUseID] = app
}

// takeMCPApp returns and forgets the MCP App recorded for the tool call id.
func (c *chatContext) takeMCPApp(toolUseID string) *models.ToolCallApp {
	if c == nil || c.mcpApps == nil {
		return nil
	}
	app := c.mcpApps[toolUseID]
	delete(c.mcpApps, toolUseID)
	return app
}

// openedMCPApp reports whether any of the calls showed an MCP App to a person who was watching, so
// a turn that says nothing else still answered them. A view kept from an unattended turn doesn't
// count: no form waits in it, and an empty reply there is a turn that stopped early.
func openedMCPApp(calls []*models.ToolCall) bool {
	return slices.ContainsFunc(calls, func(tc *models.ToolCall) bool { return tc != nil && tc.App != nil && !tc.App.Unattended })
}

// hasMCPApp reports whether any of the calls saved an MCP App, whoever was watching.
func hasMCPApp(calls []*models.ToolCall) bool {
	return slices.ContainsFunc(calls, func(tc *models.ToolCall) bool { return tc != nil && tc.App != nil })
}

// mcpAppForResult is the saved App of a tool result with a view. A raw result over
// mcpclient.MaxAppResultBytes is left out: the view still opens, with the input only. The App is
// saved with the reply, so what the server sent is cleaned like the call's text (executeToolUses).
func mcpAppForResult(out mcpclient.CallToolResult) *models.ToolCallApp {
	app := &models.ToolCallApp{ServerID: out.ServerID, ResourceURI: utils.StorableText(out.UIResourceURI), ToolName: out.ToolName}
	if len(out.Raw) > 0 && len(out.Raw) <= mcpclient.MaxAppResultBytes {
		app.Result = append(json.RawMessage(nil), utils.StorableJSON(out.Raw)...)
	}
	return app
}

// MCPAppView is what the chat needs to render a tool call's MCP App.
type MCPAppView struct {
	ToolCallID  uuid.UUID `json:"tool_call_id"`
	ServerName  string    `json:"server_name"`
	ToolName    string    `json:"tool_name"`
	ResourceURI string    `json:"resource_uri"`
	// HTML is the view's document with its Content-Security-Policy already at the top.
	HTML string `json:"html"`
	// CSP is that policy, for display and logging.
	CSP           string          `json:"csp"`
	PrefersBorder *bool           `json:"prefers_border,omitempty"`
	ToolInput     json.RawMessage `json:"tool_input"`
	ToolResult    json.RawMessage `json:"tool_result,omitempty"`
	// Tool is the tool's definition on its connector, which the view is told about in
	// ui/initialize; nil when the connector no longer lists it or could not be asked.
	Tool *mcpclient.AppToolDefinition `json:"tool,omitempty"`
}

var (
	// ErrNoMCPApp: the tool call has no MCP App.
	ErrNoMCPApp = errors.New("this tool call has no app")
	// ErrMCPAppUnavailable: the app's connector is gone or not usable now.
	ErrMCPAppUnavailable = errors.New("this app's connector is not available")
	// ErrMCPAppViewsOff: the connector's owner turned its interactive views off (ADR 0x061 §3).
	ErrMCPAppViewsOff = errors.New("interactive views are turned off for this connector")
)

// mcpAppCall loads a tool call with an App and its connector, owned by the account.
func (a *Agent) mcpAppCall(ctx context.Context, userID, chatID, toolCallID uuid.UUID) (*models.ToolCall, *models.MCPServer, error) {
	if a.ds == nil || a.mcpClient == nil {
		return nil, nil, ErrMCPAppUnavailable
	}
	tc, err := a.ds.GetChatToolCall(ctx, userID, chatID, toolCallID)
	if err != nil {
		return nil, nil, err
	}
	if tc.App == nil || tc.App.ResourceURI == "" {
		return nil, nil, ErrNoMCPApp
	}
	server, err := a.ds.GetMCPServer(ctx, userID, tc.App.ServerID)
	if errors.Is(err, datastore.ErrMCPServerNotFound) {
		return nil, nil, ErrMCPAppUnavailable
	}
	if err != nil {
		return nil, nil, err
	}
	if err := appViewsAllowed(server); err != nil {
		return nil, nil, err
	}
	return tc, server, nil
}

// appViewsAllowed refuses a connector whose owner turned its views off: ones saved before that
// neither load nor act.
func appViewsAllowed(server *models.MCPServer) error {
	if server.ViewsDisabled {
		return ErrMCPAppViewsOff
	}
	return nil
}

// MCPAppView fetches a tool call's view from its connector, wrapped in its security policy.
func (a *Agent) MCPAppView(ctx context.Context, userID, chatID, toolCallID uuid.UUID) (*MCPAppView, error) {
	tc, server, err := a.mcpAppCall(ctx, userID, chatID, toolCallID)
	if err != nil {
		return nil, err
	}
	// One session for the resource read and the tool lookup, so a discovery-cache miss doesn't open a second.
	sessions := appViewSessions()
	res, err := a.mcpClient.ReadAppResource(ctx, server, tc.App.ResourceURI, sessions)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMCPAppUnavailable, err)
	}
	policy := mcpclient.AppContentSecurityPolicy(res.CSP)
	input := json.RawMessage(tc.ToolInput)
	if !json.Valid(input) {
		input = json.RawMessage(`{}`)
	}
	// Best effort: the view still opens without its tool's definition (the chat sends a minimal one).
	var tool *mcpclient.AppToolDefinition
	if def, ok, err := a.mcpClient.AppToolDefinition(ctx, server, tc.App.ToolName, sessions); err == nil && ok {
		tool = &def
	}
	return &MCPAppView{
		ToolCallID:    tc.ID,
		ServerName:    server.Name,
		ToolName:      tc.App.ToolName,
		ResourceURI:   tc.App.ResourceURI,
		HTML:          mcpclient.WithCSPMeta(res.HTML, policy),
		CSP:           policy,
		PrefersBorder: res.PrefersBorder,
		ToolInput:     input,
		ToolResult:    tc.App.Result,
		Tool:          tool,
	}, nil
}

// CallMCPAppTool runs a tool for a tool call's view, on that view's own connector, and returns the
// raw CallToolResult. The connector decides which tools a view may call (visibility); one saved on a
// turn nobody was watching may only read.
func (a *Agent) CallMCPAppTool(ctx context.Context, userID, chatID, toolCallID uuid.UUID, name string, args json.RawMessage) (json.RawMessage, error) {
	tc, server, err := a.mcpAppCall(ctx, userID, chatID, toolCallID)
	if err != nil {
		return nil, err
	}
	return a.callToolForApp(ctx, server, tc.App, name, args)
}

func (a *Agent) callToolForApp(ctx context.Context, server *models.MCPServer, app *models.ToolCallApp, name string, args json.RawMessage) (json.RawMessage, error) {
	if app.Unattended {
		return a.mcpClient.CallReadOnlyAppTool(ctx, server, name, args, appViewSessions())
	}
	return a.mcpClient.CallAppTool(ctx, server, name, args, appViewSessions())
}

// MaxMCPAppModelContextBytes caps what one view may tell the model (ui/update-model-context).
const MaxMCPAppModelContextBytes = 16 << 10

// ErrInvalidMCPAppModelContext: the view's model context is not {content?: [...], structuredContent?: {...}} or is too large.
var ErrInvalidMCPAppModelContext = errors.New("model context must be {content?: array, structuredContent?: object} within the size limit")

// UpdateMCPAppModelContext saves what a tool call's view wants the model to know, replacing what
// it said before (MCP Apps ui/update-model-context). Later turns carry it as context. An update
// with neither content nor structuredContent clears it.
func (a *Agent) UpdateMCPAppModelContext(ctx context.Context, userID, chatID, toolCallID uuid.UUID, raw json.RawMessage) error {
	normalized, err := normalizeMCPAppModelContext(raw)
	if err != nil {
		return err
	}
	// The same checks as the view's other requests: the account still has the app's connector.
	if _, _, err := a.mcpAppCall(ctx, userID, chatID, toolCallID); err != nil {
		return err
	}
	return a.ds.SetToolCallAppModelContext(ctx, userID, chatID, toolCallID, normalized)
}

// normalizeMCPAppModelContext keeps only the spec's two fields, checked for shape and size;
// nil when there is nothing in them.
func normalizeMCPAppModelContext(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) > 4*MaxMCPAppModelContextBytes { // what it keeps is checked below
		return nil, ErrInvalidMCPAppModelContext
	}
	var in struct {
		Content           []map[string]any `json:"content"`
		StructuredContent map[string]any   `json:"structuredContent"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, ErrInvalidMCPAppModelContext
		}
	}
	if len(in.Content) == 0 && len(in.StructuredContent) == 0 {
		return nil, nil
	}
	out := map[string]any{}
	if len(in.Content) > 0 {
		out["content"] = in.Content
	}
	if len(in.StructuredContent) > 0 {
		out["structuredContent"] = in.StructuredContent
	}
	// Without HTML escaping, so <, > and & keep the size the view sent rather than growing sixfold.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(out); err != nil {
		return nil, ErrInvalidMCPAppModelContext
	}
	b := bytes.TrimRight(buf.Bytes(), "\n")
	if len(b) > MaxMCPAppModelContextBytes {
		return nil, ErrInvalidMCPAppModelContext
	}
	return b, nil
}

// appViewSessions is a session for an MCP App view the person has open: it shows views, but has
// no turn to ask on, so it does not claim elicitation (ADR 0x042 §4). It lists Views alone on
// purpose: a feature added to ClientFeatures later must be decided for views explicitly, not
// inherited from attended turns.
func appViewSessions() mcpclient.SessionState {
	sessions := make(mcpclient.SessionState)
	sessions.SetClientFeatures(mcpclient.ClientFeatures{Views: true})
	return sessions
}
