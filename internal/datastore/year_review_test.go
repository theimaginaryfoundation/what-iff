package datastore

import (
	"context"
	"strings"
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
	"github.com/theimaginaryfoundation/what-iff/ent/discordbinding"
	"github.com/theimaginaryfoundation/what-iff/ent/discordmessagelink"
	entfileattachment "github.com/theimaginaryfoundation/what-iff/ent/fileattachment"
	entmemory "github.com/theimaginaryfoundation/what-iff/ent/memory"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

// yearFixture is an account that lives in Berlin (UTC+1 in winter, UTC+2 in summer).
type yearFixture struct {
	t     *testing.T
	ds    *Datastore
	owner uuid.UUID
	now   time.Time
}

func newYearFixture(t *testing.T) *yearFixture {
	t.Helper()
	ds, cleanup := newTestDatastore(t, createGeneratedTestSchema)
	t.Cleanup(cleanup)
	f := &yearFixture{t: t, ds: ds, owner: uuid.New(), now: time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)}
	f.user(f.owner, "Europe/Berlin")
	return f
}

func (f *yearFixture) user(id uuid.UUID, tz string) {
	f.t.Helper()
	createTestUser(f.t, f.ds, id)
	require.NoError(f.t, f.ds.dbClient.User.UpdateOneID(id).SetTimezone(tz).Exec(context.Background()))
}

func (f *yearFixture) personality(name string) uuid.UUID {
	f.t.Helper()
	p, err := f.ds.dbClient.Personality.Create().SetName(name).SetSystemPrompt("x").SetUserID(f.owner).Save(context.Background())
	require.NoError(f.t, err)
	return p.ID
}

// thread makes a thread of the owner's, started at created ("2026-03-01 10:00", UTC).
func (f *yearFixture) thread(name, created string, edit ...func(*ent.ChatCreate)) uuid.UUID {
	f.t.Helper()
	c := f.ds.dbClient.Chat.Create().SetName(name).SetOwnerID(f.owner).SetCreatedAt(at(f.t, created))
	for _, e := range edit {
		e(c)
	}
	row, err := c.Save(context.Background())
	require.NoError(f.t, err)
	return row.ID
}

func with(p uuid.UUID) func(*ent.ChatCreate) {
	return func(c *ent.ChatCreate) { c.SetPersonalityID(p) }
}

func (f *yearFixture) message(chat uuid.UUID, origin chatmessage.Origin, sent, text string, edit ...func(*ent.ChatMessageCreate)) uuid.UUID {
	f.t.Helper()
	c := f.ds.dbClient.ChatMessage.Create().SetChatID(chat).SetOrigin(origin).SetMessage(text).SetSentAt(at(f.t, sent))
	for _, e := range edit {
		e(c)
	}
	row, err := c.Save(context.Background())
	require.NoError(f.t, err)
	return row.ID
}

func (f *yearFixture) say(chat uuid.UUID, sent, text string, edit ...func(*ent.ChatMessageCreate)) uuid.UUID {
	return f.message(chat, chatmessage.OriginUser, sent, text, edit...)
}

func (f *yearFixture) reply(chat uuid.UUID, sent, speaker string, edit ...func(*ent.ChatMessageCreate)) uuid.UUID {
	return f.message(chat, chatmessage.OriginAssistant, sent, "reply text", append(edit, func(c *ent.ChatMessageCreate) {
		if speaker != "" {
			c.SetGenerationPersonality(speaker)
		}
	})...)
}

func (f *yearFixture) review(year int) *models.YearInReview {
	f.t.Helper()
	r, err := f.ds.GetYearInReview(context.Background(), f.owner, year, "", f.now)
	require.NoError(f.t, err)
	return r
}

func at(t *testing.T, s string) time.Time {
	t.Helper()
	parsed, err := time.Parse("2006-01-02 15:04", s)
	require.NoError(t, err)
	return parsed.UTC()
}

func TestYearInReviewTellsTheYear(t *testing.T) {
	f := newYearFixture(t)
	ivo, wren := f.personality("Ivo"), f.personality("Wren")
	main := f.thread("Garden plans", "2026-01-02 09:00", with(ivo))
	f.say(main, "2026-01-02 09:00", "Morning. Where do we\n  start with the garden?")
	f.reply(main, "2026-01-02 09:01", "Ivo")
	f.say(main, "2026-01-03 09:30", "b")
	f.reply(main, "2026-01-03 09:31", "Ivo")
	f.say(main, "2026-01-04 09:30", "c")
	f.say(main, "2026-03-10 19:00", "d")
	f.reply(main, "2026-03-10 19:01", "Ivo")
	side := f.thread("Soup", "2026-03-10 18:00", with(wren))
	f.say(side, "2026-03-10 18:00", "e")
	f.reply(side, "2026-03-10 18:01", "Wren")

	r := f.review(2026)
	require.Equal(t, 2026, r.Year)
	require.Equal(t, "Europe/Berlin", r.Timezone)
	require.Equal(t, 5, r.MessagesSent)
	require.Equal(t, 4, r.MessagesReceived)
	require.Equal(t, 2, r.ThreadsStarted)
	require.Equal(t, 4, r.DaysTalked)
	require.Equal(t, []models.YearDay{{Date: "2026-01-02", Messages: 2}, {Date: "2026-01-03", Messages: 2}, {Date: "2026-01-04", Messages: 1}, {Date: "2026-03-10", Messages: 4}}, r.Days)
	require.Equal(t, &models.YearStreak{Days: 3, Start: "2026-01-02", End: "2026-01-04"}, r.LongestStreak)
	require.Equal(t, &models.YearDay{Date: "2026-03-10", Messages: 4}, r.BusiestDay)
	require.Equal(t, 10, *r.FavoriteHour, "9:00 UTC is 10:00 in Berlin in winter")
	require.Equal(t, 3, r.Hours[10])
	require.Equal(t, int(time.Tuesday), *r.FavoriteWeekday)
	require.Equal(t, 2, r.PersonalityCount)
	require.Equal(t, "Ivo", r.Personalities[0].Name)
	require.Equal(t, 7, r.Personalities[0].Messages)
	require.Equal(t, "2026-01-02", r.Personalities[0].FirstMessageOn)
	require.Equal(t, "Wren", r.Personalities[1].Name)
	require.Equal(t, 2, r.Personalities[1].Messages)
	require.Equal(t, &models.YearFirstMessage{
		Date: "2026-01-02", ChatID: &main, ChatName: "Garden plans", PersonalityName: "Ivo",
		Excerpt: "Morning. Where do we start with the garden?",
	}, r.FirstMessage)
	require.Equal(t, &models.YearThread{ChatID: &main, Name: "Garden plans", Messages: 7}, r.LongestThread)
	require.False(t, r.HasEarlierYear)
}

func TestYearInReviewUsesTheirMidnight(t *testing.T) {
	f := newYearFixture(t)
	c := f.thread("Late", "2025-12-01 10:00")
	f.say(c, "2025-12-31 22:59", "still 2025 in Berlin")
	f.say(c, "2025-12-31 23:00", "2026 in Berlin")
	f.say(c, "2026-06-30 21:59", "30 June, summer time")
	f.say(c, "2026-06-30 22:00", "1 July")
	f.say(c, "2026-12-31 22:59", "last of 2026")
	f.say(c, "2026-12-31 23:00", "2027 in Berlin")
	f.now = at(t, "2027-01-02 12:00")

	r := f.review(2026)
	require.Equal(t, 4, r.MessagesSent)
	require.Equal(t, "2026-01-01", r.Days[0].Date)
	require.Equal(t, []string{"2026-06-30", "2026-07-01", "2026-12-31"}, []string{r.Days[1].Date, r.Days[2].Date, r.Days[3].Date})
	require.Equal(t, "2026 in Berlin", r.FirstMessage.Excerpt)
	require.Equal(t, 0, r.ThreadsStarted, "the thread was started the year before")
	require.True(t, r.HasEarlierYear)
	require.Equal(t, 1, f.review(2025).MessagesSent)
	require.Equal(t, 1, f.review(2027).MessagesSent)
}

func TestYearInReviewHandlesQuarterHourOffsets(t *testing.T) {
	f := newYearFixture(t)
	require.NoError(t, f.ds.dbClient.User.UpdateOneID(f.owner).SetTimezone("Asia/Kathmandu").Exec(context.Background())) // UTC+5:45
	c := f.thread("Offset", "2026-02-01 10:00")
	f.say(c, "2026-02-01 18:14", "23:59")
	f.say(c, "2026-02-01 18:15", "midnight")
	r := f.review(2026)
	require.Equal(t, []models.YearDay{{Date: "2026-02-01", Messages: 1}, {Date: "2026-02-02", Messages: 1}}, r.Days)
	require.Equal(t, 1, r.Hours[0])
	require.Equal(t, 1, r.Hours[23])
}

func TestYearInReviewPicksTheTimezone(t *testing.T) {
	for name, tc := range map[string]struct{ home, current, browser, want string }{
		"their own":                            {"Europe/Berlin", "Asia/Tokyo", "Asia/Tokyo", "Europe/Berlin"},
		"default home, reported by a browser":  {"America/New_York", "Asia/Tokyo", "Europe/Paris", "Asia/Tokyo"},
		"default home, only the request knows": {"America/New_York", "", "Europe/Paris", "Europe/Paris"},
		"default home and nothing else":        {"America/New_York", "", "", "America/New_York"},
		"unusable home":                        {"Nowhere/Land", "", "", "UTC"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newYearFixture(t)
			require.NoError(t, f.ds.dbClient.User.UpdateOneID(f.owner).SetTimezone(tc.home).SetCurrentTimezone(tc.current).Exec(context.Background()))
			r, err := f.ds.GetYearInReview(context.Background(), f.owner, 2026, tc.browser, f.now)
			require.NoError(t, err)
			require.Equal(t, tc.want, r.Timezone)
		})
	}
	f := newYearFixture(t)
	for _, bad := range []string{"Mars/Base", "Local"} {
		_, err := f.ds.GetYearInReview(context.Background(), f.owner, 2026, bad, f.now)
		require.ErrorIs(t, err, ErrInvalidTimezone)
	}
}

func TestYearInReviewCountsOnlyTheConversation(t *testing.T) {
	f := newYearFixture(t)
	ctx := context.Background()
	c := f.thread("Real", "2026-02-01 10:00", with(f.personality("Ivo")))
	f.say(c, "2026-02-01 10:00", "counted")
	f.reply(c, "2026-02-01 10:01", "Ivo")

	replaced := func(m *ent.ChatMessageCreate) { m.SetSupersededAt(at(t, "2026-02-01 11:00")) }
	f.say(c, "2026-01-15 08:00", "taken back", replaced)
	f.reply(c, "2026-02-01 10:01", "Ivo", replaced)
	f.reply(c, "2026-02-02 07:00", "Ivo", func(m *ent.ChatMessageCreate) {
		m.SetJobRun(&modeltypes.JobRun{AgentJobID: uuid.New(), Prompt: "brief me"})
	})
	f.reply(c, "2026-02-03 07:00", "system")
	f.reply(c, "2026-02-04 07:00", "webhook")

	briefing := f.thread("Daily briefing", "2026-02-05 07:00")
	f.reply(briefing, "2026-02-05 07:00", "Ivo")
	f.reply(briefing, "2026-02-06 07:00", "Ivo")
	f.thread("Never used", "2026-02-07 07:00")

	stranger := uuid.New()
	f.user(stranger, "UTC")
	theirs, err := f.ds.dbClient.Chat.Create().SetName("Theirs").SetOwnerID(stranger).Save(ctx)
	require.NoError(t, err)
	f.say(theirs.ID, "2026-01-01 12:00", "not yours")

	r := f.review(2026)
	require.Equal(t, 1, r.MessagesSent)
	require.Equal(t, 1, r.MessagesReceived)
	require.Equal(t, 1, r.ThreadsStarted)
	require.Equal(t, []models.YearDay{{Date: "2026-02-01", Messages: 2}}, r.Days)
	require.Equal(t, "counted", r.FirstMessage.Excerpt)
}

func TestYearInReviewCountsABranchOnce(t *testing.T) {
	f := newYearFixture(t)
	parent := f.thread("Parent", "2026-02-01 10:00")
	f.say(parent, "2026-02-01 10:00", "one")
	pivot := f.reply(parent, "2026-02-01 10:01", "")
	f.say(parent, "2026-02-01 10:02", "after the branch point")
	branch := f.thread("What if", "2026-02-03 10:00", func(c *ent.ChatCreate) {
		c.SetForkedFromChatID(parent).SetForkedFromMessageID(pivot)
	})
	f.say(branch, "2026-02-01 10:00", "one")
	f.reply(branch, "2026-02-01 10:01", "")
	f.say(branch, "2026-02-03 10:00", "new here")

	r := f.review(2026)
	require.Equal(t, 3, r.MessagesSent)
	require.Equal(t, 1, r.MessagesReceived)

	// With the first thread gone, the copies are all that is left of it.
	require.NoError(t, f.ds.dbClient.Chat.DeleteOneID(parent).Exec(context.Background()))
	r = f.review(2026)
	require.Equal(t, 2, r.MessagesSent)
	require.Equal(t, 1, r.MessagesReceived)
}

func TestYearInReviewDatesImports(t *testing.T) {
	f := newYearFixture(t)
	imported := func(hash string) func(*ent.ChatCreate) {
		return func(c *ent.ChatCreate) { c.SetSource("openai").SetImportHash(hash).SetArchived(true) }
	}
	dated := f.thread("Old chat", "2026-04-01 10:00", imported("a"))
	f.say(dated, "2026-04-01 10:00", "from the export")
	f.reply(dated, "2026-04-01 10:01", "")
	// No dates in the export: every message is at the time of the import, a microsecond apart.
	undated := f.thread("No dates", "2026-05-05 10:00", imported("b"))
	for i, origin := range []chatmessage.Origin{chatmessage.OriginUser, chatmessage.OriginAssistant, chatmessage.OriginUser} {
		_, err := f.ds.dbClient.ChatMessage.Create().SetChatID(undated).SetOrigin(origin).SetMessage("x").
			SetSentAt(at(t, "2026-05-05 10:00").Add(time.Duration(i) * time.Microsecond)).Save(context.Background())
		require.NoError(t, err)
	}

	r := f.review(2026)
	require.Equal(t, 1, r.MessagesSent)
	require.Equal(t, []models.YearDay{{Date: "2026-04-01", Messages: 2}}, r.Days)
}

func TestYearInReviewLeavesOutOtherPeopleInChannels(t *testing.T) {
	f := newYearFixture(t)
	ctx := context.Background()
	c := f.thread("Channel thread", "2026-02-01 10:00")
	p := f.personality("Ivo")
	bot, err := f.ds.dbClient.DiscordBot.Create().SetOwnerID(f.owner).SetPersonalityID(p).SetApplicationID("1").SetBotUserID("2").SetToken("t").Save(ctx)
	require.NoError(t, err)
	bind := func(kind discordbinding.Kind, channel string) uuid.UUID {
		b, err := f.ds.dbClient.DiscordBinding.Create().SetBotID(bot.ID).SetChatID(c).SetChannelID(channel).SetKind(kind).Save(ctx)
		require.NoError(t, err)
		return b.ID
	}
	link := func(binding, message uuid.UUID, dir discordmessagelink.Direction, answers *uuid.UUID) uuid.UUID {
		l, err := f.ds.dbClient.DiscordMessageLink.Create().SetBindingID(binding).SetDirection(dir).SetChatMessageID(message).SetNillableReplyToLinkID(answers).Save(ctx)
		require.NoError(t, err)
		return l.ID
	}
	channel, dm := bind(discordbinding.KindChannel, "10"), bind(discordbinding.KindDm, "11")

	in := link(channel, f.say(c, "2026-02-01 10:00", "[Discord, #general] someone: hi"), discordmessagelink.DirectionInbound, nil)
	link(channel, f.reply(c, "2026-02-01 10:01", ""), discordmessagelink.DirectionOutbound, &in)
	link(dm, f.say(c, "2026-02-02 10:00", "[Discord DM] me: hi"), discordmessagelink.DirectionInbound, nil)
	f.say(c, "2026-02-03 10:00", "written in the app")
	// Mirrored to the channel, but an answer to the owner.
	link(channel, f.reply(c, "2026-02-03 10:01", ""), discordmessagelink.DirectionOutbound, nil)

	r := f.review(2026)
	require.Equal(t, 2, r.MessagesSent)
	require.Equal(t, 1, r.MessagesReceived)
	require.Equal(t, "2026-02-02", r.FirstMessage.Date)
	require.Empty(t, r.FirstMessage.Excerpt, "a direct message is stored with a line about where it came from")
}

func TestYearInReviewNeverShowsASandbox(t *testing.T) {
	f := newYearFixture(t)
	secret := f.thread("Secret plan", "2026-01-05 10:00", with(f.personality("Ivo")), func(c *ent.ChatCreate) { c.SetContextScope(entchat.ContextScopeSandbox) })
	f.say(secret, "2026-01-05 10:00", "nobody should read this")
	f.reply(secret, "2026-01-05 10:01", "Ivo")
	open := f.thread("Open", "2026-01-06 10:00")
	f.say(open, "2026-01-06 10:00", "hello")

	r := f.review(2026)
	require.Equal(t, 2, r.MessagesSent, "counted in the totals")
	require.Equal(t, &models.YearFirstMessage{Date: "2026-01-05"}, r.FirstMessage)
	require.Equal(t, &models.YearThread{Messages: 2}, r.LongestThread)
}

func TestYearInReviewDoesNotQuoteAPrivateTurn(t *testing.T) {
	f := newYearFixture(t)
	c := f.thread("Off the record", "2026-01-05 10:00")
	f.say(c, "2026-01-05 10:00", "do not remember this", func(m *ent.ChatMessageCreate) { m.SetExcludeFromMemory(true) })
	r := f.review(2026)
	require.Equal(t, "Off the record", r.FirstMessage.ChatName)
	require.Empty(t, r.FirstMessage.Excerpt)
}

func TestYearInReviewCreditsWhoAnswered(t *testing.T) {
	f := newYearFixture(t)
	ivo := f.personality("Ivo")
	f.personality("Wren")
	c := f.thread("Changed hands", "2026-02-01 10:00", with(ivo))
	f.say(c, "2026-02-01 10:00", "a")
	f.reply(c, "2026-02-01 10:01", "wren ") // a name is matched loosely
	f.say(c, "2026-02-02 10:00", "b")
	f.reply(c, "2026-02-02 10:01", "Ivo")
	f.say(c, "2026-02-03 10:00", "no answer yet")
	f.say(c, "2026-02-04 10:00", "d")
	f.reply(c, "2026-02-04 10:01", "Someone deleted")

	got := map[string]int{}
	r := f.review(2026)
	for _, p := range r.Personalities {
		got[p.Name] = p.Messages
	}
	require.Equal(t, map[string]int{"Wren": 2, "Ivo": 3}, got, "a turn with someone unknown is nobody's")
	require.Equal(t, 2, r.PersonalityCount)
	require.Equal(t, 4, r.MessagesSent, "but still counts in the totals")
	require.Equal(t, 3, r.MessagesReceived)
}

func TestYearInReviewCreditsARenamedPersonality(t *testing.T) {
	f := newYearFixture(t)
	ctx := context.Background()
	face := func(p uuid.UUID, key string) func(*ent.ChatMessageCreate) {
		e, err := f.ds.dbClient.PersonalityExpression.Create().SetPersonalityID(p).SetExpressionKey(key).Save(ctx)
		require.NoError(t, err)
		return func(m *ent.ChatMessageCreate) { m.SetGenerationExpressionID(e.ID) }
	}
	ivy, wren := f.personality("Ivy"), f.personality("Wren")
	c := f.thread("Renamed, then given to Wren", "2026-02-01 10:00", with(wren))
	// Ivy was called Ivo then. Only one of the replies showed an expression, which says so.
	f.say(c, "2026-02-01 10:00", "a")
	f.reply(c, "2026-02-01 10:01", "Ivo", face(ivy, "happy"))
	f.say(c, "2026-02-02 10:00", "b")
	f.reply(c, "2026-02-02 10:01", "ivo")
	// Both have been called Sam, so that name says nothing.
	f.say(c, "2026-02-03 10:00", "c")
	f.reply(c, "2026-02-03 10:01", "Sam", face(ivy, "sad"))
	f.reply(c, "2026-02-03 10:02", "Sam", face(wren, "sad"))
	f.say(c, "2026-02-04 10:00", "d")
	f.reply(c, "2026-02-04 10:01", "Wren")

	r := f.review(2026)
	got := map[string]int{}
	for _, p := range r.Personalities {
		got[p.Name] = p.Messages
	}
	require.Equal(t, map[string]int{"Ivy": 4, "Wren": 2}, got)
	require.Equal(t, "Ivy", r.FirstMessage.PersonalityName)
}

func TestYearInReviewCreditsASharedNameToTheThreadsOwn(t *testing.T) {
	f := newYearFixture(t)
	f.personality("Ivo")
	second, wren := f.personality("Ivo"), f.personality("Wren")
	for _, p := range []uuid.UUID{second, wren} { // the second thread was Ivo's before it was Wren's
		c := f.thread("Two of a name", "2026-02-01 10:00", with(p))
		f.say(c, "2026-02-01 10:00", "a")
		f.reply(c, "2026-02-01 10:01", "Ivo")
	}
	r := f.review(2026)
	require.Len(t, r.Personalities, 1)
	require.Equal(t, second, r.Personalities[0].ID)
	require.Equal(t, 2, r.Personalities[0].Messages)
}

func TestYearInReviewListsFivePersonalities(t *testing.T) {
	f := newYearFixture(t)
	for i, name := range []string{"A", "B", "C", "D", "E", "F", "G"} {
		c := f.thread(name, "2026-02-01 10:00", with(f.personality(name)))
		for range i + 1 {
			f.say(c, "2026-02-01 10:00", "x")
		}
	}
	r := f.review(2026)
	require.Equal(t, 7, r.PersonalityCount)
	require.Len(t, r.Personalities, 5)
	require.Equal(t, "G", r.Personalities[0].Name)
	require.Equal(t, "C", r.Personalities[4].Name)
}

func TestYearInReviewCountsWhatWasMade(t *testing.T) {
	f := newYearFixture(t)
	ctx := context.Background()
	c := f.thread("Making", "2026-02-01 10:00")
	f.say(c, "2026-02-01 10:00", "draw it")
	reply := f.reply(c, "2026-02-01 10:01", "")

	memory := func(scope entmemory.Scope, status entmemory.Status, when string) {
		require.NoError(t, f.ds.dbClient.Memory.Create().SetOwnerID(f.owner).SetContent("m").SetScope(scope).SetStatus(status).SetCreatedAt(at(t, when)).Exec(ctx))
	}
	memory(entmemory.ScopeUser, entmemory.StatusActive, "2026-02-01 10:00")
	memory(entmemory.ScopeUser, entmemory.StatusInactive, "2026-02-01 10:00")
	memory(entmemory.ScopeSummary, entmemory.StatusActive, "2026-02-01 10:00")
	memory(entmemory.ScopeUser, entmemory.StatusActive, "2025-02-01 10:00")

	file := func(name, mime, key string, edit ...func(*ent.FileAttachmentCreate)) {
		b := f.ds.dbClient.FileAttachment.Create().SetOwnerID(f.owner).SetName(name).SetFileType(mime).SetS3Key(key).SetCreatedAt(at(t, "2026-02-01 10:01"))
		for _, e := range edit {
			e(b)
		}
		require.NoError(t, b.Exec(ctx))
	}
	onReply := func(b *ent.FileAttachmentCreate) { b.SetChatMessageID(reply) }
	file("lake.png", "image/png", "k1", onReply)
	file("lake.png", "image/png", "k1", onReply, func(b *ent.FileAttachmentCreate) { b.SetCreatedAt(at(t, "2026-02-02 10:00")) }) // attached again
	file("seen.png", "image/png", "k2", onReply, func(b *ent.FileAttachmentCreate) { b.SetContextOnly(true) })
	file("upload.png", "image/png", "k3")
	file("notes.md", "text/markdown", "k4", func(b *ent.FileAttachmentCreate) { b.SetOrigin(entfileattachment.OriginAgent) })
	file("mine.md", "text/markdown", "k5")

	require.NoError(t, f.ds.dbClient.AgentEntity.Create().SetOwnerID(f.owner).SetKey("lake").SetTitle("Lake").SetCreatedAt(at(t, "2026-02-01 10:00")).Exec(ctx))
	require.NoError(t, f.ds.dbClient.AgentEntity.Create().SetOwnerID(f.owner).SetKey("old").SetTitle("Old").SetArchivedAt(f.now).SetCreatedAt(at(t, "2026-02-01 10:00")).Exec(ctx))

	require.Equal(t, models.YearMade{Memories: 1, Images: 1, Files: 1, Entities: 1}, f.review(2026).Made)
}

func TestYearInReviewWithNothingToTell(t *testing.T) {
	f := newYearFixture(t)
	r := f.review(2026)
	require.Zero(t, r.MessagesSent)
	require.NotNil(t, r.Days)
	require.NotNil(t, r.Personalities)
	require.Nil(t, r.FirstMessage)
	require.Nil(t, r.LongestStreak)
	require.Nil(t, r.BusiestDay)
	require.Nil(t, r.FavoriteHour)
	require.Nil(t, r.LongestThread)

	for _, year := range []int{2025, 2027} {
		_, err := f.ds.GetYearInReview(context.Background(), f.owner, year, "", f.now)
		require.ErrorIs(t, err, ErrYearNotAvailable, year)
	}
	_, err := f.ds.GetYearInReview(context.Background(), uuid.New(), 2026, "", f.now)
	require.ErrorIs(t, err, ErrUserNotFound)
}

func TestYearExcerpt(t *testing.T) {
	require.Equal(t, "one two", yearExcerpt(" one\n\ttwo "))
	long := yearExcerpt(strings.Repeat("wörter, ", 60))
	require.True(t, strings.HasSuffix(long, "wörter…"), long)
	require.LessOrEqual(t, len([]rune(long)), yearExcerptRunes+1)
	require.Len(t, []rune(yearExcerpt(strings.Repeat("ö", 400))), yearExcerptRunes+1, "no space to cut at")
}

// The other tests run on SQLite, so this one pins the SQL Postgres gets: its own epoch expression,
// its own quoting and numbered placeholders all the way into the subqueries.
func TestYearInReviewCountsMessagesOnPostgres(t *testing.T) {
	var query string
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherFunc(func(_, actual string) error {
		query = actual
		return nil
	})))
	require.NoError(t, err)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { _ = client.Close() })
	ds, err := NewDatastore(client, db, zap.NewNop(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)

	chat, fork := uuid.New(), uuid.New()
	start := time.Date(2026, 3, 1, 10, 15, 0, 0, time.UTC)
	mock.ExpectQuery("").WillReturnRows(sqlmock.NewRows([]string{"chat_id", "slot", "speaker", "sent", "received"}).
		AddRow(chat.String(), start.Unix()/900, "Ivo", 0, 2))
	span := yearSpan{from: at(t, "2026-01-01 00:00"), to: at(t, "2027-01-01 00:00")}
	got, err := ds.yearMessageCounts(context.Background(), yearConversation(uuid.New(), span, []*ent.Chat{{ImportHash: "a", ForkedFromMessageID: &fork}}))
	require.NoError(t, err)
	require.Equal(t, []yearMessageCount{{chatID: chat, start: start, speaker: "Ivo", received: 2}}, got)

	require.NotContains(t, query, "`")
	require.NotContains(t, query, "?")
	require.NotContains(t, query, "strftime")
	require.Contains(t, query, `CAST(FLOOR(EXTRACT(EPOCH FROM "chat_messages"."sent_at") / 900) AS BIGINT) AS "slot"`)
	require.Contains(t, query, `GROUP BY "chat_id", "slot", "speaker"`)
	require.Contains(t, query, `HAVING COUNT(*) > 1 AND MAX(EXTRACT(EPOCH FROM "dated"."sent_at"))`)

	mock.ExpectQuery("").WillReturnRows(sqlmock.NewRows([]string{"speaker", "personality_id"}).AddRow("Ivo", chat.String()))
	formerly, err := ds.yearFormerNames(context.Background(), uuid.New(), yearConversation(uuid.New(), span, nil), []string{"Ivo"})
	require.NoError(t, err)
	require.Equal(t, map[string]uuid.UUID{"ivo": chat}, formerly)
	require.NotContains(t, query, "`")
	require.NotContains(t, query, "?")
	require.Contains(t, query, `SELECT DISTINCT "chat_messages"."generation_personality" AS "speaker", "shown"."personality_expressions" AS "personality_id"`)
}
