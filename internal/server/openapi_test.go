package server

import (
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// undocumentedOnPurpose reports whether openapi.yaml is meant to leave r out.
func undocumentedOnPurpose(r route) bool {
	switch {
	case r.method == http.MethodHead:
		return true // GET without the body
	case r.path == "/test/auth":
		return true // a development check that a token works
	}
	// The older names of the /mcp-servers routes, kept for clients that still use them.
	segments := strings.Split(r.path, "/")
	return slices.Contains(segments, "mcp-server") || slices.Contains(segments, "available-mcp-server")
}

// TestOpenAPIMatchesTheRouter keeps openapi.yaml, which the typed web test client is generated from,
// in step with the routes the server serves.
func TestOpenAPIMatchesTheRouter(t *testing.T) {
	raw, err := os.ReadFile("../../openapi.yaml")
	require.NoError(t, err)
	var spec struct {
		Paths map[string]map[string]yaml.Node `yaml:"paths"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &spec))

	// Parameters may have other names in the spec, and mux patterns have no place in it.
	key := func(method, path string) string {
		return strings.ToUpper(method) + " " + fillPath(path, func(string) string { return "{}" })
	}
	documented := map[string]string{}
	for path, item := range spec.Paths {
		if _, hosted := item["x-hosted-only"]; hosted {
			continue // served only where a billing implementation is linked
		}
		for method := range item {
			switch method {
			case "get", "post", "put", "patch", "delete", "head":
				documented[key(method, path)] = method + " " + path
			}
		}
	}
	require.NotEmpty(t, documented)

	s, _ := newTestServer(t)
	served := map[string]bool{}
	for _, r := range apiRoutes(t, s) {
		served[key(r.method, r.path)] = true
		_, ok := documented[key(r.method, r.path)]
		assert.Equal(t, !undocumentedOnPurpose(r), ok, "%s: openapi.yaml must document it, unless undocumentedOnPurpose says why not", r)
	}
	for k, op := range documented {
		assert.True(t, served[k], "openapi.yaml documents %s, which the server does not serve", op)
	}
}
