package tools

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

type activityCall struct {
	userID, exclude uuid.UUID
	since, until    time.Time
	offset, limit   int
}

func (f *fakeRecallStore) ListChatActivity(_ context.Context, userID, exclude uuid.UUID, since, until time.Time, offset, limit int) ([]models.ChatActivity, bool, error) {
	f.activityCalls = append(f.activityCalls, activityCall{userID, exclude, since, until, offset, limit})
	rows := f.activity[min(offset, len(f.activity)):]
	if len(rows) > limit {
		return rows[:limit], true, nil
	}
	return rows, false, nil
}

func (f *fakeRecallStore) PreviousMessageTime(_ context.Context, _, _, answering uuid.UUID) (*time.Time, bool, error) {
	f.lastAnswering = answering
	return f.previousAt, f.previousByUser, f.previousErr
}

func (f *fakeRecallStore) RelayPlatformsForChat(context.Context, uuid.UUID, uuid.UUID) ([]string, error) {
	return f.relayPlatforms, f.relayErr
}

func activityRow(name string, at time.Time) models.ChatActivity {
	id := uuid.New()
	return models.ChatActivity{
		ChatID: id, Name: name, PersonalityName: "Vix", MessageCount: 2,
		FirstMessageAt: at.Add(-time.Minute), LastMessageAt: at,
		LastUserMessage: &models.ChatMessage{ChatID: id, Origin: models.MessageOriginUser, Message: "a question", SentAt: at.Add(-time.Minute)},
		LastReply:       &models.ChatMessage{ChatID: id, Origin: models.MessageOriginAssistant, Message: "an answer", SentAt: at},
	}
}

func TestDigest_DefaultsToSinceTheUsersPreviousMessage(t *testing.T) {
	at := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	previous := at.Add(-10 * time.Hour)
	store := &fakeRecallStore{activity: []models.ChatActivity{activityRow("Japan trip", at)}, previousAt: &previous, previousByUser: true}
	chat, answering := ordinaryChat(), uuid.New()

	out, mems, atts, err := newTestRecallTool(store).Recall(WithAnsweringMessage(context.Background(), answering), chat, []byte(`{"mode":"digest"}`))
	require.NoError(t, err)
	require.Empty(t, mems)
	require.Empty(t, atts)
	res := decodeRecall(t, out)
	require.Empty(t, res.Error)

	require.Equal(t, answering, store.lastAnswering)
	require.Len(t, store.activityCalls, 1)
	call := store.activityCalls[0]
	require.Equal(t, chat.UserID, call.userID)
	require.Equal(t, chat.ID, call.exclude, "the current conversation is left out")
	require.True(t, call.since.Equal(previous))
	require.WithinDuration(t, time.Now(), call.until, time.Minute)
	require.Equal(t, recallDefaultDigestConversations, call.limit)
	require.Contains(t, res.Note, "since the user's previous message")
	require.Equal(t, "2026-09-30T23:00:00Z", res.TimeScope.NormalizedStart)

	require.Len(t, res.Conversations, 1)
	conv := res.Conversations[0]
	require.Equal(t, store.activity[0].ChatID.String(), conv.ConversationID)
	require.Equal(t, "Japan trip", conv.ConversationName)
	require.Equal(t, &recallActivity{Personality: "Vix", MessageCount: 2, FirstMessageAt: "2026-10-01T08:59:00Z", LastMessageAt: "2026-10-01T09:00:00Z"}, conv.Activity)
	require.Len(t, conv.Messages, 2)
	require.Equal(t, "a question", conv.Messages[0].Text)
	require.Equal(t, "an answer", conv.Messages[1].Text)
	require.False(t, res.HasMore)
}

func TestDigest_DefaultWindowWithoutAPreviousUserMessage(t *testing.T) {
	previous := time.Now().Add(-3 * time.Hour)
	store := &fakeRecallStore{previousAt: &previous}
	res := recallJSON(t, newTestRecallTool(store), ordinaryChat(), `{"mode":"digest"}`)
	require.Contains(t, res.Note, "since the last message in this conversation", "a scheduled job's turn answers no saved message")
	require.True(t, store.activityCalls[0].since.Equal(previous))

	store = &fakeRecallStore{}
	res = recallJSON(t, newTestRecallTool(store), ordinaryChat(), `{"mode":"digest"}`)
	require.Contains(t, res.Note, "the last 24 hours")
	require.Contains(t, res.Note, "No other conversation")
	require.WithinDuration(t, time.Now().Add(-24*time.Hour), store.activityCalls[0].since, time.Minute)

	store = &fakeRecallStore{previousErr: errors.New("db down")}
	res = recallJSON(t, newTestRecallTool(store), ordinaryChat(), `{"mode":"digest"}`)
	require.Contains(t, res.Error, "pass a time_scope")
	require.NotContains(t, res.Error, "db down")
	require.Empty(t, store.activityCalls)
}

func TestDigest_TimeScope(t *testing.T) {
	store := &fakeRecallStore{previousErr: errors.New("not asked for")}
	rt := newTestRecallTool(store)

	res := recallJSON(t, rt, ordinaryChat(), `{"mode":"digest","time_scope":"last 7 days"}`)
	require.Empty(t, res.Error)
	require.Equal(t, "last 7 days", res.TimeScope.Input)
	require.WithinDuration(t, time.Now().Add(-7*24*time.Hour), store.activityCalls[0].since, time.Minute)
	require.WithinDuration(t, time.Now(), store.activityCalls[0].until, time.Minute)

	recallJSON(t, rt, ordinaryChat(), `{"mode":"digest","time_scope":"between 2026-01-01 and 2026-01-08"}`)
	require.Equal(t, "2026-01-08", store.activityCalls[1].until.Format("2006-01-02"))

	res = recallJSON(t, rt, ordinaryChat(), `{"mode":"digest","time_scope":"before 2026-01-01"}`)
	require.Contains(t, res.Error, "with a start")
	res = recallJSON(t, rt, ordinaryChat(), `{"mode":"digest","time_scope":"whenever"}`)
	require.Contains(t, res.Error, "unrecognized time_scope")
	require.Len(t, store.activityCalls, 2, "a refused window reads nothing")
}

func TestDigest_PagesWithAFrozenWindow(t *testing.T) {
	at := time.Now().Add(-time.Hour)
	store := &fakeRecallStore{activity: []models.ChatActivity{activityRow("a", at), activityRow("b", at), activityRow("c", at)}}
	rt, chat := newTestRecallTool(store), ordinaryChat()

	first := recallJSON(t, rt, chat, `{"mode":"digest","time_scope":"last 2 days","max_chunks":2}`)
	require.True(t, first.HasMore)
	require.Len(t, first.Conversations, 2)
	require.Contains(t, first.Note, "next_page_token")

	second := recallJSON(t, rt, chat, `{"mode":"digest","next_page_token":"`+first.NextPageToken+`"}`)
	require.Empty(t, second.Error)
	require.Equal(t, 2, second.Page)
	require.Len(t, second.Conversations, 1)
	require.Equal(t, "c", second.Conversations[0].ConversationName)
	require.False(t, second.HasMore)
	require.Empty(t, second.NextPageToken)
	require.True(t, store.activityCalls[0].since.Equal(store.activityCalls[1].since))
	require.True(t, store.activityCalls[0].until.Equal(store.activityCalls[1].until), "new messages cannot shift the pages")

	recallJSON(t, rt, chat, `{"mode":"digest","time_scope":"last 2 days","max_chunks":500}`)
	require.Equal(t, findContextAbsoluteMaxChunks, store.activityCalls[2].limit)

	stamp := at.UTC().Format(time.RFC3339Nano)
	for _, token := range []string{
		"garbage!",
		encodeCursor(recallCursor{Page: 2}), // lifecycle_events'
		encodeCursor(recallCursor{Page: 2, PageSize: 2, MinSentAt: stamp, MaxSentAt: stamp, ConversationID: uuid.NewString()}), // conversation's
	} {
		res := recallJSON(t, rt, chat, `{"mode":"digest","next_page_token":"`+token+`"}`)
		require.Contains(t, res.Error, "invalid next_page_token")
	}
	require.Len(t, store.activityCalls, 3)
}

func TestDigest_CutsExcerpts(t *testing.T) {
	row := activityRow("long", time.Now())
	row.LastUserMessage.Message = strings.Repeat("é", 5000)
	row.LastReply.Message = " \n "
	store := &fakeRecallStore{activity: []models.ChatActivity{row}}
	res := recallJSON(t, newTestRecallTool(store), ordinaryChat(), `{"mode":"digest"}`)
	require.Len(t, res.Conversations[0].Messages, 1, "a blank message is no excerpt")
	require.Equal(t, recallDigestExcerptRunes+1, utf8.RuneCountInString(res.Conversations[0].Messages[0].Text), "cut, with an ellipsis")
}

func TestDigest_MarksConversationsToReadWithCare(t *testing.T) {
	at := time.Now()
	rows := []models.ChatActivity{activityRow("archived", at), activityRow("sandbox", at), activityRow("job", at), activityRow("job and user", at), activityRow("relay", at), activityRow("both", at), activityRow("dm", at)}
	rows[0].Archived = true
	rows[1].Sandboxed = true
	rows[2].JobReplyCount = 2
	rows[3].JobReplyCount = 1
	rows[4].RelayPlatforms = []string{"Slack"}
	rows[5].RelayPlatforms = []string{"Buzz", "Slack"}
	rows[6].RelayPlatforms = []string{models.RelayPlatformDiscordDM}
	res := recallJSON(t, newTestRecallTool(&fakeRecallStore{activity: rows}), ordinaryChat(), `{"mode":"digest"}`)

	got := map[string]*recallActivity{}
	for _, c := range res.Conversations {
		got[c.ConversationName] = c.Activity
	}
	require.True(t, got["archived"].Archived)
	require.True(t, got["sandbox"].Sandboxed)
	require.False(t, got["archived"].Sandboxed)
	require.True(t, got["job"].ScheduledOnly)
	require.False(t, got["job and user"].ScheduledOnly)
	require.Contains(t, got["relay"].Provenance, "someone in a Slack thread, not by the user")
	require.Contains(t, got["both"].Provenance, "in a connected channel")
	require.Equal(t, []string{"Buzz", "Slack"}, got["both"].Relay)
	require.Equal(t, []string{models.RelayPlatformDiscordDM}, got["dm"].Relay)
	require.Empty(t, got["dm"].Provenance, "only the owner writes in their own DM thread")
	require.Empty(t, got["archived"].Provenance)
}

func TestDigest_RefusedWhereOthersCouldReadIt(t *testing.T) {
	secret := []models.ChatActivity{activityRow("the owner's private thread", time.Now())}
	for name, tc := range map[string]struct {
		chat      *models.Chat
		platforms []string
		lookupErr error
		want      string
	}{
		"sandboxed":                      {chat: sandboxedChat(), want: "sandboxed conversation"},
		"sandboxed relay":                {chat: sandboxedChat(), platforms: []string{"Discord"}, want: "sandboxed conversation"},
		"relay with the sandbox off":     {chat: ordinaryChat(), platforms: []string{"Discord"}, want: "through Discord"},
		"relay whose lookup fails":       {chat: ordinaryChat(), lookupErr: errors.New("db down"), want: "try again"},
		"sandboxed DM":                   {chat: sandboxedChat(), platforms: []string{models.RelayPlatformDiscordDM}, want: "sandboxed conversation"},
		"relay on more than one service": {chat: ordinaryChat(), platforms: []string{"Buzz", "Slack"}, want: "through Buzz and Slack"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, args := range []string{`{"mode":"digest"}`, `{"mode":"digest","time_scope":"last 7 days"}`} {
				store := &fakeRecallStore{activity: secret, relayPlatforms: tc.platforms, relayErr: tc.lookupErr}
				res := recallJSON(t, newTestRecallTool(store), tc.chat, args)
				require.Contains(t, res.Error, tc.want)
				require.Empty(t, res.Conversations)
				require.Empty(t, store.activityCalls, "nothing was read")
			}
		})
	}

	// The owner's own DM thread is an ordinary one that only they write in.
	store := &fakeRecallStore{activity: secret, relayPlatforms: []string{models.RelayPlatformDiscordDM}}
	require.Len(t, recallJSON(t, newTestRecallTool(store), ordinaryChat(), `{"mode":"digest"}`).Conversations, 1)
}
