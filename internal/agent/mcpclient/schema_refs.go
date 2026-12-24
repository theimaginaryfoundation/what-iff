package mcpclient

import (
	"maps"
	"slices"
	"strings"
)

// maxInlinedSchemaNodes bounds how far a schema's references are written out. A small schema whose
// definitions refer to each other can stand for a huge one.
const maxInlinedSchemaNodes = 5000

// schemaForModel returns schema in the form the model APIs take: without references, and with every
// list saying what it holds.
//
// Each reference to one of the schema's own definitions ({"$ref": "#/$defs/Person"}) is replaced by
// that definition. The model APIs are sent a tool's properties without the definitions next to them,
// and refuse a request with a reference to something that is not there. A definition that contains
// itself is written out once; inside itself only its type and description are kept, which leaves
// that part of the value open. The same goes for a reference to another document and for one past
// maxInlinedSchemaNodes.
//
// A list without "items" may hold anything. JSON Schema allows leaving that out, but some model APIs
// refuse the whole request over it, so it is written as "items": {}, which means the same.
func schemaForModel(schema map[string]any) map[string]any {
	if schema == nil {
		return nil
	}
	in := refInliner{root: schema}
	out, _ := in.schema(schema, nil).(map[string]any)
	return out
}

type refInliner struct {
	root  map[string]any
	nodes int
}

// schema returns v, a schema or a list of schemas, without references. open are the references
// being written out around v.
func (in *refInliner) schema(v any, open []string) any {
	switch val := v.(type) {
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = in.schema(item, open)
		}
		return out
	case map[string]any:
		in.nodes++
		ref, isRef := val["$ref"].(string)
		if !isRef {
			return in.keywords(val, open)
		}
		target := in.lookup(ref)
		beside := maps.Clone(val)
		delete(beside, "$ref")
		var out map[string]any
		if target == nil || in.nodes > maxInlinedSchemaNodes || slices.Contains(open, ref) {
			out = outline(target)
		} else {
			out, _ = in.schema(target, append(open[:len(open):len(open)], ref)).(map[string]any)
		}
		maps.Copy(out, in.keywords(beside, open))
		return out
	default:
		return v
	}
}

// keywords inlines the schemas inside one schema object. Values that are data, such as enum and
// default, are left alone: a "$ref" in them refers to nothing.
func (in *refInliner) keywords(schema map[string]any, open []string) map[string]any {
	out := make(map[string]any, len(schema))
	for key, v := range schema {
		switch key {
		case "$defs", "definitions":
			// Written out where they are used.
			continue
		case "properties", "patternProperties", "dependentSchemas":
			if named, ok := v.(map[string]any); ok {
				schemas := make(map[string]any, len(named))
				for name, s := range named {
					schemas[name] = in.schema(s, open)
				}
				v = schemas
			}
		case "items", "prefixItems", "additionalProperties", "propertyNames", "contains",
			"allOf", "anyOf", "oneOf", "not", "if", "then", "else":
			v = in.schema(v, open)
		}
		out[key] = v
	}
	sayWhatListHolds(out)
	return out
}

// sayWhatListHolds adds the "items" a list's schema leaves out.
func sayWhatListHolds(schema map[string]any) {
	types, _ := schema["type"].([]any)
	if schema["type"] != "array" && !slices.Contains(types, any("array")) {
		return
	}
	if schema["items"] == nil {
		schema["items"] = map[string]any{}
	}
}

// lookup finds what a reference within the schema's own document points at, or nil.
func (in *refInliner) lookup(ref string) map[string]any {
	pointer, local := strings.CutPrefix(ref, "#")
	if !local {
		return nil
	}
	at := in.root
	for _, step := range strings.Split(strings.TrimPrefix(pointer, "/"), "/") {
		if step == "" {
			continue
		}
		next, ok := at[strings.NewReplacer("~1", "/", "~0", "~").Replace(step)].(map[string]any)
		if !ok {
			return nil
		}
		at = next
	}
	return at
}

// outline is a schema without what is inside it.
func outline(schema map[string]any) map[string]any {
	out := map[string]any{}
	for _, key := range []string{"type", "description"} {
		if v, ok := schema[key]; ok {
			out[key] = v
		}
	}
	sayWhatListHolds(out)
	return out
}
