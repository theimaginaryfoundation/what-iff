package models

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseMCPFixedArguments(t *testing.T) {
	for _, raw := range []string{"", "  ", "null", "{}", " { } "} {
		got, err := ParseMCPFixedArguments(json.RawMessage(raw))
		require.NoError(t, err, raw)
		require.Nil(t, got, raw)
	}

	got, err := ParseMCPFixedArguments(json.RawMessage(`{"meta":{"k":"v"},"n":1}`))
	require.NoError(t, err)
	require.Equal(t, map[string]any{"meta": map[string]any{"k": "v"}, "n": float64(1)}, got)

	for _, raw := range []string{`[]`, `[{"a":1}]`, `"x"`, `1`, `true`, `{"a":`, `{"a":1} {"b":2}`} {
		_, err := ParseMCPFixedArguments(json.RawMessage(raw))
		require.ErrorIs(t, err, ErrMCPFixedArguments, raw)
	}

	// Exactly at the cap is accepted, one byte over is not.
	pad := MaxMCPFixedArgumentsBytes - len(`{"k":""}`)
	_, err = ParseMCPFixedArguments(json.RawMessage(`{"k":"` + strings.Repeat("x", pad) + `"}`))
	require.NoError(t, err)
	_, err = ParseMCPFixedArguments(json.RawMessage(`{"k":"` + strings.Repeat("x", pad+1) + `"}`))
	require.ErrorIs(t, err, ErrMCPFixedArguments)
}
