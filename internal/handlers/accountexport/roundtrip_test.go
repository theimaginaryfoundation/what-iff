package accountexport

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/schema"
	"entgo.io/ent/schema/field"
	"github.com/google/uuid"
	_ "github.com/mattn/go-sqlite3"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/agentjob"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/chatgroup"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/ent/memory"
	"github.com/theimaginaryfoundation/what-iff/ent/migrate"
	entmodel "github.com/theimaginaryfoundation/what-iff/ent/model"
	"github.com/theimaginaryfoundation/what-iff/ent/mood"
	"github.com/theimaginaryfoundation/what-iff/ent/personality"
	entschema "github.com/theimaginaryfoundation/what-iff/ent/schema"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/exporter"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

// server is one deployment: its own database with the real schema, and the handler over it.
type server struct {
	t      *testing.T
	db     *sql.DB
	client *ent.Client
	h      *Handler
}

func newServer(t *testing.T) *server {
	t.Helper()
	db, err := sql.Open("sqlite3", "file:"+filepath.Join(t.TempDir(), "account.db")+"?_fk=1&_journal_mode=WAL&_busy_timeout=10000&_txlock=immediate")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	drv := entsql.OpenDB(dialect.SQLite, db)
	m, err := schema.NewMigrate(drv)
	require.NoError(t, err)
	var tables []*schema.Table
	for _, tb := range migrate.Tables {
		if tb.Name != "embeddings" && tb.Name != "file_chunks" { // vector columns
			tables = append(tables, tb)
		}
	}
	require.NoError(t, m.Create(context.Background(), tables...))
	_, err = db.Exec(`CREATE TABLE embeddings (id uuid PRIMARY KEY, embedding text NOT NULL, embedding_memory uuid NOT NULL)`)
	require.NoError(t, err)
	client := ent.NewClient(ent.Driver(drv))
	t.Cleanup(func() { _ = client.Close() })
	ds, err := datastore.NewDatastore(client, db, zap.NewNop(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)

	embeddings := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		data := make([]map[string]any, len(req.Input))
		for i := range data {
			data[i] = map[string]any{"object": "embedding", "index": i, "embedding": []float32{0.1, 0.2}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data})
	}))
	t.Cleanup(embeddings.Close)
	oai := openai.NewClient(option.WithBaseURL(embeddings.URL), option.WithAPIKey("test"))
	return &server{t: t, db: db, client: client, h: &Handler{
		ds: ds, logger: zap.NewNop(), oaiClient: &oai, imports: make(chan struct{}, 1), fileStore: newStreamingStore(t),
	}}
}

func (s *server) user(name string) uuid.UUID {
	s.t.Helper()
	return s.client.User.Create().SetUsername(name).SetEmail(name + "@example.com").SetPasswordHash("hash").
		SaveX(context.Background()).ID
}

func (s *server) export(userID uuid.UUID) []byte {
	s.t.Helper()
	var buf bytes.Buffer
	_, err := s.h.writeAccountZip(context.Background(), s.h.ds, &buf, userID, "a@example.com", "a")
	require.NoError(s.t, err)
	return buf.Bytes()
}

// importZip runs the real background import and returns its result.
func (s *server) importZip(userID uuid.UUID, archive []byte, selection *models.AccountImportSelection) models.AccountImportResult {
	s.t.Helper()
	ctx := context.Background()
	file := filepath.Join(s.t.TempDir(), "import.zip")
	require.NoError(s.t, os.WriteFile(file, archive, 0o600))
	job, err := s.h.ds.CreateJob(ctx, userID, models.Job{JobType: models.JobTypeAccountImport, Reference: userID.String(), Status: models.JobStatusPending})
	require.NoError(s.t, err)
	s.h.runAccountImport(userID, job.ID, file, selection)
	done, err := s.h.ds.GetJob(ctx, userID, job.ID)
	require.NoError(s.t, err)
	require.Equal(s.t, models.JobStatusComplete, done.Status, done.Progress)
	var progress models.AccountImportProgress
	require.NoError(s.t, json.Unmarshal([]byte(done.Progress), &progress))
	require.Empty(s.t, progress.Result.Conversations.Errors)
	return *progress.Result
}

// catalogue adds the models a deployment offers. Their ids differ between deployments.
func (s *server) catalogue() (chatModel, voiceModel uuid.UUID) {
	ctx := context.Background()
	chatModel = s.client.Model.Create().SetName("chat-model").SetDisplayName("Chat").SetDescription("d").SaveX(ctx).ID
	voiceModel = s.client.Model.Create().SetName("voice-model").SetDisplayName("Voice").SetDescription("d").
		SetKind(entmodel.KindSpeech).SetSpeechVoices([]modeltypes.SpeechVoice{{ID: "alto", Name: "Alto"}}).SaveX(ctx).ID
	return chatModel, voiceModel
}

func ptr[T any](v T) *T { return &v }

// seed fills an account so that every column the export carries has a value other than its default
// in some row. TestAccountExportRoundTrip fails when a carried column has none.
func (s *server) seed(userID uuid.UUID) {
	ctx, c := context.Background(), s.client
	chatModel, voiceModel := s.catalogue()
	at := time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC)

	ada := c.Personality.Create().SetUserID(userID).SetName("Ada").SetSystemPrompt("You are Ada.").
		SetScratchpad("now").SetScratchpadUpdatePrompt("Keep it short.").
		SetAutoPinMemories(true).SetAccentColor("#A1B2C3").SetThumbnailCircle(&entschema.PersonalityThumbnailCircle{CX: 0.4, CY: 0.3, R: 0.2}).
		SetExpressionsEnabled(false).SetImageStyle("anime").SetVoiceModelID(voiceModel).SetVoice("alto").SetVoiceStyle("calm").
		SetVoiceAutoplay(true).SetContextDepth(personality.ContextDepthExtended).SetReasoningEffort(personality.ReasoningEffortHigh).
		SetAgentLoop(personality.AgentLoopAdvanced).SetBackgroundModelID(chatModel).SaveX(ctx)
	c.PersonalityCard.Create().SetPersonalityID(ada.ID).SetData(map[string]any{"first_mes": "Hello."}).
		SetOmittedFields([]string{"scenario"}).ExecX(ctx)
	c.Personality.Create().SetUserID(userID).SetName("Bea").SetSystemPrompt("You are Bea.").ExecX(ctx)

	skill := c.Ritual.Create().SetOwnerID(userID).SetName("Forms").SetSlug("forms").SetDescription("Fill in forms.").
		SetContent("Read the form first.").SetHotkeys("Ctrl+1").SetLicense("MIT").SetCompatibility("needs paper").
		SetMetadata(map[string]string{"author": "me"}).SetAllowedTools([]string{"web_search"}).
		SetDisableModelInvocation(true).SetUserInvocable(false).SetPersonalityID(ada.ID).
		SetCreatedAt(at).SetUpdatedAt(at.Add(time.Hour)).SaveX(ctx)
	focus := c.Mood.Create().SetOwnerID(userID).SetName("Focus").SetDescription("Less chatter.").SetPromptSnippet("Be brief.").
		SetRecommendedModel(chatModel.String()).SetReasoningEffort(mood.ReasoningEffortLow).SetAgentLoop(mood.AgentLoopAdvanced).
		AddPersonalityIDs(ada.ID).AddRitualIDs(skill.ID).SetCreatedAt(at).SetUpdatedAt(at.Add(time.Hour)).SaveX(ctx)

	work := c.ChatGroup.Create().SetUserID(userID).SetName("Work").SetHidden(true).SaveX(ctx)
	chat := c.Chat.Create().SetOwnerID(userID).SetName("Planning").SetGroupID(work.ID).SetCreatedAt(at).SetLastMessageTime(at.Add(2 * time.Minute)).
		SetCheckpointSummary("They planned.").SetCheckpointUserMessageCount(3).SetLastCheckpointAt(at.Add(time.Minute)).
		SetDisabledTools([]string{"web_search"}).SetTags([]string{"work"}).SetVoiceAutoplay(true).SetIsFavorite(true).
		SetIsAutoMood(false).SetArchived(true).SetContextDepth(entchat.ContextDepthExtended).
		SetReasoningEffort(entchat.ReasoningEffortHigh).SetAgentLoop(entchat.AgentLoopAdvanced).
		SetModelID(chatModel).SetPersonalityID(ada.ID).SetActiveMoodID(focus.ID).SaveX(ctx)
	c.ChatMessage.Create().SetChatID(chat.ID).SetOrigin(chatmessage.OriginUser).SetMessage("Plan my week").SetSentAt(at.Add(time.Minute)).
		SetExcludeFromMemory(true).ExecX(ctx)
	c.ChatMessage.Create().SetChatID(chat.ID).SetOrigin(chatmessage.OriginAssistant).SetMessage("Looking. Here it is.").
		SetSentAt(at.Add(2 * time.Minute)).SetGenerationModel("chat-model").SetGenerationPersonality("Ada").SetGenerationMoodID(focus.ID).
		SetFinalRoundOffset(9).SetPreambleCommentary(true).SetBookmarked(true).ExecX(ctx)

	sandbox := c.Chat.Create().SetOwnerID(userID).SetName("Test bench").SetCreatedAt(at.Add(time.Hour)).SetLastMessageTime(at.Add(time.Hour)).
		SetContextScope(entchat.ContextScopeSandbox).SetPersonalityID(ada.ID).SaveX(ctx)
	c.ChatMessage.Create().SetChatID(sandbox.ID).SetOrigin(chatmessage.OriginUser).SetMessage("Only here").SetSentAt(at.Add(time.Hour)).ExecX(ctx)
	c.SandboxScratchpad.Create().SetUserID(userID).SetChatID(sandbox.ID).SetPersonalityID(ada.ID).SetContent("kept in here").ExecX(ctx)

	table := c.ChatGroup.Create().SetUserID(userID).SetName("Game table").SetContextScope(chatgroup.ContextScopeSandbox).SaveX(ctx)
	c.ChatGroupScratchpad.Create().SetUserID(userID).SetGroupID(table.ID).SetPersonalityID(ada.ID).SetContent("the dragon is Ember").ExecX(ctx)
	for i, name := range []string{"Session one", "Session two"} {
		session := c.Chat.Create().SetOwnerID(userID).SetName(name).SetCreatedAt(at.Add(time.Duration(i+2) * time.Hour)).
			SetLastMessageTime(at.Add(time.Duration(i+2) * time.Hour)).SetGroupID(table.ID).
			SetContextScope(entchat.ContextScopeSandbox).SetPersonalityID(ada.ID).SaveX(ctx)
		c.ChatMessage.Create().SetChatID(session.ID).SetOrigin(chatmessage.OriginUser).SetMessage("We begin " + name).
			SetSentAt(at.Add(time.Duration(i+2) * time.Hour)).ExecX(ctx)
	}

	c.Memory.Create().SetOwnerID(userID).SetScope(memory.ScopeUser).SetContent("Likes tea").SetConfidence(0.9).SetStarred(true).
		SetPinnedPersonalityID(ada.ID).SetCreatedAt(at).ExecX(ctx)
	c.Memory.Create().SetOwnerID(userID).SetScope(memory.ScopeChat).SetChatID(chat.ID).SetContent("Said by a visitor").
		SetProvenance(memory.ProvenanceExternal).SetSourceSpeaker("Sam").SetSourcePlatform("Discord").SetCreatedAt(at).ExecX(ctx)

	entity := func(title, body string, pin *uuid.UUID, archived *time.Time) {
		c.AgentEntity.Create().SetOwnerID(userID).SetTitle(title).SetKey(strings.ToLower(title)).SetBody(body).
			SetNillablePinnedPersonalityID(pin).SetNillableArchivedAt(archived).SetCreatedAt(at).SetUpdatedAt(at.Add(time.Hour)).ExecX(ctx)
	}
	entity("Alex Rivera", "A friend.", nil, nil)
	entity("The Garden", "Ada's own page.", &ada.ID, nil)
	entity("Old Page", "Deleted by an agent.", nil, ptr(at.Add(time.Hour)))

	job := func(title string, kind agentjob.ScheduleType) *ent.AgentJobCreate {
		return c.AgentJob.Create().SetOwnerID(userID).SetTitle(title).SetPrompt("Write to {{who}}").SetScheduleInput("as asked").
			SetScheduleType(kind).SetTimezone("Europe/Paris").SetCreatedAt(at).SetUpdatedAt(at.Add(time.Hour)).
			SetParameters([]modeltypes.JobParameter{{Name: "who", Label: "Who", Type: modeltypes.JobParameterText}}).
			SetParameterValues(modeltypes.JobParameterValues{"who": modeltypes.TextValue("Sam")})
	}
	job("Daily", agentjob.ScheduleTypeCron).SetSchedule("0 0 8 * * ?").SetFollowUserTimezone(true).SetPersonalityID(ada.ID).
		SetModelID(chatModel).SetChatID(chat.ID).AddRitualIDs(skill.ID).SetNextRunAt(at.Add(time.Hour)).
		SetReasoningEffort(agentjob.ReasoningEffortHigh).SetAgentLoop(agentjob.AgentLoopAdvanced).ExecX(ctx)
	job("Series", agentjob.ScheduleTypeRepeat).SetRepeatIntervalMinutes(30).SetRepeatMaxRuns(5).SetRepeatRunCount(2).ExecX(ctx)
	job("Once", agentjob.ScheduleTypeAt).SetRunAt(at).SetStatus(agentjob.StatusComplete).ExecX(ctx)

	// Secrets and grants, which must never appear in the archive.
	c.MCPServer.Create().SetOwnerID(userID).SetName("connector").SetDescription("d").SetServerURL("https://connector.example").SetAuthToken("SECRET-connector").ExecX(ctx)
	c.WebhookToken.Create().SetOwnerID(userID).SetName("hook").SetTokenHash("SECRET-webhook").ExecX(ctx)
}

// rowNames is the column that names a row, for comparing links between two accounts.
var rowNames = map[string]string{
	"agent_jobs": "title", "chat_groups": "name", "chats": "name", "chat_messages": "message", "models": "name", "moods": "name",
	"personalities": "name", "rituals": "slug",
}

// query returns a table's rows with every value as text ("" for NULL).
func (s *server) query(table *schema.Table) []map[string]string {
	s.t.Helper()
	rows, err := s.db.Query("SELECT * FROM " + table.Name)
	require.NoError(s.t, err)
	defer rows.Close()
	names, err := rows.Columns()
	require.NoError(s.t, err)
	var out []map[string]string
	for rows.Next() {
		values, dest := make([]any, len(names)), make([]any, len(names))
		for i := range values {
			dest[i] = &values[i]
		}
		require.NoError(s.t, rows.Scan(dest...))
		row := map[string]string{}
		for i, name := range names {
			row[name] = asText(values[i])
		}
		out = append(out, row)
	}
	require.NoError(s.t, rows.Err())
	return out
}

func asText(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case []byte:
		return string(v)
	case time.Time:
		return v.UTC().Format(time.RFC3339Nano)
	default:
		return fmt.Sprint(v)
	}
}

// contents returns, for each exported table, its rows cut down to the columns the export carries,
// with a link shown as the name of the row it points at.
func (s *server) contents() map[string][]map[string]string {
	names := map[string]string{}
	tables := map[string]*schema.Table{}
	for _, t := range migrate.Tables {
		tables[t.Name] = t
	}
	for name, column := range rowNames {
		for _, row := range s.query(tables[name]) {
			names[row["id"]] = name + ":" + row[column]
		}
	}
	out := map[string][]map[string]string{}
	for name := range exportDecisions {
		rows := []map[string]string{}
		for _, row := range s.query(tables[name]) {
			if name == "memories" && row["scope"] == string(memory.ScopeSummary) {
				continue // the search entry of a thread's summary, made again from the thread
			}
			kept := map[string]string{}
			for _, c := range decidedColumns(tables[name], copied) {
				kept[c.Name] = row[c.Name]
			}
			for _, c := range decidedColumns(tables[name], linked) {
				if id := row[c.Name]; id != "" {
					kept[c.Name] = names[id]
					require.NotEmpty(s.t, names[id], "%s.%s points at a row that has no name in rowNames", name, c.Name)
				}
			}
			rows = append(rows, kept)
		}
		sort.Slice(rows, func(i, j int) bool { return fmt.Sprint(rows[i]) < fmt.Sprint(rows[j]) })
		out[name] = rows
	}
	return out
}

func requireSameContents(t *testing.T, want, got map[string][]map[string]string) {
	t.Helper()
	for name := range want {
		require.Equal(t, want[name], got[name], name)
	}
}

func isDefault(c *schema.Column, value string) bool {
	if value == "" || value == "[]" || value == "{}" || value == "null" {
		return true
	}
	if c.Type == field.TypeBool { // some drivers return 0 and 1
		value = strings.NewReplacer("0", "false", "1", "true").Replace(value)
	}
	if c.Default != nil && !reflect.ValueOf(c.Default).IsZero() {
		return value == fmt.Sprint(c.Default)
	}
	return value == "false" || value == "0"
}

// TestAccountExportRoundTrip exports an account in which every carried column has a value of its
// own, imports it into an account on another server, and compares the two column by column. Which
// columns are carried is decided in inventory_test.go.
func TestAccountExportRoundTrip(t *testing.T) {
	source, target := newServer(t), newServer(t)
	alice := source.user("alice")
	source.seed(alice)
	want := source.contents()

	for _, table := range migrate.Tables {
		for _, c := range append(decidedColumns(table, copied), decidedColumns(table, linked)...) {
			set := false
			for _, row := range want[table.Name] {
				set = set || !isDefault(c, row[c.Name])
			}
			require.True(t, set, "%s.%s: give it a value other than its default in seed", table.Name, c.Name)
		}
	}

	bob := target.user("bob")
	target.catalogue()
	archive := source.export(alice)
	result := target.importZip(bob, archive, nil)
	requireSameContents(t, want, target.contents())
	require.Equal(t, 4, result.Conversations.Imported)
	require.Equal(t, 2, result.Memories.ImportedCount)
	require.Equal(t, models.SectionImportCounts{Created: 2}, result.Personalities)
	require.Equal(t, models.SectionImportCounts{Created: 3}, result.Entities)
	require.Equal(t, models.SectionImportCounts{Created: 1}, result.Skills)
	require.Equal(t, models.SectionImportCounts{Created: 1}, result.Modes)
	require.Equal(t, models.SectionImportCounts{Created: 3}, result.Jobs)

	// Nothing starts by itself: the two jobs that could run are paused with no next run.
	jobs := target.client.AgentJob.Query().AllX(context.Background())
	for _, j := range jobs {
		require.Nil(t, j.NextRunAt)
		if *j.Title == "Once" {
			require.Equal(t, agentjob.StatusComplete, j.Status)
		} else {
			require.Equal(t, agentjob.StatusPaused, j.Status)
		}
	}

	// A second import, on the new server or back where it came from, adds nothing.
	target.importZip(bob, archive, nil)
	requireSameContents(t, want, target.contents())
	source.importZip(alice, archive, nil)
	requireSameContents(t, want, source.contents())

	// And the copy exports to the same account again.
	third := newServer(t)
	third.catalogue()
	third.importZip(third.user("carol"), target.export(bob), nil)
	requireSameContents(t, want, third.contents())
}

func TestAccountExportCarriesNoSecrets(t *testing.T) {
	s := newServer(t)
	alice := s.user("alice")
	s.seed(alice)
	for name, data := range unzip(t, s.export(alice)) {
		require.NotContains(t, string(data), "SECRET", name)
		require.NotContains(t, string(data), "connector.example", name)
	}
}

func unzip(t *testing.T, archive []byte) map[string][]byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	require.NoError(t, err)
	out := map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		require.NoError(t, err)
		data, err := io.ReadAll(rc)
		require.NoError(t, err)
		rc.Close()
		out[f.Name] = data
		if strings.HasSuffix(f.Name, ".zip") {
			for inner, data := range unzip(t, data) {
				out[f.Name+"/"+inner] = data
			}
		}
	}
	return out
}

func zipOf(t *testing.T, files map[string]any) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files["manifest.json"] = exporter.Manifest{SchemaVersion: exporter.SchemaVersion}
	for name, v := range files {
		w, err := zw.Create(name)
		require.NoError(t, err)
		require.NoError(t, json.NewEncoder(w).Encode(v))
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

// TestImportNeverLinksAnotherAccountsRows imports a hand-made archive whose ids are those of
// another account on the same server.
func TestImportNeverLinksAnotherAccountsRows(t *testing.T) {
	ctx := context.Background()
	s := newServer(t)
	alice, mallory := s.user("alice"), s.user("mallory")
	s.seed(alice)
	before := s.contents()
	persona := s.client.Personality.Query().Where(personality.Name("Ada")).OnlyX(ctx).ID
	skill := s.client.Ritual.Query().OnlyX(ctx).ID
	mode := s.client.Mood.Query().OnlyX(ctx).ID
	chat := s.client.Chat.Query().Where(entchat.Name("Planning")).OnlyX(ctx).ID
	entity := s.client.AgentEntity.Query().FirstX(ctx).ID
	job := s.client.AgentJob.Query().FirstX(ctx).ID
	now := time.Now().UTC()

	conversation := map[string]any{
		"uuid": uuid.NewString(), "name": "Crafted", "created_at": now,
		"whatiff_personality_id": persona, "whatiff_active_mode_id": mode, "whatiff_archived": false,
		"chat_messages": []map[string]any{{"sender": "assistant", "text": "hi", "created_at": now, "whatiff_mode_id": mode, "whatiff_final_round_offset": 99}},
	}
	result := s.importZip(mallory, zipOf(t, map[string]any{
		"conversations.json":  []any{conversation},
		exporter.SkillsFile:   []exporter.Skill{{ID: skill, Name: "Copied", Description: "d", Content: "c"}, {ID: uuid.New(), Name: "Scoped", Description: "d", Content: "c", PersonalityID: &persona}},
		exporter.ModesFile:    []exporter.Mode{{ID: mode, Name: "Copied", PersonalityIDs: []uuid.UUID{persona}, SkillIDs: []uuid.UUID{uuid.New()}}},
		exporter.EntitiesFile: []exporter.Entity{{ID: entity, Title: "Copied"}, {ID: uuid.New(), Title: "Pinned", PersonalityID: &persona}},
		exporter.JobsFile: []exporter.Job{
			{ID: job, Prompt: "p", ScheduleInput: "s", ScheduleType: "at", RunAt: &now, Timezone: "UTC", Status: "active", ConversationID: &chat},
			{ID: uuid.New(), Prompt: "p", ScheduleInput: "s", ScheduleType: "at", RunAt: &now, Timezone: "UTC", PersonalityID: &persona},
			{ID: uuid.New(), Prompt: "p", ScheduleInput: "s", ScheduleType: "cron", Schedule: "* * * * * ?", Timezone: "UTC"},
		},
	}), nil)
	require.Equal(t, models.SectionImportCounts{Created: 1, Skipped: 1}, result.Skills)
	require.Equal(t, models.SectionImportCounts{Created: 1}, result.Modes)
	require.Equal(t, models.SectionImportCounts{Created: 1, Skipped: 1}, result.Entities)
	require.Equal(t, models.SectionImportCounts{Created: 1, Skipped: 2}, result.Jobs)

	// Mallory's rows have ids of their own and link to nothing of Alice's.
	crafted := s.client.Chat.Query().Where(entchat.Name("Crafted")).WithPersonality().WithActiveMood().
		WithMessages(func(q *ent.ChatMessageQuery) { q.WithGenerationMood() }).OnlyX(ctx)
	require.Nil(t, crafted.Edges.Personality)
	require.Nil(t, crafted.Edges.ActiveMood)
	require.NotNil(t, crafted.Edges.Messages[0].Edges.GenerationMood)
	require.NotEqual(t, mode, crafted.Edges.Messages[0].Edges.GenerationMood.ID, "the mode is Mallory's own copy")
	require.Zero(t, crafted.Edges.Messages[0].FinalRoundOffset, "an offset outside the text is dropped")
	require.Empty(t, crafted.Edges.Messages[0].Edges.GenerationMood.QueryPersonalities().AllX(ctx))
	require.Empty(t, crafted.Edges.Messages[0].Edges.GenerationMood.QueryRituals().AllX(ctx))
	mine := s.client.User.GetX(ctx, mallory).QueryAgentJobs().WithChat().OnlyX(ctx)
	require.Nil(t, mine.Edges.Chat)
	require.Equal(t, agentjob.StatusPaused, mine.Status)
	require.Equal(t, 1, s.client.User.GetX(ctx, mallory).QueryRituals().CountX(ctx))

	// Alice's rows are as they were.
	after := s.contents()
	for name, rows := range before {
		for _, row := range rows {
			require.Contains(t, after[name], row, name)
		}
	}
}

func TestImportKeepsWhatTheAccountAlreadyHas(t *testing.T) {
	ctx := context.Background()
	source, target := newServer(t), newServer(t)
	alice, bob := source.user("alice"), target.user("bob")
	source.seed(alice)
	ada := target.client.Personality.Create().SetUserID(bob).SetName("ada").SetSystemPrompt("Mine.").SetImageStyle("oil").SaveX(ctx)
	target.client.AgentEntity.Create().SetOwnerID(bob).SetKey("alex rivera").SetTitle("alex rivera").SetBody("Mine.").ExecX(ctx)
	// The same name in another scope is another page.
	target.client.AgentEntity.Create().SetOwnerID(bob).SetKey("the garden").SetTitle("the garden").SetBody("Everyone's.").ExecX(ctx)
	target.client.Ritual.Create().SetOwnerID(bob).SetName("Forms").SetSlug("forms").SetDescription("d").SetContent("Mine.").SetHotkeys("").ExecX(ctx)

	result := target.importZip(bob, source.export(alice), nil)
	require.Equal(t, models.SectionImportCounts{Created: 2, Skipped: 1}, result.Entities)
	require.Equal(t, models.SectionImportCounts{Skipped: 1}, result.Skills)
	require.Equal(t, "oil", target.client.Personality.GetX(ctx, ada.ID).ImageStyle)
	bodies := map[string]string{}
	for _, e := range target.client.AgentEntity.Query().AllX(ctx) {
		scope := "all"
		if e.PinnedPersonalityID != nil {
			require.Equal(t, ada.ID, *e.PinnedPersonalityID, "pinned to the personality of that name")
			scope = "ada"
		}
		bodies[scope+"/"+e.Key] = e.Body
	}
	require.Equal(t, map[string]string{
		"all/alex rivera": "Mine.", "all/the garden": "Everyone's.", "ada/the garden": "Ada's own page.", "all/old page": "Deleted by an agent.",
	}, bodies)
	// The imported mode uses the skill the account already had.
	require.Equal(t, "Mine.", target.client.Mood.Query().OnlyX(ctx).QueryRituals().OnlyX(ctx).Content)
}

// A skill's slug can be taken by an unrelated skill. The imported mode links to that one only when it
// is offered to the same personality.
func TestImportLinksATakenSlugOnlyInTheSameScope(t *testing.T) {
	ctx := context.Background()
	ada, bea := uuid.New(), uuid.New()
	skill, mode := uuid.New(), uuid.New()
	person := func(id uuid.UUID, name string) map[string]any {
		return map[string]any{"whatiff_personality_id": id, "name": name, "system_prompt": "You are " + name + "."}
	}
	for name, tc := range map[string]struct {
		skillOf *uuid.UUID // the archive's skill's personality
		mineOf  string     // the personality of the account's own skill
		chosen  []uuid.UUID
		linked  bool
	}{
		"its personality left behind":         {skillOf: &ada, chosen: []uuid.UUID{bea}},
		"mine is another personality's":       {skillOf: &ada, mineOf: "Cy", chosen: []uuid.UUID{ada, bea}},
		"everyone's, mine is a personality's": {mineOf: "Cy", chosen: []uuid.UUID{ada, bea}},
		"mine is the same personality's":      {skillOf: &ada, mineOf: "Ada", chosen: []uuid.UUID{ada, bea}, linked: true},
		"mine is everyone's":                  {skillOf: &ada, chosen: []uuid.UUID{ada, bea}, linked: true},
	} {
		t.Run(name, func(t *testing.T) {
			s := newServer(t)
			bob := s.user("bob")
			mine := s.client.Ritual.Create().SetOwnerID(bob).SetName("Forms").SetSlug("forms").SetDescription("d").SetContent("Mine.").SetHotkeys("")
			if tc.mineOf != "" {
				mine.SetPersonality(s.client.Personality.Create().SetUserID(bob).SetName(tc.mineOf).SetSystemPrompt("Mine.").SaveX(ctx))
			}
			mine.ExecX(ctx)

			result := s.importZip(bob, zipOf(t, map[string]any{
				"personalities/" + ada.String() + "/personality.json": person(ada, "Ada"),
				"personalities/" + bea.String() + "/personality.json": person(bea, "Bea"),
				"conversations.json": []any{},
				exporter.SkillsFile:  []exporter.Skill{{ID: skill, Name: "Forms", Slug: "forms", Description: "d", Content: "Theirs.", PersonalityID: tc.skillOf}},
				exporter.ModesFile:   []exporter.Mode{{ID: mode, Name: "Focus", PersonalityIDs: []uuid.UUID{bea}, SkillIDs: []uuid.UUID{skill}}},
			}), &models.AccountImportSelection{PersonalityIDs: tc.chosen, IncludeSetup: true})
			require.Equal(t, models.SectionImportCounts{Skipped: 1}, result.Skills)
			require.Equal(t, "Mine.", s.client.Ritual.Query().OnlyX(ctx).Content)
			links := s.client.Mood.Query().OnlyX(ctx).QueryRituals().CountX(ctx)
			require.Equal(t, tc.linked, links == 1)
		})
	}
}

// A skill an earlier import restored is held to the same rule when a later archive adds a mode using it.
func TestImportLinksAnEarlierImportsSkillOnlyInItsScope(t *testing.T) {
	ctx := context.Background()
	ada, bea, skill := uuid.New(), uuid.New(), uuid.New()
	for name, tc := range map[string]struct {
		chosen []uuid.UUID
		moved  bool // the person has since given the skill to another personality
		linked bool
	}{
		"its personality left behind": {chosen: []uuid.UUID{bea}},
		"moved since":                 {chosen: []uuid.UUID{ada, bea}, moved: true},
		"its personality chosen":      {chosen: []uuid.UUID{ada, bea}, linked: true},
	} {
		t.Run(name, func(t *testing.T) {
			s := newServer(t)
			bob := s.user("bob")
			archive := map[string]any{
				"personalities/" + ada.String() + "/personality.json": map[string]any{"whatiff_personality_id": ada, "name": "Ada", "system_prompt": "You are Ada."},
				"personalities/" + bea.String() + "/personality.json": map[string]any{"whatiff_personality_id": bea, "name": "Bea", "system_prompt": "You are Bea."},
				"conversations.json": []any{},
				exporter.SkillsFile:  []exporter.Skill{{ID: skill, Name: "Forms", Slug: "forms", Description: "d", Content: "c", PersonalityID: &ada}},
			}
			result := s.importZip(bob, zipOf(t, archive), nil)
			require.Equal(t, models.SectionImportCounts{Created: 1}, result.Skills)
			if tc.moved {
				s.client.Ritual.Update().SetPersonalityID(s.client.Personality.Query().Where(personality.Name("Bea")).OnlyIDX(ctx)).ExecX(ctx)
			}

			archive[exporter.ModesFile] = []exporter.Mode{{ID: uuid.New(), Name: "Focus", PersonalityIDs: []uuid.UUID{bea}, SkillIDs: []uuid.UUID{skill}}}
			result = s.importZip(bob, zipOf(t, archive), &models.AccountImportSelection{PersonalityIDs: tc.chosen, IncludeSetup: true})
			require.Equal(t, models.SectionImportCounts{Skipped: 1}, result.Skills)
			require.Equal(t, tc.linked, s.client.Mood.Query().OnlyX(ctx).QueryRituals().ExistX(ctx))
		})
	}
}

// A mode with the same name and prompt as one the account has is that one only if it has the links
// too: else the imported mode, and the threads in it, would lose their personality or skills.
func TestImportReusesAModeOnlyWithItsLinks(t *testing.T) {
	ctx := context.Background()
	source := newServer(t)
	alice := source.user("alice")
	source.seed(alice)
	archive := source.export(alice)

	for name, tc := range map[string]struct {
		personality string // the account's own Focus mode is attached to this one
		skill       bool   // and to the skill the archive's skill maps to
		modes       int
	}{
		"another personality": {personality: "Cy", skill: true, modes: 2},
		"no skill":            {personality: "Ada", modes: 2},
		"the same links":      {personality: "Ada", skill: true, modes: 1},
	} {
		t.Run(name, func(t *testing.T) {
			target := newServer(t)
			bob := target.user("bob")
			owner := target.client.Personality.Create().SetUserID(bob).SetName(tc.personality).SetSystemPrompt("Mine.").SaveX(ctx)
			forms := target.client.Ritual.Create().SetOwnerID(bob).SetName("Forms").SetSlug("forms").SetDescription("d").SetContent("Mine.").SetHotkeys("").SaveX(ctx)
			create := target.client.Mood.Create().SetOwnerID(bob).SetName("Focus").SetDescription("Mine.").SetPromptSnippet("Be brief.").AddPersonalities(owner)
			if tc.skill {
				create.AddRituals(forms)
			}
			mine := create.SaveX(ctx)

			for range 2 { // the second import of the same file adds nothing
				target.importZip(bob, archive, nil)
				require.Equal(t, tc.modes, target.client.Mood.Query().CountX(ctx))
			}
			active := target.client.Chat.Query().Where(entchat.Name("Planning")).QueryActiveMood().OnlyX(ctx)
			require.Equal(t, tc.modes == 1, active.ID == mine.ID)
			require.Equal(t, "Ada", active.QueryPersonalities().OnlyX(ctx).Name)
			require.Equal(t, forms.ID, active.QueryRituals().OnlyIDX(ctx))

			// The account's own mode is as it was.
			mine = target.client.Mood.GetX(ctx, mine.ID)
			require.Equal(t, "Mine.", mine.Description)
			require.Equal(t, owner.ID, mine.QueryPersonalities().OnlyIDX(ctx))
			require.Equal(t, tc.skill, mine.QueryRituals().ExistX(ctx))
		})
	}
}

// A personality is created whole or not at all. A retry leaves one of that name alone, so one
// created before its settings were written would never get them.
func TestImportCreatesAPersonalityWithItsSettingsAtOnce(t *testing.T) {
	source, target := newServer(t), newServer(t)
	alice, bob := source.user("alice"), target.user("bob")
	source.seed(alice)
	target.catalogue()
	archive := source.export(alice)
	want := source.contents()

	exec := func(statement string) {
		t.Helper()
		_, err := target.db.Exec(statement)
		require.NoError(t, err)
	}
	// Stopping after the first write of a personality leaves nothing for a retry to trip over.
	exec(`CREATE TRIGGER stop_cards BEFORE INSERT ON personality_cards BEGIN SELECT RAISE(ABORT, 'stopped'); END`)
	target.importZip(bob, archive, &models.AccountImportSelection{PersonalityIDs: personalityIDs(source)})
	require.Equal(t, []string{"Bea"}, target.client.Personality.Query().Select(personality.FieldName).StringsX(context.Background()))
	exec(`DROP TRIGGER stop_cards`)

	// And no later write is needed to finish one.
	exec(`CREATE TRIGGER stop_settings BEFORE UPDATE ON personalities BEGIN SELECT RAISE(ABORT, 'stopped'); END`)
	target.importZip(bob, archive, nil)
	exec(`DROP TRIGGER stop_settings`)
	target.importZip(bob, archive, nil)
	requireSameContents(t, want, target.contents())
}

func personalityIDs(s *server) []uuid.UUID {
	return s.client.Personality.Query().IDsX(context.Background())
}

// A mode stores its recommended model as an id, which means nothing on another server. It travels
// as the model's name and comes back as the id that name has there, or as no recommendation.
func TestModeRecommendedModelTravelsByName(t *testing.T) {
	ctx := context.Background()
	source, target := newServer(t), newServer(t)
	alice, mallory := source.user("alice"), source.user("mallory")
	chatModel, _ := source.catalogue()
	private := func(owner uuid.UUID, name string) uuid.UUID {
		conn := source.client.ProviderConnection.Create().SetUserID(owner).SetName(name).SetPreset("openrouter").
			SetBaseURL("https://llm.example").SaveX(ctx)
		return source.client.Model.Create().SetName(name).SetDisplayName(name).SetDescription("d").SetConnectionID(conn.ID).SaveX(ctx).ID
	}
	for name, stored := range map[string]string{
		"By id": chatModel.String(), "By name": "Chat-Model", "By display name": "chat",
		"Own connection": private(alice, "own-model").String(), "Another account": private(mallory, "their-model").String(),
		"Gone": uuid.NewString(), "Unknown name": "retired-model", "None": "",
	} {
		source.client.Mood.Create().SetOwnerID(alice).SetName(name).SetDescription("d").SetPromptSnippet("p").SetRecommendedModel(stored).ExecX(ctx)
	}
	archive := source.export(alice)
	modes, err := exporter.ParseSection[exporter.Mode](unzip(t, archive)[exporter.ModesFile])
	require.NoError(t, err)
	exported := map[string]string{}
	for _, m := range modes {
		exported[m.Name] = m.RecommendedModel
	}
	require.Equal(t, map[string]string{
		"By id": "chat-model", "By name": "chat-model", "By display name": "chat-model", "Own connection": "own-model",
		"Another account": "", "Gone": "", "Unknown name": "retired-model", "None": "",
	}, exported)

	there, _ := target.catalogue()
	target.importZip(target.user("bob"), archive, nil)
	imported := map[string]string{}
	for _, m := range target.client.Mood.Query().AllX(ctx) {
		imported[m.Name] = m.RecommendedModel
	}
	require.Equal(t, map[string]string{
		"By id": there.String(), "By name": there.String(), "By display name": there.String(), "Own connection": "",
		"Another account": "", "Gone": "", "Unknown name": "", "None": "",
	}, imported)
}

func TestImportSelectionChoosesTheNewSections(t *testing.T) {
	source := newServer(t)
	alice := source.user("alice")
	source.seed(alice)
	archive := source.export(alice)

	target := newServer(t)
	bob := target.user("bob")
	// A client that predates the setup switch sends no include_setup.
	selection, err := parseImportSelection(`{"personality_ids":[],"conversation_ids":[],"include_memories":true}`)
	require.NoError(t, err)
	result := target.importZip(bob, archive, selection)
	require.Zero(t, result.Skills.Created+result.Modes.Created+result.Jobs.Created)
	require.Equal(t, 2, result.Entities.Created, "the page pinned to a personality left behind is not shown to all")
	require.Equal(t, 1, result.Entities.Skipped)

	selection, err = parseImportSelection(`{"personality_ids":[],"conversation_ids":[],"include_memories":false,"include_setup":true}`)
	require.NoError(t, err)
	carol := target.user("carol")
	result = target.importZip(carol, archive, selection)
	require.Zero(t, result.Entities.Created)
	require.Equal(t, 1, result.Modes.Created)
	require.Equal(t, models.SectionImportCounts{Skipped: 1}, result.Skills, "scoped to a personality left behind")
	require.Equal(t, 2, result.Jobs.Created)
	modes := target.client.User.GetX(context.Background(), carol).QueryMoods()
	require.False(t, modes.Clone().QueryPersonalities().ExistX(context.Background()))

	// Importing again with the personality attaches the mode the first import made, so the thread
	// keeps it active.
	result = target.importZip(carol, archive, nil)
	require.Zero(t, result.Modes.Created)
	focus := modes.Clone().OnlyX(context.Background())
	require.Equal(t, "Ada", focus.QueryPersonalities().OnlyX(context.Background()).Name)
	require.Equal(t, "forms", focus.QueryRituals().OnlyX(context.Background()).Slug)
	planning := target.client.User.GetX(context.Background(), carol).QueryChats().Where(entchat.Name("Planning")).QueryActiveMood().OnlyIDX(context.Background())
	require.Equal(t, focus.ID, planning)
}

// TestImportOfAnOlderExport imports files as they were before the newer fields and sections.
func TestImportOfAnOlderExport(t *testing.T) {
	ctx := context.Background()
	s := newServer(t)
	bob := s.user("bob")
	id := uuid.New()
	conversation := func(name string, extra map[string]any) map[string]any {
		c := map[string]any{"uuid": uuid.NewString(), "name": name, "created_at": "2025-01-02T03:04:05Z", "whatiff_is_auto_mood": true,
			"chat_messages": []map[string]any{{"sender": "human", "text": "hi", "created_at": "2025-01-02T03:04:05Z"}}}
		for k, v := range extra {
			c[k] = v
		}
		return c
	}
	result := s.importZip(bob, zipOf(t, map[string]any{
		"personalities/" + id.String() + "/personality.json": map[string]any{
			"whatiff_personality_id": id, "name": "Ada", "system_prompt": "You are Ada.", "auto_pin_memories": false,
		},
		"conversations.json": []any{
			conversation("Summarized", map[string]any{"whatiff_checkpoint_summary": "s"}),
			conversation("Not summarized", nil),
			conversation("Waiting", map[string]any{"whatiff_archived": false, "whatiff_needs_summary": true}),
			conversation("Unknown scope", map[string]any{"whatiff_context_scope": "sandbox"}),
		},
	}), nil)
	require.Equal(t, 1, result.Personalities.Created)
	p := s.client.Personality.Query().OnlyX(ctx)
	require.True(t, p.ExpressionsEnabled, "on by default, as for any personality")
	require.Equal(t, "auto", p.ImageStyle)

	chats := map[string]*ent.Chat{}
	for _, c := range s.client.Chat.Query().AllX(ctx) {
		chats[c.Name] = c
	}
	require.False(t, chats["Summarized"].Archived)
	require.True(t, chats["Not summarized"].Archived, "as before: a summary is made when it is first used")
	require.Empty(t, chats["Not summarized"].RehydrationState)
	require.False(t, chats["Waiting"].Archived)
	require.Empty(t, chats["Waiting"].RehydrationState, "its summary is still to be made")
}

// A thread that never needed a summary is ready as it is; one that was imported and still waits for
// its summary goes on waiting.
func TestRoundTripKeepsWhetherAThreadWaitsForItsSummary(t *testing.T) {
	ctx := context.Background()
	source, target := newServer(t), newServer(t)
	alice := source.user("alice")
	for name, from := range map[string]string{"Native": "", "From elsewhere": models.ChatSourceOpenAI} {
		c := source.client.Chat.Create().SetOwnerID(alice).SetName(name).SetSource(from).SaveX(ctx)
		source.client.ChatMessage.Create().SetChatID(c.ID).SetOrigin(chatmessage.OriginUser).SetMessage("hi").ExecX(ctx)
	}
	target.importZip(target.user("bob"), source.export(alice), nil)
	states := map[string]string{}
	for _, c := range target.client.Chat.Query().AllX(ctx) {
		require.False(t, c.Archived)
		states[c.Name] = c.RehydrationState
	}
	require.Equal(t, map[string]string{"Native": models.RehydrationStateReady, "From elsewhere": ""}, states)
}

// A scope this server doesn't know must not become an ordinary thread that reads the whole account.
func TestImportRefusesAnUnknownContextScope(t *testing.T) {
	s := newServer(t)
	bob := s.user("bob")
	convs := toImportConversations([]exporter.ParsedConversation{{
		UUID: uuid.NewString(), Name: "Odd", WhatiffContextScope: "vault",
		Messages: []exporter.ParsedMessage{{Sender: "human", Text: "hi"}},
	}}, datastore.AccountImportRefs{})
	result, err := s.h.ds.ImportChats(context.Background(), bob, convs, nil)
	require.NoError(t, err)
	require.Zero(t, result.Imported)
	require.Len(t, result.Errors, 1)
	require.Zero(t, s.client.Chat.Query().CountX(context.Background()))
}

func TestRestoredSettingsDropsOnlyWhatTheEditorWouldRefuse(t *testing.T) {
	p := restoredSettings(exporter.PersonalityFile{
		AccentColor: ptr("url(x)"), ThumbnailCircle: &models.PersonalityThumbnailCircle{CX: 0.5, CY: 0.5, R: 9},
		ContextDepth: "bottomless", ScratchpadUpdatePrompt: "kept",
	})
	require.Nil(t, p.AccentColor)
	require.Nil(t, p.ThumbnailCircle)
	require.Nil(t, p.ContextDepth)
	require.Equal(t, "kept", p.ScratchpadUpdatePrompt)
}
