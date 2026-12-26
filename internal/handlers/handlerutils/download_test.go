package handlerutils

import (
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSetAttachmentHeaders(t *testing.T) {
	for name, want := range map[string]string{
		"notes.txt":         `attachment; filename="notes.txt"`,
		"Q3 report (1).pdf": `attachment; filename="Q3 report (1).pdf"`,
		"Café +1.txt":       `attachment; filename="Caf_ +1.txt"; filename*=UTF-8''Caf%C3%A9%20%2B1.txt`,
		// A joined emoji: the joiner is part of the name, not something to spell out.
		"👩‍🚀.png":          `attachment; filename="___.png"; filename*=UTF-8''%F0%9F%91%A9%E2%80%8D%F0%9F%9A%80.png`,
		"a\"b\\c\r\nd.txt": `attachment; filename="a_b_c__d.txt"; filename*=UTF-8''a%22b%5Cc%0D%0Ad.txt`,
	} {
		w := httptest.NewRecorder()
		SetAttachmentHeaders(w, name, "text/plain")
		require.Equal(t, want, w.Header().Get("Content-Disposition"))
		require.Equal(t, "text/plain", w.Header().Get("Content-Type"))
	}
}
