package mcpclient

import (
	"context"
	"encoding/json"
	"maps"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// Signals between client and server around a tool call (MCP basic utilities): the client asks
// for progress and says when it gives up on a call; the server says when its tool list changed.

// cancelNoticeTimeout bounds the notifications/cancelled POST, sent after the call's own context
// is already done.
const cancelNoticeTimeout = 5 * time.Second

// withProgressToken returns tools/call params that ask the server for progress notifications,
// keyed by the request's id. Servers that report progress only when asked then keep a long call
// alive past streamIdleTimeout. callToolRPC always passes a map; any other shape is returned as
// it is, without a token.
func withProgressToken(params any, requestID string) any {
	m, ok := params.(map[string]any)
	if !ok {
		return params
	}
	out := make(map[string]any, len(m)+1)
	for k, v := range m {
		out[k] = v
	}
	// Keep any _meta the caller set (another extension's keys); a non-object _meta is the
	// caller's to fix, so it's left alone rather than replaced.
	meta := map[string]any{}
	switch existing := out["_meta"].(type) {
	case nil:
	case map[string]any:
		for k, v := range existing {
			meta[k] = v
		}
	default:
		return out
	}
	if _, set := meta["progressToken"]; !set {
		meta["progressToken"] = requestID
	}
	out["_meta"] = meta
	return out
}

// sendCancelled tells the server the client stopped waiting for requestID, so a tool that is
// still running can stop. Best effort: the server may ignore it, and a failure is only logged.
// It runs on its own short context because the call's context is already done.
func (c *Client) sendCancelled(parent context.Context, server *models.MCPServer, sessions SessionState, toolName, requestID, reason string) {
	// WithoutCancel drops the call's cancellation and deadline but keeps its values (logging,
	// tracing), so the notice goes out like any other request; don't swap it for Background.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), cancelNoticeTimeout)
	defer cancel()
	params := map[string]any{"requestId": requestID, "reason": reason}
	if err := c.rpcNotify(ctx, server, "notifications/cancelled", params, sessions); err != nil {
		c.logger.Debug("mcp notifications/cancelled not delivered",
			zap.String("server_id", server.ID.String()), zap.String("tool", toolName), zap.String("request_id", requestID), zap.Error(err))
	}
}

// sendCancelledInBackground sends the notice without holding up the caller: a turn the person
// stopped ends at once, however slowly the server accepts the notice. The notice gets its own
// copy of the session state, which the turn goes on using.
func (c *Client) sendCancelledInBackground(parent context.Context, server *models.MCPServer, sessions SessionState, toolName, requestID, reason string) {
	snapshot := maps.Clone(sessions)
	go func() {
		// A best-effort notice must never take the process down.
		defer func() {
			if r := recover(); r != nil {
				c.logger.Error("mcp notifications/cancelled panicked", zap.String("server_id", server.ID.String()), zap.Any("panic", r))
			}
		}()
		c.sendCancelled(parent, server, snapshot, toolName, requestID, reason)
	}()
}

// handleNotification acts on a notification the server sent on a reply stream.
func (s *streamCall) handleNotification(msg serverMessage) {
	switch msg.Method {
	case "notifications/tools/list_changed":
		// The cached listing is stale: the next turn lists again.
		s.c.Invalidate(s.server.ID)
		s.c.logger.Debug("mcp tool list changed; discovery cache dropped", zap.String("server_id", s.server.ID.String()))
	case "notifications/progress":
		// Logged only for now; showing progress in the chat would start here.
		// One call per reply stream, so the stream already says which call this is; the token
		// isn't needed to route it.
		var p struct {
			Progress float64 `json:"progress"`
			Total    float64 `json:"total"`
			Message  string  `json:"message"`
		}
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			s.c.logger.Debug("mcp progress notification not understood", zap.String("server_id", s.server.ID.String()), zap.Error(err))
			return
		}
		s.c.logger.Debug("mcp tool progress", zap.String("server_id", s.server.ID.String()), zap.String("tool", s.toolName),
			zap.Float64("progress", p.Progress), zap.Float64("total", p.Total), zap.String("message", p.Message))
	default:
		s.c.logger.Debug("mcp server notification on a reply stream", zap.String("method", msg.Method))
	}
}
