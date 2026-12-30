package handlerutils

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// quoted is a JSON string of exactly n bytes, quotes included.
func quoted(n int) string { return `"` + strings.Repeat("a", n-2) + `"` }

func TestJSONBody_ReadsUpToItsLimit(t *testing.T) {
	for name, decode := range map[string]func(http.ResponseWriter, *http.Request, *string) error{
		"decoder": func(w http.ResponseWriter, r *http.Request, v *string) error {
			return json.NewDecoder(JSONBody(w, r)).Decode(v)
		},
		"DecodeJSON": func(w http.ResponseWriter, r *http.Request, v *string) error { return DecodeJSON(w, r, v) },
	} {
		t.Run(name, func(t *testing.T) {
			var got string
			rec := httptest.NewRecorder()
			require.NoError(t, decode(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(quoted(MaxJSONBodyBytes))), &got))
			require.Len(t, got, MaxJSONBodyBytes-2)

			err := decode(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(quoted(MaxJSONBodyBytes+1))), &got)
			var tooLarge *http.MaxBytesError
			require.ErrorAs(t, err, &tooLarge)

			padded := `"a"` + strings.Repeat(" ", MaxJSONBodyBytes)
			err = decode(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(padded)), &got)
			require.ErrorAs(t, err, &tooLarge, "what follows the value counts too")

			chunked := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(quoted(MaxJSONBodyBytes+1)))
			chunked.ContentLength = -1
			require.ErrorAs(t, decode(rec, chunked, &got), &tooLarge, "a body of undeclared size")
		})
	}
}

// Handlers answer any failed decode with a 400; a body over its limit goes out as a 413 all the
// same, with the code that goes with it. Malformed JSON keeps the handler's answer.
func TestRespondWithError_OversizedBodyIs413(t *testing.T) {
	rec := httptest.NewRecorder()
	RespondWithError(rec, zap.NewNop(), http.StatusBadRequest, CodeNotSet, "Invalid request body", &http.MaxBytesError{Limit: 1})
	require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
	require.Equal(t, models.ErrCodePayloadTooLarge, decodeErrorBody(t, rec).Code)
	require.NotContains(t, rec.Body.String(), "Invalid request body")

	rec = httptest.NewRecorder()
	RespondWithError(rec, zap.NewNop(), http.StatusBadRequest, CodeNotSet, "Invalid request body", &json.SyntaxError{})
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Equal(t, "Invalid request body", decodeErrorBody(t, rec).Message)
}
