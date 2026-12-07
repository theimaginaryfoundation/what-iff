package models

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

// Unattended writes (ADR 0x061 §2): which tools a turn nobody is watching (a relay, a scheduled
// job, a subagent) may run on a connector, judged by the tools' annotations.
const (
	MCPUnattendedWritesAllow          = "allow"
	MCPUnattendedWritesNonDestructive = "non_destructive"
	MCPUnattendedWritesReadOnly       = "read_only"
)

// ErrMCPConnectorSettings is wrapped by every validation failure in this file, so a handler can
// answer 400 with the message.
var ErrMCPConnectorSettings = errors.New("invalid connector settings")

// ParseMCPUnattendedWrites validates an unattended_writes value; blank means the default, allow.
func ParseMCPUnattendedWrites(v string) (string, error) {
	switch v = strings.TrimSpace(v); v {
	case "":
		return MCPUnattendedWritesAllow, nil
	case MCPUnattendedWritesAllow, MCPUnattendedWritesNonDestructive, MCPUnattendedWritesReadOnly:
		return v, nil
	}
	return "", fmt.Errorf("%w: unattended_writes must be %s, %s or %s", ErrMCPConnectorSettings,
		MCPUnattendedWritesAllow, MCPUnattendedWritesNonDestructive, MCPUnattendedWritesReadOnly)
}

// Custom header limits (ADR 0x061 §4). They go on every request to the server.
const (
	MaxMCPCustomHeaders          = 10
	MaxMCPCustomHeaderValueBytes = 4 * 1024
)

// reservedMCPHeaders are set by the client itself or by the connector's auth settings, so a
// custom header may not replace them. Keys are canonical (http.CanonicalHeaderKey). The form's
// RESERVED_HEADERS (custom-headers.helpers.ts) mirrors this list; change both together.
var reservedMCPHeaders = map[string]bool{
	"Authorization":        true,
	"Content-Type":         true,
	"Accept":               true,
	"Content-Length":       true,
	"Host":                 true,
	"Mcp-Session-Id":       true,
	"Mcp-Protocol-Version": true,
	"Last-Event-Id":        true,
	// Go decompresses gzip itself only when it set Accept-Encoding; a custom one would leave every
	// response compressed and undecodable.
	"Accept-Encoding": true,
}

// MCPCustomHeaderInput is one header as a client sends it. A nil Value keeps the value saved
// under the same name, so the form can list saved headers without ever having their values.
type MCPCustomHeaderInput struct {
	Name  string  `json:"name"`
	Value *string `json:"value,omitempty"`
}

// ResolveMCPCustomHeaders turns the list a client sent into the headers to save: names are
// checked and canonicalized, a nil value is taken from saved, and the limits are enforced.
// An empty input means none. The connector form mirrors these rules for early feedback
// (customHeadersError in web/app/src/app/features/integrations/custom-headers.helpers.ts);
// change both together.
func ResolveMCPCustomHeaders(input []MCPCustomHeaderInput, saved []modeltypes.MCPCustomHeader) ([]modeltypes.MCPCustomHeader, error) {
	if len(input) > MaxMCPCustomHeaders {
		return nil, fmt.Errorf("%w: at most %d custom headers", ErrMCPConnectorSettings, MaxMCPCustomHeaders)
	}
	savedValues := make(map[string]string, len(saved))
	for _, h := range saved {
		savedValues[http.CanonicalHeaderKey(h.Name)] = h.Value
	}
	out := make([]modeltypes.MCPCustomHeader, 0, len(input))
	seen := make(map[string]bool, len(input))
	for _, in := range input {
		name := strings.TrimSpace(in.Name)
		if !validHeaderName(name) {
			return nil, fmt.Errorf("%w: %q is not a valid header name", ErrMCPConnectorSettings, name)
		}
		name = http.CanonicalHeaderKey(name)
		if reservedMCPHeaders[name] {
			return nil, fmt.Errorf("%w: %s is set by the connector itself and cannot be a custom header", ErrMCPConnectorSettings, name)
		}
		if seen[name] {
			return nil, fmt.Errorf("%w: %s is listed twice", ErrMCPConnectorSettings, name)
		}
		seen[name] = true

		var value string
		if in.Value == nil {
			v, ok := savedValues[name]
			if !ok {
				return nil, fmt.Errorf("%w: %s needs a value", ErrMCPConnectorSettings, name)
			}
			value = v
		} else {
			value = strings.TrimSpace(*in.Value)
		}
		if value == "" {
			return nil, fmt.Errorf("%w: %s needs a value", ErrMCPConnectorSettings, name)
		}
		if len(value) > MaxMCPCustomHeaderValueBytes {
			return nil, fmt.Errorf("%w: %s must be at most %d bytes", ErrMCPConnectorSettings, name, MaxMCPCustomHeaderValueBytes)
		}
		if !validHeaderValue(value) {
			return nil, fmt.Errorf("%w: %s contains characters a header cannot carry", ErrMCPConnectorSettings, name)
		}
		out = append(out, modeltypes.MCPCustomHeader{Name: name, Value: value})
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// MCPCustomHeaderNames lists the names of saved headers, which is all the API ever shows of them.
func MCPCustomHeaderNames(headers []modeltypes.MCPCustomHeader) []string {
	if len(headers) == 0 {
		return nil
	}
	names := make([]string, len(headers))
	for i, h := range headers {
		names[i] = h.Name
	}
	return names
}

// validHeaderName reports whether s is an HTTP token (RFC 9110 §5.6.2).
func validHeaderName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// validHeaderValue rejects control characters (CR and LF above all, which would split the
// request) and leaves visible ASCII, spaces, tabs and non-ASCII bytes alone.
func validHeaderValue(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < 0x20 && c != '\t') || c == 0x7f {
			return false
		}
	}
	return true
}
