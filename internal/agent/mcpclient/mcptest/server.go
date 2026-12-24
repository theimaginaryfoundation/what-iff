// Package mcptest is a fake MCP server, and the sign-in server in front of it, for tests.
//
// The fake speaks Streamable HTTP over loopback and is strict: it refuses what a real server
// refuses (a request without its session, a wrong protocol version, a tool argument its schema does
// not allow) and records each protocol mistake the client makes, so a test can assert there were
// none. How it behaves (JSON or SSE replies, sessions, paging, sign-in) is set by Options and can be
// changed while it runs.
//
// See docs/mcp-connector-verification.md for how to write a scenario with it.
package mcptest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Protocol versions with a difference the fake checks.
const (
	Version20251125 = "2025-11-25"
	Version20250618 = "2025-06-18"
	Version20250326 = "2025-03-26"
)

const (
	sessionHeader = "Mcp-Session-Id"
	versionHeader = "MCP-Protocol-Version"
	// Path is where the MCP endpoint is served. It is not the root, so a client that drops the
	// path of a connector's address is caught.
	Path = "/mcp"
)

// Options is how the server behaves. The zero value is a server with sessions that answers in JSON
// and needs no sign-in.
type Options struct {
	// Versions are the protocol versions the server supports, preferred first. Empty means every
	// version named in this package.
	Versions []string
	// SSE answers requests with an event stream: an empty priming event, a log notification, then
	// the response. Without it only a call that talks back to the client is streamed.
	SSE bool
	// Stateless gives out no session ids.
	Stateless bool
	// PageSize splits tools/list into pages. Zero sends one page.
	PageSize int
	// ListChanged declares that the tool list can change (see Call.ToolListChanged).
	ListChanged bool
	// Headers must be on every request with these exact values.
	Headers map[string]string
	// Auth requires an access token from this sign-in server.
	Auth *AuthServer
	// ListScope is an OAuth scope tools/list needs.
	ListScope string
	// BareUnauthorized leaves WWW-Authenticate off a 401, as many servers do.
	BareUnauthorized bool
}

// Tool is one tool the server offers.
type Tool struct {
	Name        string
	Title       string
	Description string
	// InputSchema is a JSON Schema object. Nil means the tool takes no arguments.
	InputSchema map[string]any
	// Annotations are the tool's hints, such as readOnlyHint.
	Annotations map[string]any
	// View is the ui:// resource of the tool's MCP App view. It is declared only to a client that
	// claims the MCP Apps extension, unless AlwaysDeclareView is set.
	View              string
	AlwaysDeclareView bool
	// ForViewsOnly marks a tool the server's views may call and the model may not.
	ForViewsOnly bool
	// Scope is an OAuth scope the tool needs. A token without it gets a 403 naming the scope.
	Scope string
	// Run answers a call whose arguments fit the schema. Nil answers "ok".
	Run func(*Call) Result
}

// ReadOnly is the annotation of a tool that changes nothing.
func ReadOnly() map[string]any { return map[string]any{"readOnlyHint": true} }

// Result is what a tool call answers: a tool result, or a JSON-RPC error when Error is set.
type Result struct {
	Content    []map[string]any
	Structured any
	IsError    bool
	Error      *RPCError
}

// RPCError is a JSON-RPC error.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// Text is a plain text result.
func Text(text string) Result {
	return Result{Content: []map[string]any{{"type": "text", "text": text}}}
}

// Failed is a result the tool marks as an error.
func Failed(text string) Result {
	r := Text(text)
	r.IsError = true
	return r
}

// ReceivedCall is one tools/call that reached a tool, with the arguments as they arrived.
type ReceivedCall struct {
	Tool      string
	Arguments map[string]any
	Session   string
	Meta      map[string]any
}

// Server is a running fake.
type Server struct {
	// URL is the connector address.
	URL string

	t    testing.TB
	http *httptest.Server

	mu         sync.Mutex
	opts       Options
	tools      []Tool
	views      map[string]string
	sessions   map[string]*session
	calls      []ReceivedCall
	requests   map[string]int
	violations []string
	intercept  func(http.ResponseWriter, *http.Request, Message) bool
	cancelled  map[string]string
	inFlight   map[string]*Call
}

type session struct {
	id          string
	version     string
	initialized bool
	claims      map[string]any
}

// Message is a JSON-RPC message from the client.
type Message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   json.RawMessage `json:"error"`
}

// NewServer starts a server that stops with the test.
func NewServer(t testing.TB, opts Options, tools ...Tool) *Server {
	t.Helper()
	s := &Server{
		t: t, opts: opts, tools: tools,
		views: map[string]string{}, sessions: map[string]*session{}, requests: map[string]int{},
		cancelled: map[string]string{}, inFlight: map[string]*Call{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc(Path, s.serve)
	mux.HandleFunc("/.well-known/oauth-protected-resource"+Path, s.serveResourceMetadata)
	s.http = httptest.NewServer(mux)
	s.URL = s.http.URL + Path
	t.Cleanup(func() {
		// A client that went away does not stop a tool that is still running, and Close waits for it.
		s.mu.Lock()
		for _, c := range s.inFlight {
			c.cancel(errors.New("the test ended"))
		}
		s.mu.Unlock()
		s.http.CloseClientConnections()
		s.http.Close()
	})
	return s
}

// Set changes how the running server behaves.
func (s *Server) Set(change func(*Options)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(&s.opts)
}

// SetTools replaces the tools the server offers.
func (s *Server) SetTools(tools ...Tool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tools = tools
}

// AddView serves html as the ui:// resource uri.
func (s *Server) AddView(uri, html string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.views[uri] = html
}

// Intercept lets handle answer a request instead of the server; it returns whether it did. It sees
// the request before sign-in, sessions and tools. Nil removes it.
func (s *Server) Intercept(handle func(http.ResponseWriter, *http.Request, Message) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.intercept = handle
}

// EndSessions forgets every session, as a restarted server does: the next request that names one
// gets a 404.
func (s *Server) EndSessions() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.sessions)
}

// Calls returns the calls that reached the tool named name, oldest first.
func (s *Server) Calls(name string) []ReceivedCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []ReceivedCall
	for _, c := range s.calls {
		if c.Tool == name {
			out = append(out, c)
		}
	}
	return out
}

// Requests counts the requests received for a JSON-RPC method, refused ones included.
func (s *Server) Requests(method string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests[method]
}

// Violations returns what the client did that the protocol does not allow. Things a correct client
// also meets, such as an ended session or an expired token, are not listed.
func (s *Server) Violations() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.violations)
}

// CancelReasons returns the reasons of the notifications/cancelled that named a call the server had
// received.
func (s *Server) CancelReasons() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.cancelled))
	for _, reason := range s.cancelled {
		out = append(out, reason)
	}
	return out
}

// Drop closes the connection without an answer.
func Drop(w http.ResponseWriter) {
	conn, _, err := http.NewResponseController(w).Hijack()
	if err == nil {
		_ = conn.Close()
	}
}

func (s *Server) violate(w http.ResponseWriter, status int, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	s.mu.Lock()
	s.violations = append(s.violations, msg)
	s.mu.Unlock()
	plain(w, status, msg)
}

func (s *Server) options() Options {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.opts
}

func (o Options) versions() []string {
	if len(o.Versions) > 0 {
		return o.Versions
	}
	return []string{Version20251125, Version20250618, Version20250326}
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	opts := s.options()
	if r.Method != http.MethodPost {
		// The server offers no stream of its own (GET) and does not let clients end sessions
		// (DELETE); the spec has it answer 405 to both.
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		s.violate(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json, got %q", r.Header.Get("Content-Type"))
		return
	}
	if accept := r.Header.Get("Accept"); !strings.Contains(accept, "application/json") || !strings.Contains(accept, "text/event-stream") {
		s.violate(w, http.StatusNotAcceptable, "Accept must list application/json and text/event-stream, got %q", accept)
		return
	}
	var msg Message
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&msg); err != nil || msg.JSONRPC != "2.0" {
		s.violate(w, http.StatusBadRequest, "the body is not one JSON-RPC 2.0 message (%v)", err)
		return
	}
	s.mu.Lock()
	if msg.Method != "" {
		s.requests[msg.Method]++
	}
	intercept := s.intercept
	s.mu.Unlock()
	if intercept != nil && intercept(w, r, msg) {
		return
	}
	for name, want := range opts.Headers {
		if r.Header.Get(name) != want {
			plain(w, http.StatusUnauthorized, "missing or wrong "+name)
			return
		}
	}
	token, ok := s.authorized(w, r, opts)
	if !ok {
		return
	}
	if msg.Method == "initialize" {
		s.initialize(w, r, msg, opts)
		return
	}
	sess, ok := s.session(w, r, msg, opts)
	if !ok {
		return
	}
	switch {
	case msg.Method == "":
		s.clientAnswered(w, msg)
	case len(msg.ID) == 0:
		s.notified(w, msg, sess)
	default:
		s.request(w, r, msg, sess, opts, token)
	}
}

func (s *Server) initialize(w http.ResponseWriter, r *http.Request, msg Message, opts Options) {
	if r.Header.Get(sessionHeader) != "" {
		s.violate(w, http.StatusBadRequest, "initialize was sent inside a session")
		return
	}
	var params struct {
		ProtocolVersion string         `json:"protocolVersion"`
		Capabilities    map[string]any `json:"capabilities"`
		ClientInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"clientInfo"`
	}
	if err := json.Unmarshal(msg.Params, &params); err != nil || params.ProtocolVersion == "" || params.Capabilities == nil ||
		params.ClientInfo.Name == "" || params.ClientInfo.Version == "" {
		s.violate(w, http.StatusBadRequest, "initialize needs protocolVersion, capabilities and clientInfo")
		return
	}
	version := opts.versions()[0]
	if slices.Contains(opts.versions(), params.ProtocolVersion) {
		version = params.ProtocolVersion
	}
	sess := &session{version: version, claims: params.Capabilities}
	s.mu.Lock()
	if opts.Stateless {
		// Nothing ties later requests to this one, so the last claims stand for all of them.
		s.sessions[""] = sess
		sess.initialized = true
	} else {
		sess.id = uuid.NewString()
		s.sessions[sess.id] = sess
	}
	s.mu.Unlock()
	if sess.id != "" {
		w.Header().Set(sessionHeader, sess.id)
	}
	capabilities := map[string]any{"tools": map[string]any{"listChanged": opts.ListChanged}, "resources": map[string]any{}}
	s.reply(w, msg, opts, map[string]any{
		"protocolVersion": version,
		"capabilities":    capabilities,
		"serverInfo":      map[string]any{"name": "mcptest", "version": "1.0.0"},
	}, nil)
}

// session finds the request's session and checks the headers that go with it.
func (s *Server) session(w http.ResponseWriter, r *http.Request, msg Message, opts Options) (*session, bool) {
	id := r.Header.Get(sessionHeader)
	if opts.Stateless {
		if id != "" {
			s.violate(w, http.StatusBadRequest, "%s carries a session id the server never gave out", describe(msg))
			return nil, false
		}
		s.mu.Lock()
		sess := s.sessions[""]
		s.mu.Unlock()
		if sess == nil {
			sess = &session{version: opts.versions()[0], initialized: true}
		}
		return sess, s.checkVersion(w, r, msg, sess)
	}
	if id == "" {
		s.violate(w, http.StatusBadRequest, "%s has no %s", describe(msg), sessionHeader)
		return nil, false
	}
	s.mu.Lock()
	sess := s.sessions[id]
	if sess != nil && msg.Method == "notifications/initialized" {
		sess.initialized = true
	}
	ready := sess != nil && sess.initialized
	s.mu.Unlock()
	if sess == nil {
		plain(w, http.StatusNotFound, "session not found")
		return nil, false
	}
	if !ready {
		s.violate(w, http.StatusBadRequest, "%s came before notifications/initialized", describe(msg))
		return nil, false
	}
	return sess, s.checkVersion(w, r, msg, sess)
}

// checkVersion wants the agreed version on every request after initialize. Before 2025-06-18 the
// header did not exist, so it may be missing there.
func (s *Server) checkVersion(w http.ResponseWriter, r *http.Request, msg Message, sess *session) bool {
	got := r.Header.Get(versionHeader)
	if got == sess.version || (got == "" && sess.version < Version20250618) {
		return true
	}
	s.violate(w, http.StatusBadRequest, "%s has %s %q, agreed %q", describe(msg), versionHeader, got, sess.version)
	return false
}

func describe(msg Message) string {
	if msg.Method == "" {
		return "an answer to a server request"
	}
	return msg.Method
}

// clientAnswered hands the client's answer to the call that asked.
func (s *Server) clientAnswered(w http.ResponseWriter, msg Message) {
	s.mu.Lock()
	var waiting chan Message
	for _, c := range s.inFlight {
		if ch := c.asked[string(msg.ID)]; ch != nil {
			waiting = ch
			delete(c.asked, string(msg.ID))
		}
	}
	s.mu.Unlock()
	if waiting == nil {
		s.violate(w, http.StatusBadRequest, "an answer to a request the server did not make (id %s)", msg.ID)
		return
	}
	w.WriteHeader(http.StatusAccepted)
	waiting <- msg
}

func (s *Server) notified(w http.ResponseWriter, msg Message, _ *session) {
	if msg.Method == "notifications/cancelled" {
		var params struct {
			RequestID json.RawMessage `json:"requestId"`
			Reason    string          `json:"reason"`
		}
		_ = json.Unmarshal(msg.Params, &params)
		s.mu.Lock()
		c := s.inFlight[string(params.RequestID)]
		if c != nil {
			s.cancelled[string(params.RequestID)] = params.Reason
		}
		s.mu.Unlock()
		if c != nil {
			c.cancel(errors.New("cancelled by the client"))
		}
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) request(w http.ResponseWriter, r *http.Request, msg Message, sess *session, opts Options, token *token) {
	switch msg.Method {
	case "ping":
		s.reply(w, msg, opts, map[string]any{}, nil)
	case "tools/list":
		if !s.hasScope(w, r, opts, token, opts.ListScope) {
			return
		}
		s.listTools(w, msg, sess, opts)
	case "tools/call":
		s.callTool(w, r, msg, sess, opts, token)
	case "resources/read":
		s.readResource(w, msg, opts)
	default:
		s.reply(w, msg, opts, nil, &RPCError{Code: -32601, Message: "method not found: " + msg.Method})
	}
}

func (s *Server) listTools(w http.ResponseWriter, msg Message, sess *session, opts Options) {
	var params struct {
		Cursor *string `json:"cursor"`
	}
	_ = json.Unmarshal(msg.Params, &params)
	s.mu.Lock()
	tools := slices.Clone(s.tools)
	s.mu.Unlock()
	start := 0
	if params.Cursor != nil {
		n, err := strconv.Atoi(strings.TrimPrefix(*params.Cursor, "page-"))
		if err != nil || n <= 0 || n >= len(tools) || opts.PageSize == 0 {
			s.reply(w, msg, opts, nil, &RPCError{Code: -32602, Message: "invalid cursor"})
			return
		}
		start = n
	}
	end := len(tools)
	result := map[string]any{}
	if opts.PageSize > 0 && start+opts.PageSize < len(tools) {
		end = start + opts.PageSize
		result["nextCursor"] = fmt.Sprintf("page-%d", end)
	}
	listed := make([]map[string]any, 0, end-start)
	for _, t := range tools[start:end] {
		listed = append(listed, t.definition(sess.claimsViews()))
	}
	result["tools"] = listed
	s.reply(w, msg, opts, result, nil)
}

func (t Tool) schema() map[string]any {
	if t.InputSchema == nil {
		return map[string]any{"type": "object"}
	}
	return t.InputSchema
}

func (t Tool) definition(clientShowsViews bool) map[string]any {
	def := map[string]any{"name": t.Name, "inputSchema": t.schema()}
	if t.Title != "" {
		def["title"] = t.Title
	}
	if t.Description != "" {
		def["description"] = t.Description
	}
	if t.Annotations != nil {
		def["annotations"] = t.Annotations
	}
	if t.View != "" && (clientShowsViews || t.AlwaysDeclareView) {
		def["_meta"] = map[string]any{"ui": map[string]any{"resourceUri": t.View}}
	}
	if t.ForViewsOnly {
		def["_meta"] = map[string]any{"ui": map[string]any{"visibility": []string{"app"}}}
	}
	return def
}

func (sess *session) claimsViews() bool {
	extensions, _ := sess.claims["extensions"].(map[string]any)
	_, ok := extensions["io.modelcontextprotocol/ui"]
	return ok
}

func (s *Server) readResource(w http.ResponseWriter, msg Message, opts Options) {
	var params struct {
		URI string `json:"uri"`
	}
	_ = json.Unmarshal(msg.Params, &params)
	s.mu.Lock()
	html, ok := s.views[params.URI]
	s.mu.Unlock()
	if !ok {
		s.reply(w, msg, opts, nil, &RPCError{Code: -32002, Message: "resource not found"})
		return
	}
	s.reply(w, msg, opts, map[string]any{"contents": []map[string]any{{
		"uri": params.URI, "mimeType": "text/html;profile=mcp-app", "text": html,
	}}}, nil)
}

func (s *Server) callTool(w http.ResponseWriter, r *http.Request, msg Message, sess *session, opts Options, token *token) {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		Meta      map[string]any  `json:"_meta"`
	}
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		s.reply(w, msg, opts, nil, &RPCError{Code: -32602, Message: "invalid params"})
		return
	}
	s.mu.Lock()
	i := slices.IndexFunc(s.tools, func(t Tool) bool { return t.Name == params.Name })
	var tool Tool
	if i >= 0 {
		tool = s.tools[i]
	}
	s.mu.Unlock()
	if i < 0 {
		s.reply(w, msg, opts, nil, &RPCError{Code: -32602, Message: "unknown tool: " + params.Name})
		return
	}
	if !s.hasScope(w, r, opts, token, tool.Scope) {
		return
	}
	args := map[string]any{}
	if len(params.Arguments) > 0 {
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			s.reply(w, msg, opts, nil, &RPCError{Code: -32602, Message: "arguments must be an object"})
			return
		}
	}
	if problem := checkSchema(tool.schema(), tool.schema(), args, "arguments"); problem != "" {
		s.reply(w, msg, opts, toolResult(Failed("Input validation error: "+problem)), nil)
		return
	}

	ctx, cancel := context.WithCancelCause(context.Background())
	call := &Call{Arguments: args, s: s, w: w, msg: msg, sess: sess, ctx: ctx, cancel: cancel, asked: map[string]chan Message{}}
	s.mu.Lock()
	s.calls = append(s.calls, ReceivedCall{Tool: tool.Name, Arguments: args, Session: sess.id, Meta: params.Meta})
	s.inFlight[string(msg.ID)] = call
	s.mu.Unlock()
	defer func() {
		cancel(nil)
		s.mu.Lock()
		delete(s.inFlight, string(msg.ID))
		s.mu.Unlock()
	}()
	if opts.SSE {
		call.openStream()
	}
	result := Text("ok")
	if tool.Run != nil {
		result = tool.Run(call)
	}
	if call.gone {
		return
	}
	body := response(msg, toolResult(result), result.Error)
	if call.streaming {
		writeEvent(w, body)
		return
	}
	writeJSON(w, body)
}

func toolResult(r Result) map[string]any {
	content := r.Content
	if content == nil {
		content = []map[string]any{}
	}
	out := map[string]any{"content": content}
	if r.Structured != nil {
		out["structuredContent"] = r.Structured
	}
	if r.IsError {
		out["isError"] = true
	}
	return out
}

func response(msg Message, result any, rpcErr *RPCError) map[string]any {
	out := map[string]any{"jsonrpc": "2.0", "id": msg.ID}
	if rpcErr != nil {
		out["error"] = rpcErr
	} else {
		out["result"] = result
	}
	return out
}

func (s *Server) reply(w http.ResponseWriter, msg Message, opts Options, result any, rpcErr *RPCError) {
	if !opts.SSE {
		writeJSON(w, response(msg, result, rpcErr))
		return
	}
	startStream(w)
	writeEvent(w, response(msg, result, rpcErr))
}

func writeJSON(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

// startStream begins an event stream the way the reference servers do: a priming event with no
// data, then whatever the server logs, all ahead of the response.
func startStream(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = fmt.Fprintf(w, "id: %s\ndata: \n\n", uuid.NewString())
	writeEvent(w, map[string]any{"jsonrpc": "2.0", "method": "notifications/message",
		"params": map[string]any{"level": "info", "data": "handling the request"}})
}

func writeEvent(w http.ResponseWriter, body any) {
	raw, _ := json.Marshal(body)
	_, _ = fmt.Fprintf(w, "event: message\nid: %s\ndata: %s\n\n", uuid.NewString(), raw)
	_ = http.NewResponseController(w).Flush()
}

// Call is a tool call while the tool runs. Its methods talk to the client that made it.
type Call struct {
	Arguments map[string]any

	s         *Server
	w         http.ResponseWriter
	msg       Message
	sess      *session
	ctx       context.Context
	cancel    context.CancelCauseFunc
	streaming bool
	gone      bool
	asked     map[string]chan Message
}

func (c *Call) openStream() {
	if !c.streaming {
		c.streaming = true
		startStream(c.w)
	}
}

// Notify sends the client a notification ahead of the result.
func (c *Call) Notify(method string, params any) {
	c.openStream()
	writeEvent(c.w, map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

// ToolListChanged replaces the server's tools and tells the client.
func (c *Call) ToolListChanged(tools ...Tool) {
	c.s.SetTools(tools...)
	c.Notify("notifications/tools/list_changed", map[string]any{})
}

// Drop closes the connection without a result.
func (c *Call) Drop() Result {
	c.gone = true
	Drop(c.w)
	return Result{}
}

// WaitUntilCancelled blocks until the client cancels the call, as a slow tool that listens does.
func (c *Call) WaitUntilCancelled() Result {
	c.openStream()
	<-c.ctx.Done()
	return Failed("cancelled")
}

// Claims reports whether the client claimed a capability, such as "elicitation".
func (c *Call) Claims(capability string) bool {
	_, ok := c.sess.claims[capability]
	return ok
}

// ShowsViews reports whether the client claimed the MCP Apps extension.
func (c *Call) ShowsViews() bool { return c.sess.claimsViews() }

// Answer is the client's answer to an elicitation.
type Answer struct {
	Action  string         `json:"action"`
	Content map[string]any `json:"content"`
}

// Elicit asks the person through a form and waits for the answer. Asking a client that did not claim
// elicitation is the server's mistake, so it fails the test.
func (c *Call) Elicit(message string, schema map[string]any) Answer {
	if !c.Claims("elicitation") {
		c.s.t.Errorf("mcptest: a tool elicited from a client that did not claim elicitation")
		return Answer{Action: "cancel"}
	}
	c.openStream()
	id, _ := json.Marshal("elicit-" + uuid.NewString())
	ch := make(chan Message, 1)
	c.s.mu.Lock()
	c.asked[string(id)] = ch
	c.s.mu.Unlock()
	writeEvent(c.w, map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(id), "method": "elicitation/create",
		"params": map[string]any{"mode": "form", "message": message, "requestedSchema": schema}})
	select {
	case msg := <-ch:
		var out Answer
		if err := json.Unmarshal(msg.Result, &out); err != nil {
			c.s.t.Errorf("mcptest: the client's elicitation answer is not a result: %s%s", msg.Result, msg.Error)
		}
		return out
	case <-c.ctx.Done():
		return Answer{Action: "cancel"}
	case <-time.After(30 * time.Second):
		c.s.t.Errorf("mcptest: the client never answered the elicitation")
		return Answer{Action: "cancel"}
	}
}

// plain answers with a status and a line of text, as a server or a proxy in front of it does when
// it refuses a request outside the protocol.
func plain(w http.ResponseWriter, status int, text string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = fmt.Fprintln(w, text)
}
