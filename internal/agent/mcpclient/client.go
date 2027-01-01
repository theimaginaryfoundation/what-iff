package mcpclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/netguard"
	"github.com/theimaginaryfoundation/what-iff/internal/utils"
	"go.uber.org/zap"
)

const (
	defaultDiscoveryTTL = 5 * time.Minute
	streamableAccept    = "application/json, text/event-stream"
	maxRPCResponseBytes = 5 * 1024 * 1024 // 5 MiB cap to bound memory on malformed/abusive servers.
	mcpSessionHeader    = "Mcp-Session-Id"
)

var toolNameSanitizer = regexp.MustCompile(`[^a-zA-Z0-9_]`)

type ConnectorTool struct {
	ConnectorID     uuid.UUID
	ConnectorName   string
	ConnectorStatus string
	Name            string
	FullName        string
	Description     string
	Properties      map[string]any
	Required        []string
	// UIResourceURI is the tool's MCP App view (ui://), when it has one (ADR 0x042).
	UIResourceURI string
	// ReadOnly and NonDestructive are the server's annotations (readOnlyHint true,
	// destructiveHint false), read to restrict unattended turns (ADR 0x061 §1) and to keep a
	// read-only tool's view on them (keepsViewUnattended). Both are false when the server says
	// nothing, which the spec reads as a destructive write.
	ReadOnly       bool
	NonDestructive bool
}

type DiscoveryResult struct {
	Tools  []ConnectorTool
	Errors map[uuid.UUID]string
	// Cut is, for each connector whose tools/list stopped at a cap, how many tools were kept.
	Cut map[uuid.UUID]int
	// Cached is the connectors whose tools came from the cache, so whose server was not asked anything.
	Cached map[uuid.UUID]bool
	// NeedScopes is, for each connector whose server refused discovery for lack of access
	// (InsufficientScopeError), the scopes it says it needs.
	NeedScopes map[uuid.UUID][]string
}

type Client struct {
	httpClient *http.Client
	// streamClient makes tools/call requests: the same transport without an overall timeout,
	// since a streamed call may wait on the person (elicitation). An idle timeout bounds it instead.
	streamClient *http.Client
	logger       *zap.Logger
	ttl          time.Duration
	// renewToken replaces an access token that stopped working; nil without a renewer.
	renewToken TokenRenewer

	mu    sync.RWMutex
	cache map[string]cacheEntry
}

type cacheEntry struct {
	// tools are the tools the model may call (a tool visible only to apps is left out).
	tools []ConnectorTool
	// meta is every tool's MCP App metadata by its own name, app-only tools included.
	meta map[string]toolUIMeta
	// defs is every tool's definition by its own name, for an MCP App view's toolInfo.
	defs map[string]AppToolDefinition
	// cut is whether tools/list stopped at a cap.
	cut bool
	// cached is whether the entry was found in the cache, rather than just listed.
	cached  bool
	expires time.Time
}

// New builds a client. A nil httpClient means a public-addresses-only one
// (netguard.PublicOnlyControl): connector URLs are user-chosen, so the default fails closed, and
// only an explicit client (a local-development opt-in, or a test's loopback server) widens it.
func New(httpClient *http.Client, logger *zap.Logger) *Client {
	if httpClient == nil {
		httpClient = netguard.NewHTTPClient(netguard.PublicOnlyControl, 15*time.Second)
	}
	if logger == nil {
		logger = zap.NewNop()
	}
	streamClient := *httpClient
	streamClient.Timeout = 0
	return &Client{
		httpClient:   httpClient,
		streamClient: &streamClient,
		logger:       logger,
		ttl:          defaultDiscoveryTTL,
		cache:        make(map[string]cacheEntry),
	}
}

func (c *Client) Invalidate(connectorID uuid.UUID) {
	prefix := connectorID.String() + discoveryCacheDelimiter
	c.mu.Lock()
	for k := range c.cache {
		if strings.HasPrefix(k, prefix) {
			delete(c.cache, k)
		}
	}
	c.mu.Unlock()
}

// discoveryCacheDelimiter separates a discovery-cache key's connector ID from its features.
const discoveryCacheDelimiter = "|"

// discoveryCacheKey is server's discovery-cache entry for a turn with sessions' features: a server
// may list its tools differently for a client that shows views, so one turn's list is never reused
// by another kind. Invalidate drops every entry whose key starts with the ID and the delimiter.
func discoveryCacheKey(server *models.MCPServer, sessions SessionState) string {
	return server.ID.String() + discoveryCacheDelimiter + serverFeatures(server, sessions).encode() +
		discoveryCacheDelimiter + connectionFingerprint(server)
}

// connectionFingerprint stands for where server is and what it is signed in with, since either may
// change what it lists. The sign-in counts by its time and not by its access token, or every token
// refresh would mean listing again. It is a hash, as a cache key is no place for credentials.
func connectionFingerprint(server *models.MCPServer) string {
	signedIn := ""
	if server.OAuthAuthenticatedAt != nil {
		signedIn = server.OAuthAuthenticatedAt.UTC().Format(time.RFC3339Nano)
	}
	sum := sha256.New()
	for _, part := range []string{strings.TrimSpace(server.ServerURL), server.AuthMode, server.AuthToken, signedIn} {
		fmt.Fprintf(sum, "%q ", part)
	}
	for _, h := range server.CustomHeaders {
		fmt.Fprintf(sum, "%q ", []string{h.Name, h.Value})
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// SessionState holds per-request-flow MCP session IDs. Callers should scope it
// to a single conversation turn when using turn-scoped session semantics.
// It can also hold access tokens renewed during the turn, so it must not be logged or stored.
//
// It is intentionally a plain map and is mutated in-place by client calls; it is
// not safe for concurrent use and must not be shared across goroutines.
type SessionState map[string]string

// ProbeConnection runs initialize + tools/list against a connector configuration
// without mutating cache or persistence state and returns discovered tool count.
func (c *Client) ProbeConnection(ctx context.Context, server *models.MCPServer) (int, error) {
	if server == nil {
		return 0, fmt.Errorf("server is required")
	}
	tools, _, err := c.listToolsRPC(ctx, server, make(SessionState))
	if err != nil {
		return 0, err
	}
	return len(tools), nil
}

func (c *Client) DiscoverTools(ctx context.Context, servers []*models.MCPServer) (DiscoveryResult, error) {
	return c.DiscoverToolsWithSessionState(ctx, servers, make(SessionState))
}

func (c *Client) DiscoverToolsWithSessionState(ctx context.Context, servers []*models.MCPServer, sessions SessionState) (DiscoveryResult, error) {
	if sessions == nil {
		// A server's session has to last from initialize to tools/list even for a caller that keeps none.
		sessions = make(SessionState)
	}
	res := DiscoveryResult{
		Tools:      make([]ConnectorTool, 0),
		Errors:     make(map[uuid.UUID]string),
		Cut:        make(map[uuid.UUID]int),
		Cached:     make(map[uuid.UUID]bool),
		NeedScopes: make(map[uuid.UUID][]string),
	}
	eligibleConnectors := 0
	for _, s := range servers {
		if s == nil || s.ID == uuid.Nil {
			continue
		}
		if !connectorEligible(s) {
			res.Errors[s.ID] = fmt.Sprintf("connector status %q not eligible", strings.TrimSpace(s.Status))
			continue
		}
		eligibleConnectors++
		listing, err := c.discoverConnectorTools(ctx, s, sessions)
		if err != nil {
			res.Errors[s.ID] = err.Error()
			var scopeErr *InsufficientScopeError
			if errors.As(err, &scopeErr) {
				res.NeedScopes[s.ID] = scopeErr.Scopes
			}
			continue
		}
		if listing.cut {
			res.Cut[s.ID] = len(listing.tools)
		}
		if listing.cached {
			res.Cached[s.ID] = true
		}
		res.Tools = append(res.Tools, listing.tools...)
	}
	if eligibleConnectors > 0 && len(res.Tools) == 0 && len(res.Errors) >= eligibleConnectors {
		return res, fmt.Errorf("mcp tool discovery failed for all eligible connectors")
	}
	return res, nil
}

func connectorEligible(s *models.MCPServer) bool {
	status := strings.TrimSpace(s.Status)
	if status == "" {
		status = models.MCPServerStatusActive
	}
	switch status {
	case models.MCPServerStatusActive, models.MCPServerStatusExpiring, models.MCPServerStatusRefreshError,
		models.MCPServerStatusNeedsMoreAccess:
		return true
	default:
		return false
	}
}

// discoverConnectorTools returns what server lists, from the cache or by asking it. Callers read
// everything about a tool from this one listing: by a second look the cache may have been emptied.
func (c *Client) discoverConnectorTools(ctx context.Context, server *models.MCPServer, sessions SessionState) (cacheEntry, error) {
	cacheKey := discoveryCacheKey(server, sessions)
	now := time.Now().UTC()
	c.mu.RLock()
	if e, ok := c.cache[cacheKey]; ok && now.Before(e.expires) {
		c.mu.RUnlock()
		e.cached = true
		return e.forConnector(server), nil
	}
	c.mu.RUnlock()

	rawTools, cut, err := c.listToolsRPC(ctx, server, sessions)
	if err != nil {
		return cacheEntry{}, err
	}

	rawTools = namedOnce(rawTools)
	fullNames := toolFullNames(connectorPrefix(server), rawTools)
	out := make([]ConnectorTool, 0, len(rawTools))
	meta := make(map[string]toolUIMeta, len(rawTools))
	defs := make(map[string]AppToolDefinition, len(rawTools))
	for _, t := range rawTools {
		name := t.Name
		ui := parseToolUIMeta(t.Meta)
		meta[name] = ui
		defs[name] = appToolDefinition(t)
		if !ui.visibleTo("model") {
			// An MCP App's helper tool, for its view to call: never offered to the model.
			continue
		}
		props, req := parseInputSchema(schemaForModel(t.InputSchema))
		out = append(out, ConnectorTool{
			ConnectorID:     server.ID,
			ConnectorName:   server.Name,
			ConnectorStatus: strings.TrimSpace(server.Status),
			Name:            name,
			FullName:        fullNames[name],
			Description:     mcpToolDescription(server, t),
			Properties:      props,
			Required:        req,
			UIResourceURI:   ui.ResourceURI,
			ReadOnly:        t.Annotations.readOnly(),
			NonDestructive:  t.Annotations.nonDestructive(),
		})
	}

	entry := cacheEntry{
		tools:   out,
		meta:    meta,
		defs:    defs,
		cut:     cut,
		expires: now.Add(c.ttl),
	}
	c.mu.Lock()
	// An edited connector gets a new key, so the entry under its old one is never replaced.
	maps.DeleteFunc(c.cache, func(_ string, e cacheEntry) bool { return !now.Before(e.expires) })
	if sessions[renewalFailedKey(server)] == "" {
		c.cache[cacheKey] = entry
	}
	c.mu.Unlock()
	return entry.forConnector(server), nil
}

// forConnector is the entry with its own copy of the tools, without server's fixed arguments. The
// cache holds the schemas as the server sent them, so editing a connector's fixed arguments shows in
// the very next turn, not after the entry expires.
func (e cacheEntry) forConnector(server *models.MCPServer) cacheEntry {
	e.tools = slices.Clone(e.tools)
	for i := range e.tools {
		e.tools[i].Properties, e.tools[i].Required = withoutFixedArguments(server, e.tools[i].Properties, e.tools[i].Required)
	}
	return e
}

// appOnly reports whether name is a tool only an MCP App's view may call, which the model must not
// reach even by guessing its name.
func (e cacheEntry) appOnly(name string) bool {
	meta, ok := e.meta[name]
	return ok && !meta.visibleTo("model")
}

// CallToolByFullName invokes a tool and returns its model-visible output.
// A tool-level failure can return non-empty output together with a non-nil error;
// callers must check the error even when output is present. Transport or protocol
// failures return empty output. Use CallToolByFullNameDetailed to inspect status,
// structured content and attachments separately.
func (c *Client) CallToolByFullName(ctx context.Context, servers []*models.MCPServer, fullName string, rawArgs json.RawMessage) (string, error) {
	result, err := c.CallToolByFullNameDetailed(ctx, servers, fullName, rawArgs)
	if err != nil {
		return "", err
	}
	return result.Output, result.Err()
}

// CallToolByFullNameWithSessionState invokes a tool using the supplied session map.
// Like CallToolByFullName, non-empty output can accompany a non-nil tool error;
// callers must check the error. Transport or protocol failures return empty output.
func (c *Client) CallToolByFullNameWithSessionState(ctx context.Context, servers []*models.MCPServer, fullName string, rawArgs json.RawMessage, sessions SessionState) (string, error) {
	result, err := c.CallToolByFullNameWithSessionStateDetailed(ctx, servers, fullName, rawArgs, sessions)
	if err != nil {
		return "", err
	}
	return result.Output, result.Err()
}

func (c *Client) CallToolByFullNameDetailed(ctx context.Context, servers []*models.MCPServer, fullName string, rawArgs json.RawMessage) (CallToolResult, error) {
	return c.CallToolByFullNameWithSessionStateDetailed(ctx, servers, fullName, rawArgs, make(SessionState))
}

func (c *Client) CallToolByFullNameWithSessionStateDetailed(ctx context.Context, servers []*models.MCPServer, fullName string, rawArgs json.RawMessage, sessions SessionState) (CallToolResult, error) {
	if sessions == nil {
		sessions = make(SessionState)
	}
	connectorKey, toolName, err := parseFullToolName(fullName)
	if err != nil {
		return CallToolResult{}, err
	}
	server := findServerByPrefix(servers, connectorKey)
	if server == nil {
		return CallToolResult{}, fmt.Errorf("unknown mcp connector prefix %q", connectorKey)
	}
	if !connectorEligible(server) {
		return CallToolResult{}, fmt.Errorf("connector %q is not available in status %q", server.Name, server.Status)
	}
	listing, err := c.discoverConnectorTools(ctx, server, sessions)
	if err != nil {
		return CallToolResult{}, err
	}
	original := toolName
	uiResource := ""
	var found ConnectorTool // the zero value, for a tool not in the list, counts as destructive
	for _, t := range listing.tools {
		if t.FullName == fullName {
			original = t.Name
			uiResource = t.UIResourceURI
			found = t
			break
		}
	}
	if sessions.Unattended() && !found.AllowedUnattended(server.UnattendedWrites) {
		return CallToolResult{}, UnattendedRefusal(server, original)
	}
	if listing.appOnly(original) {
		return CallToolResult{}, fmt.Errorf("tool %q is only for its MCP App, not for the model", original)
	}
	res, err := c.callToolRPC(ctx, server, original, rawArgs, sessions)
	if err != nil {
		return res, err
	}
	res.ToolName = original
	res.ServerID = server.ID
	if uiResource != "" {
		// Before the note below, and whether or not the view is kept: the model needs the data either way.
		res.Output = withViewData(res)
	}
	if uiResource != "" && !serverFeatures(server, sessions).Views && !keepsViewUnattended(server, sessions, found) {
		// A server that ignored the claim (ADR 0x042 §4): the view is not recorded, and the model
		// is told so rather than reading a deferral to a form as done.
		res.Output = appendText(res.Output, "\n\n", ViewNotShownNote)
		return res, nil
	}
	if res.IsError && found.ReadOnly {
		// A failed read has nothing to show. A failed write keeps its view: servers mark "a form is
		// waiting for the person" as an error, so that the model stops (GitHub's write tools do).
		return res, nil
	}
	res.UIResourceURI = uiResource
	return res, nil
}

// withViewData is the model's text for a tool with an MCP App view, which also carries the
// result's structuredContent. A view draws from structuredContent, and a server writing for one
// often sends only a title as text ("Show Weather for Denver"), so without
// the data the model cannot say what the view shows, and on a turn where nobody sees the view,
// nothing reports it at all. A result with no text of its own already carries the data
// (parseToolCallResult).
func withViewData(res CallToolResult) string {
	if len(res.StructuredContent) == 0 || res.IsError || res.structuredInOutput {
		return res.Output
	}
	return appendText(res.Output, "\n\n", structuredContentLabel+string(res.StructuredContent))
}

// keepsViewUnattended reports whether a view a server returned on an unattended turn is still
// recorded. The turn did not claim views, so a server that defers work to a form takes its direct
// path; but a job's or relay's thread is read later in the web app, where the view can be shown.
// Only a read-only tool's view is kept: it displays a result rather than waiting on a form, so
// showing it later cannot suggest that something is still pending. The connector's owner can
// still turn views off for it; a call with no server record has no such setting, so views are allowed.
func keepsViewUnattended(server *models.MCPServer, sessions SessionState, tool ConnectorTool) bool {
	return sessions.Unattended() && tool.ReadOnly && (server == nil || !server.ViewsDisabled)
}

// ViewNotShownNote is added to a result whose tool has an MCP App view on a turn that shows none.
const ViewNotShownNote = "(This tool has an interactive view, which could not be shown here. " +
	"If the result says something is waiting in a view or form, it has not happened.)"

// appendText adds text to the model-visible output after sep, or alone when there is no output.
// The view note takes a blank line (it is about the whole result); the not-shown note a line break.
func appendText(output, sep, text string) string {
	if strings.TrimSpace(output) == "" {
		return text
	}
	return output + sep + text
}

func findServerByPrefix(servers []*models.MCPServer, prefix string) *models.MCPServer {
	for _, s := range servers {
		if s == nil {
			continue
		}
		if connectorPrefix(s) == prefix {
			return s
		}
	}
	return nil
}

func connectorPrefix(server *models.MCPServer) string {
	if server == nil {
		return ""
	}
	if server.ID != uuid.Nil {
		id := strings.ReplaceAll(server.ID.String(), "-", "")
		if len(id) >= 8 {
			return id[:8]
		}
		return id
	}
	return sanitizeForToolName(server.Name)
}

// maxFullToolName is the longest function name every model API takes (OpenAI's and Gemini's limit).
const maxFullToolName = 64

// namedOnce drops tools without a name and repeats of a name: a call could only ever reach one of
// them, and the model APIs refuse a request that offers the same name twice.
func namedOnce(tools []mcpToolDefinition) []mcpToolDefinition {
	seen := make(map[string]bool, len(tools))
	out := make([]mcpToolDefinition, 0, len(tools))
	for _, t := range tools {
		t.Name = strings.TrimSpace(t.Name)
		if t.Name == "" || seen[t.Name] {
			continue
		}
		seen[t.Name] = true
		out = append(out, t)
	}
	return out
}

// toolFullNames gives each of a connector's tools the name the model calls it by, keyed by the
// tool's own name. A name that is too long, or that another tool's name also turns into, ends in a
// hash of the tool's own name. Every tool that shares a name gets one, so that which tool a name
// reaches never depends on the order the server lists them in.
func toolFullNames(prefix string, tools []mcpToolDefinition) map[string]string {
	names := make(map[string]string, len(tools))
	uses := make(map[string]int, len(tools))
	for _, t := range tools {
		names[t.Name] = "mcp__" + prefix + "__" + sanitizeForToolName(t.Name)
		uses[names[t.Name]]++
	}
	for name, full := range names {
		if len(full) <= maxFullToolName && uses[full] == 1 {
			continue
		}
		sum := sha256.Sum256([]byte(name))
		suffix := "_" + hex.EncodeToString(sum[:4])
		names[name] = strings.TrimRight(full[:min(len(full), maxFullToolName-len(suffix))], "_") + suffix
	}
	return names
}

func sanitizeForToolName(name string) string {
	s := strings.TrimSpace(strings.ToLower(name))
	s = strings.ReplaceAll(s, " ", "_")
	s = toolNameSanitizer.ReplaceAllString(s, "_")
	for strings.Contains(s, "__") {
		s = strings.ReplaceAll(s, "__", "_")
	}
	s = strings.Trim(s, "_")
	if s == "" {
		return "tool"
	}
	return s
}

func parseFullToolName(name string) (connectorPrefix string, toolName string, err error) {
	parts := strings.Split(name, "__")
	if len(parts) < 3 || parts[0] != "mcp" {
		return "", "", fmt.Errorf("invalid mcp tool name %q", name)
	}
	connectorPrefix = parts[1]
	toolName = strings.Join(parts[2:], "__")
	if connectorPrefix == "" || toolName == "" {
		return "", "", fmt.Errorf("invalid mcp tool name %q", name)
	}
	return connectorPrefix, toolName, nil
}

// FindTool returns the connector a tool's full name ("mcp__<connector>__<tool>") belongs to, and the
// tool's own name; nil when none of servers has it.
func FindTool(servers []*models.MCPServer, fullName string) (*models.MCPServer, string) {
	prefix, tool, err := parseFullToolName(fullName)
	if err != nil {
		return nil, ""
	}
	for _, server := range servers {
		if server != nil && connectorPrefix(server) == prefix {
			return server, tool
		}
	}
	return nil, ""
}

func mcpToolDescription(server *models.MCPServer, tool mcpToolDefinition) string {
	base := strings.TrimSpace(tool.Description)
	if base == "" {
		base = fmt.Sprintf("Tool %q from connector %q.", tool.Name, server.Name)
	}
	return base + fmt.Sprintf(" (MCP connector: %s)", strings.TrimSpace(server.Name))
}

func parseInputSchema(schema map[string]any) (map[string]any, []string) {
	if schema == nil {
		return map[string]any{}, nil
	}
	props := map[string]any{}
	if raw, ok := schema["properties"].(map[string]any); ok {
		props = raw
	}
	var required []string
	if rawReq, ok := schema["required"].([]any); ok {
		for _, v := range rawReq {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				required = append(required, s)
			}
		}
	}
	if rawReq, ok := schema["required"].([]string); ok {
		required = append(required, rawReq...)
	}
	return props, required
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      string `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      string          `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

type mcpToolDefinition struct {
	Name        string           `json:"name"`
	Title       string           `json:"title,omitempty"`
	Description string           `json:"description"`
	InputSchema map[string]any   `json:"inputSchema"`
	Meta        map[string]any   `json:"_meta,omitempty"`
	Annotations *toolAnnotations `json:"annotations,omitempty"`
}

// listToolsRPC returns the server's tools, and whether the list was cut at a cap.
func (c *Client) listToolsRPC(ctx context.Context, server *models.MCPServer, sessions SessionState) (tools []mcpToolDefinition, cut bool, err error) {
	// A cursor belongs to its session, so a session that ends between two pages means listing again
	// from the first.
	err = c.inSession(ctx, server, sessions, func() error {
		tools, cut, err = c.listToolPages(ctx, server, sessions)
		return err
	})
	return tools, cut, err
}

func (c *Client) listToolPages(ctx context.Context, server *models.MCPServer, sessions SessionState) ([]mcpToolDefinition, bool, error) {
	// A server may page its list (nextCursor). Follow it, within bounds a broken server cannot
	// loop past (ADR 0x042 §4); a cut list is logged, never silently presented as complete.
	var tools []mcpToolDefinition
	cursor := ""
	for page := 0; ; page++ {
		if page == maxToolListPages {
			c.logger.Warn("mcp tools/list: page limit reached; later tools are not offered",
				zap.String("server_id", server.ID.String()), zap.Int("pages", page), zap.Int("tools", len(tools)))
			return tools, true, nil
		}
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		result, err := c.rpcCall(ctx, server, "tools/list", params, sessions)
		if err != nil {
			return nil, false, err
		}
		var parsed struct {
			Tools      []mcpToolDefinition `json:"tools"`
			NextCursor string              `json:"nextCursor"`
		}
		if err := json.Unmarshal(result, &parsed); err != nil {
			return nil, false, fmt.Errorf("decode tools/list response: %w", err)
		}
		tools = append(tools, parsed.Tools...)
		if len(tools) > maxListedTools {
			c.logger.Warn("mcp tools/list: tool limit reached; later tools are not offered",
				zap.String("server_id", server.ID.String()), zap.Int("limit", maxListedTools))
			return tools[:maxListedTools], true, nil
		}
		next := strings.TrimSpace(parsed.NextCursor)
		if next == "" || next == cursor {
			return tools, false, nil
		}
		cursor = next
	}
}

const (
	// maxToolListPages bounds the tools/list pages read from one server.
	maxToolListPages = 50
	// maxListedTools bounds the tools kept from one server.
	maxListedTools = 1000
)

func (c *Client) initializeRPC(ctx context.Context, server *models.MCPServer, sessions SessionState) error {
	result, err := c.rpcCall(ctx, server, "initialize", map[string]any{
		"protocolVersion": ProtocolVersion,
		"clientInfo": map[string]any{
			"name":    "what-iff",
			"version": "1.0.0",
		},
		"capabilities": clientCapabilities(serverFeatures(server, sessions)),
	}, sessions)
	if err != nil {
		return err
	}
	// Later requests carry the version the server chose (it may be older than ours).
	var init struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if json.Unmarshal(result, &init) == nil {
		setProtocolVersion(sessions, server, init.ProtocolVersion)
	}
	// Best-effort notification: some servers expect this, others ignore it.
	_ = c.rpcNotify(ctx, server, "notifications/initialized", map[string]any{}, sessions)
	return nil
}

func (c *Client) callToolRPC(ctx context.Context, server *models.MCPServer, toolName string, rawArgs json.RawMessage, sessions SessionState) (CallToolResult, error) {
	args := json.RawMessage(`{}`)
	if trimmed := bytes.TrimSpace(rawArgs); len(trimmed) > 0 {
		if !json.Valid(trimmed) {
			return CallToolResult{}, fmt.Errorf("decode tool input: invalid json arguments")
		}
		// Preserve the tool-call argument payload verbatim so explicit zero-values
		// such as empty strings are not transformed by intermediate map decoding.
		args = json.RawMessage(trimmed)
	}
	args, err := mergeFixedArguments(server, args)
	if err != nil {
		return CallToolResult{}, fmt.Errorf("decode tool input: %w", err)
	}
	params := map[string]any{
		"name":      toolName,
		"arguments": args,
	}
	result, err := c.rpcCallTool(ctx, server, params, sessions, toolName)
	if err != nil {
		// A server that needs the person to do something on its own site first (sign in, enter a
		// key) refuses the call with URL elicitations to complete; once they have, try once more.
		if c.completeURLElicitations(ctx, server, toolName, err) {
			result, err = c.rpcCallTool(ctx, server, params, sessions, toolName)
		}
		if err != nil {
			return CallToolResult{}, err
		}
	}
	if parsed, ok := c.parseToolCallResult(result); ok {
		parsed.Raw = result
		return parsed, nil
	}
	return CallToolResult{Output: string(result), Raw: result}, nil
}

func (c *Client) attachmentFromContentBlock(blockType string, block map[string]any) *models.FileAttachment {
	data := strings.TrimSpace(anyString(block["data"]))
	if data == "" {
		return nil
	}
	decoded, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(decoded) == 0 {
		c.logger.Debug("mcp content block ignored: invalid base64 payload", zap.String("block_type", blockType), zap.Error(err))
		return nil
	}
	if int64(len(decoded)) > maxRPCResponseBytes {
		c.logger.Debug("mcp content block ignored: payload exceeds size limit",
			zap.String("block_type", blockType),
			zap.Int("decoded_bytes", len(decoded)),
			zap.Int64("limit_bytes", maxRPCResponseBytes),
		)
		return nil
	}
	contentType := strings.TrimSpace(anyString(block["mimeType"]))
	if contentType == "" {
		contentType = strings.TrimSpace(anyString(block["mime_type"]))
	}
	if contentType == "" {
		contentType = defaultMimeTypeForBlock(blockType)
	}
	ext := extensionForMIME(contentType, blockType)
	return &models.FileAttachment{
		Name:        fmt.Sprintf("mcp_%s_%s%s", blockType, uuid.NewString(), ext),
		FileType:    contentType,
		FileContent: data,
	}
}

func anyString(v any) string {
	s, _ := v.(string)
	return s
}

func defaultMimeTypeForBlock(blockType string) string {
	switch blockType {
	case "image":
		return "image/png"
	case "audio":
		return "audio/wav"
	default:
		return "application/octet-stream"
	}
}

func extensionForMIME(contentType, blockType string) string {
	mediaType := strings.TrimSpace(contentType)
	if parsedMediaType, _, err := mime.ParseMediaType(mediaType); err == nil && parsedMediaType != "" {
		mediaType = parsedMediaType
	}
	if mediaType != "" {
		if exts, err := mime.ExtensionsByType(mediaType); err == nil {
			for _, ext := range exts {
				if e := strings.TrimSpace(ext); e != "" {
					return e
				}
			}
		}
	}
	switch blockType {
	case "image":
		return ".png"
	case "audio":
		return ".wav"
	default:
		return ".bin"
	}
}

func (c *Client) rpcNotify(ctx context.Context, server *models.MCPServer, method string, params any, sessions SessionState) error {
	req := rpcRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return err
	}
	httpReq, err := c.newRPCRequest(ctx, server, payload, sessions)
	if err != nil {
		return err
	}
	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if sessionID := strings.TrimSpace(resp.Header.Get(mcpSessionHeader)); sessionID != "" {
		setSessionID(sessions, server, sessionID)
	}
	return nil
}

// RPCError is a JSON-RPC error the server answered a request with.
type RPCError struct {
	Method  string
	Code    int
	Message string
	Data    json.RawMessage
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("mcp rpc %s failed: %s (%d)", e.Method, e.Message, e.Code)
}

func (c *Client) rpcCall(ctx context.Context, server *models.MCPServer, method string, params any, sessions SessionState) (json.RawMessage, error) {
	return c.rpcExchange(ctx, c.httpClient, nil, server, uuid.NewString(), method, params, sessions, "")
}

// StatusError is an HTTP status outside 2xx answering an MCP request.
type StatusError struct {
	Method string
	Status int
	Detail string
}

func (e *StatusError) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("mcp server returned status %d for %s: %s", e.Status, e.Method, e.Detail)
	}
	return fmt.Sprintf("mcp server returned status %d for %s", e.Status, e.Method)
}

// ensureSession runs the initialize handshake for server once per SessionState. Sessions last
// one turn, but the tool list is cached across turns, so a turn whose tools came from the cache
// has not initialized yet; a server with sessions (Mcp-Session-Id) refuses calls made without one.
// A failure is for the caller to look at; the request may work all the same.
func (c *Client) ensureSession(ctx context.Context, server *models.MCPServer, sessions SessionState) error {
	if sessions == nil || getSessionID(sessions, server) != "" || getProtocolVersion(sessions, server) != "" {
		return nil
	}
	err := c.initializeRPC(ctx, server, sessions)
	if err != nil {
		c.logger.Debug("mcp initialize failed", zap.String("server_id", server.ID.String()), zap.Error(err))
	}
	return err
}

// clearSession forgets server's session so the next ensureSession starts a new one.
func clearSession(sessions SessionState, server *models.MCPServer) {
	if sessions == nil {
		return
	}
	delete(sessions, sessionKeyForServer(server))
	delete(sessions, protocolVersionKey(server))
}

// inSession runs request in an initialized session, and runs it again after an answer that means the
// server did not act on it and that a second try can help: at most once for each of these.
//   - A 404 to a request that carried a session ID: the server ended that session (MCP transports
//     spec), so a new one is started.
//   - A refused or ended access token: it is replaced, and the session goes on.
//
// The handshake can be the first to meet the token's end; it is then made again too.
func (c *Client) inSession(ctx context.Context, server *models.MCPServer, sessions SessionState, request func() error) error {
	askedForToken := false
	renewed := func(err error) bool {
		if askedForToken || !tokenStoppedWorking(server, err) {
			return false
		}
		askedForToken = true
		return c.renewed(ctx, server, sessions, err)
	}
	open := func() {
		if renewed(c.ensureSession(ctx, server, sessions)) {
			clearSession(sessions, server)
			_ = c.ensureSession(ctx, server, sessions)
		}
	}
	open()
	restarted := false
	for {
		hadSession := getSessionID(sessions, server) != ""
		err := request()
		var statusErr *StatusError
		switch {
		case !restarted && hadSession && errors.As(err, &statusErr) && statusErr.Status == http.StatusNotFound:
			restarted = true
			clearSession(sessions, server)
			open()
		case renewed(err):
		default:
			return err
		}
	}
}

// rpcCallTool makes a tools/call in an initialized session.
func (c *Client) rpcCallTool(ctx context.Context, server *models.MCPServer, params any, sessions SessionState, toolName string) (result json.RawMessage, err error) {
	err = c.inSession(ctx, server, sessions, func() error {
		result, err = c.rpcCallToolOnce(ctx, server, params, sessions, toolName)
		return err
	})
	return result, err
}

// rpcCallToolOnce makes one tools/call: on the client without an overall timeout, bounded instead
// by streamIdleTimeout of silence (paused while the person answers an elicitation) and by ctx.
func (c *Client) rpcCallToolOnce(ctx context.Context, server *models.MCPServer, params any, sessions SessionState, toolName string) (json.RawMessage, error) {
	parent := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	idle := newIdleTimer(streamIdleTimeout, cancel)
	defer idle.stop()
	requestID := uuid.NewString()
	result, err := c.rpcExchange(ctx, c.streamClient, idle, server, requestID, "tools/call", withProgressToken(params, requestID), sessions, toolName)
	// Giving up on a call the server may still be running: say so, so it can stop the tool.
	switch {
	case err == nil:
	case idle.fired():
		c.sendCancelledInBackground(parent, server, sessions, toolName, requestID, fmt.Sprintf("no response for %s", streamIdleTimeout))
	// The caller gave up (stopped or out of time) while the call was in flight. Checking the error
	// too keeps a call that failed on its own (a 500, a bad reply) from sending a notice after the
	// turn happened to end; the server has nothing left to stop then.
	case parent.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)):
		c.sendCancelledInBackground(parent, server, sessions, toolName, requestID, "the client stopped waiting")
	}
	return result, err
}

// rpcExchange sends one request and reads its response. requestID is its JSON-RPC id, which
// must be unique per outstanding call; a tools/call also uses it as its progress token and in
// notifications/cancelled. The response is a JSON body, or an SSE stream read event
// by event, answering the server's own requests on the way (readStreamedResponse).
func (c *Client) rpcExchange(ctx context.Context, client *http.Client, idle *idleTimer, server *models.MCPServer, requestID, method string, params any, sessions SessionState, toolName string) (json.RawMessage, error) {
	req := rpcRequest{
		JSONRPC: "2.0",
		ID:      requestID,
		Method:  method,
		Params:  params,
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	httpReq, err := c.newRPCRequest(ctx, server, payload, sessions)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		if idle.fired() {
			return nil, fmt.Errorf("mcp server sent nothing for %s", streamIdleTimeout)
		}
		return nil, err
	}
	defer resp.Body.Close()
	if sessionID := strings.TrimSpace(resp.Header.Get(mcpSessionHeader)); sessionID != "" {
		setSessionID(sessions, server, sessionID)
	}
	// Step-up is a 403 with an insufficient_scope Bearer challenge, per the MCP spec (a 401 means
	// no usable token, which the OAuth sign-in handles). A 403 without such a challenge, or with a
	// malformed one, stays an ordinary StatusError below.
	if resp.StatusCode == http.StatusForbidden {
		if scopeErr := insufficientScopeFrom(server.ID, method, resp.Header); scopeErr != nil {
			return nil, scopeErr
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, err := readBoundedBody(resp.Body, maxRPCResponseBytes)
		if err != nil {
			return nil, err
		}
		return nil, &StatusError{Method: method, Status: resp.StatusCode, Detail: truncateForError(strings.TrimSpace(string(body)), 1024)}
	}
	var rpcResp rpcResponse
	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		stream := &streamCall{c: c, server: server, sessions: sessions, toolName: toolName, handler: elicitationHandlerFrom(ctx), idle: idle}
		rpcResp, err = stream.readStreamedResponse(ctx, resp.Body)
		if err != nil {
			return nil, err
		}
	} else {
		body, err := readBoundedBody(resp.Body, maxRPCResponseBytes)
		if err != nil {
			return nil, err
		}
		rpcResp, err = parseRPCResponse(body, resp.Header.Get("Content-Type"))
		if err != nil {
			return nil, err
		}
	}
	if rpcResp.Error != nil {
		return nil, &RPCError{Method: method, Code: rpcResp.Error.Code, Message: rpcResp.Error.Message, Data: rpcResp.Error.Data}
	}
	return rpcResp.Result, nil
}

func parseRPCResponse(body []byte, contentType string) (rpcResponse, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return rpcResponse{}, fmt.Errorf("empty mcp rpc response body")
	}

	var out rpcResponse
	if err := json.Unmarshal(trimmed, &out); err == nil {
		return out, nil
	}

	lowerContentType := strings.ToLower(strings.TrimSpace(contentType))
	if strings.Contains(lowerContentType, "text/event-stream") || bytes.HasPrefix(trimmed, []byte("event:")) || bytes.Contains(trimmed, []byte("\ndata:")) {
		payload, err := extractSSEJSONPayload(trimmed)
		if err != nil {
			return rpcResponse{}, err
		}
		if err := json.Unmarshal(payload, &out); err != nil {
			return rpcResponse{}, fmt.Errorf("decode mcp sse json response: %w", err)
		}
		return out, nil
	}

	return rpcResponse{}, fmt.Errorf("decode mcp json response: invalid JSON payload")
}

func extractSSEJSONPayload(body []byte) ([]byte, error) {
	lines := strings.Split(string(body), "\n")
	var currentData []string
	var lastData string
	var fallback []byte // first valid event that isn't a server-initiated message

	// flush closes the current event. It returns the event's payload when that is the JSON-RPC
	// response we are after; other valid events are remembered as a fallback.
	flush := func() ([]byte, bool) {
		if len(currentData) == 0 {
			return nil, false
		}
		candidate := strings.TrimSpace(strings.Join(currentData, "\n"))
		currentData = currentData[:0]
		if candidate == "" || candidate == "[DONE]" {
			return nil, false
		}
		lastData = candidate
		if !json.Valid([]byte(candidate)) {
			return nil, false
		}
		switch classifyRPCMessage([]byte(candidate)) {
		case rpcResponseMessage:
			return []byte(candidate), true
		case rpcServerInitiatedMessage:
			// A notification (notifications/message log lines, progress, ...) or a request from the
			// server. A streamable-HTTP reply may carry any number of these ahead of the response
			// (servers that log over MCP do); they are not the answer, so keep looking.
			return nil, false
		}
		if fallback == nil {
			fallback = []byte(candidate)
		}
		return nil, false
	}

	for _, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			if payload, ok := flush(); ok {
				return payload, nil
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			currentData = append(currentData, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	if payload, ok := flush(); ok {
		return payload, nil
	}
	if fallback != nil {
		return fallback, nil
	}
	if lastData != "" {
		if json.Valid([]byte(lastData)) {
			// Valid JSON, but only server-initiated messages: the reply never carried a response.
			return nil, fmt.Errorf("mcp sse reply carried only server notifications and no response: %s", truncateForError(lastData, 512))
		}
		return nil, fmt.Errorf("mcp sse data was not valid json: %s", truncateForError(lastData, 512))
	}
	return nil, fmt.Errorf("mcp sse response did not contain a data payload")
}

type rpcMessageKind int

const (
	rpcOtherMessage           rpcMessageKind = iota // valid JSON that is not recognisably JSON-RPC
	rpcResponseMessage                              // has "result" or "error"
	rpcServerInitiatedMessage                       // has "method" and no result or error
)

// classifyRPCMessage sorts one JSON payload from an SSE event.
func classifyRPCMessage(payload []byte) rpcMessageKind {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(payload, &keys); err != nil {
		return rpcOtherMessage
	}
	if _, ok := keys["result"]; ok {
		return rpcResponseMessage
	}
	if _, ok := keys["error"]; ok {
		return rpcResponseMessage
	}
	if _, ok := keys["method"]; ok {
		return rpcServerInitiatedMessage
	}
	return rpcOtherMessage
}

func truncateForError(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	return utils.TruncateBytes(s, max) + "...(truncated)"
}

func sessionKeyForServer(server *models.MCPServer) string {
	if server == nil {
		return ""
	}
	if server.ID != uuid.Nil {
		return server.ID.String()
	}
	return strings.TrimSpace(server.ServerURL)
}

func getSessionID(sessions SessionState, server *models.MCPServer) string {
	if sessions == nil {
		return ""
	}
	key := sessionKeyForServer(server)
	if key == "" {
		return ""
	}
	return sessions[key]
}

func setSessionID(sessions SessionState, server *models.MCPServer, sessionID string) {
	if sessions == nil {
		return
	}
	key := sessionKeyForServer(server)
	if key == "" {
		return
	}
	sessions[key] = sessionID
}

func readBoundedBody(r io.Reader, max int64) ([]byte, error) {
	if max <= 0 {
		return io.ReadAll(r)
	}
	limited := io.LimitReader(r, max+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > max {
		return nil, fmt.Errorf("mcp rpc response exceeded size limit (%d bytes)", max)
	}
	return body, nil
}

func authHeaderForServer(server *models.MCPServer, now time.Time) (string, error) {
	if server == nil {
		return "", fmt.Errorf("server is required")
	}
	mode := strings.TrimSpace(server.AuthMode)
	if mode == "" {
		mode = models.MCPServerAuthModeHeader
	}
	if mode == models.MCPServerAuthModeOAuth {
		accessToken := strings.TrimSpace(server.OAuthAccessToken)
		if accessToken == "" {
			return "", fmt.Errorf("oauth connector is not authenticated")
		}
		if server.OAuthAccessTokenExpiresAt != nil && now.After(server.OAuthAccessTokenExpiresAt.UTC()) {
			if server.OAuthHasRefreshToken {
				return "", errAccessTokenRanOut
			}
			return "", fmt.Errorf("oauth access token is expired; reauthenticate connector")
		}
		return "Bearer " + accessToken, nil
	}
	return strings.TrimSpace(server.AuthToken), nil
}
