package mcpclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// pagedToolServer lists pages tools/list pages of perPage tools each, linked by nextCursor; with
// loop set, every page names the same next cursor forever.
func pagedToolServer(t *testing.T, pages, perPage int, loop bool, listCalls *int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     string `json:"id"`
			Method string `json:"method"`
			Params struct {
				Cursor string `json:"cursor"`
			} `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		reply := func(result any) {
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		}
		switch req.Method {
		case "initialize":
			reply(map[string]any{"protocolVersion": ProtocolVersion})
		case "tools/list":
			*listCalls++
			page := 0
			if req.Params.Cursor != "" {
				page, _ = strconv.Atoi(strings.TrimPrefix(req.Params.Cursor, "p"))
			}
			tools := make([]map[string]any, 0, perPage)
			for i := 0; i < perPage; i++ {
				tools = append(tools, map[string]any{"name": fmt.Sprintf("tool_%d_%d", page, i), "inputSchema": map[string]any{"type": "object"}})
			}
			result := map[string]any{"tools": tools}
			switch {
			case loop:
				result["nextCursor"] = "p1"
			case page+1 < pages:
				result["nextCursor"] = fmt.Sprintf("p%d", page+1)
			}
			reply(result)
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestListTools_FollowsPagesWithinBounds(t *testing.T) {
	for _, tt := range []struct {
		name               string
		pages, perPage     int
		loop               bool
		wantTools, wantMax int
		wantCut            bool
	}{
		{name: "every page is read", pages: 3, perPage: 2, wantTools: 6, wantMax: 3},
		{name: "a repeated cursor ends the list", loop: true, perPage: 2, wantTools: 4, wantMax: 2},
		{name: "the tool cap cuts a long list", pages: 5, perPage: 400, wantTools: maxListedTools, wantMax: 3, wantCut: true},
		{name: "the page cap stops an endless list", pages: 1000, perPage: 1, wantTools: maxToolListPages, wantMax: maxToolListPages, wantCut: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			listCalls := 0
			srv := pagedToolServer(t, tt.pages, tt.perPage, tt.loop, &listCalls)
			c := New(loopbackHTTPClient(), nil)
			server := &models.MCPServer{ID: uuid.New(), Name: "paged", ServerURL: srv.URL}
			res, err := c.DiscoverTools(context.Background(), uuid.New(), []*models.MCPServer{server})
			require.NoError(t, err)
			assert.Len(t, res.Tools, tt.wantTools)
			assert.LessOrEqual(t, listCalls, tt.wantMax)
			if tt.wantCut {
				assert.Equal(t, map[uuid.UUID]int{server.ID: tt.wantTools}, res.Cut, "a cut list is reported")
			} else {
				assert.Empty(t, res.Cut)
			}
		})
	}
}
