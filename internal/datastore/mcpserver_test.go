package datastore

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	entoauth "github.com/theimaginaryfoundation/what-iff/ent/mcpoauthsession"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

// createMCPServerTestSchema creates the mcp_servers table plus the chat_mcp_servers and
// ritual_mcp_servers join tables (ent/migrate/schema.go's McpServersTable,
// ChatMcpServersTable, RitualMcpServersTable). None of the existing schema-creation funcs
// provide these. Must be composed after createMemoryImportTestSchema (users/chats) and
// createAccountBackupTestSchema (rituals) via
// newTestDatastore(t, createMemoryImportTestSchema, createAccountBackupTestSchema, createMCPServerTestSchema).
func createMCPServerTestSchema(t *testing.T, db *sql.DB) {
	t.Helper()

	statements := []string{
		`CREATE TABLE mcpo_auth_sessions (
			id uuid PRIMARY KEY,
			created_at datetime NOT NULL,
			updated_at datetime NOT NULL,
			state text NOT NULL UNIQUE,
			code_verifier text,
			expires_at datetime NOT NULL,
			consumed_at datetime,
			redirect_after text,
			mcp_server_oauth_sessions uuid NOT NULL,
			user_mcp_oauth_sessions uuid NOT NULL
		)`,
		`CREATE TABLE mcp_servers (
			id uuid PRIMARY KEY,
			created_at datetime NOT NULL,
			updated_at datetime NOT NULL,
			name text NOT NULL,
			description text NOT NULL,
			server_url text NOT NULL,
			auth_mode text NOT NULL DEFAULT 'header',
			auth_token text,
			oauth_auth_url text,
			oauth_token_url text,
			oauth_client_id text,
			oauth_client_secret text,
			oauth_scopes json,
			oauth_signin_scopes json,
			oauth_pkce_policy text NOT NULL DEFAULT 'supported',
			oauth_resource text NOT NULL DEFAULT '',
			oauth_issuer text NOT NULL DEFAULT '',
			oauth_iss_param_supported bool NOT NULL DEFAULT false,
			oauth_client_registration text NOT NULL DEFAULT '',
			oauth_token_auth_method text NOT NULL DEFAULT '',
			fixed_arguments json,
			unattended_writes text not null default 'allow',
			views_disabled bool not null default false,
			custom_headers json,
			oauth_access_token text,
			oauth_refresh_token text,
			oauth_access_token_expires_at datetime,
			oauth_refresh_token_expires_at datetime,
			oauth_authenticated_at datetime,
			oauth_last_refresh_at datetime,
			oauth_refresh_fail_count integer NOT NULL DEFAULT 0,
			oauth_refresh_retries integer NOT NULL DEFAULT 0,
			oauth_refresh_retry_at datetime NULL,
			status text NOT NULL DEFAULT 'active',
			status_reason text NOT NULL DEFAULT '',
			last_checked_at datetime,
			last_healthy_at datetime,
			tool_count integer NOT NULL DEFAULT 0,
			default_enabled bool NOT NULL DEFAULT false,
			agent_can_enable bool NOT NULL DEFAULT false,
			user_mcp_servers uuid NOT NULL
		)`,
		`CREATE TABLE chat_mcp_servers (
			chat_id uuid NOT NULL,
			mcp_server_id uuid NOT NULL,
			PRIMARY KEY (chat_id, mcp_server_id)
		)`,
		`CREATE TABLE ritual_mcp_servers (
			ritual_id uuid NOT NULL,
			mcp_server_id uuid NOT NULL,
			PRIMARY KEY (ritual_id, mcp_server_id)
		)`,
		`CREATE TABLE chat_mcp_tool_states (
			id uuid PRIMARY KEY,
			created_at datetime NOT NULL,
			updated_at datetime NOT NULL,
			chat_id uuid NOT NULL,
			mcp_server_id uuid NOT NULL,
			loaded_tools json,
			UNIQUE(chat_id, mcp_server_id)
		)`,
		`CREATE TABLE mcp_oauth_sessions (
			id uuid PRIMARY KEY,
			created_at datetime NOT NULL,
			updated_at datetime NOT NULL,
			state text NOT NULL UNIQUE,
			code_verifier text,
			expires_at datetime NOT NULL,
			consumed_at datetime,
			redirect_after text,
			user_mcp_oauth_sessions uuid NOT NULL,
			mcp_server_oauth_sessions uuid NOT NULL
		)`,
	}
	for _, stmt := range statements {
		_, err := db.Exec(stmt)
		require.NoError(t, err)
	}
}

func newMCPServerTestDatastore(t *testing.T) (*Datastore, func()) {
	t.Helper()
	return newTestDatastore(t, createMemoryImportTestSchema, createAccountBackupTestSchema, createMCPServerTestSchema, alterChatsTableForAgentJobTests)
}

func createMCPServerTestUser(t *testing.T, ds *Datastore) uuid.UUID {
	t.Helper()
	id := uuid.New()
	_, err := ds.dbClient.User.Create().
		SetID(id).
		SetUsername("mcp-" + id.String()[:8]).
		SetEmail("mcp-" + id.String()[:8] + "@example.com").
		SetPasswordHash("hash").
		Save(context.Background())
	require.NoError(t, err)
	return id
}

func createMCPServerTestModel(t *testing.T, ds *Datastore) uuid.UUID {
	t.Helper()
	m, err := ds.dbClient.Model.Create().
		SetName("model-" + uuid.NewString()[:8]).
		SetDisplayName("Test Model").
		SetDescription("test model").
		Save(context.Background())
	require.NoError(t, err)
	return m.ID
}

func createMCPServerTestChat(t *testing.T, ds *Datastore, userID, modelID uuid.UUID) uuid.UUID {
	t.Helper()
	c, err := ds.dbClient.Chat.Create().
		SetName("Chat").
		SetOwnerID(userID).
		SetModelID(modelID).
		Save(context.Background())
	require.NoError(t, err)
	return c.ID
}

func createMCPServerTestRitual(t *testing.T, ds *Datastore, userID uuid.UUID) uuid.UUID {
	t.Helper()
	r, err := ds.dbClient.Ritual.Create().
		SetOwnerID(userID).
		SetName("Morning").
		SetDescription("desc").
		SetContent("content").
		SetHotkeys("").
		Save(context.Background())
	require.NoError(t, err)
	return r.ID
}

func baseMCPServerModel() models.MCPServer {
	return models.MCPServer{
		Name:        "My MCP Server",
		Description: "test server",
		ServerURL:   "https://example.com/mcp",
	}
}

func TestCreateMCPServer_Success(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)

	got, err := ds.CreateMCPServer(ctx, userID, baseMCPServerModel())
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Equal(t, "My MCP Server", got.Name)
	require.Equal(t, userID, got.UserID)
	require.Empty(t, got.ErrorMessage)
}

func TestCreateMCPServer_WithAuthToken_RoundTrips(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)

	server := baseMCPServerModel()
	server.AuthToken = "super-secret-token"

	got, err := ds.CreateMCPServer(ctx, userID, server)
	require.NoError(t, err)
	require.Equal(t, "super-secret-token", got.AuthToken)
}

func TestCreateMCPServer_UserNotFound(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	_, err := ds.CreateMCPServer(ctx, uuid.New(), baseMCPServerModel())
	require.ErrorIs(t, err, ErrUnauthorized)
}

func TestGetMCPServer_Success(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	created, err := ds.CreateMCPServer(ctx, userID, baseMCPServerModel())
	require.NoError(t, err)

	got, err := ds.GetMCPServer(ctx, userID, created.ID)
	require.NoError(t, err)
	require.Equal(t, created.ID, got.ID)
	require.Equal(t, "My MCP Server", got.Name)
}

func TestGetMCPServer_NotFound(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)

	_, err := ds.GetMCPServer(ctx, userID, uuid.New())
	require.ErrorIs(t, err, ErrMCPServerNotFound)
}

func TestGetMCPServer_WrongOwner(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	ownerID := createMCPServerTestUser(t, ds)
	otherID := createMCPServerTestUser(t, ds)
	created, err := ds.CreateMCPServer(ctx, ownerID, baseMCPServerModel())
	require.NoError(t, err)

	_, err = ds.GetMCPServer(ctx, otherID, created.ID)
	require.ErrorIs(t, err, ErrMCPServerNotFound)
}

func TestListMCPServers_FiltersAndPagination(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	otherID := createMCPServerTestUser(t, ds)

	for _, name := range []string{"Alpha Server", "Beta Server", "Gamma Tool"} {
		s := baseMCPServerModel()
		s.Name = name
		s.Description = "a distinct description"
		_, err := ds.CreateMCPServer(ctx, userID, s)
		require.NoError(t, err)
	}
	// A server owned by someone else should never show up.
	_, err := ds.CreateMCPServer(ctx, otherID, baseMCPServerModel())
	require.NoError(t, err)

	resp, err := ds.ListMCPServers(ctx, userID, 1, 10, models.MCPServerFilters{})
	require.NoError(t, err)
	require.Equal(t, 3, resp.TotalCount)
	require.Len(t, resp.Results, 3)

	query := "Server"
	resp, err = ds.ListMCPServers(ctx, userID, 1, 10, models.MCPServerFilters{Query: &query})
	require.NoError(t, err)
	require.Equal(t, 2, resp.TotalCount)

	resp, err = ds.ListMCPServers(ctx, userID, 1, 2, models.MCPServerFilters{})
	require.NoError(t, err)
	require.Equal(t, 3, resp.TotalCount)
	require.Len(t, resp.Results, 2)
	require.Equal(t, 1, resp.Page)

	resp, err = ds.ListMCPServers(ctx, userID, 0, 0, models.MCPServerFilters{})
	require.NoError(t, err)
	require.Equal(t, 1, resp.Page)
	require.Len(t, resp.Results, 3)
}

func TestUpdateMCPServer_Success(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	created, err := ds.CreateMCPServer(ctx, userID, baseMCPServerModel())
	require.NoError(t, err)

	updated := *created
	updated.Name = "Renamed Server"
	updated.DefaultEnabled = true

	got, err := ds.UpdateMCPServer(ctx, userID, updated, models.MCPServerAuthTokenUpdate{}, models.MCPOAuthSecretUpdate{}, nil)
	require.NoError(t, err)
	require.Equal(t, "Renamed Server", got.Name)
	require.True(t, got.DefaultEnabled)
}

func TestUpdateMCPServer_NotFound(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	server := baseMCPServerModel()
	server.ID = uuid.New()

	_, err := ds.UpdateMCPServer(ctx, userID, server, models.MCPServerAuthTokenUpdate{}, models.MCPOAuthSecretUpdate{}, nil)
	require.ErrorIs(t, err, ErrMCPServerNotFound)
}

func TestUpdateMCPServer_WrongOwner(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	ownerID := createMCPServerTestUser(t, ds)
	otherID := createMCPServerTestUser(t, ds)
	created, err := ds.CreateMCPServer(ctx, ownerID, baseMCPServerModel())
	require.NoError(t, err)

	_, err = ds.UpdateMCPServer(ctx, otherID, *created, models.MCPServerAuthTokenUpdate{}, models.MCPOAuthSecretUpdate{}, nil)
	require.ErrorIs(t, err, ErrMCPServerNotFound)
}

func TestUpdateMCPServer_AuthTokenSetAndClear(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	created, err := ds.CreateMCPServer(ctx, userID, baseMCPServerModel())
	require.NoError(t, err)
	require.Empty(t, created.AuthToken)

	got, err := ds.UpdateMCPServer(ctx, userID, *created, models.MCPServerAuthTokenUpdate{
		Provided: true,
		Value:    "new-token",
	}, models.MCPOAuthSecretUpdate{}, nil)
	require.NoError(t, err)
	require.Equal(t, "new-token", got.AuthToken)

	got, err = ds.UpdateMCPServer(ctx, userID, *created, models.MCPServerAuthTokenUpdate{
		Provided: true,
		Clear:    true,
	}, models.MCPOAuthSecretUpdate{}, nil)
	require.NoError(t, err)
	require.Empty(t, got.AuthToken)
}

func TestUpdateMCPServer_RitualIDsUpdate(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	created, err := ds.CreateMCPServer(ctx, userID, baseMCPServerModel())
	require.NoError(t, err)

	ritual1 := createMCPServerTestRitual(t, ds, userID)
	ritual2 := createMCPServerTestRitual(t, ds, userID)

	ritualIDs := []uuid.UUID{ritual1, ritual2}
	got, err := ds.UpdateMCPServer(ctx, userID, *created, models.MCPServerAuthTokenUpdate{}, models.MCPOAuthSecretUpdate{}, &ritualIDs)
	require.NoError(t, err)
	require.Len(t, got.RitualIDs, 2)

	// Replacing with an empty slice clears the links.
	empty := []uuid.UUID{}
	got, err = ds.UpdateMCPServer(ctx, userID, *created, models.MCPServerAuthTokenUpdate{}, models.MCPOAuthSecretUpdate{}, &empty)
	require.NoError(t, err)
	require.Empty(t, got.RitualIDs)

	// A ritual owned by someone else is rejected.
	otherUserID := createMCPServerTestUser(t, ds)
	otherRitual := createMCPServerTestRitual(t, ds, otherUserID)
	badIDs := []uuid.UUID{otherRitual}
	_, err = ds.UpdateMCPServer(ctx, userID, *created, models.MCPServerAuthTokenUpdate{}, models.MCPOAuthSecretUpdate{}, &badIDs)
	require.ErrorIs(t, err, ErrInvalidRequestBody)

	// Nil means don't touch ritual links: re-link, then confirm a nil update preserves them.
	ritualIDs = []uuid.UUID{ritual1}
	got, err = ds.UpdateMCPServer(ctx, userID, *created, models.MCPServerAuthTokenUpdate{}, models.MCPOAuthSecretUpdate{}, &ritualIDs)
	require.NoError(t, err)
	require.Len(t, got.RitualIDs, 1)

	got, err = ds.UpdateMCPServer(ctx, userID, *created, models.MCPServerAuthTokenUpdate{}, models.MCPOAuthSecretUpdate{}, nil)
	require.NoError(t, err)
	require.Len(t, got.RitualIDs, 1)
}

func TestValidateUserOwnsMCPServerIDs(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	otherUserID := createMCPServerTestUser(t, ds)

	owned, err := ds.CreateMCPServer(ctx, userID, baseMCPServerModel())
	require.NoError(t, err)
	notOwned, err := ds.CreateMCPServer(ctx, otherUserID, baseMCPServerModel())
	require.NoError(t, err)

	tx, err := ds.dbClient.Tx(ctx)
	require.NoError(t, err)
	defer tx.Rollback()

	// Empty input is always valid.
	require.NoError(t, ds.validateUserOwnsMCPServerIDs(ctx, tx, userID, nil))

	// Owned IDs (including duplicates) are valid.
	require.NoError(t, ds.validateUserOwnsMCPServerIDs(ctx, tx, userID, []uuid.UUID{owned.ID, owned.ID}))

	// An ID owned by someone else is rejected.
	err = ds.validateUserOwnsMCPServerIDs(ctx, tx, userID, []uuid.UUID{owned.ID, notOwned.ID})
	require.ErrorIs(t, err, ErrInvalidRequestBody)

	// A nonexistent ID is rejected too.
	err = ds.validateUserOwnsMCPServerIDs(ctx, tx, userID, []uuid.UUID{uuid.New()})
	require.ErrorIs(t, err, ErrInvalidRequestBody)
}

func TestDeleteMCPServer_Success(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	created, err := ds.CreateMCPServer(ctx, userID, baseMCPServerModel())
	require.NoError(t, err)

	err = ds.DeleteMCPServer(ctx, userID, created.ID)
	require.NoError(t, err)

	_, err = ds.GetMCPServer(ctx, userID, created.ID)
	require.ErrorIs(t, err, ErrMCPServerNotFound)
}

func TestDeleteMCPServer_NotFound(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)

	err := ds.DeleteMCPServer(ctx, userID, uuid.New())
	require.ErrorIs(t, err, ErrMCPServerNotFound)
}

func TestDeleteMCPServer_WrongOwner(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	ownerID := createMCPServerTestUser(t, ds)
	otherID := createMCPServerTestUser(t, ds)
	created, err := ds.CreateMCPServer(ctx, ownerID, baseMCPServerModel())
	require.NoError(t, err)

	err = ds.DeleteMCPServer(ctx, otherID, created.ID)
	require.ErrorIs(t, err, ErrMCPServerNotFound)
}

func TestListDefaultEnabledMCPServers(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)

	enabled := baseMCPServerModel()
	enabled.Name = "Enabled"
	enabled.DefaultEnabled = true
	_, err := ds.CreateMCPServer(ctx, userID, enabled)
	require.NoError(t, err)

	disabled := baseMCPServerModel()
	disabled.Name = "Disabled"
	disabled.DefaultEnabled = false
	_, err = ds.CreateMCPServer(ctx, userID, disabled)
	require.NoError(t, err)

	// A default-enabled server owned by someone else must not leak in.
	otherUserID := createMCPServerTestUser(t, ds)
	otherEnabled := baseMCPServerModel()
	otherEnabled.DefaultEnabled = true
	_, err = ds.CreateMCPServer(ctx, otherUserID, otherEnabled)
	require.NoError(t, err)

	servers, err := ds.ListDefaultEnabledMCPServers(ctx, userID)
	require.NoError(t, err)
	require.Len(t, servers, 1)
	require.Equal(t, "Enabled", servers[0].Name)
}

func TestListChatMCPServers(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	modelID := createMCPServerTestModel(t, ds)
	chatID := createMCPServerTestChat(t, ds, userID, modelID)

	created, err := ds.CreateMCPServer(ctx, userID, baseMCPServerModel())
	require.NoError(t, err)

	require.NoError(t, ds.AddMCPServerToChat(ctx, userID, chatID, created.ID))

	servers, err := ds.ListChatMCPServers(ctx, userID, chatID)
	require.NoError(t, err)
	require.Len(t, servers, 1)
	require.Equal(t, created.ID, servers[0].ID)
}

func TestListChatMCPServers_ChatNotFound(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)

	_, err := ds.ListChatMCPServers(ctx, userID, uuid.New())
	require.ErrorIs(t, err, ErrChatNotFound)
}

func TestListRitualMCPServers(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	ritual1 := createMCPServerTestRitual(t, ds, userID)
	ritual2 := createMCPServerTestRitual(t, ds, userID)

	created, err := ds.CreateMCPServer(ctx, userID, baseMCPServerModel())
	require.NoError(t, err)

	ritualIDs := []uuid.UUID{ritual1}
	_, err = ds.UpdateMCPServer(ctx, userID, *created, models.MCPServerAuthTokenUpdate{}, models.MCPOAuthSecretUpdate{}, &ritualIDs)
	require.NoError(t, err)

	servers, err := ds.ListRitualMCPServers(ctx, userID, []uuid.UUID{ritual1, ritual2})
	require.NoError(t, err)
	require.Len(t, servers, 1)
	require.Equal(t, created.ID, servers[0].ID)
}

func TestListRitualMCPServers_EmptyInput(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)

	servers, err := ds.ListRitualMCPServers(ctx, userID, nil)
	require.NoError(t, err)
	require.Empty(t, servers)
}

func TestListAvailableChatMCPServers(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	modelID := createMCPServerTestModel(t, ds)
	chatID := createMCPServerTestChat(t, ds, userID, modelID)

	attached := baseMCPServerModel()
	attached.Name = "Attached"
	attachedSrv, err := ds.CreateMCPServer(ctx, userID, attached)
	require.NoError(t, err)
	require.NoError(t, ds.AddMCPServerToChat(ctx, userID, chatID, attachedSrv.ID))

	available := baseMCPServerModel()
	available.Name = "Available"
	_, err = ds.CreateMCPServer(ctx, userID, available)
	require.NoError(t, err)

	resp, err := ds.ListAvailableChatMCPServers(ctx, userID, chatID, 1, 10, models.MCPServerFilters{})
	require.NoError(t, err)
	require.Equal(t, 1, resp.TotalCount)
	require.Len(t, resp.Results, 1)
	got, ok := resp.Results[0].(*models.MCPServer)
	require.True(t, ok)
	require.Equal(t, "Available", got.Name)
}

func TestListAvailableChatMCPServers_ChatNotFound(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)

	_, err := ds.ListAvailableChatMCPServers(ctx, userID, uuid.New(), 1, 10, models.MCPServerFilters{})
	require.ErrorIs(t, err, ErrChatNotFound)
}

func TestAddMCPServerToChat_Success(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	modelID := createMCPServerTestModel(t, ds)
	chatID := createMCPServerTestChat(t, ds, userID, modelID)
	created, err := ds.CreateMCPServer(ctx, userID, baseMCPServerModel())
	require.NoError(t, err)

	err = ds.AddMCPServerToChat(ctx, userID, chatID, created.ID)
	require.NoError(t, err)

	servers, err := ds.ListChatMCPServers(ctx, userID, chatID)
	require.NoError(t, err)
	require.Len(t, servers, 1)
}

func TestAddMCPServerToChat_ChatNotFound(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	created, err := ds.CreateMCPServer(ctx, userID, baseMCPServerModel())
	require.NoError(t, err)

	err = ds.AddMCPServerToChat(ctx, userID, uuid.New(), created.ID)
	require.ErrorIs(t, err, ErrChatNotFound)
}

func TestAddMCPServerToChat_ServerNotFound(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	modelID := createMCPServerTestModel(t, ds)
	chatID := createMCPServerTestChat(t, ds, userID, modelID)

	err := ds.AddMCPServerToChat(ctx, userID, chatID, uuid.New())
	require.ErrorIs(t, err, ErrMCPServerNotFound)
}

func TestRemoveMCPServerFromChat_Success(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	modelID := createMCPServerTestModel(t, ds)
	chatID := createMCPServerTestChat(t, ds, userID, modelID)
	created, err := ds.CreateMCPServer(ctx, userID, baseMCPServerModel())
	require.NoError(t, err)
	require.NoError(t, ds.AddMCPServerToChat(ctx, userID, chatID, created.ID))

	err = ds.RemoveMCPServerFromChat(ctx, userID, chatID, created.ID)
	require.NoError(t, err)

	servers, err := ds.ListChatMCPServers(ctx, userID, chatID)
	require.NoError(t, err)
	require.Empty(t, servers)
}

func TestRemoveMCPServerFromChat_ChatNotFound(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	created, err := ds.CreateMCPServer(ctx, userID, baseMCPServerModel())
	require.NoError(t, err)

	err = ds.RemoveMCPServerFromChat(ctx, userID, uuid.New(), created.ID)
	require.ErrorIs(t, err, ErrChatNotFound)
}

func TestRemoveMCPServerFromChat_ServerNotFound(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	modelID := createMCPServerTestModel(t, ds)
	chatID := createMCPServerTestChat(t, ds, userID, modelID)

	err := ds.RemoveMCPServerFromChat(ctx, userID, chatID, uuid.New())
	require.ErrorIs(t, err, ErrMCPServerNotFound)
}

func TestSetAndListChatMCPLoadedTools(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	modelID := createMCPServerTestModel(t, ds)
	chatID := createMCPServerTestChat(t, ds, userID, modelID)
	created, err := ds.CreateMCPServer(ctx, userID, baseMCPServerModel())
	require.NoError(t, err)
	require.NoError(t, ds.AddMCPServerToChat(ctx, userID, chatID, created.ID))

	tools := []string{
		"mcp__server__search",
		"mcp__server__search", // duplicate ignored
		"  mcp__server__get  ",
		"",
		"not_mcp_tool",
	}
	require.NoError(t, ds.SetChatMCPLoadedTools(ctx, userID, chatID, created.ID, tools))

	loaded, err := ds.ListChatMCPLoadedTools(ctx, userID, chatID)
	require.NoError(t, err)
	require.Equal(t, []string{"mcp__server__get", "mcp__server__search"}, loaded[created.ID])

	require.NoError(t, ds.ClearChatMCPLoadedTools(ctx, userID, chatID, created.ID))
	loaded, err = ds.ListChatMCPLoadedTools(ctx, userID, chatID)
	require.NoError(t, err)
	require.Empty(t, loaded[created.ID])
}

func TestClearAllChatMCPLoadedTools(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	modelID := createMCPServerTestModel(t, ds)
	chatID := createMCPServerTestChat(t, ds, userID, modelID)
	serverA, err := ds.CreateMCPServer(ctx, userID, models.MCPServer{Name: "A", Description: "A", ServerURL: "https://a.example/mcp"})
	require.NoError(t, err)
	serverB, err := ds.CreateMCPServer(ctx, userID, models.MCPServer{Name: "B", Description: "B", ServerURL: "https://b.example/mcp"})
	require.NoError(t, err)
	require.NoError(t, ds.AddMCPServerToChat(ctx, userID, chatID, serverA.ID))
	require.NoError(t, ds.AddMCPServerToChat(ctx, userID, chatID, serverB.ID))
	require.NoError(t, ds.SetChatMCPLoadedTools(ctx, userID, chatID, serverA.ID, []string{"mcp__a__one"}))
	require.NoError(t, ds.SetChatMCPLoadedTools(ctx, userID, chatID, serverB.ID, []string{"mcp__b__two"}))

	require.NoError(t, ds.ClearAllChatMCPLoadedTools(ctx, userID, chatID))
	loaded, err := ds.ListChatMCPLoadedTools(ctx, userID, chatID)
	require.NoError(t, err)
	require.Empty(t, loaded)
}

func TestRemoveMCPServerFromChat_ClearsLoadedToolState(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	modelID := createMCPServerTestModel(t, ds)
	chatID := createMCPServerTestChat(t, ds, userID, modelID)
	server, err := ds.CreateMCPServer(ctx, userID, baseMCPServerModel())
	require.NoError(t, err)
	require.NoError(t, ds.AddMCPServerToChat(ctx, userID, chatID, server.ID))
	require.NoError(t, ds.SetChatMCPLoadedTools(ctx, userID, chatID, server.ID, []string{"mcp__x__y"}))

	require.NoError(t, ds.RemoveMCPServerFromChat(ctx, userID, chatID, server.ID))
	loaded, err := ds.ListChatMCPLoadedTools(ctx, userID, chatID)
	require.NoError(t, err)
	require.Empty(t, loaded[server.ID])
}

func TestSetChatMCPLoadedTools_NormalizesAndClearsInvalidValues(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	modelID := createMCPServerTestModel(t, ds)
	chatID := createMCPServerTestChat(t, ds, userID, modelID)
	server, err := ds.CreateMCPServer(ctx, userID, baseMCPServerModel())
	require.NoError(t, err)
	require.NoError(t, ds.AddMCPServerToChat(ctx, userID, chatID, server.ID))

	require.NoError(t, ds.SetChatMCPLoadedTools(ctx, userID, chatID, server.ID, []string{" mcp__x__a ", "mcp__x__a", "bad", ""}))
	loaded, err := ds.ListChatMCPLoadedTools(ctx, userID, chatID)
	require.NoError(t, err)
	require.Equal(t, []string{"mcp__x__a"}, loaded[server.ID])

	// invalid-only list should clear stored state
	require.NoError(t, ds.SetChatMCPLoadedTools(ctx, userID, chatID, server.ID, []string{"bad", "  "}))
	loaded, err = ds.ListChatMCPLoadedTools(ctx, userID, chatID)
	require.NoError(t, err)
	require.Empty(t, loaded[server.ID])
}

// A connector that reaches the chat through a skill (not attached to the thread) can hold loaded
// tool state, but only for the user's own connectors.
func TestSetChatMCPLoadedTools_AllowsOwnedUnattachedConnectorOnly(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	otherUserID := createMCPServerTestUser(t, ds)
	modelID := createMCPServerTestModel(t, ds)
	chatID := createMCPServerTestChat(t, ds, userID, modelID)
	own, err := ds.CreateMCPServer(ctx, userID, baseMCPServerModel())
	require.NoError(t, err)
	foreign, err := ds.CreateMCPServer(ctx, otherUserID, baseMCPServerModel())
	require.NoError(t, err)

	require.NoError(t, ds.SetChatMCPLoadedTools(ctx, userID, chatID, own.ID, []string{"mcp__x__a"}))
	loaded, err := ds.ListChatMCPLoadedTools(ctx, userID, chatID)
	require.NoError(t, err)
	require.Equal(t, []string{"mcp__x__a"}, loaded[own.ID])

	err = ds.SetChatMCPLoadedTools(ctx, userID, chatID, foreign.ID, []string{"mcp__x__a"})
	require.ErrorIs(t, err, ErrMCPServerNotFound)
}

func TestSaveMCPServerOAuthTokens_RefreshTokenOnlyPreservesStatus(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	server := baseMCPServerModel()
	server.AuthMode = models.MCPServerAuthModeOAuth
	created, err := ds.CreateMCPServer(ctx, userID, server)
	require.NoError(t, err)

	require.NoError(t, ds.MarkMCPServerOAuthRefreshFailure(ctx, userID, created.ID, models.MCPOAuthRefreshFailure{Reason: "refresh failed", Refused: true}))

	now := time.Now().UTC()
	require.NoError(t, ds.SaveMCPServerOAuthTokens(ctx, userID, created.ID, models.MCPOAuthTokenSet{
		RefreshToken:  "new-refresh-token",
		LastRefreshAt: &now,
	}))

	got, err := ds.GetMCPServer(ctx, userID, created.ID)
	require.NoError(t, err)
	require.Equal(t, models.MCPServerStatusRefreshError, got.Status)
	require.Equal(t, "refresh failed", got.StatusReason)
	require.Equal(t, 1, got.OAuthRefreshFailCount)
	require.Equal(t, "new-refresh-token", got.OAuthRefreshToken)
}

func TestSaveMCPServerOAuthTokens_AccessTokenResetsStatus(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	server := baseMCPServerModel()
	server.AuthMode = models.MCPServerAuthModeOAuth
	created, err := ds.CreateMCPServer(ctx, userID, server)
	require.NoError(t, err)

	require.NoError(t, ds.MarkMCPServerOAuthRefreshFailure(ctx, userID, created.ID, models.MCPOAuthRefreshFailure{Reason: "refresh failed", Refused: true}))

	now := time.Now().UTC()
	require.NoError(t, ds.SaveMCPServerOAuthTokens(ctx, userID, created.ID, models.MCPOAuthTokenSet{
		AccessToken:   "new-access-token",
		RefreshToken:  "new-refresh-token",
		LastRefreshAt: &now,
	}))

	got, err := ds.GetMCPServer(ctx, userID, created.ID)
	require.NoError(t, err)
	require.Equal(t, models.MCPServerStatusActive, got.Status)
	require.Equal(t, "", got.StatusReason)
	require.Equal(t, 0, got.OAuthRefreshFailCount)
	require.Equal(t, "new-access-token", got.OAuthAccessToken)
	require.Equal(t, "new-refresh-token", got.OAuthRefreshToken)
}

func TestUpdateMCPServer_DoesNotOverwriteRuntimeState(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	server := baseMCPServerModel()
	server.AuthMode = models.MCPServerAuthModeOAuth
	created, err := ds.CreateMCPServer(ctx, userID, server)
	require.NoError(t, err)

	checked := time.Now().UTC().Add(-2 * time.Minute)
	healthy := checked.Add(-time.Minute)
	require.NoError(t, ds.UpdateMCPServerRuntimeState(ctx, userID, created.ID, models.MCPServerStatusRefreshError, "runtime-failure", 7, &checked, &healthy))

	now := time.Now().UTC()
	accessExpiry := now.Add(30 * time.Minute)
	refreshExpiry := now.Add(24 * time.Hour)
	require.NoError(t, ds.SaveMCPServerOAuthTokens(ctx, userID, created.ID, models.MCPOAuthTokenSet{
		AccessToken:           "access-token",
		RefreshToken:          "refresh-token",
		AccessTokenExpiresAt:  &accessExpiry,
		RefreshTokenExpiresAt: &refreshExpiry,
		AuthenticatedAt:       &now,
		LastRefreshAt:         &now,
	}))

	updated := *created
	updated.Name = "Renamed"
	updated.Status = models.MCPServerStatusInvalid
	updated.StatusReason = "should-not-apply"
	updated.ToolCount = 0
	updated.LastCheckedAt = nil
	updated.LastHealthyAt = nil
	updated.OAuthAccessToken = "should-not-apply"
	updated.OAuthRefreshToken = "should-not-apply"
	updated.OAuthAccessTokenExpiresAt = nil
	updated.OAuthRefreshTokenExpiresAt = nil
	updated.OAuthAuthenticatedAt = nil
	updated.OAuthLastRefreshAt = nil
	updated.OAuthRefreshFailCount = 0

	got, err := ds.UpdateMCPServer(ctx, userID, updated, models.MCPServerAuthTokenUpdate{}, models.MCPOAuthSecretUpdate{}, nil)
	require.NoError(t, err)
	require.Equal(t, "Renamed", got.Name)
	require.Equal(t, models.MCPServerStatusActive, got.Status)
	require.Equal(t, "", got.StatusReason)
	require.Equal(t, 7, got.ToolCount)
	require.NotNil(t, got.LastCheckedAt)
	require.NotNil(t, got.LastHealthyAt)
	require.Equal(t, "access-token", got.OAuthAccessToken)
	require.Equal(t, "refresh-token", got.OAuthRefreshToken)
	require.NotNil(t, got.OAuthAccessTokenExpiresAt)
	require.NotNil(t, got.OAuthRefreshTokenExpiresAt)
	require.NotNil(t, got.OAuthAuthenticatedAt)
	require.NotNil(t, got.OAuthLastRefreshAt)
}

// A connector moved to another OAuth client, or another authorization server, loses its
// tokens: they belong to the old one (issue #517).
func TestUpdateMCPServer_AnotherOAuthClientClearsTokens(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	server := baseMCPServerModel()
	server.AuthMode = models.MCPServerAuthModeOAuth
	server.OAuthResource = "https://mcp.example.com/mcp"
	server.OAuthIssuer = "https://auth.example.com"
	server.OAuthIssParamSupported = true
	server.OAuthClientRegistration = models.MCPOAuthRegistrationDynamic
	server.OAuthClientID = "dynamic-client"
	created, err := ds.CreateMCPServer(ctx, userID, server)
	require.NoError(t, err)
	require.Equal(t, "https://mcp.example.com/mcp", created.OAuthResource)
	require.Equal(t, "https://auth.example.com", created.OAuthIssuer)
	require.True(t, created.OAuthIssParamSupported)
	require.Equal(t, models.MCPOAuthRegistrationDynamic, created.OAuthClientRegistration)

	now := time.Now().UTC()
	signIn := func() {
		require.NoError(t, ds.SaveMCPServerOAuthTokens(ctx, userID, created.ID, models.MCPOAuthTokenSet{
			AccessToken: "access-token", RefreshToken: "refresh-token", AuthenticatedAt: &now, LastRefreshAt: &now,
		}))
	}
	signIn()

	renamed := *created
	renamed.Name = "Renamed"
	got, err := ds.UpdateMCPServer(ctx, userID, renamed, models.MCPServerAuthTokenUpdate{}, models.MCPOAuthSecretUpdate{}, nil)
	require.NoError(t, err)
	require.Equal(t, "access-token", got.OAuthAccessToken, "the same client keeps its tokens")

	for name, change := range map[string]func(*models.MCPServer){
		"another client":               func(s *models.MCPServer) { s.OAuthClientID = "another-client" },
		"another authorization server": func(s *models.MCPServer) { s.OAuthIssuer = "https://other-auth.example.com" },
		"another token endpoint":       func(s *models.MCPServer) { s.OAuthTokenURL = "https://other.example.com/token" },
		// A reused dynamic client keeps client, issuer and token URL; the token's audience is still the old server.
		"a sibling MCP server on the same authorization server": func(s *models.MCPServer) {
			s.ServerURL = "https://mcp.example.com/other"
			s.OAuthResource = "https://mcp.example.com/other"
		},
		// A typed-in client has no discovered resource: the server URL alone moves it.
		"another server URL": func(s *models.MCPServer) { s.ServerURL = "https://elsewhere.example.com/mcp" },
	} {
		signIn()
		current, err := ds.GetMCPServer(ctx, userID, created.ID)
		require.NoError(t, err)
		next := *current
		change(&next)
		got, err := ds.UpdateMCPServer(ctx, userID, next, models.MCPServerAuthTokenUpdate{}, models.MCPOAuthSecretUpdate{}, nil)
		require.NoError(t, err, name)
		require.Empty(t, got.OAuthAccessToken, name)
		require.Empty(t, got.OAuthRefreshToken, name)
		require.Nil(t, got.OAuthAuthenticatedAt, name)
		if next.OAuthClientID == current.OAuthClientID {
			require.Equal(t, current.OAuthClientID, got.OAuthClientID, "%s keeps the client ID", name)
		}
	}
}

// An update writes every column from the copy it was made from, so one read before the connector moved
// must not bring the old address back beside the secrets saved for the new one.
func TestUpdateMCPServer_RefusesACopyReadBeforeAMove(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createMCPServerTestUser(t, ds)

	for name, move := range map[string]func(*models.MCPServer){
		"another server URL": func(s *models.MCPServer) { s.ServerURL = "https://elsewhere.example.com/mcp" },
		"another token URL":  func(s *models.MCPServer) { s.OAuthTokenURL = "https://elsewhere.example.com/token" },
	} {
		created, err := ds.CreateMCPServer(ctx, userID, baseMCPServerModel())
		require.NoError(t, err, name)
		renamed, moved := *created, *created
		renamed.Name = "Renamed"
		move(&moved)
		_, err = ds.UpdateMCPServer(ctx, userID, moved, models.MCPServerAuthTokenUpdate{Provided: true, Value: "new-token"},
			models.MCPOAuthSecretUpdate{Provided: true, Value: "new-secret"}, nil)
		require.NoError(t, err, name)

		_, err = ds.UpdateMCPServer(ctx, userID, renamed, models.MCPServerAuthTokenUpdate{}, models.MCPOAuthSecretUpdate{}, nil)
		require.ErrorIs(t, err, ErrMCPServerMoved, name)

		got, err := ds.GetMCPServer(ctx, userID, created.ID)
		require.NoError(t, err, name)
		require.Equal(t, []string{created.Name, moved.ServerURL, moved.OAuthTokenURL, "new-token", "new-secret"},
			[]string{got.Name, got.ServerURL, got.OAuthTokenURL, got.AuthToken, got.OAuthClientSecret}, name)
		got.Name = "Renamed"
		_, err = ds.UpdateMCPServer(ctx, userID, *got, models.MCPServerAuthTokenUpdate{}, models.MCPOAuthSecretUpdate{}, nil)
		require.NoError(t, err, "%s: read again, it can be saved", name)
	}
}

// The provider's answer to a sign-in that is under way must not go to the connector's new address.
func TestUpdateMCPServer_AMoveEndsTheSignInUnderWay(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createMCPServerTestUser(t, ds)

	for name, tt := range map[string]struct {
		change func(*models.MCPServer)
		ends   bool
	}{
		"another name":       {func(s *models.MCPServer) { s.Name = "Renamed" }, false},
		"another server URL": {func(s *models.MCPServer) { s.ServerURL = "https://elsewhere.example.com/mcp" }, true},
		"another token URL":  {func(s *models.MCPServer) { s.OAuthTokenURL = "https://elsewhere.example.com/token" }, true},
	} {
		created, err := ds.CreateMCPServer(ctx, userID, baseMCPServerModel())
		require.NoError(t, err, name)
		_, err = ds.CreateMCPOAuthSession(ctx, userID, *created, name, "verifier", "", time.Now().Add(time.Minute))
		require.NoError(t, err, name)
		next := *created
		tt.change(&next)
		_, err = ds.UpdateMCPServer(ctx, userID, next, models.MCPServerAuthTokenUpdate{}, models.MCPOAuthSecretUpdate{}, nil)
		require.NoError(t, err, name)

		sessions, err := ds.dbClient.MCPOAuthSession.Query().Where(entoauth.StateEQ(name)).Count(ctx)
		require.NoError(t, err, name)
		require.Equal(t, tt.ends, sessions == 0, name)

		// Its tokens may arrive when the session was taken just before the move.
		err = ds.SaveMCPServerOAuthTokens(ctx, userID, created.ID, models.MCPOAuthTokenSet{AccessToken: "late", IssuedFor: created})
		got, readErr := ds.GetMCPServer(ctx, userID, created.ID)
		require.NoError(t, readErr, name)
		if tt.ends {
			require.ErrorIs(t, err, ErrMCPOAuthTokensReplaced, name)
			require.False(t, got.OAuthHasAccessToken, name)
		} else {
			require.NoError(t, err, name)
			require.True(t, got.OAuthHasAccessToken, name)
		}
	}
}

// An invalid connector is not tried again by itself, so a change of how it connects has to revive it.
func TestUpdateMCPServer_ChangedConnectionRevivesAnInvalidConnector(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createMCPServerTestUser(t, ds)
	created, err := ds.CreateMCPServer(ctx, userID, baseMCPServerModel())
	require.NoError(t, err)

	for name, tc := range map[string]struct {
		change  func(*models.MCPServer)
		token   models.MCPServerAuthTokenUpdate
		secret  models.MCPOAuthSecretUpdate
		revived bool
	}{
		"another name":    {change: func(s *models.MCPServer) { s.Name = "Renamed" }},
		"another address": {change: func(s *models.MCPServer) { s.ServerURL = "https://elsewhere.example.com/mcp" }, revived: true},
		"another header": {change: func(s *models.MCPServer) {
			s.CustomHeaders = []modeltypes.MCPCustomHeader{{Name: "X-Workspace", Value: "web"}}
		}, revived: true},
		"another key":           {token: models.MCPServerAuthTokenUpdate{Provided: true, Value: "new"}, revived: true},
		"another client secret": {secret: models.MCPOAuthSecretUpdate{Provided: true, Value: "new"}, revived: true},
	} {
		require.NoError(t, ds.UpdateMCPServerRuntimeState(ctx, userID, created.ID, models.MCPServerStatusInvalid, "refused", 0, nil, nil))
		next, err := ds.GetMCPServer(ctx, userID, created.ID)
		require.NoError(t, err)
		if tc.change != nil {
			tc.change(next)
		}
		got, err := ds.UpdateMCPServer(ctx, userID, *next, tc.token, tc.secret, nil)
		require.NoError(t, err, name)
		require.Equal(t, tc.revived, got.Status == models.MCPServerStatusActive, name)
	}
}

func TestMCPServer_FixedArguments_RoundTripAndClear(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createMCPServerTestUser(t, ds)

	fixed := map[string]any{"meta": map[string]any{"ucp-agent": map[string]any{"profile": "https://example.com/p.json"}}}
	server := baseMCPServerModel()
	server.FixedArguments = fixed
	created, err := ds.CreateMCPServer(ctx, userID, server)
	require.NoError(t, err)
	require.Equal(t, fixed, created.FixedArguments)

	got, err := ds.GetMCPServer(ctx, userID, created.ID)
	require.NoError(t, err)
	require.Equal(t, fixed, got.FixedArguments)

	// An update that carries them keeps them (the handler copies the saved model).
	renamed := *got
	renamed.Name = "Renamed"
	got, err = ds.UpdateMCPServer(ctx, userID, renamed, models.MCPServerAuthTokenUpdate{}, models.MCPOAuthSecretUpdate{}, nil)
	require.NoError(t, err)
	require.Equal(t, fixed, got.FixedArguments)

	// An update with none clears them.
	cleared := *got
	cleared.FixedArguments = nil
	got, err = ds.UpdateMCPServer(ctx, userID, cleared, models.MCPServerAuthTokenUpdate{}, models.MCPOAuthSecretUpdate{}, nil)
	require.NoError(t, err)
	require.Empty(t, got.FixedArguments)
	got, err = ds.GetMCPServer(ctx, userID, created.ID)
	require.NoError(t, err)
	require.Empty(t, got.FixedArguments)
}

func TestCreateMCPServer_WithoutFixedArgumentsHasNone(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	userID := createMCPServerTestUser(t, ds)
	created, err := ds.CreateMCPServer(context.Background(), userID, baseMCPServerModel())
	require.NoError(t, err)
	require.Empty(t, created.FixedArguments)
}

// A refresh works with the tokens it read. When the person signs in meanwhile, neither its new tokens
// nor its failure may touch the newer ones.
func TestMCPServerOAuthRefresh_LeavesNewerTokensAlone(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createMCPServerTestUser(t, ds)
	server := baseMCPServerModel()
	server.AuthMode = models.MCPServerAuthModeOAuth
	created, err := ds.CreateMCPServer(ctx, userID, server)
	require.NoError(t, err)
	save := func(set models.MCPOAuthTokenSet) error {
		return ds.SaveMCPServerOAuthTokens(ctx, userID, created.ID, set)
	}
	began := time.Now().UTC().Add(-time.Hour)
	first := &models.MCPOAuthSignIn{RefreshToken: "rt-1", AuthenticatedAt: &began}
	require.NoError(t, save(models.MCPOAuthTokenSet{AccessToken: "at-1", RefreshToken: "rt-1", AuthenticatedAt: &began}))

	require.NoError(t, save(models.MCPOAuthTokenSet{AccessToken: "at-2", RefreshToken: "rt-2", Replaces: first}))
	require.ErrorIs(t, save(models.MCPOAuthTokenSet{AccessToken: "late", RefreshToken: "late", Replaces: first}), ErrMCPOAuthTokensReplaced)
	require.ErrorIs(t, ds.MarkMCPServerOAuthRefreshFailure(ctx, userID, created.ID,
		models.MCPOAuthRefreshFailure{Reason: "refused", Terminal: true, SignIn: first}), ErrMCPOAuthTokensReplaced)

	got, err := ds.GetMCPServer(ctx, userID, created.ID)
	require.NoError(t, err)
	require.Equal(t, "at-2", got.OAuthAccessToken)
	require.Equal(t, "rt-2", got.OAuthRefreshToken)
	require.Equal(t, models.MCPServerStatusActive, got.Status)
	require.Zero(t, got.OAuthRefreshFailCount)

	// A provider may leave the refresh token as it is when the person signs in again.
	second := got.OAuthSignIn()
	now := time.Now().UTC()
	require.NoError(t, save(models.MCPOAuthTokenSet{AccessToken: "at-3", AuthenticatedAt: &now}))
	require.ErrorIs(t, save(models.MCPOAuthTokenSet{AccessToken: "late", Replaces: second}), ErrMCPOAuthTokensReplaced)
	require.ErrorIs(t, ds.MarkMCPServerOAuthRefreshFailure(ctx, userID, created.ID,
		models.MCPOAuthRefreshFailure{Reason: "refused", Terminal: true, SignIn: second}), ErrMCPOAuthTokensReplaced)
	got, err = ds.GetMCPServer(ctx, userID, created.ID)
	require.NoError(t, err)
	require.Equal(t, "at-3", got.OAuthAccessToken)
	require.Equal(t, models.MCPServerStatusActive, got.Status)
	require.NoError(t, save(models.MCPOAuthTokenSet{AccessToken: "at-4", Replaces: got.OAuthSignIn()}))

	require.NoError(t, ds.DeleteMCPServer(ctx, userID, created.ID))
	require.ErrorIs(t, save(models.MCPOAuthTokenSet{AccessToken: "at-5"}), ErrMCPServerNotFound)
}

// Tokens may also be written between the check and the update.
func TestMCPServerOAuthTokensUpdate_ChecksAgainWhenItWrites(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createMCPServerTestUser(t, ds)
	server := baseMCPServerModel()
	server.AuthMode = models.MCPServerAuthModeOAuth
	created, err := ds.CreateMCPServer(ctx, userID, server)
	require.NoError(t, err)

	for _, accessToken := range []string{"at-1", "at-2"} { // from none to one, and from one to another
		current, err := ds.GetMCPServer(ctx, userID, created.ID)
		require.NoError(t, err)
		tx, err := ds.dbClient.Tx(ctx)
		require.NoError(t, err)
		_, upd, err := ds.oauthTokensUpdate(ctx, tx, userID, created.ID, current.OAuthSignIn())
		require.NoError(t, err)
		cipher, err := ds.encryptTokenForWrite(accessToken)
		require.NoError(t, err)
		require.NoError(t, tx.MCPServer.UpdateOneID(created.ID).SetOauthAccessToken(cipher).Exec(ctx))

		require.ErrorIs(t, saveOAuthTokensUpdate(ctx, upd.SetStatusReason("late"), current.OAuthSignIn()), ErrMCPOAuthTokensReplaced)
		require.NoError(t, tx.Commit())
	}
}

// A connector whose sign-in server is down waits for its retry time outside the list of due ones, and
// its sign-in is not counted as refused.
func TestListOAuthMCPServersDueForRefresh_WaitsForTheRetryTime(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createMCPServerTestUser(t, ds)
	server := baseMCPServerModel()
	server.AuthMode = models.MCPServerAuthModeOAuth
	created, err := ds.CreateMCPServer(ctx, userID, server)
	require.NoError(t, err)
	now := time.Now().UTC()
	require.NoError(t, ds.SaveMCPServerOAuthTokens(ctx, userID, created.ID, models.MCPOAuthTokenSet{
		AccessToken: "at", RefreshToken: "rt", AccessTokenExpiresAt: &now, LastRefreshAt: &now,
	}))
	due := func() int {
		servers, err := ds.ListOAuthMCPServersDueForRefresh(ctx, now.Add(time.Hour), 10)
		require.NoError(t, err)
		return len(servers)
	}
	unanswered := func(retryAt time.Time) {
		require.NoError(t, ds.MarkMCPServerOAuthRefreshFailure(ctx, userID, created.ID,
			models.MCPOAuthRefreshFailure{Reason: "no answer", SignIn: &models.MCPOAuthSignIn{RefreshToken: "rt"}, RetryAt: &retryAt}))
	}
	require.Equal(t, 1, due())

	unanswered(now.Add(time.Hour))
	require.Zero(t, due())
	unanswered(now.Add(-time.Second))
	require.Equal(t, 1, due())
	got, err := ds.GetMCPServer(ctx, userID, created.ID)
	require.NoError(t, err)
	require.Equal(t, models.MCPServerStatusRefreshError, got.Status)
	require.Equal(t, 2, got.OAuthRefreshRetries)
	require.Zero(t, got.OAuthRefreshFailCount)

	unanswered(now.Add(time.Hour))
	require.NoError(t, ds.SaveMCPServerOAuthTokens(ctx, userID, created.ID, models.MCPOAuthTokenSet{AccessToken: "at-2", AccessTokenExpiresAt: &now}))
	require.Equal(t, 1, due(), "new tokens end the wait")
	got, err = ds.GetMCPServer(ctx, userID, created.ID)
	require.NoError(t, err)
	require.Zero(t, got.OAuthRefreshRetries)
}
