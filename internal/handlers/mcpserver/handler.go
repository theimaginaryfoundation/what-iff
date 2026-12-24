package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/mcpoauth"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/netguard"
	"go.uber.org/zap"
)

type Handler struct {
	provider       Provider
	prober         ConnectionProber
	oauth          OAuthService
	logger         *zap.Logger
	config         Config
	resolveHostIPs func(ctx context.Context, host string) ([]net.IPAddr, error)
}

type Config struct {
	// AllowLocalhostConnections permits testing localhost/loopback MCP URLs.
	// Keep false by default to reduce SSRF risk in shared deployments.
	AllowLocalhostConnections bool
	// ResolveHostIPs optionally overrides hostname-to-IP resolution (test seam).
	// Nil defaults to net.DefaultResolver.LookupIPAddr.
	ResolveHostIPs func(ctx context.Context, host string) ([]net.IPAddr, error)
}

type ConnectionProber interface {
	ProbeConnection(ctx context.Context, server *models.MCPServer) (int, error)
}

func NewHandler(provider Provider, prober ConnectionProber, oauth OAuthService, logger *zap.Logger, cfg Config) *Handler {
	resolver := cfg.ResolveHostIPs
	if resolver == nil {
		resolver = net.DefaultResolver.LookupIPAddr
	}
	return &Handler{
		provider:       provider,
		prober:         prober,
		oauth:          oauth,
		logger:         logger,
		config:         cfg,
		resolveHostIPs: resolver,
	}
}

func (h *Handler) RegisterRoutes(router *mux.Router) {
	for _, prefix := range []string{"/mcp-servers", "/mcp-server"} {
		mcpRouter := router.PathPrefix(prefix).Subrouter()
		mcpRouter.HandleFunc("", h.CreateMCPServer).Methods("POST")
		mcpRouter.HandleFunc("", h.ListMCPServers).Methods("GET")
		mcpRouter.HandleFunc("/test-connection", h.TestMCPServerConnection).Methods("POST")
		mcpRouter.HandleFunc("/oauth/config", h.GetMCPServerOAuthConfig).Methods("GET")
		mcpRouter.HandleFunc("/oauth/discover", h.DiscoverMCPServerOAuth).Methods("POST")
		mcpRouter.HandleFunc("/oauth/finish", h.FinishMCPServerOAuth).Methods("POST")
		mcpRouter.HandleFunc("/{id}/oauth/start", h.StartMCPServerOAuth).Methods("POST")
		mcpRouter.HandleFunc("/{id}", h.GetMCPServer).Methods("GET")
		mcpRouter.HandleFunc("/{id}", h.UpdateMCPServer).Methods("PUT")
		mcpRouter.HandleFunc("/{id}", h.UpdateMCPServer).Methods("PATCH")
		mcpRouter.HandleFunc("/{id}", h.DeleteMCPServer).Methods("DELETE")
	}
}

func (h *Handler) RegisterPublicRoutes(router *mux.Router) {
	for _, prefix := range []string{"/mcp-servers", "/mcp-server"} {
		mcpRouter := router.PathPrefix(prefix).Subrouter()
		mcpRouter.HandleFunc("/oauth/callback", h.HandleMCPServerOAuthCallback).Methods("GET")
		mcpRouter.HandleFunc("/oauth/client-metadata.json", h.ServeClientMetadataDocument).Methods("GET")
	}
}

type createMCPServerRequest struct {
	Name              string   `json:"name"`
	Description       string   `json:"description"`
	ServerURL         string   `json:"server_url"`
	AuthMode          string   `json:"auth_mode"`
	Authentication    string   `json:"authentication"`
	DefaultEnabled    bool     `json:"default_enabled"`
	AgentCanEnable    bool     `json:"agent_can_enable"`
	OAuthAuthURL      string   `json:"oauth_auth_url"`
	OAuthTokenURL     string   `json:"oauth_token_url"`
	OAuthClientID     string   `json:"oauth_client_id"`
	OAuthClientSecret string   `json:"oauth_client_secret"`
	OAuthScopes       []string `json:"oauth_scopes"`
	OAuthPKCEPolicy   string   `json:"oauth_pkce_policy"`
	// OAuthAuto sets an oauth connector up from its server URL (issue #517): its sign-in is
	// read from the server and a client is registered, unless oauth_client_id is given. The
	// endpoint, scope and PKCE fields are then ignored.
	OAuthAuto bool `json:"oauth_auto"`
	// FixedArguments is a JSON object merged into every tools/call to the connector and hidden
	// from the model (issue #561). Absent, null and {} mean none.
	FixedArguments json.RawMessage `json:"fixed_arguments"`
	// Connector settings (ADR 0x061): blank unattended_writes means allow.
	UnattendedWrites string                        `json:"unattended_writes"`
	ViewsDisabled    bool                          `json:"views_disabled"`
	CustomHeaders    []models.MCPCustomHeaderInput `json:"custom_headers"`
}

type testMCPServerConnectionRequest struct {
	ServerURL      string              `json:"server_url"`
	AuthMode       string              `json:"auth_mode,omitempty"`
	Authentication nullableStringField `json:"authentication,omitempty"`
	ConnectorID    *uuid.UUID          `json:"connector_id,omitempty"`
	// CustomHeaders is the header list as the form holds it, saved or not: a header without a
	// value takes the saved connector's. Absent tests with the saved headers.
	CustomHeaders *[]models.MCPCustomHeaderInput `json:"custom_headers,omitempty"`
}

type testMCPServerConnectionResponse struct {
	Pass      bool   `json:"pass"`
	ToolCount int    `json:"tool_count"`
	Message   string `json:"message,omitempty"`
}

func (h *Handler) CreateMCPServer(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	var req createMCPServerRequest
	if err := json.NewDecoder(handlerutils.JSONBody(w, r)).Decode(&req); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request body", err)
		return
	}

	name := strings.TrimSpace(req.Name)
	description := strings.TrimSpace(req.Description)
	serverURL := strings.TrimSpace(req.ServerURL)
	authMode := strings.TrimSpace(req.AuthMode)
	if authMode == "" {
		authMode = models.MCPServerAuthModeHeader
	}
	pkcePolicy := strings.TrimSpace(req.OAuthPKCEPolicy)
	if pkcePolicy == "" {
		pkcePolicy = models.MCPServerPKCESupported
	}
	if name == "" || description == "" || serverURL == "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "name, description, and server_url are required", nil)
		return
	}
	if err := validateConnectionTestURL(r.Context(), serverURL, h.config.AllowLocalhostConnections, h.resolveHostIPs); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, err.Error(), nil)
		return
	}
	if authMode != models.MCPServerAuthModeHeader && authMode != models.MCPServerAuthModeOAuth {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "auth_mode must be 'header' or 'oauth'", nil)
		return
	}
	if authMode == models.MCPServerAuthModeOAuth && !req.OAuthAuto {
		if strings.TrimSpace(req.OAuthAuthURL) == "" || strings.TrimSpace(req.OAuthTokenURL) == "" || strings.TrimSpace(req.OAuthClientID) == "" {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "oauth_auth_url, oauth_token_url, and oauth_client_id are required for oauth mode", nil)
			return
		}
		if !validPKCEPolicy(pkcePolicy) {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "oauth_pkce_policy must be required, supported, or not_supported", nil)
			return
		}
		if err := h.validateOAuthURLs(r.Context(), req.OAuthAuthURL, req.OAuthTokenURL); err != nil {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, err.Error(), nil)
			return
		}
	}

	fixedArguments, err := models.ParseMCPFixedArguments(req.FixedArguments)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, err.Error(), nil)
		return
	}
	unattendedWrites, err := models.ParseMCPUnattendedWrites(req.UnattendedWrites)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, err.Error(), nil)
		return
	}
	customHeaders, err := models.ResolveMCPCustomHeaders(req.CustomHeaders, nil)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, err.Error(), nil)
		return
	}

	newServer := models.MCPServer{
		FixedArguments:    fixedArguments,
		UnattendedWrites:  unattendedWrites,
		ViewsDisabled:     req.ViewsDisabled,
		CustomHeaders:     customHeaders,
		Name:              name,
		Description:       description,
		ServerURL:         serverURL,
		AuthMode:          authMode,
		AuthToken:         strings.TrimSpace(req.Authentication),
		DefaultEnabled:    req.DefaultEnabled,
		AgentCanEnable:    req.AgentCanEnable,
		OAuthAuthURL:      strings.TrimSpace(req.OAuthAuthURL),
		OAuthTokenURL:     strings.TrimSpace(req.OAuthTokenURL),
		OAuthClientID:     strings.TrimSpace(req.OAuthClientID),
		OAuthClientSecret: strings.TrimSpace(req.OAuthClientSecret),
		OAuthScopes:       normalizeScopes(req.OAuthScopes),
		OAuthPKCEPolicy:   pkcePolicy,
	}
	if authMode == models.MCPServerAuthModeOAuth {
		newServer.OAuthClientRegistration = models.MCPOAuthRegistrationManual
		if req.OAuthAuto {
			secret, ok := h.autoConfigure(w, r, &newServer, req.OAuthClientID, req.OAuthClientSecret, nil)
			if !ok {
				return
			}
			newServer.OAuthClientSecret = secret
		}
	}

	server, err := h.provider.CreateMCPServer(r.Context(), userID, newServer)
	if err != nil {
		h.logger.Error("failed to create mcp server", zap.String("user_id", userID.String()), zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to create MCP server", err)
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusCreated, server)
}

func (h *Handler) TestMCPServerConnection(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	if h.prober == nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "MCP connection testing is unavailable", nil)
		return
	}

	var req testMCPServerConnectionRequest
	if err := json.NewDecoder(handlerutils.JSONBody(w, r)).Decode(&req); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request body", err)
		return
	}

	serverURL := strings.TrimSpace(req.ServerURL)
	if serverURL == "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "server_url is required", nil)
		return
	}
	if err := validateConnectionTestURL(r.Context(), serverURL, h.config.AllowLocalhostConnections, h.resolveHostIPs); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, err.Error(), nil)
		return
	}

	testServer := &models.MCPServer{
		ID:        uuid.New(),
		Name:      "test-connection",
		ServerURL: serverURL,
		AuthMode:  models.MCPServerAuthModeHeader,
		Status:    models.MCPServerStatusActive,
	}
	var saved *models.MCPServer
	if req.ConnectorID != nil {
		testServer.ID = *req.ConnectorID
		current, err := h.provider.GetMCPServer(r.Context(), userID, *req.ConnectorID)
		if ent.IsNotFound(err) || err == datastore.ErrMCPServerNotFound {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "MCP server not found", err)
			return
		}
		if err != nil {
			h.logger.Error("failed to load mcp server for connection test", zap.String("user_id", userID.String()), zap.Error(err))
			handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to test MCP server connection", err)
			return
		}
		saved = current
		testServer.AuthMode = strings.TrimSpace(current.AuthMode)
		// Saved secrets go only to the saved server: the OAuth token was issued for it (its RFC 8707
		// audience), and the header token and custom header values were entered for it. A URL edited
		// in the form but not saved yet is tested without them.
		if !addressMoved(current.ServerURL, serverURL) {
			testServer.AuthToken = strings.TrimSpace(current.AuthToken)
			testServer.OAuthAccessToken = strings.TrimSpace(current.OAuthAccessToken)
			testServer.OAuthAccessTokenExpiresAt = current.OAuthAccessTokenExpiresAt
			testServer.CustomHeaders = current.CustomHeaders
		}
	}
	if req.Authentication.IsSet {
		if req.Authentication.Value != nil {
			testServer.AuthToken = strings.TrimSpace(*req.Authentication.Value)
		} else {
			testServer.AuthToken = ""
		}
	}
	if mode := strings.TrimSpace(req.AuthMode); mode != "" {
		testServer.AuthMode = mode
	}
	headers, err := connectionTestHeaders(req.CustomHeaders, testServer.CustomHeaders)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, err.Error(), nil)
		return
	}
	testServer.CustomHeaders = headers
	if strings.TrimSpace(testServer.AuthMode) == models.MCPServerAuthModeOAuth && (req.ConnectorID == nil || testServer.OAuthAccessToken == "") {
		// A signed-in OAuth connector is tested with its token; one not signed in yet can't be.
		handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, testMCPServerConnectionResponse{
			Pass:      false,
			ToolCount: 0,
			Message:   "OAuth connectors require Authenticate/Reauthenticate before testing tool discovery.",
		})
		return
	}
	if saved != nil && saved.AuthToken != "" && !req.Authentication.IsSet && addressMoved(saved.ServerURL, serverURL) {
		// Without the token the test would only say that the new address refused the request.
		handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, testMCPServerConnectionResponse{Message: sentence(errTokenOfOldAddress.Error())})
		return
	}

	testsSaved := saved != nil && sameConnection(testServer, saved)
	if testsSaved {
		// Only a test of the saved connector may renew its access token: it stands for the connector.
		testServer.UserID = saved.UserID
		// Nothing renews the sign-in of an invalid or disabled connector, so the answer must not say so.
		testServer.OAuthHasRefreshToken = saved.OAuthHasRefreshToken &&
			saved.Status != models.MCPServerStatusInvalid && saved.Status != models.MCPServerStatusDisabled
	}
	toolCount, err := h.prober.ProbeConnection(r.Context(), testServer)
	if err != nil {
		h.logger.Warn("mcp test connection failed",
			zap.String("user_id", userID.String()),
			zap.String("server_url", testServer.ServerURL),
			zap.Error(err),
		)
		handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, testMCPServerConnectionResponse{
			Pass:      false,
			ToolCount: 0,
			Message:   err.Error(),
		})
		return
	}
	if testsSaved {
		status, reason := models.MCPServerStatusActive, ""
		if saved.Status == models.MCPServerStatusNeedsMoreAccess {
			// Listing works, but a tool asked for more access: that stands until a sign-in.
			status, reason = saved.Status, saved.StatusReason
		}
		now := time.Now().UTC()
		if err := h.provider.UpdateMCPServerRuntimeState(
			r.Context(),
			userID,
			*req.ConnectorID,
			status,
			reason,
			toolCount,
			&now,
			&now,
		); err != nil {
			h.logger.Warn("failed to update mcp connector runtime state after successful connection test",
				zap.String("user_id", userID.String()),
				zap.String("mcp_server_id", req.ConnectorID.String()),
				zap.Error(err),
			)
		}
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, testMCPServerConnectionResponse{
		Pass:      true,
		ToolCount: toolCount,
		Message:   "Connected successfully",
	})
}

func (h *Handler) ListMCPServers(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	queryParams := r.URL.Query()
	page := handlerutils.PageParam(queryParams.Get("page"))
	pageSize := handlerutils.PageSizeParam(queryParams.Get("limit"), 10, handlerutils.MaxPageSize)

	filters := models.MCPServerFilters{}
	if q := strings.TrimSpace(queryParams.Get("search")); q != "" {
		filters.Query = &q
	}

	resp, err := h.provider.ListMCPServers(r.Context(), userID, page, pageSize, filters)
	if err != nil {
		h.logger.Error("failed to list mcp servers", zap.String("user_id", userID.String()), zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to list MCP servers", err)
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, resp)
}

func (h *Handler) GetMCPServer(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	id, ok := parseMCPServerID(w, h.logger, r)
	if !ok {
		return
	}

	server, err := h.provider.GetMCPServer(r.Context(), userID, id)
	if ent.IsNotFound(err) || err == datastore.ErrMCPServerNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "MCP server not found", err)
		return
	}
	if err != nil {
		h.logger.Error("failed to get mcp server", zap.String("user_id", userID.String()), zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to get MCP server", err)
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, server)
}

type updateMCPServerRequest struct {
	Name              *string             `json:"name,omitempty"`
	Description       *string             `json:"description,omitempty"`
	ServerURL         *string             `json:"server_url,omitempty"`
	AuthMode          *string             `json:"auth_mode,omitempty"`
	Authentication    nullableStringField `json:"authentication,omitempty"`
	DefaultEnabled    *bool               `json:"default_enabled,omitempty"`
	AgentCanEnable    *bool               `json:"agent_can_enable,omitempty"`
	RitualIDs         *[]uuid.UUID        `json:"ritual_ids,omitempty"`
	OAuthAuthURL      *string             `json:"oauth_auth_url,omitempty"`
	OAuthTokenURL     *string             `json:"oauth_token_url,omitempty"`
	OAuthClientID     *string             `json:"oauth_client_id,omitempty"`
	OAuthClientSecret nullableStringField `json:"oauth_client_secret,omitempty"`
	OAuthScopes       *[]string           `json:"oauth_scopes,omitempty"`
	OAuthPKCEPolicy   *string             `json:"oauth_pkce_policy,omitempty"`
	// OAuthAuto reads the connector's sign-in from its server URL again and gets a client for
	// it (issue #517), as on create; the endpoint, scope and PKCE fields are then ignored.
	OAuthAuto bool `json:"oauth_auto,omitempty"`
	// FixedArguments replaces the connector's fixed tool arguments (issue #561); null or {}
	// clears them, and leaving it out keeps what is saved.
	FixedArguments json.RawMessage `json:"fixed_arguments,omitempty"`
	// Connector settings (ADR 0x061); each left out keeps what is saved.
	UnattendedWrites *string `json:"unattended_writes,omitempty"`
	ViewsDisabled    *bool   `json:"views_disabled,omitempty"`
	// CustomHeaders replaces the header list: a header without a value keeps its saved value,
	// and null or [] removes them all.
	CustomHeaders json.RawMessage `json:"custom_headers,omitempty"`
}

type nullableStringField struct {
	IsSet bool
	Value *string
}

func (f *nullableStringField) UnmarshalJSON(data []byte) error {
	f.IsSet = true
	if string(data) == "null" {
		f.Value = nil
		return nil
	}
	var v string
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	f.Value = &v
	return nil
}

func (h *Handler) UpdateMCPServer(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	id, ok := parseMCPServerID(w, h.logger, r)
	if !ok {
		return
	}

	var req updateMCPServerRequest
	if err := json.NewDecoder(handlerutils.JSONBody(w, r)).Decode(&req); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request body", err)
		return
	}

	current, err := h.provider.GetMCPServer(r.Context(), userID, id)
	if ent.IsNotFound(err) || err == datastore.ErrMCPServerNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "MCP server not found", err)
		return
	}
	if err != nil {
		h.logger.Error("failed to load mcp server for update", zap.String("user_id", userID.String()), zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to update MCP server", err)
		return
	}

	updated := *current
	if req.Name != nil {
		updated.Name = strings.TrimSpace(*req.Name)
	}
	if req.Description != nil {
		updated.Description = strings.TrimSpace(*req.Description)
	}
	if req.ServerURL != nil {
		updated.ServerURL = strings.TrimSpace(*req.ServerURL)
	}
	if req.DefaultEnabled != nil {
		updated.DefaultEnabled = *req.DefaultEnabled
	}
	if req.AgentCanEnable != nil {
		updated.AgentCanEnable = *req.AgentCanEnable
	}
	if req.AuthMode != nil {
		updated.AuthMode = strings.TrimSpace(*req.AuthMode)
	}
	if req.FixedArguments != nil {
		// Present: replaces the saved object; null or {} clears it. Absent leaves it alone.
		fixedArguments, err := models.ParseMCPFixedArguments(req.FixedArguments)
		if err != nil {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, err.Error(), nil)
			return
		}
		updated.FixedArguments = fixedArguments
	}
	if err := applyConnectorSettings(&updated, current, req.UnattendedWrites, req.ViewsDisabled, req.CustomHeaders); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, sentence(err.Error()), nil)
		return
	}
	if req.OAuthAuthURL != nil {
		updated.OAuthAuthURL = strings.TrimSpace(*req.OAuthAuthURL)
	}
	if req.OAuthTokenURL != nil {
		updated.OAuthTokenURL = strings.TrimSpace(*req.OAuthTokenURL)
	}
	if req.OAuthClientID != nil {
		updated.OAuthClientID = strings.TrimSpace(*req.OAuthClientID)
	}
	if req.OAuthScopes != nil {
		updated.OAuthScopes = normalizeScopes(*req.OAuthScopes)
	}
	if req.OAuthPKCEPolicy != nil {
		updated.OAuthPKCEPolicy = strings.TrimSpace(*req.OAuthPKCEPolicy)
	}
	if !req.OAuthAuto && updated.OAuthIssuer != "" && updated.ServerURL != current.ServerURL {
		// A discovered connector moved to another server: its sign-in is read from that one.
		req.OAuthAuto = true
	}
	if !req.OAuthAuto && updated.OAuthIssuer != "" &&
		(updated.OAuthAuthURL != current.OAuthAuthURL || updated.OAuthTokenURL != current.OAuthTokenURL || updated.OAuthClientID != current.OAuthClientID) {
		clearDiscovered(&updated)
		if updated.OAuthClientID != current.OAuthClientID {
			// A client typed in sends its secret in the form; the registered client's method went with it.
			updated.OAuthTokenAuthMethod = ""
		}
	}
	if req.OAuthAuto && updated.AuthMode == models.MCPServerAuthModeOAuth {
		clientID, clientSecret := "", ""
		if req.OAuthClientID != nil {
			clientID = strings.TrimSpace(*req.OAuthClientID)
		}
		if req.OAuthClientSecret.IsSet && req.OAuthClientSecret.Value != nil {
			clientSecret = strings.TrimSpace(*req.OAuthClientSecret.Value)
		}
		secret, ok := h.autoConfigure(w, r, &updated, clientID, clientSecret, current)
		if !ok {
			return
		}
		keepSecret := secret == "" && updated.OAuthClientRegistration == models.MCPOAuthRegistrationManual &&
			updated.OAuthClientID == current.OAuthClientID
		if !keepSecret {
			// The client's secret goes with its client: a new one, or none. The person's own client,
			// unchanged and sent without a secret, keeps the one it has.
			req.OAuthClientSecret = nullableStringField{IsSet: true}
			if secret != "" {
				req.OAuthClientSecret.Value = &secret
			}
		}
	}

	if updated.Name == "" || updated.Description == "" || updated.ServerURL == "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "name, description, and server_url are required", nil)
		return
	}
	// Checked only when the address changes, so a connector saved before this check existed
	// can still be renamed; the client's dial guard refuses non-public addresses regardless.
	if updated.ServerURL != current.ServerURL {
		if err := validateConnectionTestURL(r.Context(), updated.ServerURL, h.config.AllowLocalhostConnections, h.resolveHostIPs); err != nil {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, err.Error(), nil)
			return
		}
	}
	if strings.TrimSpace(updated.AuthMode) == "" {
		updated.AuthMode = models.MCPServerAuthModeHeader
	}
	if updated.AuthMode != models.MCPServerAuthModeHeader && updated.AuthMode != models.MCPServerAuthModeOAuth {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "auth_mode must be 'header' or 'oauth'", nil)
		return
	}
	if updated.AuthMode == models.MCPServerAuthModeOAuth {
		if strings.TrimSpace(updated.OAuthAuthURL) == "" || strings.TrimSpace(updated.OAuthTokenURL) == "" || strings.TrimSpace(updated.OAuthClientID) == "" {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "oauth_auth_url, oauth_token_url, and oauth_client_id are required for oauth mode", nil)
			return
		}
		if strings.TrimSpace(updated.OAuthPKCEPolicy) == "" {
			updated.OAuthPKCEPolicy = models.MCPServerPKCESupported
		}
		if !validPKCEPolicy(updated.OAuthPKCEPolicy) {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "oauth_pkce_policy must be required, supported, or not_supported", nil)
			return
		}
		// Like server_url, checked only when something about them changes.
		if updated.AuthMode != current.AuthMode || updated.OAuthAuthURL != current.OAuthAuthURL || updated.OAuthTokenURL != current.OAuthTokenURL {
			if err := h.validateOAuthURLs(r.Context(), updated.OAuthAuthURL, updated.OAuthTokenURL); err != nil {
				handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, err.Error(), nil)
				return
			}
		}
	}

	authTokenUpdate := models.MCPServerAuthTokenUpdate{}
	oauthSecretUpdate := models.MCPOAuthSecretUpdate{}
	if req.Authentication.IsSet {
		authTokenUpdate.Provided = true
		if req.Authentication.Value == nil {
			authTokenUpdate.Clear = true
		} else {
			authTokenUpdate.Value = *req.Authentication.Value
		}
	}
	if req.OAuthClientSecret.IsSet {
		oauthSecretUpdate.Provided = true
		if req.OAuthClientSecret.Value == nil {
			oauthSecretUpdate.Clear = true
		} else {
			oauthSecretUpdate.Value = strings.TrimSpace(*req.OAuthClientSecret.Value)
		}
	}
	if err := dropSecretsOfOldAddresses(current, &updated, &authTokenUpdate, &oauthSecretUpdate); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, sentence(err.Error()), nil)
		return
	}

	server, err := h.provider.UpdateMCPServer(r.Context(), userID, updated, authTokenUpdate, oauthSecretUpdate, req.RitualIDs)
	if ent.IsNotFound(err) || err == datastore.ErrMCPServerNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "MCP server not found", err)
		return
	}
	if errors.Is(err, datastore.ErrMCPServerMoved) {
		handlerutils.RespondWithError(w, h.logger, http.StatusConflict, handlerutils.CodeNotSet,
			"This connector's address was changed at the same time, so nothing was saved. Load it again, then repeat your change.", nil)
		return
	}
	if errors.Is(err, datastore.ErrInvalidRequestBody) {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid ritual_ids", err)
		return
	}
	if err != nil {
		h.logger.Error("failed to update mcp server", zap.String("user_id", userID.String()), zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to update MCP server", err)
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, server)
}

type startMCPServerOAuthRequest struct {
	RedirectAfter string `json:"redirect_after,omitempty"`
}

type startMCPServerOAuthResponse struct {
	AuthorizationURL string `json:"authorization_url"`
}

type mcpServerOAuthConfigResponse struct {
	RedirectURI string `json:"redirect_uri"`
}

// GetMCPServerOAuthConfig reports the redirect_uri users must register with an
// OAuth provider. It comes from server config, so self-hosted installs show
// their own callback rather than the hosted one.
func (h *Handler) GetMCPServerOAuthConfig(w http.ResponseWriter, r *http.Request) {
	if _, ok := middleware.GetUserIDFromContext(r.Context()); !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}
	if h.oauth == nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "OAuth service unavailable", nil)
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, mcpServerOAuthConfigResponse{RedirectURI: h.oauth.CallbackURL()})
}

func (h *Handler) StartMCPServerOAuth(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}
	if h.oauth == nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "OAuth service unavailable", nil)
		return
	}
	id, ok := parseMCPServerID(w, h.logger, r)
	if !ok {
		return
	}
	var req startMCPServerOAuthRequest
	if err := json.NewDecoder(handlerutils.JSONBody(w, r)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request body", err)
		return
	}
	authURL, err := h.oauth.StartAuth(r.Context(), userID, id, strings.TrimSpace(req.RedirectAfter))
	if errors.Is(err, datastore.ErrMCPServerNotFound) {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "MCP server not found", err)
		return
	}
	if errors.Is(err, datastore.ErrMCPOAuthConnectorNotReady) {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Connector OAuth configuration is incomplete", err)
		return
	}
	if errors.Is(err, mcpoauth.ErrInvalidRedirectAfter) {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "redirect_after must be on an allowed origin", err)
		return
	}
	if err != nil {
		h.logger.Error("failed to start connector oauth", zap.String("user_id", userID.String()), zap.String("mcp_server_id", id.String()), zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to start connector authentication", nil)
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, startMCPServerOAuthResponse{AuthorizationURL: authURL})
}

// signInExpiredMessage is shown for a sign-in that can't be finished any more, or never could.
const signInExpiredMessage = "OAuth session is invalid or expired. Start authentication again."

// HandleMCPServerOAuthCallback is where the provider sends the browser back to. It only passes the
// answer on to the web app's sign-in page, which finishes the sign-in through
// FinishMCPServerOAuth: this request carries no account (mcpoauth.Service.SignInPageURL).
func (h *Handler) HandleMCPServerOAuthCallback(w http.ResponseWriter, r *http.Request) {
	if h.oauth == nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "OAuth service unavailable", nil)
		return
	}
	q := r.URL.Query()
	page, err := h.oauth.SignInPageURL(r.Context(), signInAnswer(q.Get("state"), q.Get("code"), q.Get("iss"), q.Get("error"), q.Get("error_description")))
	if err != nil && !isSignInExpired(err) {
		h.logger.Error("failed to read a connector sign-in", zap.Error(err))
	}
	// The address holds the provider's one-time code.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, page, http.StatusFound)
}

func signInAnswer(state, code, iss, oauthErr, description string) mcpoauth.SignInAnswer {
	return mcpoauth.SignInAnswer{
		State: strings.TrimSpace(state), Code: strings.TrimSpace(code), Iss: strings.TrimSpace(iss),
		Error: strings.TrimSpace(oauthErr), ErrorDescription: strings.TrimSpace(description),
	}
}

func isSignInExpired(err error) bool {
	return errors.Is(err, datastore.ErrMCPOAuthSessionNotFound) ||
		errors.Is(err, datastore.ErrMCPOAuthSessionExpired) ||
		errors.Is(err, datastore.ErrMCPOAuthSessionConsumed)
}

type finishMCPServerOAuthResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	// RedirectURL is where the sign-in was started, with its result in oauth_* query parameters.
	RedirectURL string `json:"redirect_url"`
}

// finishSignInWait covers the sign-in and the tool listing after it (signInListingWait).
const finishSignInWait = mcpoauth.FinishSignInLimit + 10*time.Second

// FinishMCPServerOAuth finishes a connector sign-in for the person who started it, and nobody else.
func (h *Handler) FinishMCPServerOAuth(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}
	if h.oauth == nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "OAuth service unavailable", nil)
		return
	}
	var req mcpoauth.SignInAnswer // as the callback passed it to the page
	if err := json.NewDecoder(handlerutils.JSONBody(w, r)).Decode(&req); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request body", err)
		return
	}
	// Longer than the server's own deadline, so the person gets the answer without asking again.
	handlerutils.RefreshResponseWriteDeadline(w, h.logger, finishSignInWait)
	result, err := h.oauth.FinishSignIn(r.Context(), userID, signInAnswer(req.State, req.Code, req.Iss, req.Error, req.ErrorDescription))
	switch {
	case errors.Is(err, datastore.ErrMCPOAuthSessionOtherUser):
		h.logger.Warn("connector sign-in finished by another user than started it", zap.String("user_id", userID.String()))
		handlerutils.RespondWithError(w, h.logger, http.StatusForbidden, handlerutils.CodeNotSet,
			"This sign-in was started from another account, so nothing was connected. If you started it, sign in to that account here and authenticate the connector again. If you didn't, someone else sent you the link: remove the access you just approved in that service's settings.", nil)
		return
	case errors.Is(err, mcpoauth.ErrSignInUnderWay):
		handlerutils.RespondWithError(w, h.logger, http.StatusConflict, handlerutils.CodeNotSet,
			"This sign-in is still being finished. Wait a few seconds, then try again.", nil)
		return
	case isSignInExpired(err):
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, signInExpiredMessage, nil)
		return
	case err != nil:
		h.logger.Error("failed to finish a connector sign-in", zap.String("user_id", userID.String()), zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to finish connector authentication", nil)
		return
	}
	if result.Success {
		// Authenticate first, then enumerate: the connector's tools are listed now that it can be asked.
		h.listToolsAfterSignInBriefly(r.Context(), userID, result.ConnectorID)
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, finishMCPServerOAuthResponse{
		Success: result.Success, Message: result.Message, RedirectURL: result.RedirectURL,
	})
}

func (h *Handler) DeleteMCPServer(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	id, ok := parseMCPServerID(w, h.logger, r)
	if !ok {
		return
	}

	err := h.provider.DeleteMCPServer(r.Context(), userID, id)
	if ent.IsNotFound(err) || err == datastore.ErrMCPServerNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "MCP server not found", err)
		return
	}
	if err != nil {
		h.logger.Error("failed to delete mcp server", zap.String("user_id", userID.String()), zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to delete MCP server", err)
		return
	}

	handlerutils.RespondWithNoContent(w)
}

func parseMCPServerID(w http.ResponseWriter, logger *zap.Logger, r *http.Request) (uuid.UUID, bool) {
	idStr := mux.Vars(r)["id"]
	id, err := uuid.Parse(idStr)
	if err != nil {
		handlerutils.RespondWithError(w, logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid MCP server ID", err)
		return uuid.Nil, false
	}
	return id, true
}

func validPKCEPolicy(v string) bool {
	switch strings.TrimSpace(v) {
	case models.MCPServerPKCERequired, models.MCPServerPKCESupported, models.MCPServerPKCENotSupported:
		return true
	default:
		return false
	}
}

func normalizeScopes(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			continue
		}
		out = append(out, trimmed)
	}
	return out
}

// validateOAuthURLs checks a connector's OAuth endpoints with the server_url policy. The token
// URL is fetched by the server; the authorization URL is only visited by the browser, but the
// same rule keeps both on https and off internal hosts.
func (h *Handler) validateOAuthURLs(ctx context.Context, authURL, tokenURL string) error {
	if err := validateMCPURL(ctx, "oauth_auth_url", authURL, h.config.AllowLocalhostConnections, h.resolveHostIPs); err != nil {
		return err
	}
	return validateMCPURL(ctx, "oauth_token_url", tokenURL, h.config.AllowLocalhostConnections, h.resolveHostIPs)
}

// validateConnectionTestURL checks server_url; see validateMCPURL.
func validateConnectionTestURL(
	ctx context.Context,
	rawURL string,
	allowLocalhost bool,
	resolveHostIPs func(context.Context, string) ([]net.IPAddr, error),
) error {
	return validateMCPURL(ctx, "server_url", rawURL, allowLocalhost, resolveHostIPs)
}

// validateMCPURL is the early, friendly check on a user-chosen MCP address (field names it in
// errors). It applies the same policy the client enforces at connect time
// (netguard.Control(allowLocalhost)): public addresses, plus loopback when local connections are
// allowed. Plain http is accepted only for loopback. Path is intentionally unrestricted: self-hosted
// MCP servers may expose JSON-RPC under non-root routes.
func validateMCPURL(
	ctx context.Context,
	field, rawURL string,
	allowLocalhost bool,
	resolveHostIPs func(context.Context, string) ([]net.IPAddr, error),
) error {
	if resolveHostIPs == nil {
		resolveHostIPs = net.DefaultResolver.LookupIPAddr
	}
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed == nil {
		return fmt.Errorf("%s must be a valid absolute URL", field)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("%s must use http or https", field)
	}
	host := strings.TrimSpace(parsed.Hostname())
	if host == "" {
		return fmt.Errorf("%s host is required", field)
	}

	ips, err := hostIPs(ctx, host, resolveHostIPs)
	if err != nil {
		return fmt.Errorf("%s host could not be resolved", field)
	}

	allLoopback := true
	for _, ip := range ips {
		switch {
		case ip.IsLoopback():
			if !allowLocalhost {
				return fmt.Errorf("localhost MCP URLs are disabled by server policy")
			}
		case netguard.IsPublicIP(ip):
			allLoopback = false
		default:
			return fmt.Errorf("private network MCP URLs are not allowed")
		}
	}
	if parsed.Scheme != "https" && !allLoopback {
		return fmt.Errorf("%s must use https for non-loopback addresses", field)
	}
	return nil
}

// hostIPs is every address host stands for: both loopbacks for a localhost name, the literal itself
// for an IP, otherwise what it resolves to.
func hostIPs(
	ctx context.Context,
	host string,
	resolveHostIPs func(context.Context, string) ([]net.IPAddr, error),
) ([]net.IP, error) {
	if isLocalhostName(host) {
		return []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}, nil
	}
	if ip := net.ParseIP(host); ip != nil {
		return []net.IP{ip}, nil
	}
	addrs, err := resolveHostIPs(ctx, host)
	if err != nil {
		return nil, err
	}
	ips := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		if a.IP != nil {
			ips = append(ips, a.IP)
		}
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("no addresses for %s", host)
	}
	return ips, nil
}

func isLocalhostName(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	return h == "localhost" || strings.HasSuffix(h, ".localhost")
}

// sameConnection reports whether a connection test reached the saved connector's server the way the
// connector does. A test of values that are only in the form says nothing about the saved ones.
func sameConnection(tested, saved *models.MCPServer) bool {
	savedMode := strings.TrimSpace(saved.AuthMode)
	if savedMode == "" {
		savedMode = models.MCPServerAuthModeHeader
	}
	testedMode := strings.TrimSpace(tested.AuthMode)
	if testedMode == "" {
		testedMode = models.MCPServerAuthModeHeader
	}
	sameToken := testedMode == models.MCPServerAuthModeOAuth || tested.AuthToken == strings.TrimSpace(saved.AuthToken)
	return testedMode == savedMode && sameToken && sameMCPResource(tested.ServerURL, saved.ServerURL) &&
		slices.Equal(tested.CustomHeaders, saved.CustomHeaders)
}

// sameMCPResource reports whether a and b are the same MCP server once canonicalised
// (mcpoauth.CanonicalResource), so a token issued for one may be sent to the other.
func sameMCPResource(a, b string) bool {
	ca, errA := mcpoauth.CanonicalResource(a)
	cb, errB := mcpoauth.CanonicalResource(b)
	return errA == nil && errB == nil && ca == cb
}
