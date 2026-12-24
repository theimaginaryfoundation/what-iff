package mcpserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
)

func TestRoutesLimitTheirBody(t *testing.T) {
	id := uuid.NewString()
	body := []byte(`{"name":"` + strings.Repeat("a", handlerutils.MaxJSONBodyBytes) + `"}`)
	for _, route := range []struct{ method, path string }{
		{http.MethodPost, "/mcp-servers"},
		{http.MethodPatch, "/mcp-servers/" + id},
		{http.MethodPost, "/mcp-servers/test-connection"},
		{http.MethodPost, "/mcp-servers/oauth/discover"},
		{http.MethodPost, "/mcp-servers/" + id + "/oauth/start"},
		{http.MethodPost, "/mcp-servers/oauth/finish"},
	} {
		provider := &fakeProvider{}
		rec := httptest.NewRecorder()
		newRouterWithOAuth(provider, &fakeProber{}, &fakeOAuthService{}).ServeHTTP(rec, newAuthedRequest(t, route.method, route.path, body))
		require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code, route.path)
		require.Nil(t, provider.created)
		require.Nil(t, provider.updated)
	}
}

func TestListMCPServersLimitsThePage(t *testing.T) {
	provider := &fakeProvider{}
	rec := httptest.NewRecorder()
	newRouter(provider, &fakeProber{}).ServeHTTP(rec, newAuthedRequest(t, http.MethodGet, "/mcp-servers?page=9223372036854775807&limit=100000000", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, handlerutils.MaxPageSize, provider.pageSize)
	require.Equal(t, handlerutils.MaxPage, provider.page)
}
