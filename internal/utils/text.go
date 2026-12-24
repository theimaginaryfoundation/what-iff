package utils

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// TruncateBytes returns s cut to at most maxBytes bytes, without cutting a character in half.
func TruncateBytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := max(maxBytes, 0)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// StorableText makes s text Postgres takes: invalid UTF-8 becomes the replacement character, and
// NUL bytes, which its text columns refuse, are left out. For text that comes from outside, such as
// a tool's or a server's.
func StorableText(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "")
}

// StorableJSON is StorableText for a JSON document from outside: a jsonb column refuses an escaped
// NUL and half of a surrogate pair as well. A document with nothing to clean is returned as it came,
// and one that is not valid JSON as nil.
func StorableJSON(raw json.RawMessage) json.RawMessage {
	if !json.Valid(raw) {
		return nil
	}
	if utf8.Valid(raw) && !bytes.Contains(raw, []byte(`\u0000`)) && !bytes.Contains(bytes.ToLower(raw), []byte(`\ud`)) {
		return raw
	}
	// Decoding replaces invalid UTF-8 and lone surrogates; only the NULs are left to take out.
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // a large number keeps its digits
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil
	}
	out, err := json.Marshal(storableValue(doc))
	if err != nil {
		return nil
	}
	return out
}

func storableValue(v any) any {
	switch v := v.(type) {
	case string:
		return StorableText(v)
	case []any:
		for i := range v {
			v[i] = storableValue(v[i])
		}
		return v
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			out[StorableText(k)] = storableValue(item)
		}
		return out
	default:
		return v
	}
}
