package utils

import "testing"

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
