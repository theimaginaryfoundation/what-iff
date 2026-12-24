package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	_ "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

func TestMCPLifecycleTools_LoadAndUnloadFlow(t *testing.T) {
	ctx := context.Background()
	srv := newTestMCPRPCServer()
	defer srv.Close()

	agent, chatCtx, mcpServerID, cleanup := newMCPLifecycleAgentFixture(t, srv.URL)
	defer cleanup()

	loadArgs := map[string]any{
		"mcp_server_id": mcpServerID.String(),
		"tools":         []string{"search", "missing"},
	}
	loadRaw, _ := json.Marshal(loadArgs)
	out, err := agent.loadMCPToolsTool(ctx, chatCtx, loadRaw)
	require.NoError(t, err)
	var loadRes mcpToolLifecycleResult
	require.NoError(t, json.Unmarshal([]byte(out), &loadRes))
	require.Equal(t, mcpServerID.String(), loadRes.ServerID)
	require.Len(t, loadRes.Loaded, 1)
	require.Contains(t, loadRes.Loaded[0], "mcp__")
	require.Contains(t, loadRes.Note, "Ignored unknown tool names")

	// Unload specific tool then verify remaining set updates.
	unloadArgs := map[string]any{
		"mcp_server_id": mcpServerID.String(),
		"tools":         []string{loadRes.Loaded[0], "mcp__nope__missing"},
	}
	unloadRaw, _ := json.Marshal(unloadArgs)
	out, err = agent.unloadMCPToolsTool(ctx, chatCtx, unloadRaw)
	require.NoError(t, err)
	var unloadRes mcpToolLifecycleResult
	require.NoError(t, json.Unmarshal([]byte(out), &unloadRes))
	require.Equal(t, []string{loadRes.Loaded[0]}, unloadRes.Unloaded)
	require.Equal(t, []string{"mcp__nope__missing"}, unloadRes.NotLoaded)
	require.Empty(t, unloadRes.Remaining)
}

// A connector that answers is healthy even when it lists no tools, so an earlier failure's status
// does not stay on it.
func TestMCPDiscovery_AnEmptyToolListIsHealthy(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req["id"], "result": map[string]any{"tools": []any{}}})
	}))
	defer srv.Close()
	agent, chatCtx, id, cleanup := newMCPLifecycleAgentFixture(t, srv.URL)
	defer cleanup()

	discover := func(status, reason string) *models.MCPServer {
		require.NoError(t, agent.ds.UpdateMCPServerRuntimeState(ctx, chatCtx.userID, id, status, reason, 3, nil, nil))
		servers, err := agent.ds.ListChatMCPServers(ctx, chatCtx.userID, chatCtx.chat.ID)
		require.NoError(t, err)
		specs, _ := agent.discoverMCPFunctionToolSpecs(ctx, chatCtx.userID, servers, mcpclient.SessionState{})
		require.Empty(t, specs)
		servers, err = agent.ds.ListChatMCPServers(ctx, chatCtx.userID, chatCtx.chat.ID)
		require.NoError(t, err)
		require.Len(t, servers, 1)
		return servers[0]
	}

	got := discover(models.MCPServerStatusRefreshError, "server returned 503")
	require.Equal(t, models.MCPServerStatusActive, got.Status)
	require.Empty(t, got.StatusReason)
	require.Zero(t, got.ToolCount)
	require.NotNil(t, got.LastHealthyAt)

	got = discover(models.MCPServerStatusNeedsMoreAccess, "sign in again")
	require.Equal(t, models.MCPServerStatusNeedsMoreAccess, got.Status, "more access is still needed until a sign-in")
	require.Equal(t, "sign in again", got.StatusReason)
}

func TestMCPLifecycleTools_UnloadAllWithoutServerID(t *testing.T) {
	ctx := context.Background()
	srv := newTestMCPRPCServer()
	defer srv.Close()

	agent, chatCtx, mcpServerID, cleanup := newMCPLifecycleAgentFixture(t, srv.URL)
	defer cleanup()

	loadAll, _ := json.Marshal(map[string]any{
		"mcp_server_id": mcpServerID.String(),
		"tools":         []string{"all"},
	})
	_, err := agent.loadMCPToolsTool(ctx, chatCtx, loadAll)
	require.NoError(t, err)

	out, err := agent.unloadMCPToolsTool(ctx, chatCtx, []byte(`{"tools":["*"]}`))
	require.NoError(t, err)
	var res mcpToolLifecycleResult
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	require.Contains(t, res.Note, "Unloaded all tools")
}

func TestLoadMCPToolsTool_ServerNotConnected(t *testing.T) {
	ctx := context.Background()
	srv := newTestMCPRPCServer()
	defer srv.Close()

	agent, chatCtx, _, cleanup := newMCPLifecycleAgentFixture(t, srv.URL)
	defer cleanup()

	raw, _ := json.Marshal(map[string]any{
		"mcp_server_id": uuid.NewString(),
		"tools":         []string{"search"},
	})
	out, err := agent.loadMCPToolsTool(ctx, chatCtx, raw)
	require.NoError(t, err)
	require.Contains(t, out, "not available in this chat")
}

// newSkillOnlyConnector creates a connector that is NOT attached to the fixture thread and links it
// to a new skill (ritual), the way "Also attach to skills" does. It returns the connector and skill IDs.
func newSkillOnlyConnector(t *testing.T, agent *Agent, chatCtx *chatContext, serverURL string) (connectorID, skillID uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	connector, err := agent.ds.CreateMCPServer(ctx, chatCtx.userID, models.MCPServer{
		Name:        "skill-tracker",
		Description: "reachable only through a skill",
		ServerURL:   serverURL,
	})
	require.NoError(t, err)
	skill, err := agent.ds.CreateRitual(ctx, chatCtx.userID, models.Ritual{
		Name:         "tracking",
		Description:  "uses the tracker",
		Content:      "use it",
		MCPServerIDs: &[]uuid.UUID{connector.ID},
	})
	require.NoError(t, err)
	return connector.ID, skill.ID
}

func mcpToolNames(specs []agenttools.FunctionToolSpec) []string {
	names := make([]string, 0, len(specs))
	for _, spec := range specs {
		names = append(names, spec.Name)
	}
	return names
}

// A connector reached only through the active skill (Mode or /skill) is registered for the turn,
// so it must also show up in list, be loadable, and be callable.
func TestMCPLifecycleTools_SkillOnlyConnectorListLoadCall(t *testing.T) {
	ctx := context.Background()
	srv := newTestMCPRPCServer()
	defer srv.Close()

	agent, chatCtx, threadServerID, cleanup := newMCPLifecycleAgentFixture(t, srv.URL)
	defer cleanup()
	agent.listTool = agenttools.NewListTool(agent.ds, zap.NewNop())
	agent.listTool.SetMCPDiscoverer(agent.mcpClient)
	skillServerID, skillID := newSkillOnlyConnector(t, agent, chatCtx, srv.URL)

	// Turn preparation fills the in-scope cache (thread-attached + the skill's connector).
	specs := agent.prepareTurnMCPToolSpecs(ctx, chatCtx, chatCtx.userID, chatCtx.chat.ID, []uuid.UUID{skillID})
	require.Len(t, specs, 4, "two tools from each of the two connectors are registered")
	require.Len(t, chatCtx.mcpServers, 2)

	// list(kind="mcp_servers") shows both.
	listOut, _, err := agent.toolHandlers(chatCtx)["list"](ctx, []byte(`{"kind":"mcp_servers"}`))
	require.NoError(t, err)
	require.Contains(t, listOut, skillServerID.String())
	require.Contains(t, listOut, threadServerID.String())

	// load_tools resolves the skill-only connector.
	loadRaw, _ := json.Marshal(map[string]any{"mcp_server_id": skillServerID.String(), "tools": []string{"search"}})
	out, err := agent.loadMCPToolsTool(ctx, chatCtx, loadRaw)
	require.NoError(t, err)
	var loadRes mcpToolLifecycleResult
	require.NoError(t, json.Unmarshal([]byte(out), &loadRes))
	require.Empty(t, loadRes.Error)
	require.Len(t, loadRes.Loaded, 1)

	// ...and the loaded tool is callable (dispatch gating sees the same scope).
	got, _, err := agent.dispatchMCPToolUse(ctx, chatCtx, provider.ToolUse{Name: loadRes.Loaded[0], Input: json.RawMessage(`{}`)})
	require.NoError(t, err)
	require.Equal(t, "called", got)

	// An uncached chatCtx (cache miss) still reaches the skill connector via mcpRitualIDs.
	fresh := &chatContext{userID: chatCtx.userID, chat: chatCtx.chat, mcpRitualIDs: []uuid.UUID{skillID}}
	got, _, err = agent.dispatchMCPToolUse(ctx, fresh, provider.ToolUse{Name: loadRes.Loaded[0], Input: json.RawMessage(`{}`)})
	require.NoError(t, err)
	require.Equal(t, "called", got)
}

// Loaded state is per chat and persists across Mode changes; once the skill is no longer active the
// connector is out of scope: not sent, not listed, not loadable, not callable. Re-activating the
// skill brings the still-loaded tools back.
func TestMCPLifecycleTools_SkillConnectorOutOfScopeAfterModeSwitch(t *testing.T) {
	ctx := context.Background()
	srv := newTestMCPRPCServer()
	defer srv.Close()

	agent, chatCtx, _, cleanup := newMCPLifecycleAgentFixture(t, srv.URL)
	defer cleanup()
	agent.listTool = agenttools.NewListTool(agent.ds, zap.NewNop())
	agent.listTool.SetMCPDiscoverer(agent.mcpClient)
	skillServerID, skillID := newSkillOnlyConnector(t, agent, chatCtx, srv.URL)

	agent.prepareTurnMCPToolSpecs(ctx, chatCtx, chatCtx.userID, chatCtx.chat.ID, []uuid.UUID{skillID})
	loadRaw, _ := json.Marshal(map[string]any{"mcp_server_id": skillServerID.String(), "tools": []string{"search"}})
	out, err := agent.loadMCPToolsTool(ctx, chatCtx, loadRaw)
	require.NoError(t, err)
	var loadRes mcpToolLifecycleResult
	require.NoError(t, json.Unmarshal([]byte(out), &loadRes))
	require.Len(t, loadRes.Loaded, 1)
	toolName := loadRes.Loaded[0]

	// Next turn: the Mode (skill) is gone.
	specs := agent.prepareTurnMCPToolSpecs(ctx, chatCtx, chatCtx.userID, chatCtx.chat.ID, nil)
	require.NotContains(t, mcpToolNames(specs), toolName, "out-of-scope tools are not sent")
	require.Len(t, specs, 2, "only the thread-attached connector's tools are sent")

	listOut, _, err := agent.toolHandlers(chatCtx)["list"](ctx, []byte(`{"kind":"mcp_servers"}`))
	require.NoError(t, err)
	require.NotContains(t, listOut, skillServerID.String())

	out, err = agent.loadMCPToolsTool(ctx, chatCtx, loadRaw)
	require.NoError(t, err)
	require.Contains(t, out, "not available in this chat")

	_, _, err = agent.dispatchMCPToolUse(ctx, chatCtx, provider.ToolUse{Name: toolName, Input: json.RawMessage(`{}`)})
	require.ErrorContains(t, err, "not in scope")

	// The loaded state was kept, so switching back restores access without a new load.
	specs = agent.prepareTurnMCPToolSpecs(ctx, chatCtx, chatCtx.userID, chatCtx.chat.ID, []uuid.UUID{skillID})
	require.Contains(t, mcpToolNames(specs), toolName)
	got, _, err := agent.dispatchMCPToolUse(ctx, chatCtx, provider.ToolUse{Name: toolName, Input: json.RawMessage(`{}`)})
	require.NoError(t, err)
	require.Equal(t, "called", got)
}

// On a cache miss dispatch resolves the scope before deciding why a call is refused, so the message
// matches the real scope: "not loaded" for an in-scope connector, "not in scope" once the skill that
// brought the connector is no longer active.
func TestDispatchMCPToolUse_CacheMissRefusalReasonFollowsResolvedScope(t *testing.T) {
	ctx := context.Background()
	srv := newTestMCPRPCServer()
	defer srv.Close()

	agent, chatCtx, _, cleanup := newMCPLifecycleAgentFixture(t, srv.URL)
	defer cleanup()
	skillServerID, skillID := newSkillOnlyConnector(t, agent, chatCtx, srv.URL)

	agent.prepareTurnMCPToolSpecs(ctx, chatCtx, chatCtx.userID, chatCtx.chat.ID, []uuid.UUID{skillID})
	loadRaw, _ := json.Marshal(map[string]any{"mcp_server_id": skillServerID.String(), "tools": []string{"search"}})
	out, err := agent.loadMCPToolsTool(ctx, chatCtx, loadRaw)
	require.NoError(t, err)
	var loadRes mcpToolLifecycleResult
	require.NoError(t, json.Unmarshal([]byte(out), &loadRes))
	require.Len(t, loadRes.Loaded, 1)
	loaded := loadRes.Loaded[0]
	notLoaded := strings.TrimSuffix(loaded, "search") + "get"

	// Cache miss, skill still active: the connector is in scope, its other tool was never loaded.
	fresh := &chatContext{userID: chatCtx.userID, chat: chatCtx.chat, mcpRitualIDs: []uuid.UUID{skillID}}
	_, _, err = agent.dispatchMCPToolUse(ctx, fresh, provider.ToolUse{Name: notLoaded, Input: json.RawMessage(`{}`)})
	require.ErrorContains(t, err, "is not loaded for this chat")
	require.NotContains(t, err.Error(), "not in scope")

	// Cache miss, skill gone: the loaded tool's connector is out of scope.
	fresh = &chatContext{userID: chatCtx.userID, chat: chatCtx.chat}
	_, _, err = agent.dispatchMCPToolUse(ctx, fresh, provider.ToolUse{Name: loaded, Input: json.RawMessage(`{}`)})
	require.ErrorContains(t, err, "not in scope")
}

// A failure to resolve the in-scope connectors is reported, not treated as "no connectors".
func TestDispatchMCPToolUse_ScopeResolveFailureIsReported(t *testing.T) {
	ctx := context.Background()
	srv := newTestMCPRPCServer()
	defer srv.Close()

	agent, chatCtx, _, cleanup := newMCPLifecycleAgentFixture(t, srv.URL)
	cleanup() // closes the database, so reading the thread's connectors fails

	fresh := &chatContext{userID: chatCtx.userID, chat: chatCtx.chat}
	_, _, err := agent.dispatchMCPToolUse(ctx, fresh, provider.ToolUse{Name: "mcp__tracker__search", Input: json.RawMessage(`{}`)})
	require.ErrorContains(t, err, "unable to resolve the connectors")
}

func newMCPLifecycleAgentFixture(t *testing.T, serverURL string, opts ...func(*models.MCPServer)) (*Agent, *chatContext, uuid.UUID, func()) {
	t.Helper()
	ctx := context.Background()

	db, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?mode=memory&_fk=1", uuid.NewString()))
	require.NoError(t, err)
	drv := entsql.OpenDB(dialect.SQLite, db)
	client := ent.NewClient(ent.Driver(drv))

	for _, stmt := range []string{
		`CREATE TABLE users (
			id uuid PRIMARY KEY,
			created_at datetime NOT NULL,
			updated_at datetime NOT NULL,
			username text NOT NULL UNIQUE,
			email text NOT NULL UNIQUE,
			password_hash text NOT NULL,
			cognito_sub text UNIQUE,
			first_name text,
			last_name text,
			timezone text NOT NULL DEFAULT 'America/New_York',
			current_timezone text,
			current_timezone_changes json,
			current_timezone_reported_at datetime,
			timezone_following_paused_at datetime,
			status text NOT NULL DEFAULT 'active',
			enable_experimental_models bool NOT NULL DEFAULT false,
			last_login datetime,
			last_seen datetime,
			terms_accepted_at datetime,
			refresh_token_id text,
			deletion_scheduled_for datetime,
			release_notes_seen_at datetime,
			early_access bool NOT NULL DEFAULT false
		)`,
		`CREATE TABLE chats (
			id uuid PRIMARY KEY,
			created_at datetime NOT NULL,
			updated_at datetime NOT NULL,
			name text NOT NULL,
			response_id text,
			checkpoint_summary text,
			checkpoint_user_message_count integer NOT NULL DEFAULT 0,
			last_message_time datetime,
			last_checkpoint_at datetime,
			checkpoint_started_at datetime,
			disabled_tools json,
			tags json,
			is_favorite bool NOT NULL DEFAULT false,
			is_auto_mood bool NOT NULL DEFAULT true,
			archived bool NOT NULL DEFAULT false,
			chat_model uuid,
			chat_personality uuid,
			chat_active_mood uuid,
			source text,
			import_hash text,
			rehydration_state text,
			context_scope text NOT NULL DEFAULT 'account',
			user_chats uuid NOT NULL,
			reasoning_effort text,
			agent_loop text,
			voice_autoplay bool NULL,
			context_depth text NULL,
			forked_from_chat_id uuid NULL,
			forked_from_message_id uuid NULL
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
		`CREATE TABLE rituals (
			id uuid PRIMARY KEY,
			created_at datetime NOT NULL,
			updated_at datetime NOT NULL,
			name text NOT NULL,
			description text NOT NULL,
			content text NOT NULL,
			hotkeys text NOT NULL,
			slug text NOT NULL DEFAULT '',
			license text NOT NULL DEFAULT '',
			compatibility text NOT NULL DEFAULT '',
			metadata json,
			allowed_tools json,
			disable_model_invocation bool NOT NULL DEFAULT false,
			user_invocable bool NOT NULL DEFAULT true,
			ritual_personality uuid,
			user_rituals uuid NOT NULL
		)`,
		`CREATE TABLE mood_rituals (
			mood_id uuid NOT NULL,
			ritual_id uuid NOT NULL,
			PRIMARY KEY (mood_id, ritual_id)
		)`,
		`CREATE TABLE agent_job_rituals (
			agent_job_id uuid NOT NULL,
			ritual_id uuid NOT NULL,
			PRIMARY KEY (agent_job_id, ritual_id)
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
	} {
		_, err = db.Exec(stmt)
		require.NoError(t, err)
	}

	ds, err := datastore.NewDatastore(client, db, zap.NewNop(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)

	userID := uuid.New()
	chatID := uuid.New()
	now := time.Now().UTC()
	_, err = db.Exec(`INSERT INTO users (id, created_at, updated_at, username, email, password_hash) VALUES (?, ?, ?, ?, ?, ?)`,
		userID, now, now, "mcp-user", "mcp-user@example.com", "hash")
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO chats (id, created_at, updated_at, name, user_chats) VALUES (?, ?, ?, ?, ?)`,
		chatID, now, now, "test chat", userID)
	require.NoError(t, err)

	connector := models.MCPServer{
		Name:        "tracker",
		Description: "test mcp",
		ServerURL:   serverURL,
	}
	for _, opt := range opts {
		opt(&connector)
	}
	created, err := ds.CreateMCPServer(ctx, userID, connector)
	require.NoError(t, err)
	require.NoError(t, ds.AddMCPServerToChat(ctx, userID, chatID, created.ID))

	agent := &Agent{
		ds:        ds,
		logger:    zap.NewNop(),
		mcpClient: mcpclient.New(loopbackMCPHTTPClient(), nil),
	}
	chatCtx := &chatContext{
		userID: userID,
		chat:   &models.Chat{ID: chatID, UserID: userID},
	}
	return agent, chatCtx, created.ID, func() {
		_ = client.Close()
		_ = db.Close()
	}
}

func newTestMCPRPCServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		method, _ := req["method"].(string)
		switch method {
		case "initialize", "notifications/initialized":
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req["id"], "result": map[string]any{}})
		case "tools/list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req["id"],
				"result": map[string]any{
					"tools": []map[string]any{
						{
							"name":        "search",
							"description": "Search issues",
							"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
						},
						{
							"name":        "get",
							"description": "Get issue",
							"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
						},
					},
				},
			})
		case "tools/call":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req["id"],
				"result":  map[string]any{"content": []map[string]any{{"type": "text", "text": "called"}}},
			})
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
}
