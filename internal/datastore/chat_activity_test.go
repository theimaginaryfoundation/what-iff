package datastore

import (
	"context"
	"fmt"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

type activityFixture struct {
	ds      *Datastore
	owner   uuid.UUID
	other   uuid.UUID
	persona uuid.UUID
	current uuid.UUID
	now     time.Time
}

func newActivityFixture(t *testing.T) *activityFixture {
	t.Helper()
	ds, cleanup := newTestDatastore(t, createGeneratedTestSchema)
	t.Cleanup(cleanup)
	f := &activityFixture{ds: ds, owner: uuid.New(), other: uuid.New(), persona: uuid.New(), now: time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)}
	createTestUser(t, ds, f.owner)
	createTestUser(t, ds, f.other)
	createTestPersonality(t, ds, f.persona, f.owner)
	f.current = f.chat(t, f.owner, "current", nil)
	return f
}

func (f *activityFixture) chat(t *testing.T, owner uuid.UUID, name string, with func(*ent.ChatCreate)) uuid.UUID {
	t.Helper()
	c := f.ds.dbClient.Chat.Create().SetName(name).SetOwnerID(owner)
	if with != nil {
		with(c)
	}
	row, err := c.Save(context.Background())
	require.NoError(t, err)
	return row.ID
}

// say saves a message sent ago before f.now and moves the thread's last_message_time as a turn does.
func (f *activityFixture) say(t *testing.T, chatID uuid.UUID, origin chatmessage.Origin, text string, ago time.Duration, with ...func(*ent.ChatMessageCreate)) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	at := f.now.Add(-ago)
	c := f.ds.dbClient.ChatMessage.Create().SetChatID(chatID).SetOrigin(origin).SetMessage(text).SetSentAt(at)
	for _, w := range with {
		w(c)
	}
	m, err := c.Save(ctx)
	require.NoError(t, err)
	row, err := f.ds.dbClient.Chat.Get(ctx, chatID)
	require.NoError(t, err)
	if row.LastMessageTime == nil || at.After(*row.LastMessageTime) {
		require.NoError(t, f.ds.dbClient.Chat.UpdateOneID(chatID).SetLastMessageTime(at).Exec(ctx))
	}
	return m.ID
}

func (f *activityFixture) list(t *testing.T, within time.Duration, offset, limit int) ([]models.ChatActivity, bool) {
	t.Helper()
	rows, more, err := f.ds.ListChatActivity(context.Background(), f.owner, f.current, f.now.Add(-within), f.now, offset, limit)
	require.NoError(t, err)
	return rows, more
}

func activityNames(rows []models.ChatActivity) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Name
	}
	return out
}

const (
	byUser      = chatmessage.OriginUser
	byAssistant = chatmessage.OriginAssistant
)

func TestListChatActivity_CountsAndExcerptsInsideTheWindow(t *testing.T) {
	f := newActivityFixture(t)
	trip := f.chat(t, f.owner, "trip", func(c *ent.ChatCreate) { c.SetPersonalityID(f.persona) })
	f.say(t, trip, byUser, "before the window", 48*time.Hour)
	f.say(t, trip, byUser, "first question", 5*time.Hour)
	f.say(t, trip, byAssistant, "first answer", 4*time.Hour)
	f.say(t, trip, byUser, "last question", 3*time.Hour)
	f.say(t, trip, byAssistant, "last answer", 2*time.Hour)
	f.say(t, trip, byAssistant, "", time.Hour) // a reply that only called tools
	f.say(t, trip, byUser, "taken back", 30*time.Minute, func(c *ent.ChatMessageCreate) { c.SetSupersededAt(f.now) })

	recent := f.chat(t, f.owner, "recent", nil)
	f.say(t, recent, byUser, "hello", 10*time.Minute)

	stale := f.chat(t, f.owner, "stale", nil)
	f.say(t, stale, byUser, "long ago", 25*time.Hour) // past the window, within the prefilter's slack
	f.chat(t, f.owner, "never used", nil)
	f.say(t, f.current, byUser, "this thread", time.Minute)
	theirs := f.chat(t, f.other, "another user's", nil)
	f.say(t, theirs, byUser, "private", time.Minute)

	rows, more := f.list(t, 24*time.Hour, 0, 10)
	require.False(t, more)
	require.Equal(t, []string{"recent", "trip"}, activityNames(rows), "newest activity first; no stale, empty, current or other users' threads")

	got := rows[1]
	require.Equal(t, trip, got.ChatID)
	require.Equal(t, "personality-"+f.persona.String(), got.PersonalityName)
	require.Equal(t, 5, got.MessageCount, "the superseded message and the one before the window are not counted")
	require.Zero(t, got.JobReplyCount)
	require.True(t, got.FirstMessageAt.Equal(f.now.Add(-5*time.Hour)))
	require.True(t, got.LastMessageAt.Equal(f.now.Add(-time.Hour)))
	require.Equal(t, "last question", got.LastUserMessage.Message)
	require.Equal(t, "last answer", got.LastReply.Message, "an empty reply is not an excerpt")

	require.Equal(t, 1, rows[0].MessageCount)
	require.Nil(t, rows[0].LastReply)
	require.Empty(t, rows[0].PersonalityName)
}

// PATCH /chat/{id} takes a last_message_time from the client, so it can be far behind the messages.
func TestListChatActivity_AStaleLastMessageTimeHidesNothing(t *testing.T) {
	f := newActivityFixture(t)
	id := f.chat(t, f.owner, "patched", nil)
	f.say(t, id, byUser, "hello", time.Hour)
	require.NoError(t, f.ds.dbClient.Chat.UpdateOneID(id).
		SetLastMessageTime(f.now.Add(-72*time.Hour)).SetUpdatedAt(f.now.Add(-time.Hour)).Exec(context.Background()))

	rows, _ := f.list(t, 2*time.Hour, 0, 10)
	require.Equal(t, []string{"patched"}, activityNames(rows))
}

func TestListChatActivity_MarksArchivedSandboxedJobAndRelayThreads(t *testing.T) {
	f := newActivityFixture(t)
	ctx := context.Background()

	archived := f.chat(t, f.owner, "archived", func(c *ent.ChatCreate) { c.SetArchived(true) })
	f.say(t, archived, byUser, "old import", time.Hour)
	sandbox := f.chat(t, f.owner, "sandbox", func(c *ent.ChatCreate) { c.SetContextScope(entchat.ContextScopeSandbox) })
	f.say(t, sandbox, byUser, "role play", 2*time.Hour)
	job := f.chat(t, f.owner, "job", nil)
	f.say(t, job, byAssistant, "morning brief", 3*time.Hour, func(c *ent.ChatMessageCreate) {
		c.SetJobRun(&modeltypes.JobRun{AgentJobID: uuid.New()})
	})
	relay := f.chat(t, f.owner, "relay", nil)
	f.say(t, relay, byUser, "alice (Discord, #general): hi", 4*time.Hour)
	dm := f.chat(t, f.owner, "dm", nil)
	f.say(t, dm, byUser, "sam (Discord DM): hi", 5*time.Hour)

	bot, err := f.ds.CreateDiscordBot(ctx, f.owner, models.DiscordBotCreate{PersonalityID: f.persona, ApplicationID: "app", BotUserID: "111", BotUsername: "vix", Token: "t"})
	require.NoError(t, err)
	_, err = f.ds.CreateDiscordBinding(ctx, f.owner, bot.ID, models.DiscordBindingCreate{ChatID: relay, GuildID: "g", ChannelID: "c1"})
	require.NoError(t, err)
	_, err = f.ds.CreateDiscordBinding(ctx, f.owner, bot.ID, models.DiscordBindingCreate{ChatID: relay, GuildID: "g", ChannelID: "c2"})
	require.NoError(t, err)
	_, err = f.ds.CreateDiscordBinding(ctx, f.owner, bot.ID, models.DiscordBindingCreate{ChatID: dm, Kind: models.DiscordBindingDM, ChannelID: "dm1"})
	require.NoError(t, err)
	app, err := f.ds.CreateSlackApp(ctx, f.owner, models.SlackAppCreate{PersonalityID: f.persona, AppID: "A1", TeamID: "T1", BotUserID: "U1", BotToken: "xoxb", AppToken: "xapp"})
	require.NoError(t, err)
	_, err = f.ds.CreateSlackBinding(ctx, f.owner, app.ID, models.SlackBindingCreate{ChatID: relay, ChannelID: "C1"})
	require.NoError(t, err)

	rows, _ := f.list(t, 24*time.Hour, 0, 10)
	require.Equal(t, []string{"archived", "sandbox", "job", "relay", "dm"}, activityNames(rows))
	require.True(t, rows[0].Archived)
	require.False(t, rows[0].Sandboxed)
	require.True(t, rows[1].Sandboxed)
	require.Equal(t, 1, rows[2].JobReplyCount)
	for i, id := range []uuid.UUID{archived, sandbox, job, relay, dm} {
		single, err := f.ds.RelayPlatformsForChat(ctx, f.owner, id)
		require.NoError(t, err)
		require.Equal(t, single, rows[i].RelayPlatforms, "the batched lookup agrees with RelayPlatformsForChat for %s", rows[i].Name)
	}
	require.Equal(t, []string{"Slack", "Discord"}, rows[3].RelayPlatforms)
	require.Equal(t, []string{models.RelayPlatformDiscordDM}, rows[4].RelayPlatforms)
}

func TestListChatActivity_Pages(t *testing.T) {
	f := newActivityFixture(t)
	for i := range 5 {
		id := f.chat(t, f.owner, fmt.Sprintf("t%d", i), nil)
		f.say(t, id, byUser, "hi", time.Duration(i+1)*time.Hour)
	}
	first, more := f.list(t, 24*time.Hour, 0, 2)
	require.True(t, more)
	require.Equal(t, []string{"t0", "t1"}, activityNames(first))
	last, more := f.list(t, 24*time.Hour, 4, 2)
	require.False(t, more)
	require.Equal(t, []string{"t4"}, activityNames(last))
	none, more := f.list(t, 24*time.Hour, 10, 2)
	require.False(t, more)
	require.Empty(t, none)
}

func TestPreviousMessageTime(t *testing.T) {
	f := newActivityFixture(t)
	ctx := context.Background()

	at, userTurn, err := f.ds.PreviousMessageTime(ctx, f.owner, f.current, uuid.New())
	require.NoError(t, err)
	require.Nil(t, at, "an empty thread has no previous message")
	require.False(t, userTurn)

	first := f.say(t, f.current, byUser, "yesterday", 20*time.Hour)
	f.say(t, f.current, byAssistant, "reply", 19*time.Hour)
	f.say(t, f.current, byUser, "taken back", 10*time.Hour, func(c *ent.ChatMessageCreate) { c.SetSupersededAt(f.now) })
	f.say(t, f.current, byAssistant, "a job's reply", 5*time.Hour)
	answering := f.say(t, f.current, byUser, "what did I miss?", time.Hour)
	f.say(t, f.current, byUser, "steering, sent while it runs", time.Minute)

	at, userTurn, err = f.ds.PreviousMessageTime(ctx, f.owner, f.current, answering)
	require.NoError(t, err)
	require.True(t, userTurn)
	require.True(t, at.Equal(f.now.Add(-20*time.Hour)), "the user's live message before the one being answered, got %v", at)

	at, userTurn, err = f.ds.PreviousMessageTime(ctx, f.owner, f.current, first)
	require.NoError(t, err)
	require.True(t, userTurn)
	require.Nil(t, at, "the first message has none before it")

	// A job's prompt is never saved, so its id matches nothing: the thread's newest message counts.
	for _, unsaved := range []uuid.UUID{uuid.New(), uuid.Nil} {
		at, userTurn, err = f.ds.PreviousMessageTime(ctx, f.owner, f.current, unsaved)
		require.NoError(t, err)
		require.False(t, userTurn)
		require.True(t, at.Equal(f.now.Add(-time.Minute)))
	}

	at, _, err = f.ds.PreviousMessageTime(ctx, f.other, f.current, answering)
	require.NoError(t, err)
	require.Nil(t, at, "another user's thread says nothing")
}

// The rest of these tests run on SQLite, which accepts MySQL-style backticks that Postgres rejects,
// so the raw expressions in the queries are checked in the Postgres dialect too.
func TestListChatActivity_QueriesAreQuotedForPostgres(t *testing.T) {
	var queries []string
	matcher := sqlmock.QueryMatcherFunc(func(_, actual string) error {
		queries = append(queries, actual)
		return nil
	})
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(matcher))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectQuery("").WillReturnRows(sqlmock.NewRows([]string{"chat_messages", "count", "job_replies"}).AddRow(uuid.NewString(), 1, 0))
	mock.ExpectQuery("").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	for range 3 { // the relay platforms
		mock.ExpectQuery("").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	}
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	ds, err := NewDatastore(client, db, zap.NewNop(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)

	_, _, err = ds.ListChatActivity(context.Background(), uuid.New(), uuid.New(), time.Now().Add(-time.Hour), time.Now(), 0, 10)
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet(), "a fixed number of queries")
	for _, q := range queries {
		require.NotContains(t, q, "`")
		require.NotContains(t, q, "?")
	}
	// Without a bound on the threads, the count would read every message the account has.
	require.Contains(t, queries[0], `"last_message_time" >= `)
	require.Contains(t, queries[0], `"updated_at" >= `)
}
