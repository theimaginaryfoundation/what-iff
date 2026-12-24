package handlerutils

import (
	"net/http"
	"net/url"
	"strings"
)

// SetAttachmentHeaders makes the response a download saved as name. A name outside plain ASCII is
// sent twice (RFC 6266): encoded as filename*, which browsers prefer, and with "_" for each
// character that filename= cannot carry.
func SetAttachmentHeaders(w http.ResponseWriter, name, contentType string) {
	plain := strings.Map(func(r rune) rune {
		if r < ' ' || r > '~' || r == '"' || r == '\\' {
			return '_'
		}
		return r
	}, name)
	disposition := `attachment; filename="` + plain + `"`
	if plain != name {
		disposition += "; filename*=UTF-8''" + strings.ReplaceAll(url.QueryEscape(name), "+", "%20")
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", disposition)
}
