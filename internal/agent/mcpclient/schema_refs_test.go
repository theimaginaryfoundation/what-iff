package mcpclient

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSchemaForModel(t *testing.T) {
	for _, tc := range []struct{ name, schema, want string }{
		{"no references", `{"type":"object","properties":{"a":{"type":"string"}}}`, `{"type":"object","properties":{"a":{"type":"string"}}}`},
		{"beside other keywords",
			`{"properties":{"to":{"$ref":"#/$defs/P","description":"Who"}},"$defs":{"P":{"type":"object","description":"A person"}}}`,
			`{"properties":{"to":{"type":"object","description":"Who"}}}`},
		{"in lists, choices and maps",
			`{"properties":{"a":{"type":"array","items":{"$ref":"#/definitions/T"}},"b":{"anyOf":[{"$ref":"#/definitions/T"},{"type":"null"}]},"c":{"type":"object","additionalProperties":{"$ref":"#/definitions/T"}}},"definitions":{"T":{"type":"string"}}}`,
			`{"properties":{"a":{"type":"array","items":{"type":"string"}},"b":{"anyOf":[{"type":"string"},{"type":"null"}]},"c":{"type":"object","additionalProperties":{"type":"string"}}}}`},
		{"the schema itself", `{"$ref":"#/$defs/Args","$defs":{"Args":{"type":"object","properties":{"a":{"type":"string"}}}}}`,
			`{"type":"object","properties":{"a":{"type":"string"}}}`},
		{"a definition inside itself",
			`{"properties":{"n":{"$ref":"#/$defs/Node"}},"$defs":{"Node":{"type":"object","properties":{"next":{"$ref":"#/$defs/Node"},"kids":{"$ref":"#/$defs/Nodes"}}},"Nodes":{"type":"array","items":{"$ref":"#/$defs/Node"}}}}`,
			`{"properties":{"n":{"type":"object","properties":{"next":{"type":"object"},"kids":{"type":"array","items":{"type":"object"}}}}}}`},
		{"a list inside itself",
			`{"properties":{"l":{"$ref":"#/$defs/L"}},"$defs":{"L":{"type":"array","items":{"$ref":"#/$defs/L"}}}}`,
			`{"properties":{"l":{"type":"array","items":{"type":"array","items":{}}}}}`},
		{"lists that do not say what they hold",
			`{"properties":{"a":{"type":"array"},"b":{"type":["array","null"]},"c":{"type":"array","items":{"type":"array"}},"items":{"type":"string"}}}`,
			`{"properties":{"a":{"type":"array","items":{}},"b":{"type":["array","null"],"items":{}},"c":{"type":"array","items":{"type":"array","items":{}}},"items":{"type":"string"}}}`},
		{"nothing there, or another document", `{"properties":{"a":{"$ref":"#/$defs/Gone"},"b":{"$ref":"https://example.com/s.json"}}}`, `{"properties":{"a":{},"b":{}}}`},
		{"names and data that look like references",
			`{"properties":{"$ref":{"type":"string"},"$defs":{"type":"string"},"d":{"type":"object","default":{"$ref":"#/x"}}}}`,
			`{"properties":{"$ref":{"type":"string"},"$defs":{"type":"string"},"d":{"type":"object","default":{"$ref":"#/x"}}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var schema map[string]any
			require.NoError(t, json.Unmarshal([]byte(tc.schema), &schema))
			got, err := json.Marshal(schemaForModel(schema))
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(got))
			after, _ := json.Marshal(schema)
			assert.JSONEq(t, tc.schema, string(after), "the server's own schema, which views are shown, is left as it was")
		})
	}
}

// Thirty definitions that each use the next one twice would write out a billion schemas.
func TestSchemaForModel_IsBounded(t *testing.T) {
	defs := map[string]any{"D30": map[string]any{"type": "string"}}
	for i := range 30 {
		next := map[string]any{"$ref": fmt.Sprintf("#/$defs/D%d", i+1)}
		defs[fmt.Sprintf("D%d", i)] = map[string]any{"type": "object", "properties": map[string]any{"a": next, "b": next}}
	}
	got, err := json.Marshal(schemaForModel(map[string]any{"$ref": "#/$defs/D0", "$defs": defs}))
	require.NoError(t, err)
	assert.Less(t, len(got), 1<<20)
	assert.NotContains(t, string(got), "$ref")
}
