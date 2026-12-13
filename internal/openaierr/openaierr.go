// Package openaierr puts the provider's own error fields back into the text of openai-go errors.
//
// openai-go's Error() is a bare status summary ("OpenAI API error: 400 Bad Request"): from v3.51
// it stopped including the response body, because the request URL and some body fields can carry
// secrets. The provider's error fields are what callers match on (content-policy refusals,
// context overflow, the reasoning-summary verification error) and what makes a failure readable
// in a log, so this package restores them: only type, code, param and message, never the URL or
// the raw body.
package openaierr

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/openai/openai-go/v3"
)

// Fields is the provider error fields of the *openai.Error in err's chain, as {"error":{...}}
// JSON (the response body's own shape), or "" when err holds none or they are all empty.
func Fields(err error) string {
	var apiErr *openai.Error
	if !errors.As(err, &apiErr) || apiErr == nil {
		return ""
	}
	fields := map[string]string{}
	for k, v := range map[string]string{
		"type": apiErr.Type, "code": apiErr.Code, "param": apiErr.Param, "message": apiErr.Message,
	} {
		if v = strings.TrimSpace(v); v != "" {
			fields[k] = v
		}
	}
	if len(fields) == 0 {
		return ""
	}
	out, mErr := json.Marshal(map[string]any{"error": fields})
	if mErr != nil {
		return ""
	}
	return string(out)
}

// Text is err's text with the provider's error fields appended when the text lacks them.
// Matchers on provider error wording read this rather than err.Error().
func Text(err error) string {
	if err == nil {
		return ""
	}
	text := err.Error()
	if f := Fields(err); f != "" && !strings.Contains(text, f) {
		return text + ": " + f
	}
	return text
}

// detailed carries an *openai.Error with its provider fields in its text. It unwraps to the
// original, so errors.As and status classification are unchanged.
type detailed struct {
	err  error
	text string
}

func (e *detailed) Error() string { return e.text }
func (e *detailed) Unwrap() error { return e.err }

// WithDetail returns err with the provider's error fields in its text (see Text), or err itself
// when there are none to add.
func WithDetail(err error) error {
	if err == nil {
		return nil
	}
	text := Text(err)
	if text == err.Error() {
		return err
	}
	return &detailed{err: err, text: text}
}
