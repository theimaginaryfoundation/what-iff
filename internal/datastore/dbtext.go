package datastore

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// Text that comes from outside (a tool's output, a page, a server's error) can hold characters
// Postgres refuses to store, and one refused value fails the whole transaction it is written in.
// SQLite accepts them, so tests on it do not show the failure.

// dbText is s without what a Postgres text column refuses: NUL characters are removed, and bytes
// that are not UTF-8 become the replacement character.
func dbText(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "")
}

// dbJSON is raw without what a Postgres jsonb column refuses: the escape \u0000, half of a
// surrogate pair, and bytes that are not UTF-8. JSON with none of them is returned as it is, and
// text that is not JSON is dropped.
func dbJSON(raw json.RawMessage) json.RawMessage {
	if utf8.Valid(raw) && !bytes.Contains(raw, []byte(`\u0000`)) && !bytes.Contains(bytes.ToLower(raw), []byte(`\ud`)) {
		return raw
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // keep large numbers exactly as written
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil
	}
	// Decoding has already replaced lone surrogates and invalid bytes.
	clean, err := json.Marshal(withoutNUL(v))
	if err != nil {
		return nil
	}
	return clean
}

// withoutNUL is a decoded JSON value with NUL characters removed from its strings and keys.
func withoutNUL(v any) any {
	switch t := v.(type) {
	case string:
		return dbText(t)
	case []any:
		for i := range t {
			t[i] = withoutNUL(t[i])
		}
		return t
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[dbText(k)] = withoutNUL(val)
		}
		return out
	default:
		return v
	}
}
