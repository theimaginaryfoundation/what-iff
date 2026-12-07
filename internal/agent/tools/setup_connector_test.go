package tools

import (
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
