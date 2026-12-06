package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

func TestCreateMCPServer_ConnectorSettings(t *testing.T) {
	t.Parallel()
	base := `"name":"n","description":"d","server_url":"https://8.8.8.8/mcp"`
	for _, tc := range []struct {
		name       string
		body       string
		want       int
		unattended string
		views      bool
		headers    []modeltypes.MCPCustomHeader
	}{
		{"defaults", `{` + base + `}`, http.StatusCreated, models.MCPUnattendedWritesAllow, false, nil},
		{"all set", `{` + base + `,"unattended_writes":"read_only","views_disabled":true,"custom_headers":[{"name":"x-api-key","value":"k"}]}`,
			http.StatusCreated, models.MCPUnattendedWritesReadOnly, true, []modeltypes.MCPCustomHeader{{Name: "X-Api-Key", Value: "k"}}},
		{"unknown unattended_writes refused", `{` + base + `,"unattended_writes":"never"}`, http.StatusBadRequest, "", false, nil},
		{"reserved header refused", `{` + base + `,"custom_headers":[{"name":"Authorization","value":"k"}]}`, http.StatusBadRequest, "", false, nil},
		{"header without value refused", `{` + base + `,"custom_headers":[{"name":"X-Api-Key"}]}`, http.StatusBadRequest, "", false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := &fakeProvider{}
			router := newRouterWithConfig(provider, &fakeProber{}, Config{})
			rr := httptest.NewRecorder()
			router.ServeHTTP(rr, newAuthedRequest(t, http.MethodPost, "/mcp-servers", []byte(tc.body)))
			require.Equal(t, tc.want, rr.Code, rr.Body.String())
			if tc.want != http.StatusCreated {
				require.Nil(t, provider.created, "a refused request saves nothing")
				return
			}
			require.Equal(t, tc.unattended, provider.created.UnattendedWrites)
			require.Equal(t, tc.views, provider.created.ViewsDisabled)
			require.Equal(t, tc.headers, provider.created.CustomHeaders)
		})
	}
}

func TestUpdateMCPServer_ConnectorSettings(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	saved := []modeltypes.MCPCustomHeader{{Name: "X-Api-Key", Value: "saved-key"}}
	for _, tc := range []struct {
		name       string
		body       string
		want       int
		unattended string
		views      bool
		headers    []modeltypes.MCPCustomHeader
	}{
		{"absent keeps everything", `{"name":"renamed"}`, http.StatusOK, models.MCPUnattendedWritesNonDestructive, true, saved},
		{"settings change", `{"unattended_writes":"allow","views_disabled":false}`, http.StatusOK, models.MCPUnattendedWritesAllow, false, saved},
		{"a header without value keeps its saved value", `{"custom_headers":[{"name":"X-Api-Key"},{"name":"X-Tenant","value":"acme"}]}`,
			http.StatusOK, models.MCPUnattendedWritesNonDestructive, true, append(append([]modeltypes.MCPCustomHeader{}, saved...), modeltypes.MCPCustomHeader{Name: "X-Tenant", Value: "acme"})},
		{"a header left out is removed", `{"custom_headers":[{"name":"X-Tenant","value":"acme"}]}`,
			http.StatusOK, models.MCPUnattendedWritesNonDestructive, true, []modeltypes.MCPCustomHeader{{Name: "X-Tenant", Value: "acme"}}},
		{"null clears", `{"custom_headers":null}`, http.StatusOK, models.MCPUnattendedWritesNonDestructive, true, nil},
		{"empty list clears", `{"custom_headers":[]}`, http.StatusOK, models.MCPUnattendedWritesNonDestructive, true, nil},
		{"not a list refused", `{"custom_headers":{"X-Api-Key":"k"}}`, http.StatusBadRequest, "", false, nil},
		{"unknown unattended_writes refused", `{"unattended_writes":"x"}`, http.StatusBadRequest, "", false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := &fakeProvider{getFn: func(context.Context, uuid.UUID, uuid.UUID) (*models.MCPServer, error) {
				return &models.MCPServer{
					ID: id, Name: "n", Description: "d", ServerURL: "https://8.8.8.8/mcp", AuthMode: models.MCPServerAuthModeHeader,
					UnattendedWrites: models.MCPUnattendedWritesNonDestructive, ViewsDisabled: true, CustomHeaders: saved,
				}, nil
			}}
			router := newRouterWithConfig(provider, &fakeProber{}, Config{})
			rr := httptest.NewRecorder()
			router.ServeHTTP(rr, newAuthedRequest(t, http.MethodPatch, "/mcp-servers/"+id.String(), []byte(tc.body)))
			require.Equal(t, tc.want, rr.Code, rr.Body.String())
			if tc.want != http.StatusOK {
				require.Nil(t, provider.updated, "a refused request saves nothing")
				return
			}
			require.Equal(t, tc.unattended, provider.updated.UnattendedWrites)
			require.Equal(t, tc.views, provider.updated.ViewsDisabled)
			require.Equal(t, tc.headers, provider.updated.CustomHeaders)
		})
	}
}

func TestMCPServerResponse_NeverIncludesHeaderValues(t *testing.T) {
	t.Parallel()
	body, err := json.Marshal(models.MCPServer{
		CustomHeaders:     []modeltypes.MCPCustomHeader{{Name: "X-Api-Key", Value: "secret-value"}},
		CustomHeaderNames: []string{"X-Api-Key"},
	})
	require.NoError(t, err)
	require.NotContains(t, string(body), "secret-value")
	require.Contains(t, string(body), `"custom_header_names":["X-Api-Key"]`)
}

func TestConnectionTest_CustomHeaders(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	saved := []modeltypes.MCPCustomHeader{{Name: "X-Api-Key", Value: "saved-key"}}
	getFn := func(context.Context, uuid.UUID, uuid.UUID) (*models.MCPServer, error) {
		return &models.MCPServer{ID: id, ServerURL: "https://8.8.8.8/mcp", AuthMode: models.MCPServerAuthModeHeader, CustomHeaders: saved}, nil
	}
	for _, tc := range []struct {
		name    string
		body    string
		want    int
		headers []modeltypes.MCPCustomHeader
	}{
		{"saved headers go to the saved server", `{"server_url":"https://8.8.8.8/mcp","connector_id":"` + id.String() + `"}`, http.StatusOK, saved},
		{"saved values never go to another server", `{"server_url":"https://8.8.4.4/mcp","connector_id":"` + id.String() + `"}`, http.StatusOK, nil},
		{"the form's list, a missing value from saved", `{"server_url":"https://8.8.8.8/mcp","connector_id":"` + id.String() + `","custom_headers":[{"name":"X-Api-Key"},{"name":"X-Tenant","value":"t"}]}`,
			http.StatusOK, []modeltypes.MCPCustomHeader{{Name: "X-Api-Key", Value: "saved-key"}, {Name: "X-Tenant", Value: "t"}}},
		{"a missing value with nothing saved is refused", `{"server_url":"https://8.8.4.4/mcp","connector_id":"` + id.String() + `","custom_headers":[{"name":"X-Api-Key"}]}`, http.StatusBadRequest, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prober := &fakeProber{}
			router := newRouterWithConfig(&fakeProvider{getFn: getFn}, prober, Config{})
			rr := httptest.NewRecorder()
			router.ServeHTTP(rr, newAuthedRequest(t, http.MethodPost, "/mcp-servers/test-connection", []byte(tc.body)))
			require.Equal(t, tc.want, rr.Code, rr.Body.String())
			if tc.want != http.StatusOK {
				return
			}
			require.NotNil(t, prober.last)
			require.Equal(t, tc.headers, prober.last.CustomHeaders)
		})
	}
}
