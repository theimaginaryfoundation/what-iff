package evalkit

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// StringList is a repeatable string flag.
type StringList []string

func (s *StringList) String() string     { return strings.Join(*s, ",") }
func (s *StringList) Set(v string) error { *s = append(*s, v); return nil }

// SplitList splits a comma-separated list, dropping blanks.
func SplitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// SHA256Hex is s's SHA-256.
func SHA256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// LoadEnvFile sets KEY=VALUE lines from path in this process's environment, without overriding
// variables already set. It holds API keys: never log, print or wrap a value in an error here;
// diagnostics may name keys only.
func LoadEnvFile(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "export "))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"'`)
		if _, set := os.LookupEnv(k); !set {
			if err := os.Setenv(k, v); err != nil {
				return fmt.Errorf("env file: cannot set %s", k)
			}
		}
	}
	return nil
}

// Patterns are the case-insensitive regular expressions of a planted-fact check: the fact counts as
// present when any of them matches.
type Patterns []*regexp.Regexp

// CompilePatterns compiles a check's expressions.
func CompilePatterns(exprs []string) (Patterns, error) {
	if len(exprs) == 0 {
		return nil, fmt.Errorf("no patterns")
	}
	out := make(Patterns, 0, len(exprs))
	for _, e := range exprs {
		re, err := regexp.Compile("(?i)" + e)
		if err != nil {
			return nil, err
		}
		out = append(out, re)
	}
	return out, nil
}

// Find reports whether any pattern matches text, and the first match.
func (p Patterns) Find(text string) (bool, string) {
	for _, re := range p {
		if m := re.FindString(text); m != "" {
			return true, m
		}
	}
	return false, ""
}
