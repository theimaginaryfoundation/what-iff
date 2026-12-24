package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/schema"
	"github.com/google/uuid"
	_ "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/ent/migrate"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/skills"
)

// newSkillsAgentFixture builds an agent over an in-memory sqlite datastore with the generated
// schema (minus the pgvector tables), one user and one chat, for skill lifecycle tests.
func newSkillsAgentFixture(t *testing.T) (*Agent, *datastore.Datastore, *ent.Client, uuid.UUID, *models.Chat) {
	t.Helper()
	// A file in WAL mode rather than a shared-cache in-memory database: background workers (a
	// queued turn's job) write while the test reads, and shared cache answers that collision with
	// "database table is locked" at once, which no busy timeout covers. WAL lets readers through, and
	// the busy timeout with immediate write transactions makes writers wait their turn instead.
	db, err := sql.Open("sqlite3", "file:"+filepath.Join(t.TempDir(), "agent.db")+"?_fk=1&_journal_mode=WAL&_busy_timeout=10000&_txlock=immediate")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	drv := entsql.OpenDB(dialect.SQLite, db)
	m, err := schema.NewMigrate(drv)
	require.NoError(t, err)
	var tables []*schema.Table
	for _, tb := range migrate.Tables {
		if tb.Name == "embeddings" || tb.Name == "file_chunks" {
			continue
		}
		tables = append(tables, tb)
	}
	require.NoError(t, m.Create(context.Background(), tables...))
	client := ent.NewClient(ent.Driver(drv))
	t.Cleanup(func() { _ = client.Close() })

	userID := uuid.New()
	require.NoError(t, client.User.Create().
		SetID(userID).
		SetUsername("skills-"+userID.String()[:8]).
		SetEmail("skills-"+userID.String()[:8]+"@example.com").
		SetPasswordHash("hash").
		Exec(context.Background()))
	chatRow, err := client.Chat.Create().SetName("c").SetOwnerID(userID).Save(context.Background())
	require.NoError(t, err)

	ds, err := datastore.NewDatastore(client, db, zap.NewNop(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)
	a := &Agent{ds: ds, logger: zap.NewNop()}
	chat := &models.Chat{ID: chatRow.ID, UserID: userID, ToolsEnabled: true}
	return a, ds, client, userID, chat
}

func boolPtr(b bool) *bool { return &b }

func createTestSkill(t *testing.T, ds *datastore.Datastore, userID uuid.UUID, r models.Ritual) *models.Ritual {
	t.Helper()
	if r.Description == "" {
		r.Description = "Use when testing " + r.Name + "."
	}
	if r.Content == "" {
		r.Content = "Instructions for " + r.Name + "."
	}
	created, err := ds.CreateRitual(context.Background(), userID, r)
	require.NoError(t, err)
	return created
}

func TestFormatSkillsSegment(t *testing.T) {
	require.Empty(t, formatSkillsSegment(nil))
	require.Empty(t, formatSkillsSegment([]*models.Ritual{{Slug: "empty", Content: "  "}}))
	got := formatSkillsSegment([]*models.Ritual{{Slug: "pdf-forms", Content: "Fill the form."}, {Name: "No Slug Yet", Content: "Body."}})
	require.True(t, strings.HasPrefix(got, skillsSegmentPreamble+"\n\n"))
	require.Contains(t, got, "<skill name=\"pdf-forms\">\nFill the form.\n</skill>")
	require.Contains(t, got, "<skill name=\"no-slug-yet\">\nBody.\n</skill>")
}

func TestRenderSkillsIndex_BudgetTiers(t *testing.T) {
	s := &turnSkills{usedEarlier: map[uuid.UUID]struct{}{}}
	hidden := &models.Ritual{ID: uuid.New(), Slug: "hidden", Description: "never listed", DisableModelInvocation: boolPtr(true)}
	active := &models.Ritual{ID: uuid.New(), Slug: "active", Description: "already active"}
	used := &models.Ritual{ID: uuid.New(), Slug: "notes", Description: "Keep notes. Use when the user wants something written down for later."}
	long := &models.Ritual{ID: uuid.New(), Slug: "pdf-forms", Description: strings.Repeat("Fill PDF forms from data. ", 20)}
	s.inScope = []*models.Ritual{long, hidden, active, used}
	s.active = []*models.Ritual{active}
	s.usedEarlier[used.ID] = struct{}{}

	full := renderSkillsIndex(s, 0)
	require.Contains(t, full, "- notes: Keep notes.")
	require.Contains(t, full, "notes: Keep notes. Use when the user wants something written down for later."+skillsIndexUsedEarlierMark)
	require.Contains(t, full, "- pdf-forms: Fill PDF forms")
	require.NotContains(t, full, "hidden")
	require.NotContains(t, full, "- active")
	require.True(t, strings.Index(full, "- notes") < strings.Index(full, "- pdf-forms"), "sorted by slug")

	// A tight budget shortens descriptions, then drops them; slugs always stay.
	short := renderSkillsIndex(s, skills.EstimateTokens(full)-20)
	require.Contains(t, short, "- pdf-forms: ")
	require.Contains(t, short, "…")
	require.Less(t, len(short), len(full))

	slugsOnly := renderSkillsIndex(s, 20)
	require.Contains(t, slugsOnly, "\n- notes"+skillsIndexUsedEarlierMark)
	require.Contains(t, slugsOnly, "\n- pdf-forms")
	require.NotContains(t, slugsOnly, "Fill PDF")
	require.Contains(t, slugsOnly, "Descriptions left out")

	require.Empty(t, renderSkillsIndex(&turnSkills{inScope: []*models.Ritual{active}, active: []*models.Ritual{active}}, 0), "nothing to list when every skill is active")
}

func TestPrepareTurnSkills_ScopeLoadedActiveAndIndex(t *testing.T) {
	a, ds, client, userID, chat := newSkillsAgentFixture(t)
	ctx := context.Background()
	pdf := createTestSkill(t, ds, userID, models.Ritual{Name: "PDF Forms"})
	notes := createTestSkill(t, ds, userID, models.Ritual{Name: "Notes"})
	hidden := createTestSkill(t, ds, userID, models.Ritual{Name: "Hidden", DisableModelInvocation: boolPtr(true)})
	modeSkill := createTestSkill(t, ds, userID, models.Ritual{Name: "Mode Skill"})
	_, err := ds.AddChatLoadedSkills(ctx, userID, chat.ID, []uuid.UUID{notes.ID})
	require.NoError(t, err)

	chatCtx := &chatContext{userID: userID, chat: chat, activeMoodRituals: []*models.Ritual{modeSkill}}
	msg := &models.ChatMessage{ChatID: chat.ID, Rituals: []*models.Ritual{{ID: pdf.ID}}}
	a.prepareTurnSkills(ctx, userID, chatCtx, msg)

	s := chatCtx.skills
	require.Len(t, s.inScope, 4)
	require.Equal(t, []uuid.UUID{notes.ID}, chatCtx.loadedSkillIDs())
	var activeSlugs []string
	for _, r := range chatCtx.activeSkills() {
		activeSlugs = append(activeSlugs, r.Slug)
	}
	require.Equal(t, []string{"mode-skill", "notes", "pdf-forms"}, activeSlugs, "loaded ∪ mode ∪ message, sorted by slug")
	require.False(t, chatCtx.skillLoadOffered(), "every loadable skill is active, so load_skill has nothing to load")
	require.True(t, chatCtx.skillUnloadOffered(), "notes is loaded")
	policy := a.buildTurnToolPolicy(ctx, chatCtx, userID, msg)
	require.True(t, policy.disabledTools[agenttools.LoadSkillToolSpec.Name])
	require.False(t, policy.disabledTools[agenttools.UnloadSkillToolSpec.Name])

	index := a.skillsIndexDeveloperContext(chatCtx)
	require.NotContains(t, index, "pdf-forms", "active skills are not listed")
	require.NotContains(t, index, "notes")
	require.NotContains(t, index, hidden.Slug, "disable_model_invocation keeps a skill out of the index")
	require.Equal(t, "", index, "every listable skill is active, so there is no index")

	// A fresh turn without the message's skill: pdf-forms is listed and marked as used earlier
	// once a message in the thread invoked it.
	_, err = client.ChatMessage.Create().SetMessage("hi").SetOrigin(chatmessage.OriginUser).SetChatID(chat.ID).AddRitualIDs(pdf.ID).Save(ctx)
	require.NoError(t, err)
	next := &chatContext{userID: userID, chat: chat}
	a.prepareTurnSkills(ctx, userID, next, &models.ChatMessage{ChatID: chat.ID})
	index = a.skillsIndexDeveloperContext(next)
	require.Contains(t, index, "- pdf-forms: Use when testing PDF Forms."+skillsIndexUsedEarlierMark)
	require.Contains(t, index, "- mode-skill: ")
	require.NotContains(t, index, "- notes", "loaded skills are active, not listed")

	// The policy brings the loaded skill into the connector scope and offers the skill tools.
	policy = a.buildTurnToolPolicy(ctx, next, userID, &models.ChatMessage{})
	require.Contains(t, policy.ritualIDs, notes.ID)
	require.False(t, policy.disabledTools[agenttools.LoadSkillToolSpec.Name])

	// Nothing loaded: unload_skill is not offered.
	_, err = ds.RemoveChatLoadedSkills(ctx, userID, chat.ID, []uuid.UUID{notes.ID})
	require.NoError(t, err)
	bare := &chatContext{userID: userID, chat: chat}
	a.prepareTurnSkills(ctx, userID, bare, &models.ChatMessage{ChatID: chat.ID})
	require.True(t, bare.skillLoadOffered())
	require.False(t, bare.skillUnloadOffered())

	// A sandboxed chat sees nothing.
	sandboxed := &chatContext{userID: userID, chat: &models.Chat{ID: chat.ID, UserID: userID, ContextScope: sandboxScope(true)}}
	a.prepareTurnSkills(ctx, userID, sandboxed, msg)
	require.Empty(t, sandboxed.activeSkills())
	require.False(t, sandboxed.skillLoadOffered())
	require.False(t, sandboxed.skillUnloadOffered())
	require.Nil(t, sandboxed.loadedSkillIDs())
}

func TestLoadAndUnloadSkillTools(t *testing.T) {
	a, ds, _, userID, chat := newSkillsAgentFixture(t)
	ctx := context.Background()
	tools := []string{"web_search", "find_context", "not_a_tool"}
	pdf := createTestSkill(t, ds, userID, models.Ritual{Name: "PDF Forms", AllowedTools: &tools, Compatibility: strPtr("needs pypdf")})
	hidden := createTestSkill(t, ds, userID, models.Ritual{Name: "Hidden", DisableModelInvocation: boolPtr(true)})
	modeSkill := createTestSkill(t, ds, userID, models.Ritual{Name: "Mode Skill"})

	chatCtx := &chatContext{userID: userID, chat: chat, activeMoodRituals: []*models.Ritual{modeSkill}}
	a.prepareTurnSkills(ctx, userID, chatCtx, &models.ChatMessage{ChatID: chat.ID})
	offered := gatedOffered("web_search", "find_context", agenttools.LoadSkillToolSpec.Name)
	chatCtx.setOfferedTools(offered)
	a.prepareTurnLoadableTools(ctx, chatCtx, offered)

	// Unknown and non-model-invocable slugs are refused; the mode's skill is already active.
	out, err := a.loadSkillTool(ctx, chatCtx, []byte(`{"skills":["nope","`+hidden.Slug+`","mode-skill"]}`))
	require.NoError(t, err)
	var res skillLifecycleResult
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	require.Empty(t, res.Loaded)
	require.Equal(t, []string{"nope", hidden.Slug}, res.Unknown)
	require.Equal(t, []string{"mode-skill"}, res.AlreadyActive)

	// Loading returns the instructions, loads the allowed built-in tool, reports the rest.
	out, err = a.loadSkillTool(ctx, chatCtx, []byte(`{"skills":["pdf-forms"]}`))
	require.NoError(t, err)
	res = skillLifecycleResult{}
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	require.Len(t, res.Loaded, 1)
	got := res.Loaded[0]
	require.Equal(t, "pdf-forms", got.Slug)
	require.Contains(t, got.Instructions, "<skill name=\"pdf-forms\">\nInstructions for PDF Forms.\n</skill>")
	require.Equal(t, "needs pypdf", got.Compatibility)
	require.Equal(t, []string{"web_search"}, got.ToolsLoaded)
	require.Equal(t, []string{"find_context"}, got.ToolsAvailable)
	require.Equal(t, []string{"not_a_tool"}, got.ToolsNotAvailable)
	require.False(t, chatCtx.builtinToolNeedsLoad("web_search"), "allowed_tools are loaded with the skill")

	require.Equal(t, []uuid.UUID{pdf.ID}, chatCtx.loadedSkillIDs())
	stored, err := ds.ListChatLoadedSkillIDs(ctx, userID, chat.ID)
	require.NoError(t, err)
	require.Equal(t, []uuid.UUID{pdf.ID}, stored, "persisted for later turns")
	require.True(t, chatCtx.skills.isActive(pdf.ID))

	// Loading it again is a no-op.
	out, err = a.loadSkillTool(ctx, chatCtx, []byte(`{"skills":["pdf-forms"]}`))
	require.NoError(t, err)
	res = skillLifecycleResult{}
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	require.Equal(t, []string{"pdf-forms"}, res.AlreadyActive)

	// The next turn injects it; the index no longer lists it.
	turn2 := &chatContext{userID: userID, chat: chat}
	a.prepareTurnSkills(ctx, userID, turn2, &models.ChatMessage{ChatID: chat.ID})
	require.Equal(t, []uuid.UUID{pdf.ID}, turn2.loadedSkillIDs())
	mc := &provider.ModelContext{}
	appendSkillsContext(mc, turn2.activeSkills(), a.skillsIndexDeveloperContext(turn2))
	var kinds []provider.ModelContextSegmentKind
	for _, seg := range mc.Segments {
		kinds = append(kinds, seg.Kind)
	}
	require.Equal(t, []provider.ModelContextSegmentKind{provider.SegmentKindSkills, provider.SegmentKindSkillsIndex}, kinds)
	require.Contains(t, mc.Segments[0].Content, "<skill name=\"pdf-forms\">")
	require.NotContains(t, mc.Segments[1].Content, "pdf-forms")

	// Unloading: the mode's skill is not loaded state; "all" clears what load_skill loaded.
	out, err = a.unloadSkillTool(ctx, turn2, []byte(`{"skills":["mode-skill"]}`))
	require.NoError(t, err)
	res = skillLifecycleResult{}
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	require.Equal(t, []string{"mode-skill"}, res.NotLoaded)
	out, err = a.unloadSkillTool(ctx, turn2, []byte(`{"skills":["all"]}`))
	require.NoError(t, err)
	res = skillLifecycleResult{}
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	require.Equal(t, []string{"pdf-forms"}, res.Unloaded)
	require.Empty(t, turn2.loadedSkillIDs())
	stored, err = ds.ListChatLoadedSkillIDs(ctx, userID, chat.ID)
	require.NoError(t, err)
	require.Empty(t, stored)
}

// A skill can be loaded and also belong to the mode. Unloading it forgets the load; the mode keeps it
// active for this turn, so it is not offered for loading again.
func TestUnloadSkill_KeepsAModesSkillActive(t *testing.T) {
	a, ds, _, userID, chat := newSkillsAgentFixture(t)
	ctx := context.Background()
	notes := createTestSkill(t, ds, userID, models.Ritual{Name: "Notes"})
	other := createTestSkill(t, ds, userID, models.Ritual{Name: "Other"})
	_, err := ds.AddChatLoadedSkills(ctx, userID, chat.ID, []uuid.UUID{notes.ID})
	require.NoError(t, err)

	chatCtx := &chatContext{userID: userID, chat: chat, activeMoodRituals: []*models.Ritual{notes}}
	a.prepareTurnSkills(ctx, userID, chatCtx, &models.ChatMessage{ChatID: chat.ID})
	_, err = a.loadSkillTool(ctx, chatCtx, []byte(`{"skills":["other"]}`))
	require.NoError(t, err)

	_, err = a.unloadSkillTool(ctx, chatCtx, []byte(`{"skills":["all"]}`))
	require.NoError(t, err)
	require.Empty(t, chatCtx.loadedSkillIDs())
	require.True(t, chatCtx.skills.isActive(notes.ID), "the mode's skill stays for the turn")
	require.False(t, chatCtx.skills.isActive(other.ID))
	require.Equal(t, []string{"other"}, loadableSkillSlugs(chatCtx.skills))
}

func TestLoadSkillTool_ListsBundleFilesAndLoadsFileRead(t *testing.T) {
	a, ds, _, userID, chat := newSkillsAgentFixture(t)
	ctx := context.Background()
	pdf := createTestSkill(t, ds, userID, models.Ritual{Name: "PDF Forms"})
	folder, name, err := datastore.SkillFileFolder(pdf.Slug, "references/FORMS.md")
	require.NoError(t, err)
	_, err = ds.CreateSkillFile(ctx, userID, pdf.ID, folder, name, datastore.SkillFileObject{Key: "users/u/skills/s/forms.md", FileType: "text/markdown", Size: 4})
	require.NoError(t, err)
	plain := createTestSkill(t, ds, userID, models.Ritual{Name: "Plain"})

	chatCtx := &chatContext{userID: userID, chat: chat}
	a.prepareTurnSkills(ctx, userID, chatCtx, &models.ChatMessage{ChatID: chat.ID})
	offered := gatedOffered(agenttools.AgentFileReadToolSpec.Name, agenttools.LoadSkillToolSpec.Name)
	chatCtx.setOfferedTools(offered)
	a.prepareTurnLoadableTools(ctx, chatCtx, offered)

	out, err := a.loadSkillTool(ctx, chatCtx, []byte(`{"skills":["pdf-forms","plain"]}`))
	require.NoError(t, err)
	var res skillLifecycleResult
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	require.Len(t, res.Loaded, 2)
	byslug := map[string]loadedSkillResult{}
	for _, item := range res.Loaded {
		byslug[item.Slug] = item
	}
	require.Equal(t, []string{"skills/pdf-forms/references/FORMS.md"}, byslug["pdf-forms"].Resources)
	require.Equal(t, []string{agenttools.AgentFileReadToolSpec.Name}, byslug["pdf-forms"].ToolsLoaded, "a bundle with files loads agent_file_read")
	require.Empty(t, byslug["plain"].Resources)
	require.Empty(t, byslug["plain"].ToolsLoaded)
	require.Contains(t, res.Note, "skills/pdf-forms/references/FORMS.md")
	require.False(t, chatCtx.builtinToolNeedsLoad(agenttools.AgentFileReadToolSpec.Name))
	_ = plain
}

func TestLoadSkillTool_ScriptsNoteWithoutARunner(t *testing.T) {
	a, ds, _, userID, chat := newSkillsAgentFixture(t)
	ctx := context.Background()
	scripted := createTestSkill(t, ds, userID, models.Ritual{Name: "Scripted", Compatibility: strPtr("needs python")})
	folder, name, err := datastore.SkillFileFolder(scripted.Slug, "scripts/run.py")
	require.NoError(t, err)
	_, err = ds.CreateSkillFile(ctx, userID, scripted.ID, folder, name, datastore.SkillFileObject{Key: "users/u/skills/s/run.py", FileType: "text/x-python", Size: 4})
	require.NoError(t, err)

	chatCtx := &chatContext{userID: userID, chat: chat}
	a.prepareTurnSkills(ctx, userID, chatCtx, &models.ChatMessage{ChatID: chat.ID})
	chatCtx.setOfferedTools(gatedOffered(agenttools.LoadSkillToolSpec.Name))

	prev := skillScriptsRunnableForChat
	t.Cleanup(func() { skillScriptsRunnableForChat = prev })
	skillScriptsRunnableForChat = nil
	out, err := a.loadSkillTool(ctx, chatCtx, []byte(`{"skills":["scripted"]}`))
	require.NoError(t, err)
	var res skillLifecycleResult
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	require.Len(t, res.Loaded, 1)
	require.Equal(t, skillScriptsNote, res.Loaded[0].Note)
	require.Equal(t, "needs python", res.Loaded[0].Compatibility)

	// A build that runs scripts says nothing.
	_, err = a.unloadSkillTool(ctx, chatCtx, []byte(`{"skills":["scripted"]}`))
	require.NoError(t, err)
	skillScriptsRunnableForChat = func(*Agent, *models.Chat) bool { return true }
	out, err = a.loadSkillTool(ctx, chatCtx, []byte(`{"skills":["scripted"]}`))
	require.NoError(t, err)
	res = skillLifecycleResult{}
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	require.Empty(t, res.Loaded[0].Note)

	// Tool handlers see the turn's chat context.
	require.Nil(t, turnChatContextFrom(ctx))
	require.Same(t, chatCtx, turnChatContextFrom(withTurnChatContext(ctx, chatCtx)))
}

func TestSkillSlugsFromFileReadInputs(t *testing.T) {
	require.Equal(t, []string{"pdf-forms", "notes"}, skillSlugsFromFileReadInputs([]string{
		`{"file":"skills/pdf-forms/references/FORMS.md"}`,
		`{"file":"/Skills/notes/x.md"}`,
		`{"file":"skills/"}`,
		`{"file":"notes/journal.md"}`,
		`not json`,
	}))
}

func TestUnloadSkillsUnusedInSegment(t *testing.T) {
	a, ds, client, userID, chat := newSkillsAgentFixture(t)
	ctx := context.Background()
	tools := []string{"web_search"}
	reloadedTools := []string{"fetch_page"}
	staleTools := []string{"generate_image"}
	kept := createTestSkill(t, ds, userID, models.Ritual{Name: "Kept By Tool", AllowedTools: &tools})
	reloaded := createTestSkill(t, ds, userID, models.Ritual{Name: "Reloaded", AllowedTools: &reloadedTools})
	stale := createTestSkill(t, ds, userID, models.Ritual{Name: "Stale", AllowedTools: &staleTools})
	_, err := ds.AddChatLoadedSkills(ctx, userID, chat.ID, []uuid.UUID{kept.ID, reloaded.ID, stale.ID})
	require.NoError(t, err)
	// Loading the skills loaded their allowed_tools; none of them but web_search is called below.
	require.NoError(t, ds.SetChatLoadedBuiltinTools(ctx, userID, chat.ID, []string{"web_search", "fetch_page", "generate_image"}))

	read := createTestSkill(t, ds, userID, models.Ritual{Name: "Read From"})
	_, err = ds.AddChatLoadedSkills(ctx, userID, chat.ID, []uuid.UUID{read.ID})
	require.NoError(t, err)

	// The segment holds one load_skill call naming "reloaded", used web_search, and read a file of
	// "read-from"'s bundle.
	msg, err := client.ChatMessage.Create().SetMessage("hi").SetOrigin(chatmessage.OriginAssistant).SetChatID(chat.ID).Save(ctx)
	require.NoError(t, err)
	require.NoError(t, client.ToolCall.Create().SetToolName(agenttools.LoadSkillToolSpec.Name).SetToolInput(`{"skills":["reloaded"]}`).SetChatMessageID(msg.ID).Exec(ctx))
	require.NoError(t, client.ToolCall.Create().SetToolName("web_search").SetToolInput(`{}`).SetChatMessageID(msg.ID).Exec(ctx))
	require.NoError(t, client.ToolCall.Create().SetToolName(agenttools.AgentFileReadToolSpec.Name).SetToolInput(`{"file":"skills/read-from/references/a.md"}`).SetChatMessageID(msg.ID).Exec(ctx))

	a.unloadToolsUnusedInSegment(ctx, userID, chat.ID, nil)

	loaded, err := ds.ListChatLoadedSkillIDs(ctx, userID, chat.ID)
	require.NoError(t, err)
	require.ElementsMatch(t, []uuid.UUID{kept.ID, reloaded.ID, read.ID}, loaded, "stale was neither loaded in the segment, read from, nor had a tool it brought in called")

	builtins, err := ds.ListChatLoadedBuiltinTools(ctx, userID, chat.ID)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"web_search", "fetch_page"}, builtins,
		"a skill kept by its load_skill call keeps its allowed_tools; the unloaded skill's go")
}

// A skill that stays loaded keeps agent_file_read when it has files to read, as load_skill loads it.
func TestUnloadToolsUnusedInSegment_KeepsFileReadForASkillWithFiles(t *testing.T) {
	for _, withFiles := range []bool{true, false} {
		a, ds, client, userID, chat := newSkillsAgentFixture(t)
		ctx := context.Background()
		skillTools := []string{"web_search"}
		skill := createTestSkill(t, ds, userID, models.Ritual{Name: "With Files", AllowedTools: &skillTools})
		_, err := ds.AddChatLoadedSkills(ctx, userID, chat.ID, []uuid.UUID{skill.ID})
		require.NoError(t, err)
		if withFiles {
			_, err = ds.CreateSkillFile(ctx, userID, skill.ID, "skills/with-files/references", "a.md", datastore.SkillFileObject{Key: uuid.NewString(), FileType: "text/markdown"})
			require.NoError(t, err)
		}
		require.NoError(t, ds.SetChatLoadedBuiltinTools(ctx, userID, chat.ID, []string{"web_search", agenttools.AgentFileReadToolSpec.Name}))
		msg, err := client.ChatMessage.Create().SetMessage("hi").SetOrigin(chatmessage.OriginAssistant).SetChatID(chat.ID).Save(ctx)
		require.NoError(t, err)
		require.NoError(t, client.ToolCall.Create().SetToolName("web_search").SetToolInput(`{}`).SetChatMessageID(msg.ID).Exec(ctx))

		a.unloadToolsUnusedInSegment(ctx, userID, chat.ID, nil)

		want := []string{"web_search"}
		if withFiles {
			want = append(want, agenttools.AgentFileReadToolSpec.Name)
		}
		builtins, err := ds.ListChatLoadedBuiltinTools(ctx, userID, chat.ID)
		require.NoError(t, err)
		require.ElementsMatch(t, want, builtins)
	}
}

// When the loaded skills can't be read, which tools they need is unknown, so none is unloaded.
func TestUnloadToolsUnusedInSegment_KeepsToolsWhenSkillsCannotBeRead(t *testing.T) {
	a, ds, client, userID, chat := newSkillsAgentFixture(t)
	ctx := context.Background()
	skillTools := []string{"web_search", "fetch_page"}
	skill := createTestSkill(t, ds, userID, models.Ritual{Name: "Unreadable", AllowedTools: &skillTools})
	_, err := ds.AddChatLoadedSkills(ctx, userID, chat.ID, []uuid.UUID{skill.ID})
	require.NoError(t, err)
	require.NoError(t, ds.SetChatLoadedBuiltinTools(ctx, userID, chat.ID, skillTools))
	client.Ritual.Intercept(ent.InterceptFunc(func(ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(context.Context, ent.Query) (ent.Value, error) { return nil, errCoverageTestSentinel })
	}))

	a.unloadToolsUnusedInSegment(ctx, userID, chat.ID, nil)

	builtins, err := ds.ListChatLoadedBuiltinTools(ctx, userID, chat.ID)
	require.NoError(t, err)
	require.ElementsMatch(t, skillTools, builtins)
}

func TestSlugsFromLoadSkillInputs(t *testing.T) {
	require.Equal(t, []string{"a", "b", "c"}, slugsFromLoadSkillInputs([]string{`{"skills":["A ","b"]}`, "not json", `{"skills":["c","all"]}`}))
}

func TestSubagentInvocableSkills_RefusesUserOnlySkillsUnlessActive(t *testing.T) {
	open := &models.Ritual{ID: uuid.New(), Slug: "open"}
	userOnly := &models.Ritual{ID: uuid.New(), Slug: "user-only", DisableModelInvocation: boolPtr(true)}
	invoked := &models.Ritual{ID: uuid.New(), Slug: "invoked", DisableModelInvocation: boolPtr(true)}
	chatCtx := &chatContext{skills: &turnSkills{active: []*models.Ritual{invoked}}}

	got := subagentInvocableSkills(chatCtx, []*models.Ritual{open, userOnly, invoked})
	require.Equal(t, []*models.Ritual{open, invoked}, got, "the user invoked one this turn, so passing it on is fine")
	require.Equal(t, []*models.Ritual{open}, subagentInvocableSkills(nil, []*models.Ritual{open, userOnly}))
}
