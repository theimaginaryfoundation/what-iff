package buzzrelay

import "github.com/theimaginaryfoundation/what-iff/internal/relaykit"

// The Buzz relay is off unless the operator switches it on with BUZZ_RELAY_ENABLED=true; when it
// is on, it is on for every user of the server. The routes, the gateway and the post_to_buzz
// tool all ask Enabled.

// Enabled reports whether the operator switched the relay on: BUZZ_RELAY_ENABLED is true, 1 or
// on. It is read on every call, so a value from the server's .env file counts.
func Enabled() bool { return relaykit.EnvFlag("BUZZ_RELAY_ENABLED") }
