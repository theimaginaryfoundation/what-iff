// Package mcptoolserver serves What Iff's own tools to outside agents over the Model Context Protocol
// (ADR 0x065): a stateless, tools-only server on the Streamable HTTP transport.
package mcptoolserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/buildinfo"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

const (
	// Route is the endpoint, under /api.
	Route = "/mcp"
	// personalityParam names the personality a connection acts as, in the endpoint's address.
	personalityParam = "personality"

	// maxRequestBytes fits the largest call, a file write (its tool caps the text well below this).
	maxRequestBytes = 2 << 20
	// callsPerMinute is per account and instance. A busy agent makes a few calls a turn.
	callsPerMinute = 120
	// toolTimeout ends a call before the server's 15s write timeout would cut its response off.
	toolTimeout = 13 * time.Second
)

// ToolRunner runs a served tool. *agent.Agent satisfies it.
type ToolRunner interface {
	CallMCPServerTool(ctx context.Context, caller agent.MCPServerCaller, tool tools.MCPServerTool, args json.RawMessage) (agent.MCPServerResult, error)
}

// Personalities looks up one of an account's personalities. *datastore.Datastore satisfies it.
type Personalities interface {
	GetPersonality(ctx context.Context, userID, id uuid.UUID) (*models.Personality, error)
}

// Handler answers MCP requests. It must sit behind middleware.WebhookAuthMiddleware.
type Handler struct {
	Tools         ToolRunner
	Personalities Personalities
	// Entitled says whether the account may use the server at all (featuregate.IsEntitled).
	Entitled func(ctx context.Context, userID uuid.UUID) bool
	// OriginAllowed says whether a browser page on this origin may call the server.
	OriginAllowed func(origin string) bool
	Logger        *zap.Logger

	limiter *rateLimiter
}

// RegisterRoutes mounts the endpoint on a router that authenticates API tokens.
func (h *Handler) RegisterRoutes(r *mux.Router) {
	if h.limiter == nil {
		h.limiter = newRateLimiter(callsPerMinute, time.Minute)
	}
	r.HandleFunc(Route, h.post).Methods(http.MethodPost)
	// GET would open a stream for messages the server starts, and DELETE end a session. It has
	// neither, which the transport says to answer with 405.
	r.HandleFunc(Route, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
	}).Methods(http.MethodGet, http.MethodDelete)
}

// connection is who a request comes from and what it may do.
type connection struct {
	userID      uuid.UUID
	scopes      []models.WebhookScope
	personality *models.Personality
}

func (h *Handler) post(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	conn, refusal := h.connect(r)
	if refusal != nil {
		h.respondError(w, refusal.status, nil, codeRefused, refusal.message)
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			h.respondError(w, http.StatusRequestEntityTooLarge, nil, codeInvalidRequest, "Request too large")
			return
		}
		h.respondError(w, http.StatusBadRequest, nil, codeParseError, "Could not read the request")
		return
	}
	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil {
		if bytes.HasPrefix(bytes.TrimSpace(body), []byte("[")) {
			h.respondError(w, http.StatusBadRequest, nil, codeInvalidRequest, "Batches are not supported; send one message per request")
			return
		}
		h.respondError(w, http.StatusBadRequest, nil, codeParseError, "Invalid JSON")
		return
	}
	if req.JSONRPC != "2.0" {
		h.respondError(w, http.StatusBadRequest, nil, codeInvalidRequest, `jsonrpc must be "2.0"`)
		return
	}
	if req.isNotification() {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if !req.validID() || req.Method == "" {
		h.respondError(w, http.StatusBadRequest, nil, codeInvalidRequest, "A request needs a method and an id that is a string or a number")
		return
	}
	if v := r.Header.Get(protocolVersionHeader); v != "" && req.Method != "initialize" && !slices.Contains(protocolVersions, v) {
		h.respondError(w, http.StatusBadRequest, req.ID, codeInvalidRequest,
			"Unsupported "+protocolVersionHeader+"; supported: "+strings.Join(protocolVersions, ", "))
		return
	}

	switch req.Method {
	case "initialize":
		h.initialize(w, req, conn)
	case "ping":
		h.respond(w, req.ID, struct{}{})
	case "tools/list":
		h.respond(w, req.ID, listTools(conn))
	case "tools/call":
		h.callTool(w, r, req, conn)
	default:
		h.respondError(w, http.StatusOK, req.ID, codeMethodNotFound, "Method not found: "+req.Method)
	}
}

type refusal struct {
	status  int
	message string
}

// connect decides whether the request may be answered, before its body is read. Every request is
// checked in full: there is no session to remember an earlier answer.
func (h *Handler) connect(r *http.Request) (connection, *refusal) {
	// The transport asks servers to check Origin. Clients that are not web pages send none.
	if origin := r.Header.Get("Origin"); origin != "" && (h.OriginAllowed == nil || !h.OriginAllowed(origin)) {
		return connection{}, &refusal{http.StatusForbidden, "This origin may not call the MCP server"}
	}
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		return connection{}, &refusal{http.StatusUnauthorized, "Unauthorized"}
	}
	conn := connection{userID: userID}
	tokenScopes, _ := middleware.GetWebhookScopesFromContext(r.Context())
	for _, t := range tools.MCPServerTools() {
		if slices.Contains(tokenScopes, t.Scope) && !slices.Contains(conn.scopes, t.Scope) {
			conn.scopes = append(conn.scopes, t.Scope)
		}
	}
	if len(conn.scopes) == 0 {
		return connection{}, &refusal{http.StatusForbidden, "This API token has no MCP access. Create one with an MCP scope (mcp:read, mcp:write or mcp:jobs)"}
	}
	if h.Entitled != nil && !h.Entitled(r.Context(), userID) {
		return connection{}, &refusal{http.StatusForbidden, "The MCP server needs an active subscription"}
	}
	raw := strings.TrimSpace(r.URL.Query().Get(personalityParam))
	if raw == "" {
		return conn, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return connection{}, &refusal{http.StatusBadRequest, "personality must be a personality's ID"}
	}
	conn.personality, err = h.Personalities.GetPersonality(r.Context(), userID, id)
	switch {
	case errors.Is(err, datastore.ErrPersonalityNotFound) || (err == nil && conn.personality == nil):
		return connection{}, &refusal{http.StatusNotFound, "Personality not found; check the personality in the server's address"}
	case err != nil:
		h.Logger.Error("mcp server: could not load the personality", zap.String("user_id", userID.String()), zap.Error(err))
		return connection{}, &refusal{http.StatusInternalServerError, "Could not load the personality; try again"}
	}
	return conn, nil
}

func (h *Handler) initialize(w http.ResponseWriter, req rpcRequest, conn connection) {
	var params struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		h.respondError(w, http.StatusOK, req.ID, codeInvalidParams, "Invalid initialize params")
		return
	}
	h.respond(w, req.ID, initializeResult{
		ProtocolVersion: negotiateVersion(params.ProtocolVersion),
		Capabilities:    map[string]any{"tools": struct{}{}},
		ServerInfo:      implementation{Name: "what-iff", Title: "What Iff", Version: buildinfo.Get().Version},
		Instructions:    instructions(conn),
	})
}

// instructions tell the client's model when to reach for this server, and name only what this
// connection can do.
func instructions(conn connection) string {
	var b strings.Builder
	b.WriteString("What Iff holds the user's long-term memory across AI personalities: memories, pages about the people, places and projects in their life, files, and past conversations.")
	if slices.Contains(conn.scopes, models.WebhookScopeMCPRead) {
		b.WriteString(" When the user's preferences, history, people or projects would help, look them up with find_context (or entity_get for someone or something by name) before asking the user.")
	}
	if slices.Contains(conn.scopes, models.WebhookScopeMCPWrite) {
		b.WriteString(" When the user states a lasting fact, preference or decision, or asks you to remember something, save it with create_memory.")
	}
	if conn.personality != nil {
		// %q: the name is the user's text, kept visibly apart from the instructions.
		fmt.Fprintf(&b, " This connection acts as the user's personality %q", conn.personality.Name)
		if slices.Contains(conn.scopes, models.WebhookScopeMCPRead) {
			b.WriteString("; read who that is with get_personality if the user wants you to be them")
		}
		b.WriteString(".")
	}
	return b.String()
}

func (c connection) offers(t tools.MCPServerTool) bool {
	return slices.Contains(c.scopes, t.Scope) && (!t.NeedsPersonality || c.personality != nil)
}

func listTools(conn connection) listToolsResult {
	out := listToolsResult{Tools: []toolDefinition{}}
	for _, t := range tools.MCPServerTools() {
		if !conn.offers(t) {
			continue
		}
		schema := map[string]any{"type": "object", "properties": t.Spec.Properties}
		if len(t.Spec.Required) > 0 {
			schema["required"] = t.Spec.Required
		}
		out.Tools = append(out.Tools, toolDefinition{
			Name: t.Spec.Name, Title: t.Title, Description: t.Spec.Description, InputSchema: schema,
			Annotations: toolAnnotations{ReadOnlyHint: t.ReadOnly, DestructiveHint: t.Destructive},
		})
	}
	return out
}

func (h *Handler) callTool(w http.ResponseWriter, r *http.Request, req rpcRequest, conn connection) {
	var params callToolParams
	if err := json.Unmarshal(req.Params, &params); err != nil || params.Name == "" {
		h.respondError(w, http.StatusOK, req.ID, codeInvalidParams, "tools/call needs params with the tool's name")
		return
	}
	all := tools.MCPServerTools()
	i := slices.IndexFunc(all, func(t tools.MCPServerTool) bool { return t.Spec.Name == params.Name })
	if i < 0 {
		h.respondError(w, http.StatusOK, req.ID, codeInvalidParams, "Unknown tool: "+params.Name)
		return
	}
	tool := all[i]
	if !conn.offers(tool) {
		msg := fmt.Sprintf("%s needs an API token with the %s scope", params.Name, tool.Scope)
		if slices.Contains(conn.scopes, tool.Scope) {
			msg = fmt.Sprintf("%s needs a connection that acts as a personality: add ?%s=<personality ID> to the server's address", params.Name, personalityParam)
		}
		h.respondError(w, http.StatusOK, req.ID, codeInvalidParams, msg)
		return
	}
	if ok, wait := h.limiter.allow(conn.userID); !ok {
		seconds := int(math.Ceil(wait.Seconds()))
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		h.respondError(w, http.StatusTooManyRequests, req.ID, codeRefused, fmt.Sprintf("Too many calls; try again in %d seconds", seconds))
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), toolTimeout)
	defer cancel()
	started := time.Now()
	res, err := h.Tools.CallMCPServerTool(ctx, agent.MCPServerCaller{UserID: conn.userID, Personality: conn.personality}, tool, params.Arguments)

	// Who called what, and whether it worked. Never the arguments or the result.
	tokenID, _ := r.Context().Value(middleware.WebhookTokenIDKey).(uuid.UUID)
	fields := []zap.Field{
		zap.String("tool", params.Name), zap.String("user_id", conn.userID.String()), zap.String("token_id", tokenID.String()),
		zap.Duration("duration", time.Since(started)),
	}
	if err != nil {
		h.Logger.Error("mcp server tool call failed", append(fields, zap.Error(err))...)
		h.respond(w, req.ID, callToolResult{Content: []content{textContent(params.Name + " failed in What Iff; try again")}, IsError: true})
		return
	}
	h.Logger.Info("mcp server tool call", append(fields, zap.Bool("refused", res.IsError))...)

	out := callToolResult{Content: []content{textContent(res.Text)}, IsError: res.IsError}
	for _, img := range res.Images {
		out.Content = append(out.Content, content{Type: "image", Data: img.Data, MIMEType: img.MIMEType})
	}
	h.respond(w, req.ID, out)
}

func (h *Handler) respond(w http.ResponseWriter, id json.RawMessage, result any) {
	h.write(w, http.StatusOK, rpcResponse{JSONRPC: "2.0", ID: id, Result: result})
}

func (h *Handler) respondError(w http.ResponseWriter, status int, id json.RawMessage, code int, message string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	h.write(w, status, rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: message}})
}

func (h *Handler) write(w http.ResponseWriter, status int, res rpcResponse) {
	raw, err := json.Marshal(res)
	if err != nil {
		h.Logger.Error("mcp server: could not encode a response", zap.Error(err))
		status = http.StatusInternalServerError
		raw = fmt.Appendf(nil, `{"jsonrpc":"2.0","id":null,"error":{"code":%d,"message":"Internal error"}}`, codeInternal)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, err := w.Write(raw); err != nil {
		h.Logger.Debug("mcp server: client went away", zap.Error(err))
	}
}
