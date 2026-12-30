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
//
// A body that declares a larger size is refused before any of it is read: a json.Decoder stops at the
// end of the first value, so it would not notice what follows. Without a declared size (a chunked
// body) that part is not noticed, and not read into memory either.
func JSONBody(w http.ResponseWriter, r *http.Request) io.Reader {
	if r.ContentLength > MaxJSONBodyBytes {
		return tooLargeBody{}
	}
	return http.MaxBytesReader(w, r.Body, MaxJSONBodyBytes)
}

// tooLargeBody fails its first read, as a body over MaxJSONBodyBytes does in the end.
type tooLargeBody struct{}

func (tooLargeBody) Read([]byte) (int, error) {
	return 0, &http.MaxBytesError{Limit: MaxJSONBodyBytes}
}

// DecodeJSON decodes r's whole body, up to MaxJSONBodyBytes, into v.
func DecodeJSON(w http.ResponseWriter, r *http.Request, v interface{}) error {
	body, err := io.ReadAll(JSONBody(w, r))
	if err != nil {
		return err
	}
	return json.Unmarshal(body, v)
}
