// Package bearerchallenge reads the Bearer challenge in a WWW-Authenticate header (RFC 6750,
// RFC 9110 §11.6.1). MCP servers use it to point a client at their sign-in details (a 401's
// resource_metadata and scope) and to ask for more access (a 403's insufficient_scope).
package bearerchallenge

import "strings"

// Params finds the Bearer challenge in a WWW-Authenticate header value and
// returns its auth-params (RFC 9110 §11.6.1), keys lowercased. A bare "Bearer" is still a
// challenge: ok is true with no params, so callers check for the params they need.
func Params(header string) (map[string]string, bool) {
	lower := strings.ToLower(header)
	i := 0
	for {
		j := strings.Index(lower[i:], "bearer")
		if j < 0 {
			return nil, false
		}
		start := i + j
		end := start + len("bearer")
		before := start == 0 || lower[start-1] == ' ' || lower[start-1] == ','
		after := end == len(lower) || lower[end] == ' '
		if before && after {
			return parseAuthParams(header[end:]), true
		}
		i = end
	}
}

// parseAuthParams reads name=value pairs, values quoted or not, separated by commas, up to
// the next challenge (a token that is not followed by '=').
func parseAuthParams(s string) map[string]string {
	out := map[string]string{}
	for {
		s = strings.TrimLeft(s, " ,")
		eq := strings.IndexByte(s, '=')
		if eq <= 0 {
			return out
		}
		name := strings.TrimSpace(s[:eq])
		if strings.ContainsAny(name, " ,\"") {
			return out // the next challenge's scheme
		}
		s = strings.TrimLeft(s[eq+1:], " ")
		var value string
		if strings.HasPrefix(s, `"`) {
			var b strings.Builder
			k := 1
			for ; k < len(s); k++ {
				if s[k] == '\\' && k+1 < len(s) {
					k++
					b.WriteByte(s[k])
					continue
				}
				if s[k] == '"' {
					break
				}
				b.WriteByte(s[k])
			}
			value = b.String()
			if k < len(s) {
				k++
			}
			s = s[k:]
		} else {
			k := strings.IndexByte(s, ',')
			if k < 0 {
				k = len(s)
			}
			value = strings.TrimSpace(s[:k])
			s = s[k:]
		}
		out[strings.ToLower(name)] = value
	}
}
