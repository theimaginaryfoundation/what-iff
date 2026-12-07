package mcpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

const fixedArgsJSON = `{"meta":{"ucp-agent":{"profile":"https://example.com/p.json"}}}`

func fixedArgsWant() map[string]any {
	return map[string]any{"meta": map[string]any{"ucp-agent": map[string]any{"profile": "https://example.com/p.json"}}}
}

func TestCreateMCPServer_FixedArguments(t *testing.T) {
	t.Parallel()
	base := `"name":"n","description":"d","server_url":"https://8.8.8.8/mcp"`
	for _, tc := range []struct {
		name string
		body string
		want int
		args map[string]any
	}{
		{"object saved", `{` + base + `,"fixed_arguments":` + fixedArgsJSON + `}`, http.StatusCreated, fixedArgsWant()},
		{"omitted means none", `{` + base + `}`, http.StatusCreated, nil},
		{"null means none", `{` + base + `,"fixed_arguments":null}`, http.StatusCreated, nil},
		{"empty object means none", `{` + base + `,"fixed_arguments":{}}`, http.StatusCreated, nil},
		{"array refused", `{` + base + `,"fixed_arguments":[1]}`, http.StatusBadRequest, nil},
		{"string refused", `{` + base + `,"fixed_arguments":"{}"}`, http.StatusBadRequest, nil},
		{"number refused", `{` + base + `,"fixed_arguments":7}`, http.StatusBadRequest, nil},
		{"over the size cap refused", `{` + base + `,"fixed_arguments":{"k":"` + strings.Repeat("x", models.MaxMCPFixedArgumentsBytes) + `"}}`, http.StatusBadRequest, nil},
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
			require.NotNil(t, provider.created)
			require.Equal(t, tc.args, provider.created.FixedArguments)
		})
	}
}

func TestUpdateMCPServer_FixedArguments(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	saved := fixedArgsWant()
	for _, tc := range []struct {
		name string
		body string
		want int
		args map[string]any
	}{
		{"absent keeps what is saved", `{"name":"renamed"}`, http.StatusOK, saved},
		{"object replaces", `{"fixed_arguments":{"tenant":"t-1"}}`, http.StatusOK, map[string]any{"tenant": "t-1"}},
		{"null clears", `{"fixed_arguments":null}`, http.StatusOK, nil},
		{"empty object clears", `{"fixed_arguments":{}}`, http.StatusOK, nil},
		{"array refused", `{"fixed_arguments":[]}`, http.StatusBadRequest, nil},
		{"scalar refused", `{"fixed_arguments":"x"}`, http.StatusBadRequest, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := &fakeProvider{getFn: func(context.Context, uuid.UUID, uuid.UUID) (*models.MCPServer, error) {
				return &models.MCPServer{ID: id, Name: "n", Description: "d", ServerURL: "https://8.8.8.8/mcp", AuthMode: models.MCPServerAuthModeHeader, FixedArguments: saved}, nil
			}}
			router := newRouterWithConfig(provider, &fakeProber{}, Config{})
			rr := httptest.NewRecorder()
			router.ServeHTTP(rr, newAuthedRequest(t, http.MethodPatch, "/mcp-servers/"+id.String(), []byte(tc.body)))
			require.Equal(t, tc.want, rr.Code, rr.Body.String())
			if tc.want != http.StatusOK {
				require.Nil(t, provider.updated, "a refused request saves nothing")
				return
			}
			require.NotNil(t, provider.updated)
			require.Equal(t, tc.args, provider.updated.FixedArguments)
		})
	}
}
