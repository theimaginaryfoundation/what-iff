package mcptest

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"sort"
	"strings"
)

// checkSchema returns what is wrong with v against schema, or "". It knows the part of JSON Schema
// tool arguments use: type, enum, properties, required, additionalProperties, items and local $ref.
func checkSchema(root, schema map[string]any, v any, path string) string {
	if ref, ok := schema["$ref"].(string); ok {
		target := resolveRef(root, ref)
		if target == nil {
			return fmt.Sprintf("%s: schema reference %s leads nowhere", path, ref)
		}
		return checkSchema(root, target, v, path)
	}
	if t, ok := schema["type"].(string); ok && !hasType(t, v) {
		return fmt.Sprintf("%s must be %s", path, t)
	}
	if enum := list(schema["enum"]); enum != nil && !slices.ContainsFunc(enum, func(e any) bool { return reflect.DeepEqual(e, v) }) {
		return fmt.Sprintf("%s must be one of %v", path, enum)
	}
	switch val := v.(type) {
	case map[string]any:
		return checkObject(root, schema, val, path)
	case []any:
		items, ok := schema["items"].(map[string]any)
		if !ok {
			return ""
		}
		for i, item := range val {
			if problem := checkSchema(root, items, item, fmt.Sprintf("%s[%d]", path, i)); problem != "" {
				return problem
			}
		}
	}
	return ""
}

func checkObject(root, schema, val map[string]any, path string) string {
	for _, name := range list(schema["required"]) {
		if _, ok := val[fmt.Sprint(name)]; !ok {
			return fmt.Sprintf("%s.%v is required", path, name)
		}
	}
	props, _ := schema["properties"].(map[string]any)
	names := make([]string, 0, len(val))
	for name := range val {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if prop, ok := props[name].(map[string]any); ok {
			if problem := checkSchema(root, prop, val[name], path+"."+name); problem != "" {
				return problem
			}
			continue
		}
		if schema["additionalProperties"] == false {
			return fmt.Sprintf("%s.%s is not allowed", path, name)
		}
	}
	return ""
}

func resolveRef(root map[string]any, ref string) map[string]any {
	rest, ok := strings.CutPrefix(ref, "#/")
	if !ok {
		return nil
	}
	cur := root
	for _, part := range strings.Split(rest, "/") {
		next, ok := cur[part].(map[string]any)
		if !ok {
			return nil
		}
		cur = next
	}
	return cur
}

// list reads a schema list, which a test may write as []string or []any.
func list(v any) []any {
	switch val := v.(type) {
	case []any:
		return val
	case []string:
		out := make([]any, len(val))
		for i, s := range val {
			out[i] = s
		}
		return out
	default:
		return nil
	}
}

func hasType(t string, v any) bool {
	switch t {
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "number":
		_, ok := v.(float64)
		return ok
	case "integer":
		n, ok := v.(float64)
		return ok && n == math.Trunc(n)
	default:
		return true
	}
}
