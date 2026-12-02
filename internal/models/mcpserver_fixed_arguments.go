package models

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

// MaxMCPFixedArgumentsBytes caps the JSON a connector's fixed arguments may take (issue #561).
// They are merged into every tools/call, so a large object would bloat each request.
const MaxMCPFixedArgumentsBytes = 4 * 1024

// ErrMCPFixedArguments is wrapped by every ParseMCPFixedArguments failure, so a handler can
// answer 400 with the message.
var ErrMCPFixedArguments = errors.New("invalid fixed_arguments")

// ParseMCPFixedArguments validates a connector's fixed arguments as sent by a client: absent,
// null, blank and {} all mean "none" and return nil; anything else must be a JSON object of at
// most MaxMCPFixedArgumentsBytes.
func ParseMCPFixedArguments(raw json.RawMessage) (map[string]any, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, nil
	}
	if len(raw) > MaxMCPFixedArgumentsBytes {
		return nil, fmt.Errorf("%w: must be at most %d bytes", ErrMCPFixedArguments, MaxMCPFixedArgumentsBytes)
	}
	if raw[0] != '{' {
		return nil, fmt.Errorf("%w: must be a JSON object", ErrMCPFixedArguments)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("%w: not valid JSON", ErrMCPFixedArguments)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}
