package tools

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestParseSetupConnectorArgs(t *testing.T) {
	p, err := ParseSetupConnectorArgs([]byte(`{"name":"Tracker","description":"Issues","server_url":"https://mcp.example.com/mcp"}`))
	require.NoError(t, err)
	require.Equal(t, models.AgentPromptKindConnectorSetup, p.Kind)
	require.Equal(t, "https://mcp.example.com/mcp", p.URL)
	for _, raw := range []string{
		`{"name":"Tracker","description":"Issues","server_url":"http://mcp.example.com/mcp"}`,
		`{"name":"Tracker","description":"Issues","server_url":"https://user:secret@mcp.example.com/mcp"}`,
		`{"name":"Tracker","description":"Issues","server_url":"https://mcp.example.com/mcp?token=secret"}`,
		`{"name":"Tracker","description":"Issues","server_url":"https://mcp.example.com/mcp#secret"}`,
		`{"name":"Tracker","description":"Issues","server_url":"https://mcp.example.com/mcp","token":"secret"}`,
		`{"name":"","description":"Issues","server_url":"https://mcp.example.com/mcp"}`,
	} {
		_, err := ParseSetupConnectorArgs([]byte(raw))
		require.Error(t, err)
	}
}

func TestParseSetupConnectorBounds(t *testing.T) {
	for _, tc := range []struct {
		name, description, endpoint, want string
	}{
		{strings.Repeat("n", 101), "Issues", "https://mcp.example.com", "name exceeds"},
		{"Tracker", strings.Repeat("d", 501), "https://mcp.example.com", "description exceeds"},
		{"Tracker", "Issues", "https://mcp.example.com/" + strings.Repeat("x", 2048), "URL exceeds"},
	} {
		raw, err := json.Marshal(map[string]string{"name": tc.name, "description": tc.description, "server_url": tc.endpoint})
		require.NoError(t, err)
		_, err = ParseSetupConnectorArgs(raw)
		require.ErrorContains(t, err, tc.want)
	}
	p, err := ParseSetupConnectorArgs([]byte(`{"name":"Tracker","description":"Issues","server_url":"https://MCP.EXAMPLE.COM/mcp/"}`))
	require.NoError(t, err)
	require.Equal(t, "https://mcp.example.com/mcp/", p.URL)
	_, err = ParseSetupConnectorArgs([]byte(`{"name":"Tracker","description":"Issues","server_url":"https://mcp.example.com"} {}`))
	require.ErrorContains(t, err, "exactly one")
}

func TestParseSetupConnectorSafeDecodeErrors(t *testing.T) {
	_, err := ParseSetupConnectorArgs([]byte(`{"name":"Tracker","secret-in-field-name":"secret-value"}`))
	require.ErrorContains(t, err, "unexpected fields")
	require.NotContains(t, err.Error(), "secret-in-field-name")
	require.NotContains(t, err.Error(), "secret-value")
	_, err = ParseSetupConnectorArgs([]byte(`{"name":`))
	require.ErrorContains(t, err, "valid JSON object")
	_, err = ParseSetupConnectorArgs([]byte(`{"name":123}`))
	require.ErrorContains(t, err, "string fields")
}

func TestParseSetupConnectorPreservesPath(t *testing.T) {
	p, err := ParseSetupConnectorArgs([]byte(`{"name":"Tracker","description":"Issues","server_url":"https://MCP.EXAMPLE.COM/Case/%61uth/"}`))
	require.NoError(t, err)
	require.Equal(t, "https://mcp.example.com/Case/%61uth/", p.URL)
}
