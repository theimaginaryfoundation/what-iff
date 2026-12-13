package agent

import (
	"encoding/json"
	"fmt"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
)

// Anthropic rejects a strict tool, and with it the whole request, when any object
// schema in input_schema leaves out additionalProperties: false. ClaudeFunctionTool
// closes nested schemas only for strict tools, so this checks every built-in strict
// tool. A tool added to the strict list later is covered automatically.
func TestClaudeStrictToolsCloseEveryObjectSchema(t *testing.T) {
	specs := append(agenttools.AgentFunctionToolSpecs(true), agenttools.ExecutableFunctionToolSpecs()...)
	var strict []agenttools.FunctionToolSpec
	for _, spec := range specs {
		if agenttools.ClaudeToolStrict(spec) {
			strict = append(strict, spec)
		}
	}
	require.NotEmpty(t, strict, "no built-in strict tools found")
	for _, tool := range claudeFunctionTools(strict) {
		raw, err := json.Marshal(tool)
		require.NoError(t, err)
		var decoded struct {
			Name        string         `json:"name"`
			InputSchema map[string]any `json:"input_schema"`
		}
		require.NoError(t, json.Unmarshal(raw, &decoded))
		require.NotNil(t, decoded.InputSchema, "tool %s has no input_schema", decoded.Name)
		var open []string
		collectOpenObjectSchemas("input_schema", decoded.InputSchema, &open)
		sort.Strings(open)
		assert.Empty(t, open, "tool %s has object schemas without additionalProperties: false", decoded.Name)
	}
}

// collectOpenObjectSchemas walks decoded JSON and records every object schema that
// doesn't set additionalProperties: false. It visits every key on purpose, since an
// object schema can sit under properties, items, anyOf and so on.
// Paths are best-effort labels for the failure message, not JSONPath; the caller sorts
// them, since map iteration order is random. Input is decoded JSON, so any value that
// is not a map or slice is a scalar and ends the walk.
func collectOpenObjectSchemas(path string, v any, open *[]string) {
	switch val := v.(type) {
	case map[string]any:
		typ, _ := val["type"].(string)
		// Only an explicit false closes an object; absent or anything else counts as open.
		allowsExtra, isBool := val["additionalProperties"].(bool)
		if typ == "object" && (!isBool || allowsExtra) {
			*open = append(*open, path)
		}
		for k, inner := range val {
			collectOpenObjectSchemas(path+"."+k, inner, open)
		}
	case []any:
		for i, inner := range val {
			collectOpenObjectSchemas(fmt.Sprintf("%s[%d]", path, i), inner, open)
		}
	}
}
