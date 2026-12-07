package mcpclient

import (
	"context"
	"encoding/json"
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
// alive past streamIdleTimeout.
func withProgressToken(params any, requestID string) any {
	m, ok := params.(map[string]any)
	if !ok {
		return params
	}
	out := make(map[string]any, len(m)+1)
	for k, v := range m {
		out[k] = v
	}
	out["_meta"] = map[string]any{"progressToken": requestID}
	return out
}

// sendCancelled tells the server the client stopped waiting for requestID, so a tool that is
// still running can stop. Best effort: the server may ignore it, and a failure is only logged.
// It runs on its own short context because the call's context is already done.
func (c *Client) sendCancelled(parent context.Context, server *models.MCPServer, sessions SessionState, toolName, requestID, reason string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), cancelNoticeTimeout)
	defer cancel()
	params := map[string]any{"requestId": requestID, "reason": reason}
	if err := c.rpcNotify(ctx, server, "notifications/cancelled", params, sessions); err != nil {
		c.logger.Debug("mcp notifications/cancelled not delivered",
			zap.String("server_id", server.ID.String()), zap.String("tool", toolName), zap.Error(err))
	}
}

// handleNotification acts on a notification the server sent on a reply stream.
func (s *streamCall) handleNotification(msg serverMessage) {
	switch msg.Method {
	case "notifications/tools/list_changed":
		// The cached listing is stale: the next turn lists again.
		s.c.Invalidate(s.server.ID)
		s.c.logger.Debug("mcp tool list changed; discovery cache dropped", zap.String("server_id", s.server.ID.String()))
	case "notifications/progress":
		var p struct {
			Progress float64 `json:"progress"`
			Total    float64 `json:"total"`
			Message  string  `json:"message"`
		}
		_ = json.Unmarshal(msg.Params, &p)
		s.c.logger.Debug("mcp tool progress", zap.String("server_id", s.server.ID.String()), zap.String("tool", s.toolName),
			zap.Float64("progress", p.Progress), zap.Float64("total", p.Total), zap.String("message", p.Message))
	default:
		s.c.logger.Debug("mcp server notification on a reply stream", zap.String("method", msg.Method))
	}
}
