package mcpclient

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Fixed arguments (issue #561) are values a connector always sends with a tools/call, for
// servers that require a parameter fixed by the deployment or the client rather than the
// conversation. They are merged in just before the call and removed from the schema the model
// sees, so the model neither has to supply them nor can get them wrong. The code knows
// nothing about any particular server: it is the connector's own data.

// mergeFixedArguments returns rawArgs with server's fixed arguments deep-merged over it: where
// both hold an object the merge goes one level further, and anywhere else the fixed value
// replaces what the model sent (arrays included, they are never concatenated).
//
// A connector with no fixed arguments gets rawArgs back untouched, so its calls stay
// byte-for-byte what the model produced. Only when there is something to merge are the
// arguments decoded and re-encoded. Empty or null arguments count as {}; arguments that are
// not a JSON object are refused, because a fixed object cannot be merged into them and
// dropping either side silently would send the server something nobody asked for.
func mergeFixedArguments(server *models.MCPServer, rawArgs json.RawMessage) (json.RawMessage, error) {
	if server == nil || len(server.FixedArguments) == 0 {
		return rawArgs, nil
	}
	merged := map[string]any{}
	if trimmed := bytes.TrimSpace(rawArgs); len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
		// UseNumber keeps the model's numbers exactly as written (large ids, 1.0) through the round trip.
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.UseNumber()
		if err := dec.Decode(&merged); err != nil {
			return nil, fmt.Errorf("connector %q adds fixed arguments, which need the tool arguments to be a JSON object", server.Name)
		}
	}
	deepMergeFixed(merged, server.FixedArguments)

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // keep & < > in URLs as the person typed them
	if err := enc.Encode(merged); err != nil {
		return nil, fmt.Errorf("encode tool input: %w", err)
	}
	return json.RawMessage(bytes.TrimRight(buf.Bytes(), "\n")), nil
}

// deepMergeFixed writes fixed into dst. fixed is never modified, and no map of it is stored in
// dst (a later merge into dst could otherwise change the connector's saved values).
func deepMergeFixed(dst, fixed map[string]any) {
	for k, fv := range fixed {
		if fm, ok := fv.(map[string]any); ok {
			dm, ok := dst[k].(map[string]any)
			if !ok {
				dm = map[string]any{}
				dst[k] = dm
			}
			deepMergeFixed(dm, fm)
			continue
		}
		dst[k] = fv
	}
}

// withoutFixedArguments drops the properties the connector's fixed arguments cover from a tool's
// input schema, and from its required list. Only a top-level key the fixed object has is removed,
// whole: a schema's nested properties are never trimmed, because a half-described object would
// mislead the model more than a full one. props is not modified (it belongs to the discovery
// cache); a connector with no fixed arguments gets both back unchanged.
func withoutFixedArguments(server *models.MCPServer, props map[string]any, required []string) (map[string]any, []string) {
	if server == nil || len(server.FixedArguments) == 0 {
		return props, required
	}
	outProps := make(map[string]any, len(props))
	for k, v := range props {
		if _, fixed := server.FixedArguments[k]; !fixed {
			outProps[k] = v
		}
	}
	var outRequired []string
	if required != nil {
		outRequired = slices.DeleteFunc(slices.Clone(required), func(k string) bool {
			_, fixed := server.FixedArguments[k]
			return fixed
		})
	}
	return outProps, outRequired
}
