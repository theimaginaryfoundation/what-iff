package auth

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// MinSecretLen mirrors datastore.MinTokenEncryptionSecretLen — the same
// minimum-strength bar applied to every signing/encryption secret in this
// project, not just TOKEN_ENCRYPTION_SECRET.
const MinSecretLen = 32

// knownPlaceholders are values that have shipped as a docker-compose or
// .env.example default at some point. A shipped value is public the moment
// this repo is public, so length alone doesn't make it safe — reject these
// outright regardless of length, alongside the generic terms below.
var knownPlaceholders = []string{
	"devsecret",
	"devrefresh",
	"changeme",
	"changeit",
	"secret",
	"password",
	"example",
	"test",
	"your_super_secret_key_change_this_in_production",
	"change_this_secret_to_a_long_random_value",
}

var (
	errSecretNotConfigured = errors.New("secret is not configured")
	errSecretTooShort      = fmt.Errorf("secret must be at least %d characters", MinSecretLen)
)

// IsKnownPlaceholder reports whether value is one that has shipped as a default or an example, so it
// is public whatever its length.
func IsKnownPlaceholder(value string) bool {
	return slices.Contains(knownPlaceholders, strings.ToLower(strings.TrimSpace(value)))
}

// ValidateSecret enforces minimum-strength constraints on a named
// signing/encryption secret read from the environment: non-empty, at least
// MinSecretLen characters, and not a value that has ever shipped as a
// default or documentation example in this repo. name is used only to
// identify which secret failed in the returned error.
func ValidateSecret(name, value string) error {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return fmt.Errorf("%s: %w", name, errSecretNotConfigured)
	}

	if IsKnownPlaceholder(trimmed) {
		return fmt.Errorf("%s: refusing known placeholder value %q", name, strings.ToLower(trimmed))
	}

	if len(trimmed) < MinSecretLen {
		return fmt.Errorf("%s: %w", name, errSecretTooShort)
	}

	return nil
}
