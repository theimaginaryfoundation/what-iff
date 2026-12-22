package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

type mcpServerFixture struct {
	agent       *Agent
	ds          *datastore.Datastore
	client      *ent.Client
	userID      uuid.UUID
	personality *models.Personality
}

func newMCPServerFixture(t *testing.T) *mcpServerFixture {
	t.Helper()
	a, ds, client, userID, _ := newSkillsAgentFixture(t)
	ctx := context.Background()
	files := newRecordingFileStore()
	log := zap.NewNop()
	a.fileStore = files
	a.listTool = agenttools.NewListTool(ds, log)
	a.entityTool = agenttools.NewEntityTool(ds, log)
	a.archiveMemoryTool = agenttools.NewArchiveMemoryTool(ds, log)
	a.scratchpadTool = agenttools.NewScratchpadTool(ds, log)
	a.agentFileTool = agenttools.NewAgentFileTool(ds, files, log)

	row, err := client.Personality.Create().SetName("Vix").SetSystemPrompt("You are Vix.").SetScratchpad("Likes tea.").SetUserID(userID).Save(ctx)
	require.NoError(t, err)
	p, err := ds.GetPersonality(ctx, userID, row.ID)
	require.NoError(t, err)
	return &mcpServerFixture{a, ds, client, userID, p}
}

func (f *mcpServerFixture) call(t *testing.T, p *models.Personality, name, args string) (MCPServerResult, map[string]any) {
	t.Helper()
	for _, tool := range agenttools.MCPServerTools() {
		if tool.Spec.Name != name {
			continue
		}
		res, err := f.agent.CallMCPServerTool(context.Background(), MCPServerCaller{UserID: f.userID, Personality: p}, tool, json.RawMessage(args))
		require.NoError(t, err)
		var out map[string]any
		_ = json.Unmarshal([]byte(res.Text), &out)
		return res, out
	}
	t.Fatalf("%s is not served", name)
	return MCPServerResult{}, nil
}

func TestCallMCPServerTool_WritesNameNoConversation(t *testing.T) {
	f := newMCPServerFixture(t)
	ctx := context.Background()

	res, _ := f.call(t, f.personality, "entity_write", `{"action":"write","name":"Project Orchard","text":"Ships in May."}`)
	require.False(t, res.IsError, res.Text)
	page := f.client.AgentEntity.Query().OnlyX(ctx)
	require.Nil(t, page.LastChatID)
	require.Equal(t, f.personality.ID, *page.LastPersonalityID)

	_, out := f.call(t, f.personality, "entity_get", `{"names":["project orchard"]}`)
	require.Equal(t, "Ships in May.", out["entities"].([]any)[0].(map[string]any)["body"])

	res, _ = f.call(t, f.personality, "agent_file_write", `{"action":"create","path":"notes/a.md","content":"# Hi"}`)
	require.False(t, res.IsError, res.Text)
	file := f.client.FileAttachment.Query().OnlyX(ctx)
	require.Nil(t, file.CreatedByChatID)
	require.Equal(t, f.personality.ID, *file.CreatedByPersonalityID)
	res, _ = f.call(t, f.personality, "agent_file_write", `{"action":"append","file":"notes/a.md","content":"more"}`)
	require.False(t, res.IsError, "the personality can go on with its own file: %s", res.Text)
	_, out = f.call(t, nil, "agent_file_read", `{"action":"read","file":"notes/a.md"}`)
	require.Contains(t, out["content"], "more")

	mem := f.client.Memory.Create().SetContent("Lives in Berlin").SetScope("User").SetOwnerID(f.userID).SaveX(ctx)
	res, _ = f.call(t, nil, "archive_memory", `{"memory_id":"`+mem.ID.String()+`","reason":"moved"}`)
	require.False(t, res.IsError, res.Text)
	mem = f.client.Memory.GetX(ctx, mem.ID)
	require.NotNil(t, mem.ArchivedAt)
	require.Nil(t, mem.ArchivedByChatID)
}

// The memory an outside agent saves reaches every conversation: it is account-wide whatever the call
// asked, belongs to no conversation, and is filed on the pages it is about.
func TestCallMCPServerTool_CreateMemory(t *testing.T) {
	f := newMCPServerFixture(t)
	ctx := context.Background()
	vector := make([]float32, 1536)
	vector[0] = 1
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": []any{map[string]any{"object": "embedding", "index": 0, "embedding": vector}}})
	}))
	t.Cleanup(srv.Close)
	oai := openai.NewClient(option.WithBaseURL(srv.URL), option.WithAPIKey("test-key"), option.WithMaxRetries(0))
	f.agent.memoryTool = agenttools.NewVectorStoreMemoryTool(f.ds, &oai, zap.NewNop())

	res, out := f.call(t, f.personality, "create_memory", `{"content":"Allergic to peanuts","scope":"Chat","about":["Health"]}`)
	require.False(t, res.IsError, res.Text)
	require.Equal(t, "User", out["scope"])
	mem := f.client.Memory.Query().OnlyX(ctx)
	require.Equal(t, "Allergic to peanuts", mem.Content)
	require.EqualValues(t, "User", mem.Scope)
	require.Zero(t, mem.QueryChat().CountX(ctx))
	require.Contains(t, f.client.AgentEntity.Query().OnlyX(ctx).Body, "Allergic to peanuts")
}

// A Chat-scoped memory that has lost its conversation has no chat id either; that must not make it
// this caller's.
func TestCallMCPServerTool_ChatMemoriesAreNotTheCallers(t *testing.T) {
	f := newMCPServerFixture(t)
	mem := f.client.Memory.Create().SetContent("x").SetScope("Chat").SetOwnerID(f.userID).SaveX(context.Background())
	res, _ := f.call(t, nil, "archive_memory", `{"memory_id":"`+mem.ID.String()+`"}`)
	require.True(t, res.IsError, "a refusal in the tool's JSON is flagged for the client")
	require.Contains(t, res.Text, "another conversation")
}

func TestCallMCPServerTool_Personality(t *testing.T) {
	f := newMCPServerFixture(t)

	_, out := f.call(t, f.personality, "get_personality", ``)
	require.Equal(t, map[string]any{"id": f.personality.ID.String(), "name": "Vix", "system_prompt": "You are Vix.", "scratchpad": "Likes tea."}, out)

	res, _ := f.call(t, f.personality, "update_scratchpad", `{"content":"Moved to Lisbon."}`)
	require.False(t, res.IsError, res.Text)
	p, err := f.ds.GetPersonality(context.Background(), f.userID, f.personality.ID)
	require.NoError(t, err)
	require.Contains(t, p.Scratchpad, "Likes tea.")
	require.Contains(t, p.Scratchpad, "Moved to Lisbon.")

	for _, name := range []string{"get_personality", "update_scratchpad", "agent_file_write"} {
		res, _ := f.call(t, nil, name, `{}`)
		require.True(t, res.IsError, name)
		require.Contains(t, res.Text, "personality", name)
	}
}

func TestCallMCPServerTool_ListsOnlyTheAccounts(t *testing.T) {
	f := newMCPServerFixture(t)
	other := f.client.User.Create().SetUsername("other").SetEmail("other@example.com").SetPasswordHash("h").SaveX(context.Background())
	f.client.Personality.Create().SetName("Not yours").SetSystemPrompt("s").SetUserID(other.ID).SaveX(context.Background())

	res, out := f.call(t, nil, "list", `{"kind":"personalities"}`)
	require.False(t, res.IsError)
	require.Len(t, out["items"], 1)
	require.Equal(t, "Vix", out["items"].([]any)[0].(map[string]any)["name"])
	require.NotContains(t, res.Text, "You are Vix.", "prompts come only from get_personality")
}

func TestCallMCPServerTool_NeedsAUser(t *testing.T) {
	_, err := (&Agent{}).CallMCPServerTool(context.Background(), MCPServerCaller{}, agenttools.MCPServerTools()[0], nil)
	require.Error(t, err)
}
