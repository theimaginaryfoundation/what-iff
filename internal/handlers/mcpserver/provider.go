package mcpserver

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/mcpoauth"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

type Provider interface {
	CreateMCPServer(ctx context.Context, userID uuid.UUID, server models.MCPServer) (*models.MCPServer, error)
	GetMCPServer(ctx context.Context, userID, id uuid.UUID) (*models.MCPServer, error)
	ListMCPServers(ctx context.Context, userID uuid.UUID, pageNum, pageSize int, filters models.MCPServerFilters) (*models.PaginatedResponse, error)
	UpdateMCPServer(ctx context.Context, userID uuid.UUID, server models.MCPServer, authTokenUpdate models.MCPServerAuthTokenUpdate, oauthSecretUpdate models.MCPOAuthSecretUpdate, ritualIDsUpdate *[]uuid.UUID) (*models.MCPServer, error)
	UpdateMCPServerRuntimeState(ctx context.Context, userID, mcpServerID uuid.UUID, status, reason string, toolCount int, checkedAt, healthyAt *time.Time) error
	DeleteMCPServer(ctx context.Context, userID, id uuid.UUID) error
}

type OAuthService interface {
	StartAuth(ctx context.Context, userID, connectorID uuid.UUID, redirectAfter string) (string, error)
	// SignInPageURL is where the callback sends the browser, with the provider's answer.
	SignInPageURL(ctx context.Context, a mcpoauth.SignInAnswer) (string, error)
	// FinishSignIn exchanges the answer to a sign-in that userID started, and stores the tokens. Asked
	// again, it says how that went, or mcpoauth.ErrSignInUnderWay.
	FinishSignIn(ctx context.Context, userID uuid.UUID, a mcpoauth.SignInAnswer) (mcpoauth.SignInResult, error)
	// CallbackURL is the redirect_uri sent to OAuth providers. Users register it
	// with the provider, so the UI shows it; it differs per deployment.
	CallbackURL() string
	// Discover reads how to sign in to an MCP server from the server (issue #517).
	Discover(ctx context.Context, serverURL string) (*mcpoauth.Discovery, error)
	// RegistrationPlan says how a client would be got for a discovered server.
	RegistrationPlan(d *mcpoauth.Discovery) string
	// AutoConfigure discovers a server's sign-in and gets a client for it: the one given, the
	// dynamic client previous already has at the same issuer, or one registered.
	AutoConfigure(ctx context.Context, serverURL, clientID, clientSecret string, previous *models.MCPServer) (*mcpoauth.AutoConfig, error)
	// ClientMetadataDocument is this deployment's Client ID Metadata Document, if it has one.
	ClientMetadataDocument() (any, bool)
}
