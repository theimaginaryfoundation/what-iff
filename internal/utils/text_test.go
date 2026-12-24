package utils

import (
	"encoding/json"
	"testing"
)

func TestTruncateBytes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in   string
		max  int
		want string
	}{
		{"short", 10, "short"},
		{"exact", 5, "exact"},
		{"longer", 4, "long"},
		{"a界界", 4, "a界"},
		{"a界界", 5, "a界"},
		{"a界界", 3, "a"},
		{"界", 2, ""},
		{"x", 0, ""},
		{"x", -1, ""},
	} {
		if got := TruncateBytes(tc.in, tc.max); got != tc.want {
			t.Errorf("TruncateBytes(%q, %d) = %q, want %q", tc.in, tc.max, got, tc.want)
		}
	}
}

func TestStorableText(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"plain 界\n":    "plain 界\n",
		"a\x00b":       "ab",
		"a\xffb":       "a\uFFFDb",
		"cut \xe7\x95": "cut \uFFFD",
	} {
		if got := StorableText(in); got != want {
			t.Errorf("StorableText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStorableJSON(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		`{ "a": "plain 界" }`:                      `{ "a": "plain 界" }`, // left as it came
		`{"n":12345678901234567890,"d":1.0}`:      `{"n":12345678901234567890,"d":1.0}`,
		`{"a\u0000":["b\u0000c",1.0,null]}`:       `{"a":["bc",1.0,null]}`,
		`{"a":"\\u0000"}`:                         `{"a":"\\u0000"}`, // a backslash and the text u0000
		`{"a":"\ud800"}`:                          "{\"a\":\"\uFFFD\"}",
		`{"a":"\ud83d\ude00"}`:                    `{"a":"😀"}`,
		"{\"a\":\"b\xff\"}":                       "{\"a\":\"b\uFFFD\"}",
		`{ "a": "caf\u00e9" }`:                    `{ "a": "caf\u00e9" }`, // an escape the database takes
		`{"n":12345678901234567890,"a":"\u0000"}`: `{"a":"","n":12345678901234567890}`,
		`{"a":`:             "",
		"":                  "",
		`{"a":"\u0000"} {}`: "",
	} {
		if got := StorableJSON(json.RawMessage(in)); string(got) != want {
			t.Errorf("StorableJSON(%q) = %q, want %q", in, got, want)
		}
	}
}
