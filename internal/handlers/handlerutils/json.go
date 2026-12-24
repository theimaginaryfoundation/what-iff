package handlerutils

import (
	"encoding/json"
	"io"
	"net/http"
)

// MaxJSONBodyBytes is the most a JSON route reads of a request body unless it sets its own limit
// with http.MaxBytesReader. It is well above the largest body the app sends to such a route (long
// prompts, a full batch of memories) and only there so that one request cannot fill the server's
// memory: length limits on single fields are checked after decoding, too late for that.
const MaxJSONBodyBytes = 8 << 20

// JSONBody is r's body, readable up to MaxJSONBodyBytes. Read JSON bodies through it (or through a
// http.MaxBytesReader with a smaller limit), and pass the read or decode error to RespondWithError
// with a 400: a body over its limit is answered 413.
func JSONBody(w http.ResponseWriter, r *http.Request) io.Reader {
	return http.MaxBytesReader(w, r.Body, MaxJSONBodyBytes)
}

// DecodeJSON decodes r's whole body, up to MaxJSONBodyBytes, into v.
func DecodeJSON(w http.ResponseWriter, r *http.Request, v interface{}) error {
	body, err := io.ReadAll(JSONBody(w, r))
	if err != nil {
		return err
	}
	return json.Unmarshal(body, v)
}
