package mcpserver

import (
	"errors"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// A saved secret (the header token, a custom header's value, the OAuth client's secret) is only sent
// to the address it was saved for. The API never shows one, so an update or a connection test that
// names another address has to bring the secret again, or remove it.

// The messages are shown to the person as they are.
var (
	errTokenOfOldAddress   = errors.New("this connector's address changed. Enter its token again, or remove it: a saved token is only sent to the address it was saved for")
	errHeadersOfOldAddress = errors.New("this connector's address changed. Enter its custom header values again, or remove them: a saved value is only sent to the address it was saved for")
	errSecretOfOldAddress  = errors.New("this connector's OAuth token URL changed. Enter the client secret again, or remove it: a saved secret is only sent to the address it was saved for")
)

// addressMoved reports whether a secret saved for one address may not be sent to next. Another scheme,
// host, port or path is a move; other letter case in the host, a trailing slash, a query or a fragment
// is not. An address left as it is has not moved, even one that can't be parsed.
func addressMoved(saved, next string) bool {
	return strings.TrimSpace(saved) != strings.TrimSpace(next) && !sameMCPResource(saved, next)
}

// dropSecretsOfOldAddresses keeps an update from taking the header token or the client secret along
// to another address. When the connector still uses the secret, the error says to enter it again. One
// its auth mode does not use is removed, so that a later change of mode can't send it either.
func dropSecretsOfOldAddresses(current, updated *models.MCPServer, token *models.MCPServerAuthTokenUpdate, secret *models.MCPOAuthSecretUpdate) error {
	oauth := updated.AuthMode == models.MCPServerAuthModeOAuth
	// The form sends an empty value to keep what is saved.
	tokenGiven := token.Clear || strings.TrimSpace(token.Value) != ""
	if !tokenGiven && addressMoved(current.ServerURL, updated.ServerURL) {
		if current.AuthToken != "" && !oauth {
			return errTokenOfOldAddress
		}
		*token = models.MCPServerAuthTokenUpdate{Provided: true, Clear: true}
	}
	secretGiven := secret.Clear || strings.TrimSpace(secret.Value) != ""
	if !secretGiven && addressMoved(current.OAuthTokenURL, updated.OAuthTokenURL) {
		if current.OAuthClientSecret != "" && oauth {
			return errSecretOfOldAddress
		}
		*secret = models.MCPOAuthSecretUpdate{Provided: true, Clear: true}
	}
	return nil
}
