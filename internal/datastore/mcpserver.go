package datastore

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	entchatmcptoolstate "github.com/theimaginaryfoundation/what-iff/ent/chatmcptoolstate"
	entoauth "github.com/theimaginaryfoundation/what-iff/ent/mcpoauthsession"
	entmcp "github.com/theimaginaryfoundation/what-iff/ent/mcpserver"
	"github.com/theimaginaryfoundation/what-iff/ent/ritual"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

func (d *Datastore) toMCPServerModel(e *ent.MCPServer) *models.MCPServer {
	if e == nil {
		return nil
	}

	userID := uuid.Nil
	if e.Edges.Owner != nil {
		userID = e.Edges.Owner.ID
	}

	decryptedToken := ""
	errorMessage := ""
	if strings.TrimSpace(e.AuthToken) != "" {
		token, err := d.decryptTokenForRead(e.AuthToken)
		if err != nil {
			// Never return ciphertext as a usable auth token.
			decryptedToken = ""
			errorMessage = "Authentication token decryption failed. Please re-enter and save the token."
			if d.logger != nil {
				d.logger.Error("failed to decrypt mcp auth token",
					zap.String("mcp_server_id", e.ID.String()),
					zap.Error(err))
			}
		} else {
			decryptedToken = token
		}
	}
	customHeaders, headersOK := d.decryptCustomHeaders(e.ID.String(), e.CustomHeaders)
	if !headersOK && errorMessage == "" {
		errorMessage = "A custom header could not be decrypted. Please re-enter it and save."
	}
	decryptedOAuthClientSecret := ""
	if strings.TrimSpace(e.OauthClientSecret) != "" {
		secret, err := d.decryptTokenForRead(e.OauthClientSecret)
		if err != nil {
			if errorMessage == "" {
				errorMessage = "OAuth client secret decryption failed. Please re-enter and save credentials."
			}
			if d.logger != nil {
				d.logger.Error("failed to decrypt mcp oauth client secret",
					zap.String("mcp_server_id", e.ID.String()),
					zap.Error(err))
			}
		} else {
			decryptedOAuthClientSecret = secret
		}
	}
	decryptedOAuthAccessToken := ""
	if strings.TrimSpace(e.OauthAccessToken) != "" {
		token, err := d.decryptTokenForRead(e.OauthAccessToken)
		if err != nil {
			if errorMessage == "" {
				errorMessage = "OAuth access token decryption failed. Please reauthenticate connector."
			}
			if d.logger != nil {
				d.logger.Error("failed to decrypt mcp oauth access token",
					zap.String("mcp_server_id", e.ID.String()),
					zap.Error(err))
			}
		} else {
			decryptedOAuthAccessToken = token
		}
	}
	decryptedOAuthRefreshToken := ""
	if strings.TrimSpace(e.OauthRefreshToken) != "" {
		token, err := d.decryptTokenForRead(e.OauthRefreshToken)
		if err != nil {
			if errorMessage == "" {
				errorMessage = "OAuth refresh token decryption failed. Please reauthenticate connector."
			}
			if d.logger != nil {
				d.logger.Error("failed to decrypt mcp oauth refresh token",
					zap.String("mcp_server_id", e.ID.String()),
					zap.Error(err))
			}
		} else {
			decryptedOAuthRefreshToken = token
		}
	}

	m := &models.MCPServer{
		SavedFor:                   connectorAddresses(e),
		ID:                         e.ID,
		UserID:                     userID,
		Name:                       e.Name,
		Description:                e.Description,
		ServerURL:                  e.ServerURL,
		AuthMode:                   strings.TrimSpace(e.AuthMode),
		AuthToken:                  decryptedToken,
		OAuthAuthURL:               strings.TrimSpace(e.OauthAuthURL),
		OAuthTokenURL:              strings.TrimSpace(e.OauthTokenURL),
		OAuthClientID:              strings.TrimSpace(e.OauthClientID),
		OAuthClientSecret:          decryptedOAuthClientSecret,
		OAuthScopes:                e.OauthScopes,
		OAuthSignInScopes:          e.OauthSigninScopes,
		OAuthPKCEPolicy:            strings.TrimSpace(e.OauthPkcePolicy),
		OAuthResource:              e.OauthResource,
		OAuthIssuer:                e.OauthIssuer,
		OAuthIssParamSupported:     e.OauthIssParamSupported,
		OAuthClientRegistration:    e.OauthClientRegistration,
		OAuthTokenAuthMethod:       e.OauthTokenAuthMethod,
		OAuthAccessToken:           decryptedOAuthAccessToken,
		OAuthRefreshToken:          decryptedOAuthRefreshToken,
		OAuthAccessTokenExpiresAt:  e.OauthAccessTokenExpiresAt,
		OAuthRefreshTokenExpiresAt: e.OauthRefreshTokenExpiresAt,
		OAuthAuthenticatedAt:       e.OauthAuthenticatedAt,
		OAuthLastRefreshAt:         e.OauthLastRefreshAt,
		OAuthRefreshFailCount:      e.OauthRefreshFailCount,
		OAuthRefreshRetries:        e.OauthRefreshRetries,
		OAuthRefreshRetryAt:        e.OauthRefreshRetryAt,
		OAuthHasAccessToken:        strings.TrimSpace(e.OauthAccessToken) != "",
		OAuthHasRefreshToken:       strings.TrimSpace(e.OauthRefreshToken) != "",
		Status:                     strings.TrimSpace(e.Status),
		StatusReason:               strings.TrimSpace(e.StatusReason),
		ErrorMessage:               errorMessage,
		DefaultEnabled:             e.DefaultEnabled,
		AgentCanEnable:             e.AgentCanEnable,
		FixedArguments:             e.FixedArguments,
		UnattendedWrites:           e.UnattendedWrites,
		ViewsDisabled:              e.ViewsDisabled,
		CustomHeaders:              customHeaders,
		CustomHeaderNames:          models.MCPCustomHeaderNames(customHeaders),
		LastCheckedAt:              e.LastCheckedAt,
		LastHealthyAt:              e.LastHealthyAt,
		ToolCount:                  e.ToolCount,
		CreatedAt:                  e.CreatedAt,
		UpdatedAt:                  e.UpdatedAt,
	}
	if m.Status == "" {
		m.Status = models.MCPServerStatusActive
	}
	if m.AuthMode == "" {
		m.AuthMode = models.MCPServerAuthModeHeader
	}
	if m.OAuthPKCEPolicy == "" {
		m.OAuthPKCEPolicy = models.MCPServerPKCESupported
	}
	if len(e.Edges.Rituals) > 0 {
		m.RitualIDs = make([]uuid.UUID, len(e.Edges.Rituals))
		for i, r := range e.Edges.Rituals {
			m.RitualIDs[i] = r.ID
		}
	}
	return m
}

func (d *Datastore) CreateMCPServer(ctx context.Context, userID uuid.UUID, server models.MCPServer) (*models.MCPServer, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error("failed to start transaction", zap.Error(err))
		return nil, err
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	userExists, err := tx.User.Query().Where(user.ID(userID)).Exist(ctx)
	if err != nil {
		d.logger.Error("failed to query user", zap.Error(err))
		tx.Rollback()
		return nil, err
	}
	if !userExists {
		tx.Rollback()
		return nil, ErrUnauthorized
	}

	create := tx.MCPServer.Create().
		SetName(server.Name).
		SetDescription(server.Description).
		SetServerURL(server.ServerURL).
		SetAuthMode(strings.TrimSpace(server.AuthMode)).
		SetStatus(models.MCPServerStatusActive).
		SetDefaultEnabled(server.DefaultEnabled).
		SetAgentCanEnable(server.AgentCanEnable).
		SetOwnerID(userID)

	if len(server.FixedArguments) > 0 {
		create.SetFixedArguments(server.FixedArguments)
	}
	if err := d.setConnectorSettings(create.Mutation(), &server); err != nil {
		tx.Rollback()
		return nil, err
	}

	if strings.TrimSpace(server.AuthMode) == "" {
		create.SetAuthMode(models.MCPServerAuthModeHeader)
	}

	if strings.TrimSpace(server.AuthToken) != "" {
		encryptedToken, err := d.encryptTokenForWrite(server.AuthToken)
		if err != nil {
			d.logger.Error("failed to encrypt mcp auth token", zap.Error(err))
			tx.Rollback()
			return nil, err
		}
		create.SetAuthToken(encryptedToken)
	}
	if s := strings.TrimSpace(server.OAuthAuthURL); s != "" {
		create.SetOauthAuthURL(s)
	}
	if s := strings.TrimSpace(server.OAuthTokenURL); s != "" {
		create.SetOauthTokenURL(s)
	}
	if s := strings.TrimSpace(server.OAuthClientID); s != "" {
		create.SetOauthClientID(s)
	}
	if len(server.OAuthScopes) > 0 {
		create.SetOauthScopes(server.OAuthScopes)
	}
	if s := strings.TrimSpace(server.OAuthPKCEPolicy); s != "" {
		create.SetOauthPkcePolicy(s)
	}
	create.SetOauthResource(strings.TrimSpace(server.OAuthResource)).
		SetOauthIssuer(strings.TrimSpace(server.OAuthIssuer)).
		SetOauthIssParamSupported(server.OAuthIssParamSupported).
		SetOauthClientRegistration(strings.TrimSpace(server.OAuthClientRegistration)).
		SetOauthTokenAuthMethod(strings.TrimSpace(server.OAuthTokenAuthMethod))
	if s := strings.TrimSpace(server.OAuthClientSecret); s != "" {
		encryptedSecret, err := d.encryptTokenForWrite(s)
		if err != nil {
			d.logger.Error("failed to encrypt mcp oauth client secret", zap.Error(err))
			tx.Rollback()
			return nil, err
		}
		create.SetOauthClientSecret(encryptedSecret)
	}

	entServer, err := create.Save(ctx)
	if err != nil {
		d.logger.Error("failed to create mcp server", zap.Error(err))
		tx.Rollback()
		return nil, err
	}

	entServer, err = tx.MCPServer.Query().
		Where(entmcp.ID(entServer.ID)).
		WithOwner().
		WithRituals().
		Only(ctx)
	if err != nil {
		d.logger.Error("failed to load mcp server owner", zap.Error(err))
		tx.Rollback()
		return nil, err
	}

	model := d.toMCPServerModel(entServer)
	if model != nil && strings.TrimSpace(model.ErrorMessage) != "" {
		d.logger.Error("mcp server create failed token verification",
			zap.String("mcp_server_id", entServer.ID.String()),
			zap.String("error_message", model.ErrorMessage))
		tx.Rollback()
		return nil, fmt.Errorf("failed to verify mcp server token after create: %w", ErrInternalDatastore)
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error("failed to commit transaction", zap.Error(err))
		return nil, err
	}
	return model, nil
}

func (d *Datastore) GetMCPServer(ctx context.Context, userID, id uuid.UUID) (*models.MCPServer, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error("failed to start transaction", zap.Error(err))
		return nil, err
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	entServer, err := tx.MCPServer.Query().
		Where(
			entmcp.ID(id),
			entmcp.HasOwnerWith(user.ID(userID)),
		).
		WithOwner().
		WithRituals().
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			tx.Rollback()
			return nil, ErrMCPServerNotFound
		}
		d.logger.Error("failed to get mcp server", zap.Error(err))
		tx.Rollback()
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error("failed to commit transaction", zap.Error(err))
		return nil, err
	}
	return d.toMCPServerModel(entServer), nil
}

func (d *Datastore) ListMCPServers(ctx context.Context, userID uuid.UUID, pageNum, pageSize int, filters models.MCPServerFilters) (*models.PaginatedResponse, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error("failed to start transaction", zap.Error(err))
		return nil, err
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	query := tx.MCPServer.Query().
		Where(entmcp.HasOwnerWith(user.ID(userID))).
		WithOwner().
		WithRituals()

	if filters.Query != nil && strings.TrimSpace(*filters.Query) != "" {
		q := strings.TrimSpace(*filters.Query)
		query = query.Where(entmcp.Or(
			entmcp.NameContainsFold(q),
			entmcp.DescriptionContainsFold(q),
		))
	}

	totalCount, err := query.Count(ctx)
	if err != nil {
		d.logger.Error("failed to count mcp servers", zap.Error(err))
		tx.Rollback()
		return nil, err
	}

	if pageNum < 1 {
		pageNum = 1
	}
	if pageSize < 1 {
		pageSize = 10
	}

	offset := (pageNum - 1) * pageSize
	servers, err := query.
		Offset(offset).
		Limit(pageSize).
		Order(ent.Desc(entmcp.FieldCreatedAt)).
		All(ctx)
	if err != nil {
		d.logger.Error("failed to list mcp servers", zap.Error(err))
		tx.Rollback()
		return nil, err
	}

	results := make([]any, len(servers))
	for i := range servers {
		results[i] = d.toMCPServerModel(servers[i])
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error("failed to commit transaction", zap.Error(err))
		return nil, err
	}
	return &models.PaginatedResponse{
		Results:    results,
		TotalCount: totalCount,
		Page:       pageNum,
	}, nil
}

func (d *Datastore) validateUserOwnsRitualIDs(ctx context.Context, tx *ent.Tx, userID uuid.UUID, ritualIDs []uuid.UUID) error {
	if len(ritualIDs) == 0 {
		return nil
	}
	seen := make(map[uuid.UUID]struct{}, len(ritualIDs))
	unique := make([]uuid.UUID, 0, len(ritualIDs))
	for _, id := range ritualIDs {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	n, err := tx.Ritual.Query().
		Where(
			ritual.IDIn(unique...),
			ritual.HasOwnerWith(user.ID(userID)),
		).
		Count(ctx)
	if err != nil {
		return err
	}
	if n != len(unique) {
		return ErrInvalidRequestBody
	}
	return nil
}

func (d *Datastore) validateUserOwnsMCPServerIDs(ctx context.Context, tx *ent.Tx, userID uuid.UUID, mcpServerIDs []uuid.UUID) error {
	if len(mcpServerIDs) == 0 {
		return nil
	}
	seen := make(map[uuid.UUID]struct{}, len(mcpServerIDs))
	unique := make([]uuid.UUID, 0, len(mcpServerIDs))
	for _, id := range mcpServerIDs {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	n, err := tx.MCPServer.Query().
		Where(
			entmcp.IDIn(unique...),
			entmcp.HasOwnerWith(user.ID(userID)),
		).
		Count(ctx)
	if err != nil {
		return err
	}
	if n != len(unique) {
		return ErrInvalidRequestBody
	}
	return nil
}

// UpdateMCPServer updates user-editable MCP server configuration owned by the user.
// Runtime health/token state is intentionally excluded; use UpdateMCPServerRuntimeState
// and OAuth token-specific methods for those fields.
// Auth token update semantics are controlled via authTokenUpdate.
// ritualIDsUpdate: nil means do not change ritual links; non-nil replaces the set (empty clears).
// server is an edited copy of what the store returned. ErrMCPServerMoved refuses one read before the
// connector got another address.
func (d *Datastore) UpdateMCPServer(ctx context.Context, userID uuid.UUID, server models.MCPServer, authTokenUpdate models.MCPServerAuthTokenUpdate, oauthSecretUpdate models.MCPOAuthSecretUpdate, ritualIDsUpdate *[]uuid.UUID) (*models.MCPServer, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error("failed to start transaction", zap.Error(err))
		return nil, err
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	current, err := tx.MCPServer.Query().
		Where(
			entmcp.ID(server.ID),
			entmcp.HasOwnerWith(user.ID(userID)),
		).
		Modify(lockRowForUpdate). // tokens saved meanwhile would belong to the connector as it was
		Only(ctx)
	if ent.IsNotFound(err) {
		tx.Rollback()
		return nil, ErrMCPServerNotFound
	}
	if err != nil {
		d.logger.Error("failed to query mcp server", zap.Error(err))
		tx.Rollback()
		return nil, err
	}
	if connectorAddresses(current) != server.SavedFor {
		// Every column is written from the copy, but the secrets it leaves alone are the row's: they
		// were saved for the address the connector has now, not for the one in the copy.
		tx.Rollback()
		return nil, ErrMCPServerMoved
	}

	update := tx.MCPServer.UpdateOneID(server.ID).
		SetName(server.Name).
		SetDescription(server.Description).
		SetServerURL(server.ServerURL).
		SetAuthMode(strings.TrimSpace(server.AuthMode)).
		SetOauthAuthURL(strings.TrimSpace(server.OAuthAuthURL)).
		SetOauthTokenURL(strings.TrimSpace(server.OAuthTokenURL)).
		SetOauthClientID(strings.TrimSpace(server.OAuthClientID)).
		SetOauthScopes(server.OAuthScopes).
		SetOauthPkcePolicy(strings.TrimSpace(server.OAuthPKCEPolicy)).
		SetOauthResource(strings.TrimSpace(server.OAuthResource)).
		SetOauthIssuer(strings.TrimSpace(server.OAuthIssuer)).
		SetOauthIssParamSupported(server.OAuthIssParamSupported).
		SetOauthClientRegistration(strings.TrimSpace(server.OAuthClientRegistration)).
		SetOauthTokenAuthMethod(strings.TrimSpace(server.OAuthTokenAuthMethod)).
		SetDefaultEnabled(server.DefaultEnabled).
		SetAgentCanEnable(server.AgentCanEnable)

	if len(server.FixedArguments) > 0 {
		update.SetFixedArguments(server.FixedArguments)
	} else {
		update.ClearFixedArguments()
	}
	if err := d.setConnectorSettings(update.Mutation(), &server); err != nil {
		tx.Rollback()
		return nil, err
	}
	if strings.TrimSpace(server.AuthMode) == "" {
		update.SetAuthMode(models.MCPServerAuthModeHeader)
	}
	if strings.TrimSpace(server.OAuthPKCEPolicy) == "" {
		update.SetOauthPkcePolicy(models.MCPServerPKCESupported)
	}
	if oauthClientChanged(current, server) {
		// Tokens belong to one client at one authorization server: another client, or another
		// server's tokens, must not be sent on (MCP authorization, client registration). The
		// connector authenticates again.
		update.ClearOauthAccessToken().ClearOauthRefreshToken().
			ClearOauthAccessTokenExpiresAt().ClearOauthRefreshTokenExpiresAt().
			ClearOauthAuthenticatedAt().SetOauthRefreshFailCount(0).
			SetOauthRefreshRetries(0).ClearOauthRefreshRetryAt()
		// So does a sign-in under way: its answer is not for the new client or server. Its session is
		// deleted, as one marked consumed is one whose tokens may still arrive.
		if _, err := tx.MCPOAuthSession.Delete().
			Where(entoauth.HasMcpServerWith(entmcp.ID(server.ID)), entoauth.ConsumedAtIsNil()).
			Exec(ctx); err != nil {
			d.logger.Error("failed to end a sign-in of a changed mcp server", zap.Error(err))
			tx.Rollback()
			return nil, err
		}
	}
	if current.Status == models.MCPServerStatusInvalid && d.connectionChanged(current, server, authTokenUpdate, oauthSecretUpdate) {
		// The old way to connect was refused for good, which says nothing about the new one. An
		// invalid connector is never tried again by itself, so without this the correction has no
		// effect.
		update.SetStatus(models.MCPServerStatusActive).SetStatusReason("")
	}

	if authTokenUpdate.Provided {
		if authTokenUpdate.Clear {
			update.ClearAuthToken()
		} else if token := strings.TrimSpace(authTokenUpdate.Value); token != "" {
			encryptedToken, err := d.encryptTokenForWrite(token)
			if err != nil {
				d.logger.Error("failed to encrypt mcp auth token for update", zap.Error(err))
				tx.Rollback()
				return nil, err
			}
			update.SetAuthToken(encryptedToken)
		}
	}
	if oauthSecretUpdate.Provided {
		if oauthSecretUpdate.Clear {
			update.ClearOauthClientSecret()
		} else if secret := strings.TrimSpace(oauthSecretUpdate.Value); secret != "" {
			encryptedSecret, err := d.encryptTokenForWrite(secret)
			if err != nil {
				d.logger.Error("failed to encrypt mcp oauth client secret for update", zap.Error(err))
				tx.Rollback()
				return nil, err
			}
			update.SetOauthClientSecret(encryptedSecret)
		}
	}
	entServer, err := update.Save(ctx)
	if err != nil {
		d.logger.Error("failed to update mcp server", zap.Error(err))
		tx.Rollback()
		return nil, err
	}

	if ritualIDsUpdate != nil {
		if err := d.validateUserOwnsRitualIDs(ctx, tx, userID, *ritualIDsUpdate); err != nil {
			tx.Rollback()
			return nil, err
		}
		edgeUpd := tx.MCPServer.UpdateOneID(entServer.ID).ClearRituals()
		if len(*ritualIDsUpdate) > 0 {
			edgeUpd = edgeUpd.AddRitualIDs((*ritualIDsUpdate)...)
		}
		if _, err := edgeUpd.Save(ctx); err != nil {
			d.logger.Error("failed to update mcp server ritual edges", zap.Error(err))
			tx.Rollback()
			return nil, err
		}
	}

	entServer, err = tx.MCPServer.Query().
		Where(entmcp.ID(entServer.ID)).
		WithOwner().
		WithRituals().
		Only(ctx)
	if err != nil {
		d.logger.Error("failed to load mcp server owner", zap.Error(err))
		tx.Rollback()
		return nil, err
	}

	model := d.toMCPServerModel(entServer)
	if model != nil && strings.TrimSpace(model.ErrorMessage) != "" {
		d.logger.Error("mcp server update failed token verification",
			zap.String("mcp_server_id", entServer.ID.String()),
			zap.String("error_message", model.ErrorMessage))
		tx.Rollback()
		return nil, fmt.Errorf("failed to verify mcp server token after update: %w", ErrInternalDatastore)
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error("failed to commit transaction", zap.Error(err))
		return nil, err
	}
	return model, nil
}

func (d *Datastore) DeleteMCPServer(ctx context.Context, userID, id uuid.UUID) error {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error("failed to start transaction", zap.Error(err))
		return err
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	exists, err := tx.MCPServer.Query().
		Where(
			entmcp.ID(id),
			entmcp.HasOwnerWith(user.ID(userID)),
		).
		Exist(ctx)
	if err != nil {
		d.logger.Error("failed to query mcp server", zap.Error(err))
		tx.Rollback()
		return err
	}
	if !exists {
		tx.Rollback()
		return ErrMCPServerNotFound
	}

	if err := tx.MCPServer.DeleteOneID(id).Exec(ctx); err != nil {
		d.logger.Error("failed to delete mcp server", zap.Error(err))
		tx.Rollback()
		return err
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error("failed to commit transaction", zap.Error(err))
		return err
	}
	return nil
}

func (d *Datastore) ListDefaultEnabledMCPServers(ctx context.Context, userID uuid.UUID) ([]*models.MCPServer, error) {
	servers, err := d.dbClient.MCPServer.Query().
		Where(
			entmcp.HasOwnerWith(user.ID(userID)),
			entmcp.DefaultEnabledEQ(true),
		).
		WithOwner().
		Order(ent.Desc(entmcp.FieldCreatedAt)).
		All(ctx)
	if err != nil {
		d.logger.Error("failed to list default-enabled mcp servers", zap.Error(err))
		return nil, err
	}

	out := make([]*models.MCPServer, 0, len(servers))
	for _, srv := range servers {
		out = append(out, d.toMCPServerModel(srv))
	}
	return out, nil
}

func (d *Datastore) ListChatMCPServers(ctx context.Context, userID, chatID uuid.UUID) ([]*models.MCPServer, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error("failed to start transaction", zap.Error(err))
		return nil, err
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	chatExists, err := tx.Chat.Query().
		Where(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))).
		Exist(ctx)
	if err != nil {
		d.logger.Error("failed to query chat", zap.Error(err))
		tx.Rollback()
		return nil, err
	}
	if !chatExists {
		tx.Rollback()
		return nil, ErrChatNotFound
	}

	servers, err := tx.MCPServer.Query().
		Where(
			entmcp.HasOwnerWith(user.ID(userID)),
			entmcp.HasChatsWith(entchat.ID(chatID)),
		).
		WithOwner().
		Order(ent.Desc(entmcp.FieldCreatedAt)).
		All(ctx)
	if err != nil {
		d.logger.Error("failed to list chat mcp servers", zap.Error(err))
		tx.Rollback()
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error("failed to commit transaction", zap.Error(err))
		return nil, err
	}

	out := make([]*models.MCPServer, 0, len(servers))
	for _, srv := range servers {
		out = append(out, d.toMCPServerModel(srv))
	}
	return out, nil
}

func (d *Datastore) ListRitualMCPServers(ctx context.Context, userID uuid.UUID, ritualIDs []uuid.UUID) ([]*models.MCPServer, error) {
	if len(ritualIDs) == 0 {
		return []*models.MCPServer{}, nil
	}

	servers, err := d.dbClient.MCPServer.Query().
		Where(
			entmcp.HasOwnerWith(user.ID(userID)),
			entmcp.HasRitualsWith(ritual.IDIn(ritualIDs...)),
		).
		WithOwner().
		All(ctx)
	if err != nil {
		d.logger.Error("failed to list ritual mcp servers", zap.Error(err))
		return nil, err
	}

	out := make([]*models.MCPServer, 0, len(servers))
	for _, srv := range servers {
		out = append(out, d.toMCPServerModel(srv))
	}
	return out, nil
}

func (d *Datastore) ListAvailableChatMCPServers(ctx context.Context, userID, chatID uuid.UUID, pageNum, pageSize int, filters models.MCPServerFilters) (*models.PaginatedResponse, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error("failed to start transaction", zap.Error(err))
		return nil, err
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	chatExists, err := tx.Chat.Query().
		Where(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))).
		Exist(ctx)
	if err != nil {
		d.logger.Error("failed to query chat", zap.Error(err))
		tx.Rollback()
		return nil, err
	}
	if !chatExists {
		tx.Rollback()
		return nil, ErrChatNotFound
	}

	query := tx.MCPServer.Query().
		Where(
			entmcp.HasOwnerWith(user.ID(userID)),
			entmcp.Not(entmcp.HasChatsWith(entchat.ID(chatID))),
		).
		WithOwner()

	if filters.Query != nil && strings.TrimSpace(*filters.Query) != "" {
		q := strings.TrimSpace(*filters.Query)
		query = query.Where(entmcp.Or(
			entmcp.NameContainsFold(q),
			entmcp.DescriptionContainsFold(q),
		))
	}

	totalCount, err := query.Count(ctx)
	if err != nil {
		d.logger.Error("failed to count available chat mcp servers", zap.Error(err))
		tx.Rollback()
		return nil, err
	}

	if pageNum < 1 {
		pageNum = 1
	}
	if pageSize < 1 {
		pageSize = 10
	}

	offset := (pageNum - 1) * pageSize
	servers, err := query.
		Offset(offset).
		Limit(pageSize).
		Order(ent.Desc(entmcp.FieldCreatedAt)).
		All(ctx)
	if err != nil {
		d.logger.Error("failed to list available chat mcp servers", zap.Error(err))
		tx.Rollback()
		return nil, err
	}

	results := make([]any, len(servers))
	for i := range servers {
		results[i] = d.toMCPServerModel(servers[i])
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error("failed to commit transaction", zap.Error(err))
		return nil, err
	}
	return &models.PaginatedResponse{
		Results:    results,
		TotalCount: totalCount,
		Page:       pageNum,
	}, nil
}

func (d *Datastore) encryptTokenForWrite(plaintext string) (string, error) {
	if strings.TrimSpace(plaintext) == "" {
		return "", nil
	}
	if d.tokenCrypto == nil {
		if d.logger != nil {
			d.logger.Error("token crypto is not configured during mcp token encryption",
				zap.String("required_env_var", TokenEncryptionSecretEnvVar),
				zap.Error(errTokenEncryptionSecretNotConfigured))
		}
		return "", errTokenEncryptionSecretNotConfigured
	}
	return d.tokenCrypto.Encrypt(plaintext)
}

func (d *Datastore) decryptTokenForRead(ciphertext string) (string, error) {
	if strings.TrimSpace(ciphertext) == "" {
		return "", nil
	}
	if d.tokenCrypto == nil {
		if d.logger != nil {
			d.logger.Error("token crypto is not configured during mcp token decryption",
				zap.String("required_env_var", TokenEncryptionSecretEnvVar),
				zap.Error(errTokenEncryptionSecretNotConfigured))
		}
		return "", errTokenEncryptionSecretNotConfigured
	}
	return d.tokenCrypto.Decrypt(ciphertext)
}

func (d *Datastore) AddMCPServerToChat(ctx context.Context, userID, chatID, mcpServerID uuid.UUID) error {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error("failed to start transaction", zap.Error(err))
		return err
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	chatExists, err := tx.Chat.Query().
		Where(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))).
		Exist(ctx)
	if err != nil {
		d.logger.Error("failed to query chat", zap.Error(err))
		tx.Rollback()
		return err
	}
	if !chatExists {
		tx.Rollback()
		return ErrChatNotFound
	}

	serverExists, err := tx.MCPServer.Query().
		Where(entmcp.ID(mcpServerID), entmcp.HasOwnerWith(user.ID(userID))).
		Exist(ctx)
	if err != nil {
		d.logger.Error("failed to query mcp server", zap.Error(err))
		tx.Rollback()
		return err
	}
	if !serverExists {
		tx.Rollback()
		return ErrMCPServerNotFound
	}

	if _, err := tx.Chat.UpdateOneID(chatID).AddMcpServerIDs(mcpServerID).Save(ctx); err != nil {
		d.logger.Error("failed to add mcp server to chat", zap.Error(err))
		tx.Rollback()
		return err
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error("failed to commit transaction", zap.Error(err))
		return err
	}
	return nil
}

func (d *Datastore) RemoveMCPServerFromChat(ctx context.Context, userID, chatID, mcpServerID uuid.UUID) error {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error("failed to start transaction", zap.Error(err))
		return err
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	chatExists, err := tx.Chat.Query().
		Where(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))).
		Exist(ctx)
	if err != nil {
		d.logger.Error("failed to query chat", zap.Error(err))
		tx.Rollback()
		return err
	}
	if !chatExists {
		tx.Rollback()
		return ErrChatNotFound
	}

	serverExists, err := tx.MCPServer.Query().
		Where(entmcp.ID(mcpServerID), entmcp.HasOwnerWith(user.ID(userID))).
		Exist(ctx)
	if err != nil {
		d.logger.Error("failed to query mcp server", zap.Error(err))
		tx.Rollback()
		return err
	}
	if !serverExists {
		tx.Rollback()
		return ErrMCPServerNotFound
	}

	if _, err := tx.Chat.UpdateOneID(chatID).RemoveMcpServerIDs(mcpServerID).Save(ctx); err != nil {
		d.logger.Error("failed to remove mcp server from chat", zap.Error(err))
		tx.Rollback()
		return err
	}
	if _, err := tx.ChatMCPToolState.Delete().
		Where(
			entchatmcptoolstate.ChatIDEQ(chatID),
			entchatmcptoolstate.McpServerIDEQ(mcpServerID),
		).
		Exec(ctx); err != nil {
		d.logger.Error("failed to clear chat mcp tool state", zap.Error(err))
		tx.Rollback()
		return err
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error("failed to commit transaction", zap.Error(err))
		return err
	}
	return nil
}

// ListChatMCPLoadedTools returns loaded MCP full tool names grouped by connector for one chat.
func (d *Datastore) ListChatMCPLoadedTools(ctx context.Context, userID, chatID uuid.UUID) (map[uuid.UUID][]string, error) {
	rows, err := d.listChatToolStateRows(ctx, userID, chatID)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID][]string, len(rows))
	for _, row := range rows {
		if row == nil || row.McpServerID == builtinToolStateKey {
			continue
		}
		tools := normalizeLoadedMCPToolNames(row.LoadedTools)
		if len(tools) == 0 {
			continue
		}
		out[row.McpServerID] = tools
	}
	return out, nil
}

// builtinToolStateKey is the mcp_server_id of the chat_mcp_tool_states row holding a chat's loaded
// built-in tools: the loadable native tools (web search, image generation, sub-agents, jobs) keep
// their per-chat loaded state alongside the MCP connectors' (#305). No connector has the nil ID.
var builtinToolStateKey = uuid.Nil

// ListChatLoadedBuiltinTools returns the built-in tool names loaded in one chat.
func (d *Datastore) ListChatLoadedBuiltinTools(ctx context.Context, userID, chatID uuid.UUID) ([]string, error) {
	rows, err := d.listChatToolStateRows(ctx, userID, chatID)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row != nil && row.McpServerID == builtinToolStateKey {
			return normalizeLoadedBuiltinToolNames(row.LoadedTools), nil
		}
	}
	return nil, nil
}

// SetChatLoadedBuiltinTools replaces the built-in tool names loaded in one chat. An empty list
// clears them.
func (d *Datastore) SetChatLoadedBuiltinTools(ctx context.Context, userID, chatID uuid.UUID, names []string) error {
	return d.setChatToolStateRow(ctx, userID, chatID, builtinToolStateKey, normalizeLoadedBuiltinToolNames(names))
}

// listChatToolStateRows returns every loaded-tool row of a chat the user owns: one per MCP
// connector, plus the built-in tools' row.
func (d *Datastore) listChatToolStateRows(ctx context.Context, userID, chatID uuid.UUID) ([]*ent.ChatMCPToolState, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error("failed to start transaction", zap.Error(err))
		return nil, err
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	chatExists, err := tx.Chat.Query().
		Where(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))).
		Exist(ctx)
	if err != nil {
		tx.Rollback()
		return nil, err
	}
	if !chatExists {
		tx.Rollback()
		return nil, ErrChatNotFound
	}

	rows, err := tx.ChatMCPToolState.Query().
		Where(entchatmcptoolstate.ChatIDEQ(chatID)).
		All(ctx)
	if err != nil {
		tx.Rollback()
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return rows, nil
}

// SetChatMCPLoadedTools replaces the loaded MCP tool set for one chat+connector. The connector
// only has to belong to the user: it may be attached to the chat or reach it through a skill, and
// the agent decides which connectors are in scope for a turn.
func (d *Datastore) SetChatMCPLoadedTools(ctx context.Context, userID, chatID, mcpServerID uuid.UUID, fullToolNames []string) error {
	if mcpServerID == builtinToolStateKey {
		return ErrMCPServerNotFound
	}
	return d.setChatToolStateRow(ctx, userID, chatID, mcpServerID, normalizeLoadedMCPToolNames(fullToolNames))
}

// setChatToolStateRow replaces one loaded-tool row of a chat the user owns: an MCP connector's
// (which must belong to the user too) or, for builtinToolStateKey, the built-in tools'. tools is
// already normalized; empty deletes the row.
func (d *Datastore) setChatToolStateRow(ctx context.Context, userID, chatID, mcpServerID uuid.UUID, tools []string) error {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error("failed to start transaction", zap.Error(err))
		return err
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	chatExists, err := tx.Chat.Query().
		Where(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))).
		Exist(ctx)
	if err != nil {
		tx.Rollback()
		return err
	}
	if !chatExists {
		tx.Rollback()
		return ErrChatNotFound
	}

	if mcpServerID != builtinToolStateKey {
		serverOwned, err := tx.MCPServer.Query().
			Where(
				entmcp.ID(mcpServerID),
				entmcp.HasOwnerWith(user.ID(userID)),
			).
			Exist(ctx)
		if err != nil {
			tx.Rollback()
			return err
		}
		if !serverOwned {
			tx.Rollback()
			return ErrMCPServerNotFound
		}
	}

	if len(tools) == 0 {
		if _, err := tx.ChatMCPToolState.Delete().
			Where(
				entchatmcptoolstate.ChatIDEQ(chatID),
				entchatmcptoolstate.McpServerIDEQ(mcpServerID),
			).
			Exec(ctx); err != nil {
			tx.Rollback()
			return err
		}
	} else {
		existing, err := tx.ChatMCPToolState.Query().
			Where(
				entchatmcptoolstate.ChatIDEQ(chatID),
				entchatmcptoolstate.McpServerIDEQ(mcpServerID),
			).
			Only(ctx)
		if err != nil && !ent.IsNotFound(err) {
			tx.Rollback()
			return err
		}
		if ent.IsNotFound(err) {
			if _, err := tx.ChatMCPToolState.Create().
				SetChatID(chatID).
				SetMcpServerID(mcpServerID).
				SetLoadedTools(tools).
				Save(ctx); err != nil {
				tx.Rollback()
				return err
			}
		} else {
			if _, err := tx.ChatMCPToolState.UpdateOneID(existing.ID).
				SetLoadedTools(tools).
				Save(ctx); err != nil {
				tx.Rollback()
				return err
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}
	return nil
}

func (d *Datastore) ClearChatMCPLoadedTools(ctx context.Context, userID, chatID, mcpServerID uuid.UUID) error {
	return d.SetChatMCPLoadedTools(ctx, userID, chatID, mcpServerID, nil)
}

// RetainChatLoadedTools keeps only the loaded tools of a chat whose names are in keep, across
// every connector's row and the built-in tools' row, in one transaction. It returns the names it
// unloaded, sorted.
func (d *Datastore) RetainChatLoadedTools(ctx context.Context, userID, chatID uuid.UUID, keep map[string]struct{}) ([]string, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error("failed to start transaction", zap.Error(err))
		return nil, err
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	chatExists, err := tx.Chat.Query().
		Where(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))).
		Exist(ctx)
	if err != nil {
		tx.Rollback()
		return nil, err
	}
	if !chatExists {
		tx.Rollback()
		return nil, ErrChatNotFound
	}
	rows, err := tx.ChatMCPToolState.Query().
		Where(entchatmcptoolstate.ChatIDEQ(chatID)).
		All(ctx)
	if err != nil {
		tx.Rollback()
		return nil, err
	}

	var unloaded []string
	for _, row := range rows {
		var kept []string
		for _, name := range row.LoadedTools {
			if _, ok := keep[name]; ok {
				kept = append(kept, name)
			} else {
				unloaded = append(unloaded, name)
			}
		}
		if len(kept) == len(row.LoadedTools) {
			continue
		}
		if len(kept) == 0 {
			err = tx.ChatMCPToolState.DeleteOneID(row.ID).Exec(ctx)
		} else {
			err = tx.ChatMCPToolState.UpdateOneID(row.ID).SetLoadedTools(kept).Exec(ctx)
		}
		if err != nil {
			tx.Rollback()
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	sort.Strings(unloaded)
	return unloaded, nil
}

// ClearAllChatMCPLoadedTools clears every loaded tool of a chat: all connectors' and the built-in
// tools'.
func (d *Datastore) ClearAllChatMCPLoadedTools(ctx context.Context, userID, chatID uuid.UUID) error {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error("failed to start transaction", zap.Error(err))
		return err
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	chatExists, err := tx.Chat.Query().
		Where(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))).
		Exist(ctx)
	if err != nil {
		tx.Rollback()
		return err
	}
	if !chatExists {
		tx.Rollback()
		return ErrChatNotFound
	}

	if _, err := tx.ChatMCPToolState.Delete().
		Where(entchatmcptoolstate.ChatIDEQ(chatID)).
		Exec(ctx); err != nil {
		tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return nil
}

func normalizeLoadedMCPToolNames(fullToolNames []string) []string {
	if len(fullToolNames) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(fullToolNames))
	out := make([]string, 0, len(fullToolNames))
	for _, name := range fullToolNames {
		n := strings.TrimSpace(name)
		if n == "" || !strings.HasPrefix(n, "mcp__") {
			continue
		}
		if _, ok := seen[n]; ok {
			continue
		}
		seen[n] = struct{}{}
		out = append(out, n)
	}
	if len(out) == 0 {
		return nil
	}
	sort.Strings(out)
	return slices.Clip(out)
}

// normalizeLoadedBuiltinToolNames trims, de-duplicates and sorts built-in tool names. MCP names
// never belong in the built-in row.
func normalizeLoadedBuiltinToolNames(names []string) []string {
	seen := make(map[string]struct{}, len(names))
	out := make([]string, 0, len(names))
	for _, name := range names {
		n := strings.TrimSpace(name)
		if n == "" || strings.HasPrefix(n, "mcp__") {
			continue
		}
		if _, ok := seen[n]; ok {
			continue
		}
		seen[n] = struct{}{}
		out = append(out, n)
	}
	if len(out) == 0 {
		return nil
	}
	sort.Strings(out)
	return slices.Clip(out)
}

// UpdateMCPServerRuntimeState updates runtime health metadata for one user-owned connector.
// Empty status defaults to active; zero-value pointers clear corresponding timestamps.
func (d *Datastore) UpdateMCPServerRuntimeState(ctx context.Context, userID, mcpServerID uuid.UUID, status, reason string, toolCount int, checkedAt, healthyAt *time.Time) error {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error("failed to start transaction", zap.Error(err))
		return err
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	exists, err := tx.MCPServer.Query().
		Where(
			entmcp.ID(mcpServerID),
			entmcp.HasOwnerWith(user.ID(userID)),
		).
		Exist(ctx)
	if err != nil {
		tx.Rollback()
		return err
	}
	if !exists {
		tx.Rollback()
		return ErrMCPServerNotFound
	}

	nextStatus := strings.TrimSpace(status)
	if nextStatus == "" {
		nextStatus = models.MCPServerStatusActive
	}
	upd := tx.MCPServer.UpdateOneID(mcpServerID).
		SetStatus(nextStatus).
		SetStatusReason(strings.TrimSpace(reason)).
		SetToolCount(max(toolCount, 0))
	if checkedAt != nil {
		upd.SetLastCheckedAt(*checkedAt)
	} else {
		upd.ClearLastCheckedAt()
	}
	if healthyAt != nil {
		upd.SetLastHealthyAt(*healthyAt)
	} else {
		upd.ClearLastHealthyAt()
	}
	if _, err := upd.Save(ctx); err != nil {
		tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return nil
}

// connectionChanged reports whether an update changes where the connector connects or what it signs
// in with.
func (d *Datastore) connectionChanged(current *ent.MCPServer, next models.MCPServer, authToken models.MCPServerAuthTokenUpdate, oauthSecret models.MCPOAuthSecretUpdate) bool {
	headers, _ := d.decryptCustomHeaders(current.ID.String(), current.CustomHeaders)
	return authToken.Provided || oauthSecret.Provided ||
		strings.TrimSpace(current.AuthMode) != strings.TrimSpace(next.AuthMode) ||
		oauthClientChanged(current, next) ||
		!slices.Equal(headers, next.CustomHeaders)
}

func connectorAddresses(e *ent.MCPServer) models.MCPServerAddresses {
	return models.MCPServerAddresses{ServerURL: e.ServerURL, OAuthTokenURL: e.OauthTokenURL}
}

// oauthClientChanged reports whether an update moves the connector to another OAuth client,
// authorization server or MCP server, so its tokens can't be kept. The resource and server URL
// matter on their own: a reused dynamic client keeps its client ID, issuer and token URL when the
// connector moves to a sibling MCP server behind the same sign-in server, and the old token's
// audience (RFC 8707) is the old resource.
func oauthClientChanged(current *ent.MCPServer, next models.MCPServer) bool {
	return strings.TrimSpace(current.OauthClientID) != strings.TrimSpace(next.OAuthClientID) ||
		strings.TrimSpace(current.OauthIssuer) != strings.TrimSpace(next.OAuthIssuer) ||
		strings.TrimSpace(current.OauthTokenURL) != strings.TrimSpace(next.OAuthTokenURL) ||
		strings.TrimSpace(current.OauthResource) != strings.TrimSpace(next.OAuthResource) ||
		strings.TrimSpace(current.ServerURL) != strings.TrimSpace(next.ServerURL)
}
