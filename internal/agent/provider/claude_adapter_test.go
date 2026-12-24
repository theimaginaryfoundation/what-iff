package provider

import (
	"encoding/json"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/stretchr/testify/require"
)

func TestClaudeFunctionToolStripsUnsupportedArrayMaxItems(t *testing.T) {
	props := map[string]interface{}{
		"queries": map[string]interface{}{
			"type":     "array",
			"items":    map[string]string{"type": "string"},
			"maxItems": 3,
		},
		"max_chunks": map[string]interface{}{
			"type":    "integer",
			"default": 5,
		},
	}
	tp := ClaudeFunctionTool("find_context", "Find context", props, []string{"queries"}, false).OfTool
	require.NotNil(t, tp)

	props, ok := tp.InputSchema.Properties.(map[string]interface{})
	require.True(t, ok)

	queriesSchema, ok := props["queries"].(map[string]interface{})
	require.True(t, ok)

	_, hasMaxItems := queriesSchema["maxItems"]
	require.False(t, hasMaxItems, "maxItems must be stripped for Claude")

	maxChunksSchema, ok := props["max_chunks"].(map[string]interface{})
	require.True(t, ok)
	_, hasDefault := maxChunksSchema["default"]
	require.False(t, hasDefault, "default must be stripped for Claude")
}

func TestClaudeFunctionToolStrictFlag(t *testing.T) {
	t.Parallel()

	strict := ClaudeFunctionTool("create_agent_job", "Schedule job", map[string]interface{}{
		"prompt": map[string]interface{}{"type": "string"},
	}, []string{"prompt"}, true).OfTool
	require.NotNil(t, strict)
	require.True(t, strict.Strict.Valid())
	require.True(t, strict.Strict.Value)

	loose := ClaudeFunctionTool("update_scratchpad", "Update scratchpad", map[string]interface{}{}, []string{}, false).OfTool
	require.NotNil(t, loose)
	require.True(t, loose.Strict.Valid())
	require.False(t, loose.Strict.Value)
}

func TestClaudeFunctionToolStripsUnsupportedNumericBounds(t *testing.T) {
	props := map[string]interface{}{
		"count": map[string]interface{}{
			"type":    "integer",
			"minimum": 1,
			"maximum": 4,
		},
	}
	tp := ClaudeFunctionTool("generate_image", "Generate image", props, []string{"prompt"}, true).OfTool
	require.NotNil(t, tp)

	props, ok := tp.InputSchema.Properties.(map[string]interface{})
	require.True(t, ok)

	countSchema, ok := props["count"].(map[string]interface{})
	require.True(t, ok)
	_, hasMinimum := countSchema["minimum"]
	_, hasMaximum := countSchema["maximum"]
	require.False(t, hasMinimum, "minimum must be stripped for Claude")
	require.False(t, hasMaximum, "maximum must be stripped for Claude")
}

// A connector's tool may name its parameters after schema keywords. Only the keywords go.
func TestFunctionToolsKeepParametersNamedLikeKeywords(t *testing.T) {
	number := func() map[string]interface{} {
		return map[string]interface{}{"type": "integer", "minimum": 1, "maximum": 9, "default": 3}
	}
	props := map[string]interface{}{
		"minimum": number(),
		"default": number(),
		"filter": map[string]interface{}{
			"type":       "object",
			"default":    map[string]interface{}{},
			"properties": map[string]interface{}{"maxItems": number(), "properties": number()},
			"$defs":      map[string]interface{}{"maximum": number()},
		},
	}
	want := `{
		"minimum": {"type": "integer"},
		"default": {"type": "integer"},
		"filter": {
			"type": "object",
			"properties": {"maxItems": {"type": "integer"}, "properties": {"type": "integer"}},
			"$defs": {"maximum": {"type": "integer"}}
		}
	}`
	required := []string{"default"}

	claude, err := json.Marshal(ClaudeFunctionTool("t", "d", props, required, false).OfTool.InputSchema.Properties)
	require.NoError(t, err)
	require.JSONEq(t, want, string(claude))

	chat, err := json.Marshal(OpenAIChatCompletionFunctionTool("t", "d", props, required).OfFunction.Function.Parameters["properties"])
	require.NoError(t, err)
	require.JSONEq(t, want, string(chat))
}

func TestClaudeFunctionToolNormalizesNilRequired(t *testing.T) {
	tp := ClaudeFunctionTool("get_me", "Get current user", map[string]interface{}{
		"type": map[string]interface{}{"type": "string"},
	}, nil, false).OfTool
	require.NotNil(t, tp)
	require.NotNil(t, tp.InputSchema.Required)
	require.Len(t, tp.InputSchema.Required, 0)
}

// Strict tools get every nested object schema closed, as Anthropic requires. Non-strict
// tools (MCP tools among them) keep free-form maps as declared, so the model still sees
// that the parameter takes arbitrary keys.
func TestClaudeFunctionToolClosesNestedSchemasOnlyWhenStrict(t *testing.T) {
	t.Parallel()

	props := func() map[string]interface{} {
		return map[string]interface{}{
			"meta": map[string]interface{}{"type": "object"},
			"tags": map[string]interface{}{
				"type":                 "object",
				"additionalProperties": map[string]interface{}{"type": "string"},
			},
		}
	}
	inputSchema := func(t *testing.T, strict bool) map[string]any {
		t.Helper()
		raw, err := json.Marshal(ClaudeFunctionTool("t", "d", props(), nil, strict))
		require.NoError(t, err)
		var decoded struct {
			InputSchema map[string]any `json:"input_schema"`
		}
		require.NoError(t, json.Unmarshal(raw, &decoded))
		return decoded.InputSchema["properties"].(map[string]any)
	}

	open := inputSchema(t, false)
	require.NotContains(t, open["meta"].(map[string]any), "additionalProperties")
	require.Equal(t, map[string]any{"type": "string"}, open["tags"].(map[string]any)["additionalProperties"])

	closed := inputSchema(t, true)
	require.Equal(t, false, closed["meta"].(map[string]any)["additionalProperties"])
	require.Equal(t, false, closed["tags"].(map[string]any)["additionalProperties"])
}

// A tool with no parameters still encodes "properties": {}, strict or not.
func TestClaudeFunctionToolNilPropertiesEncodeEmpty(t *testing.T) {
	t.Parallel()

	for _, strict := range []bool{false, true} {
		raw, err := json.Marshal(ClaudeFunctionTool("t", "d", nil, nil, strict))
		require.NoError(t, err)
		require.Contains(t, string(raw), `"properties":{}`, "strict=%v", strict)
	}
}

// The beta (MCP connector) path converts the same tools and patches their schemas again.
// It must follow the same rule: nested schemas closed only for strict tools, and the
// top-level additionalProperties: false, lost in conversion, set again for every tool.
func TestClaudeBetaParamsCloseNestedSchemasOnlyWhenStrict(t *testing.T) {
	t.Parallel()

	freeForm := func() map[string]interface{} {
		return map[string]interface{}{
			"meta": map[string]interface{}{"type": "object"},
		}
	}
	in := anthropic.MessageNewParams{
		Model:     "claude-sonnet-5",
		MaxTokens: 1024,
		Tools: []anthropic.ToolUnionParam{
			ClaudeFunctionTool("loose", "d", freeForm(), nil, false),
			ClaudeFunctionTool("tight", "d", freeForm(), nil, true),
		},
	}
	out, err := buildClaudeBetaMCPParams(in, &ClaudeMCPConfig{})
	require.NoError(t, err)

	schemas := map[string]map[string]any{}
	for _, tool := range out.Tools {
		raw, err := json.Marshal(tool)
		require.NoError(t, err)
		var decoded struct {
			Name        string         `json:"name"`
			InputSchema map[string]any `json:"input_schema"`
		}
		require.NoError(t, json.Unmarshal(raw, &decoded))
		schemas[decoded.Name] = decoded.InputSchema
	}
	for _, name := range []string{"loose", "tight"} {
		require.Equal(t, false, schemas[name]["additionalProperties"], "%s top level", name)
	}
	loose := schemas["loose"]["properties"].(map[string]any)["meta"].(map[string]any)
	require.NotContains(t, loose, "additionalProperties")
	tight := schemas["tight"]["properties"].(map[string]any)["meta"].(map[string]any)
	require.Equal(t, false, tight["additionalProperties"])
}
