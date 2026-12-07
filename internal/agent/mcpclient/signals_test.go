package mcpclient

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// signalsServer is an MCP server whose tools/call is scripted per test. It records every message
// it receives, by method.
type signalsServer struct {
	mu   sync.Mutex
	seen map[string][]map[string]any // method -> each message
	call func(w http.ResponseWriter, r *http.Request, id any)
}

func newSignalsServer(t *testing.T, call func(w http.ResponseWriter, r *http.Request, id any)) (*signalsServer, *httptest.Server) {
	t.Helper()
	s := &signalsServer{seen: map[string][]map[string]any{}, call: call}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var msg map[string]any
		_ = json.Unmarshal(body, &msg)
		method, _ := msg["method"].(string)
		s.mu.Lock()
		s.seen[method] = append(s.seen[method], msg)
		s.mu.Unlock()
		id, hasID := msg["id"]
		if !hasID {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		switch method {
		case "initialize":
			writeRPCResult(w, id, map[string]any{"protocolVersion": ProtocolVersion, "capabilities": map[string]any{}})
		case "tools/list":
			writeRPCResult(w, id, map[string]any{"tools": []any{map[string]any{"name": "work", "inputSchema": map[string]any{"type": "object"}}}})
		case "tools/call":
			s.call(w, r, id)
		}
	}))
	t.Cleanup(srv.Close)
	return s, srv
}

func writeRPCResult(w http.ResponseWriter, id any, result any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func sseEvent(w http.ResponseWriter, msg any) {
	b, _ := json.Marshal(msg)
	_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", b)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *signalsServer) messages(method string) []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]map[string]any(nil), s.seen[method]...)
}

func signalsConnector(url string) *models.MCPServer {
	return &models.MCPServer{ID: uuid.New(), Name: "signals", ServerURL: url, AuthMode: models.MCPServerAuthModeHeader}
}

func TestToolCall_AsksForProgress(t *testing.T) {
	s, srv := newSignalsServer(t, func(w http.ResponseWriter, _ *http.Request, id any) {
		writeRPCResult(w, id, map[string]any{"content": []any{map[string]any{"type": "text", "text": "ok"}}})
	})
	c := New(loopbackHTTPClient(), nil)
	server := signalsConnector(srv.URL)

	_, err := c.CallToolByFullNameWithSessionStateDetailed(context.Background(), []*models.MCPServer{server}, "mcp__"+connectorPrefix(server)+"__work", json.RawMessage(`{}`), make(SessionState))
	require.NoError(t, err)

	calls := s.messages("tools/call")
	require.Len(t, calls, 1)
	params := calls[0]["params"].(map[string]any)
	meta, _ := params["_meta"].(map[string]any)
	require.NotNil(t, meta, "tools/call carries _meta")
	assert.Equal(t, calls[0]["id"], meta["progressToken"], "the progress token is the request id")
}

func TestToolCall_StoppedTurnSendsCancelled(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	started := make(chan struct{})
	s, srv := newSignalsServer(t, func(w http.ResponseWriter, r *http.Request, id any) {
		// Start a stream, then go quiet until the client goes away.
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		close(started)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	c := New(loopbackHTTPClient(), nil)
	server := signalsConnector(srv.URL)

	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-started; cancel() }()
	_, err := c.CallToolByFullNameWithSessionStateDetailed(ctx, []*models.MCPServer{server}, "mcp__"+connectorPrefix(server)+"__work", json.RawMessage(`{}`), make(SessionState))
	require.ErrorIs(t, err, context.Canceled)

	calls := s.messages("tools/call")
	require.Len(t, calls, 1)
	cancelled := waitForCancelled(t, s)
	require.Len(t, cancelled, 1, "the server is told the call was abandoned")
	params := cancelled[0]["params"].(map[string]any)
	assert.Equal(t, calls[0]["id"], params["requestId"])
	assert.NotEmpty(t, params["reason"])
}

func TestToolCall_DeadlineSendsCancelled(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	s, srv := newSignalsServer(t, func(w http.ResponseWriter, r *http.Request, id any) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	c := New(loopbackHTTPClient(), nil)
	server := signalsConnector(srv.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err := c.CallToolByFullNameWithSessionStateDetailed(ctx, []*models.MCPServer{server}, "mcp__"+connectorPrefix(server)+"__work", json.RawMessage(`{}`), make(SessionState))
	require.ErrorIs(t, err, context.DeadlineExceeded)

	calls := s.messages("tools/call")
	require.Len(t, calls, 1)
	cancelled := waitForCancelled(t, s)
	require.Len(t, cancelled, 1, "a caller's deadline abandons the call too")
	assert.Equal(t, calls[0]["id"], cancelled[0]["params"].(map[string]any)["requestId"])
}

func TestToolCall_CompletedCallSendsNoCancelled(t *testing.T) {
	s, srv := newSignalsServer(t, func(w http.ResponseWriter, _ *http.Request, id any) {
		writeRPCResult(w, id, map[string]any{"content": []any{}})
	})
	c := New(loopbackHTTPClient(), nil)
	server := signalsConnector(srv.URL)

	_, err := c.CallToolByFullNameWithSessionStateDetailed(context.Background(), []*models.MCPServer{server}, "mcp__"+connectorPrefix(server)+"__work", json.RawMessage(`{}`), make(SessionState))
	require.NoError(t, err)
	assert.Empty(t, s.messages("notifications/cancelled"))
}

func TestToolCall_ListChangedDropsTheDiscoveryCache(t *testing.T) {
	_, srv := newSignalsServer(t, func(w http.ResponseWriter, _ *http.Request, id any) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		sseEvent(w, map[string]any{"jsonrpc": "2.0", "method": "notifications/progress", "params": map[string]any{"progressToken": "x", "progress": 1, "total": 2, "message": "halfway"}})
		sseEvent(w, map[string]any{"jsonrpc": "2.0", "method": "notifications/tools/list_changed"})
		sseEvent(w, map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"content": []any{map[string]any{"type": "text", "text": "done"}}}})
	})
	c := New(loopbackHTTPClient(), nil)
	server := signalsConnector(srv.URL)
	sessions := make(SessionState)

	_, err := c.DiscoverToolsWithSessionState(context.Background(), uuid.New(), []*models.MCPServer{server}, sessions)
	require.NoError(t, err)
	require.True(t, c.hasCachedDiscovery(server.ID), "discovery is cached")

	res, err := c.CallToolByFullNameWithSessionStateDetailed(context.Background(), []*models.MCPServer{server}, "mcp__"+connectorPrefix(server)+"__work", json.RawMessage(`{}`), sessions)
	require.NoError(t, err)
	assert.Contains(t, res.Output, "done", "notifications before the response don't disturb it")
	assert.False(t, c.hasCachedDiscovery(server.ID), "list_changed drops the cached listing")
}

// hasCachedDiscovery reports whether any discovery entry for connectorID is cached.
func (c *Client) hasCachedDiscovery(connectorID uuid.UUID) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for k := range c.cache {
		if strings.HasPrefix(k, connectorID.String()+discoveryCacheDelimiter) {
			return true
		}
	}
	return false
}

func TestWithProgressToken_KeepsExistingMeta(t *testing.T) {
	got := withProgressToken(map[string]any{"name": "work"}, "req-1").(map[string]any)
	assert.Equal(t, map[string]any{"progressToken": "req-1"}, got["_meta"], "no _meta yet: one is added")

	got = withProgressToken(map[string]any{"name": "work", "_meta": map[string]any{"io.example/trace": "t1"}}, "req-1").(map[string]any)
	assert.Equal(t, map[string]any{"io.example/trace": "t1", "progressToken": "req-1"}, got["_meta"])

	got = withProgressToken(map[string]any{"_meta": map[string]any{"progressToken": "caller"}}, "req-1").(map[string]any)
	assert.Equal(t, "caller", got["_meta"].(map[string]any)["progressToken"], "a caller's own token wins")

	got = withProgressToken(map[string]any{"_meta": "not an object"}, "req-1").(map[string]any)
	assert.Equal(t, "not an object", got["_meta"], "a non-object _meta is left as it is")

	original := map[string]any{"_meta": map[string]any{"k": "v"}}
	withProgressToken(original, "req-1")
	assert.Equal(t, map[string]any{"k": "v"}, original["_meta"], "the caller's map is not modified")
}

// waitForCancelled waits for the notifications/cancelled the client sends in the background.
func waitForCancelled(t *testing.T, s *signalsServer) []map[string]any {
	t.Helper()
	require.Eventually(t, func() bool { return len(s.messages("notifications/cancelled")) > 0 }, 5*time.Second, 10*time.Millisecond)
	return s.messages("notifications/cancelled")
}

func TestToolCall_SlowCancelNoticeDoesNotHoldUpTheCaller(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	noticeArrived := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var msg map[string]any
		_ = json.Unmarshal(body, &msg)
		id, hasID := msg["id"]
		switch msg["method"] {
		case "notifications/cancelled":
			close(noticeArrived)
			<-release // the server takes as long as it likes to accept the notice
			w.WriteHeader(http.StatusAccepted)
			return
		case "initialize":
			writeRPCResult(w, id, map[string]any{"protocolVersion": ProtocolVersion, "capabilities": map[string]any{}})
			return
		case "tools/list":
			writeRPCResult(w, id, map[string]any{"tools": []any{map[string]any{"name": "work", "inputSchema": map[string]any{"type": "object"}}}})
			return
		}
		if !hasID {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		close(started)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	// One cleanup, in order: release the parked handlers, then close the server, which waits
	// for them to return.
	t.Cleanup(func() { close(release); srv.Close() })
	c := New(loopbackHTTPClient(), nil)
	server := signalsConnector(srv.URL)

	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-started; cancel() }()
	begun := time.Now()
	_, err := c.CallToolByFullNameWithSessionStateDetailed(ctx, []*models.MCPServer{server}, "mcp__"+connectorPrefix(server)+"__work", json.RawMessage(`{}`), make(SessionState))
	require.Error(t, err)
	assert.Less(t, time.Since(begun), time.Second, "Stop returns at once; the notice goes out in the background")
	select {
	case <-noticeArrived:
	case <-time.After(5 * time.Second):
		t.Fatal("the cancel notice never reached the server")
	}
}
