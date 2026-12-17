package models

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

func TestParseMCPUnattendedWrites(t *testing.T) {
	for in, want := range map[string]string{
		"":                MCPUnattendedWritesAllow,
		" allow ":         MCPUnattendedWritesAllow,
		"non_destructive": MCPUnattendedWritesNonDestructive,
		"read_only":       MCPUnattendedWritesReadOnly,
	} {
		got, err := ParseMCPUnattendedWrites(in)
		require.NoError(t, err, in)
		require.Equal(t, want, got, in)
	}
	_, err := ParseMCPUnattendedWrites("readonly")
	require.ErrorIs(t, err, ErrMCPConnectorSettings)
}

func strPtr(s string) *string { return &s }

func TestResolveMCPCustomHeaders(t *testing.T) {
	saved := []modeltypes.MCPCustomHeader{{Name: "X-Api-Key", Value: "old-key"}}

	t.Run("new values are canonicalized and trimmed", func(t *testing.T) {
		got, err := ResolveMCPCustomHeaders([]MCPCustomHeaderInput{{Name: " x-tenant ", Value: strPtr(" acme ")}}, nil)
		require.NoError(t, err)
		require.Equal(t, []modeltypes.MCPCustomHeader{{Name: "X-Tenant", Value: "acme"}}, got)
	})

	t.Run("a nil value keeps the saved one, matched case-insensitively", func(t *testing.T) {
		got, err := ResolveMCPCustomHeaders([]MCPCustomHeaderInput{{Name: "x-api-key"}}, saved)
		require.NoError(t, err)
		require.Equal(t, saved, got)
	})

	t.Run("a new value replaces the saved one", func(t *testing.T) {
		got, err := ResolveMCPCustomHeaders([]MCPCustomHeaderInput{{Name: "X-Api-Key", Value: strPtr("new-key")}}, saved)
		require.NoError(t, err)
		require.Equal(t, "new-key", got[0].Value)
	})

	t.Run("empty input means none", func(t *testing.T) {
		got, err := ResolveMCPCustomHeaders(nil, saved)
		require.NoError(t, err)
		require.Nil(t, got)
	})

	tooMany := make([]MCPCustomHeaderInput, MaxMCPCustomHeaders+1)
	for i := range tooMany {
		tooMany[i] = MCPCustomHeaderInput{Name: "X-H" + strings.Repeat("a", i+1), Value: strPtr("v")}
	}

	for name, input := range map[string][]MCPCustomHeaderInput{
		"reserved name":            {{Name: "authorization", Value: strPtr("x")}},
		"reserved session header":  {{Name: "Mcp-Session-Id", Value: strPtr("x")}},
		"reserved protocol header": {{Name: "MCP-Protocol-Version", Value: strPtr("x")}},
		"reserved encoding header": {{Name: "accept-encoding", Value: strPtr("gzip")}},
		"invalid name":             {{Name: "X Api Key", Value: strPtr("x")}},
		"empty name":               {{Name: " ", Value: strPtr("x")}},
		"duplicate":                {{Name: "X-A", Value: strPtr("1")}, {Name: "x-a", Value: strPtr("2")}},
		"empty value":              {{Name: "X-A", Value: strPtr("  ")}},
		"nil value, nothing saved": {{Name: "X-New"}},
		"newline in value":         {{Name: "X-A", Value: strPtr("a\r\nX-Evil: 1")}},
		"value too long":           {{Name: "X-A", Value: strPtr(strings.Repeat("v", MaxMCPCustomHeaderValueBytes+1))}},
		"too many":                 tooMany,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ResolveMCPCustomHeaders(input, saved)
			require.ErrorIs(t, err, ErrMCPConnectorSettings)
		})
	}
}
