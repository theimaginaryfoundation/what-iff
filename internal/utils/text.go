package utils

import (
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
