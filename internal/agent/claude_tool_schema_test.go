package agent

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
)

// Anthropic rejects a strict tool, and with it the whole request, when any object
// schema in input_schema leaves out additionalProperties: false.
func TestClaudeFunctionToolsCloseEveryObjectSchema(t *testing.T) {
	specs := append(agenttools.AgentFunctionToolSpecs(true), agenttools.ExecutableFunctionToolSpecs()...)
	for _, tool := range claudeFunctionTools(specs) {
		raw, err := json.Marshal(tool)
		require.NoError(t, err)
		var decoded struct {
			Name        string         `json:"name"`
			InputSchema map[string]any `json:"input_schema"`
		}
		require.NoError(t, json.Unmarshal(raw, &decoded))
		var open []string
		collectOpenObjectSchemas("input_schema", decoded.InputSchema, &open)
		require.Empty(t, open, "tool %s has object schemas without additionalProperties: false", decoded.Name)
	}
}

func collectOpenObjectSchemas(path string, v any, open *[]string) {
	switch val := v.(type) {
	case map[string]any:
		if val["type"] == "object" && val["additionalProperties"] != false {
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
