package models

import (
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

// MCPServer represents a user-configured remote MCP server.
// AuthToken is intentionally excluded from JSON responses.
type MCPServer struct {
	ID            uuid.UUID `json:"id"`
	UserID        uuid.UUID `json:"user_id"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	ServerURL     string    `json:"server_url"`
	AuthMode      string    `json:"auth_mode"`
	AuthToken     string    `json:"-"`
	OAuthAuthURL  string    `json:"oauth_auth_url,omitempty"`
	OAuthTokenURL string    `json:"oauth_token_url,omitempty"`
	OAuthClientID string    `json:"oauth_client_id,omitempty"`
	OAuthScopes   []string  `json:"oauth_scopes,omitempty"`
	// OAuthSignInScopes are the scopes the last completed sign-in asked for (internal; nil when
	// unknown, for connectors signed in before it was recorded).
	OAuthSignInScopes []string `json:"-"`
	OAuthPKCEPolicy   string   `json:"oauth_pkce_policy,omitempty"`
	// OAuthResource, OAuthIssuer, OAuthIssParamSupported and OAuthClientRegistration are
	// set when the OAuth settings were discovered from the server (issue #517); see
	// MCPOAuthDiscovery. Empty for settings typed in by hand.
	OAuthResource           string `json:"oauth_resource,omitempty"`
	OAuthIssuer             string `json:"oauth_issuer,omitempty"`
	OAuthIssParamSupported  bool   `json:"-"`
	OAuthClientRegistration string `json:"oauth_client_registration,omitempty"`
	// OAuthTokenAuthMethod is how the client secret is sent to the token endpoint:
	// MCPOAuthTokenAuthBasic, or the form (MCPOAuthTokenAuthPost, also when empty).
	OAuthTokenAuthMethod       string      `json:"-"`
	OAuthClientSecret          string      `json:"-"`
	OAuthAccessToken           string      `json:"-"`
	OAuthRefreshToken          string      `json:"-"`
	OAuthAccessTokenExpiresAt  *time.Time  `json:"oauth_access_token_expires_at,omitempty"`
	OAuthRefreshTokenExpiresAt *time.Time  `json:"oauth_refresh_token_expires_at,omitempty"`
	OAuthAuthenticatedAt       *time.Time  `json:"oauth_authenticated_at,omitempty"`
	OAuthLastRefreshAt         *time.Time  `json:"oauth_last_refresh_at,omitempty"`
	OAuthRefreshFailCount      int         `json:"oauth_refresh_fail_count,omitempty"`
	OAuthHasRefreshToken       bool        `json:"oauth_has_refresh_token,omitempty"`
	OAuthHasAccessToken        bool        `json:"oauth_has_access_token,omitempty"`
	Status                     string      `json:"status"`
	StatusReason               string      `json:"status_reason,omitempty"`
	ErrorMessage               string      `json:"error_message,omitempty"`
	DefaultEnabled             bool        `json:"default_enabled"`
	AgentCanEnable             bool        `json:"agent_can_enable"` // enable_connectors may attach it without asking
	RitualIDs                  []uuid.UUID `json:"ritual_ids,omitempty"`
	LastCheckedAt              *time.Time  `json:"last_checked_at,omitempty"`
	LastHealthyAt              *time.Time  `json:"last_healthy_at,omitempty"`
	ToolCount                  int         `json:"tool_count,omitempty"`
	CreatedAt                  time.Time   `json:"created_at"`
	UpdatedAt                  time.Time   `json:"updated_at"`

	// FixedArguments is a JSON object merged into the arguments of every tools/call to the
	// connector, over what the model sent, and hidden from the model's tool schemas (issue
	// #561). It is stored unencrypted: credentials belong in the auth fields. Nil or empty
	// means the connector sends nothing extra.
	FixedArguments map[string]any `json:"fixed_arguments,omitempty"`

	// SavedFor is where the connector's saved secrets belonged when the store read it. Leave it as it is
	// when editing: UpdateMCPServer refuses a copy whose connector has been moved since.
	SavedFor MCPServerAddresses `json:"-"`

	// OAuthRefreshRetries counts the token refreshes in a row that got no usable answer.
	OAuthRefreshRetries int `json:"-"`
	// OAuthRefreshRetryAt is when to ask again after a refresh that got no usable answer.
	OAuthRefreshRetryAt *time.Time `json:"-"`

	// UnattendedWrites is which tools turns nobody is watching may run (ADR 0x061 §2): one of
	// the MCPUnattendedWrites values, allow when empty.
	UnattendedWrites string `json:"unattended_writes"`
	// ViewsDisabled stops the MCP Apps extension being claimed to this connector, even on
	// attended turns (ADR 0x061 §3). Negated so that the zero value keeps views on.
	ViewsDisabled bool `json:"views_disabled"`
	// CustomHeaders are sent on every request to the server (ADR 0x061 §4). Their values are
	// decrypted here for use and never serialized; CustomHeaderNames is what the API shows.
	CustomHeaders     []modeltypes.MCPCustomHeader `json:"-"`
	CustomHeaderNames []string                     `json:"custom_header_names,omitempty"`
}

const (
	MCPServerAuthModeHeader = "header"
	MCPServerAuthModeOAuth  = "oauth"
)

const (
	MCPServerPKCERequired     = "required"
	MCPServerPKCESupported    = "supported"
	MCPServerPKCENotSupported = "not_supported"
)

// How a connector's OAuth client was set up (issue #517).
const (
	// MCPOAuthRegistrationManual is a client ID (and maybe a secret) the person registered
	// with the provider and typed in.
	MCPOAuthRegistrationManual = "manual"
	// MCPOAuthRegistrationMetadataDocument is a Client ID Metadata Document: the client ID is
	// the URL of a document this deployment serves describing itself.
	MCPOAuthRegistrationMetadataDocument = "metadata_document"
	// MCPOAuthRegistrationDynamic is RFC 7591 Dynamic Client Registration.
	MCPOAuthRegistrationDynamic = "dynamic"

	// Token endpoint client authentication methods (RFC 7591 token_endpoint_auth_method).
	MCPOAuthTokenAuthNone  = "none"
	MCPOAuthTokenAuthPost  = "client_secret_post"
	MCPOAuthTokenAuthBasic = "client_secret_basic"
)

const (
	MCPServerStatusActive       = "active"
	MCPServerStatusExpiring     = "expiring"
	MCPServerStatusRefreshError = "refresh_failed"
	MCPServerStatusInvalid      = "invalid"
	MCPServerStatusDisabled     = "disabled"
	// MCPServerStatusNeedsMoreAccess: the server asked for scopes the OAuth token lacks (step-up
	// authorization). The connector still works for what it can reach; reconnecting asks for the
	// saved scopes plus the new ones, and a completed sign-in sets it back to active.
	MCPServerStatusNeedsMoreAccess = "needs_more_access"
)

type MCPServerFilters struct {
	Query *string `json:"query,omitempty"`
}

// MCPServerAuthTokenUpdate is a tri-state patch for authentication token updates.
// Semantics:
// - Provided=false: no change
// - Provided=true, Clear=true: clear existing token
// - Provided=true, Clear=false, Value non-empty: set new token value
// - Provided=true, Clear=false, Value empty: no change
type MCPServerAuthTokenUpdate struct {
	Provided bool
	Clear    bool
	Value    string
}

// MCPServerAddresses are the addresses a connector's saved secrets belong to: the header token and
// custom header values to ServerURL, the OAuth client secret to OAuthTokenURL.
type MCPServerAddresses struct {
	ServerURL     string
	OAuthTokenURL string
}

// MCPOAuthSecretUpdate controls tri-state updates for encrypted OAuth client secret.
// - Provided=false: no change
// - Provided=true, Clear=true: clear existing secret
// - Provided=true, Clear=false, Value non-empty: set new value
type MCPOAuthSecretUpdate struct {
	Provided bool
	Clear    bool
	Value    string
}

type MCPOAuthTokenSet struct {
	AccessToken           string
	RefreshToken          string
	AccessTokenExpiresAt  *time.Time
	RefreshTokenExpiresAt *time.Time
	AuthenticatedAt       *time.Time
	LastRefreshAt         *time.Time
	// Replaces is the sign-in these tokens renew. The save is refused when the connector has another
	// one by then, so its newer tokens stay. Nil for a sign-in, which replaces whatever is there.
	Replaces *MCPOAuthSignIn
	// IssuedFor is the connector as it was when a sign-in asked for these tokens. The save is refused
	// when it has another server or OAuth client by then, which must not be sent them. Nil for a
	// refresh, whose sign-in (Replaces) is gone once the connector moves.
	IssuedFor *MCPServer
}

// MCPOAuthSignIn tells one sign-in of a connector from another. The refresh token alone does not: a
// provider may give the same one again, or none, when the person signs in again.
type MCPOAuthSignIn struct {
	RefreshToken    string
	AuthenticatedAt *time.Time
}

// Same reports whether both are the same sign-in, with the same refresh token.
func (s *MCPOAuthSignIn) Same(other *MCPOAuthSignIn) bool {
	if strings.TrimSpace(s.RefreshToken) != strings.TrimSpace(other.RefreshToken) {
		return false
	}
	if s.AuthenticatedAt == nil || other.AuthenticatedAt == nil {
		return s.AuthenticatedAt == other.AuthenticatedAt
	}
	return s.AuthenticatedAt.Equal(*other.AuthenticatedAt)
}

// OAuthSignIn is the sign-in s holds; its fields are empty when it has none.
func (s *MCPServer) OAuthSignIn() *MCPOAuthSignIn {
	return &MCPOAuthSignIn{RefreshToken: s.OAuthRefreshToken, AuthenticatedAt: s.OAuthAuthenticatedAt}
}

// MCPOAuthRefreshFailure is a token request that brought no tokens.
type MCPOAuthRefreshFailure struct {
	// Reason is shown to the person.
	Reason string
	// Refused is whether the sign-in server refused the refresh token, rather than being out of
	// reach. Only refusals in a row are counted, since only they say something about the sign-in.
	Refused bool
	// Terminal means only the person can go on, by signing in: nothing is tried again before that.
	Terminal bool
	// RetryAt is when to try again; nil is at the next sweep.
	RetryAt *time.Time
	// SignIn is the sign-in the connector had when the request was made. A connector that has another
	// one by then is left alone, since the failure says nothing about that one. Nil applies the
	// failure whatever the connector holds.
	SignIn *MCPOAuthSignIn
}

// AgentConnectorEnable is an audit record of connectors an agent turned on for a thread
// (enable_connectors).
type AgentConnectorEnable struct {
	UserID       uuid.UUID
	ChatID       uuid.UUID
	MCPServerIDs []uuid.UUID
	Names        []string
	// PromptID is the approval the person gave; nil when PreApproved.
	PromptID uuid.UUID
	// PreApproved: every connector was set to let agents turn it on without asking.
	PreApproved bool
}

// AgentConnectorActionEnable is the audit action of AgentConnectorEnable.
const AgentConnectorActionEnable = "agent_enable"
