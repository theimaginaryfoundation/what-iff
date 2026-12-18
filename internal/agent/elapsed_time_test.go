package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
)

func TestElapsedGap_ReadsLikeAPerson(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		gap  time.Duration
		want string
	}{
		{time.Hour, "about an hour"},
		{90 * time.Minute, "about 2 hours"},
		{23 * time.Hour, "about 23 hours"},
		{24 * time.Hour, "a day"},
		{47 * time.Hour, "2 days"},
		{13 * 24 * time.Hour, "13 days"},
		{14 * 24 * time.Hour, "2 weeks"},
		{58 * 24 * time.Hour, "8 weeks"},
		{60 * 24 * time.Hour, "about 2 months"},
		{329 * 24 * time.Hour, "about 11 months"},
		{365 * 24 * time.Hour, "about a year"},
		{547 * 24 * time.Hour, "about a year"},
		{548 * 24 * time.Hour, "about 2 years"},
		{1100 * 24 * time.Hour, "about 3 years"},
	} {
		require.Equal(t, tt.want, elapsedGap(tt.gap), tt.gap)
	}
}

func TestWithElapsedNote_OnlyAfterABreak(t *testing.T) {
	t.Parallel()
	sent := time.Date(2026, 12, 17, 14, 2, 11, 0, time.UTC)
	stamped := formatUserMessageWithTime(sent, "UTC", "hey again")

	require.Equal(t, "[sys:Thu 2026-12-17 14:02:11 +00:00, 2 days since the last message] hey again",
		withElapsedNote(stamped, sent, sent.Add(-48*time.Hour)))
	require.Equal(t, stamped, withElapsedNote(stamped, sent, sent.Add(-59*time.Minute)), "under an hour: no note")
	require.Equal(t, stamped, withElapsedNote(stamped, sent, time.Time{}), "nothing before it: no note")
	require.Equal(t, "hey again", withElapsedNote("hey again", sent, sent.Add(-48*time.Hour)), "no stamp: unchanged")
}

// A message renders the same as the turn's own message and, on the next turn, in the history, so
// the history stays a stable prompt-cache prefix.
func TestElapsedNote_RendersTheSameWhenNewAndInHistory(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	chat := &models.Chat{ID: uuid.New()}
	start := time.Date(2026, 12, 15, 21, 4, 0, 0, time.UTC)
	reply := &models.ChatMessage{ID: uuid.New(), Origin: models.MessageOriginAssistant, Message: "Good night!", SentAt: start}
	later := &models.ChatMessage{ID: uuid.New(), Origin: models.MessageOriginUser, Message: "Morning! Did you sleep?", SentAt: start.Add(2 * 24 * time.Hour)}
	next := &models.ChatMessage{ID: uuid.New(), Origin: models.MessageOriginUser, Message: "Hello?", SentAt: later.SentAt.Add(time.Minute)}

	build := func(history []*models.ChatMessage, current *models.ChatMessage) *provider.ModelContext {
		b, err := newMessageContextBuilder(nil, &telemetry.Telemetry{Logger: zap.NewNop()}, nil, func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, int, *time.Time, string) []*models.ChatMessage {
			return history
		}, nil)
		require.NoError(t, err)
		mc, err := b.build(ctx, messageContextBuildRequest{UserID: uuid.New(), Chat: chat, CurrentMessage: current,
			UserPrompt: withFileCommentContext(formatUserMessageWithTime(current.SentAt, "UTC", current.Message), current)})
		require.NoError(t, err)
		return mc
	}
	content := func(mc *provider.ModelContext, kind provider.ModelContextSegmentKind, text string) string {
		for _, s := range mc.Segments {
			if s.Kind == kind && strings.Contains(s.Content, text) {
				return s.Content
			}
		}
		t.Fatalf("no %s segment with %q", kind, text)
		return ""
	}

	asNew := content(build([]*models.ChatMessage{reply}, later), provider.SegmentKindUserMessage, later.Message)
	require.Equal(t, "[sys:Thu 2026-12-17 21:04:00 +00:00, 2 days since the last message] Morning! Did you sleep?", asNew)
	asHistory := content(build([]*models.ChatMessage{reply, later}, next), provider.SegmentKindHistoryTurn, later.Message)
	require.Equal(t, asNew, asHistory)
	require.NotContains(t, content(build([]*models.ChatMessage{reply, later}, next), provider.SegmentKindUserMessage, next.Message), "since the last message",
		"a minute later: no note")
}

// A reply saved after the turn's message was sent (a job finishing while it waited) is not the
// message before it: the note measures from where the message will sit in later history.
func TestPreviousSentAt_IgnoresWhatCameAfter(t *testing.T) {
	t.Parallel()
	morning := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	sent := morning.Add(5 * time.Hour)
	history := []*models.ChatMessage{{SentAt: morning}, {SentAt: sent.Add(2 * time.Minute)}}
	require.Equal(t, morning, previousSentAt(sent, nil, history))
	require.True(t, previousSentAt(time.Time{}, nil, history).IsZero(), "no time, no previous")
}

// A chat that turns the note off gets none, on the turn's message or in history.
func TestElapsedNote_CanBeTurnedOffForAChat(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 12, 15, 21, 4, 0, 0, time.UTC)
	reply := &models.ChatMessage{ID: uuid.New(), Origin: models.MessageOriginAssistant, Message: "The dragon sleeps.", SentAt: start}
	later := &models.ChatMessage{ID: uuid.New(), Origin: models.MessageOriginUser, Message: "I draw my sword.", SentAt: start.Add(2 * 24 * time.Hour)}
	next := &models.ChatMessage{ID: uuid.New(), Origin: models.MessageOriginUser, Message: "And strike!", SentAt: later.SentAt.Add(3 * time.Hour)}
	b, err := newMessageContextBuilder(nil, &telemetry.Telemetry{Logger: zap.NewNop()}, nil, func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, int, *time.Time, string) []*models.ChatMessage {
		return []*models.ChatMessage{reply, later}
	}, nil)
	require.NoError(t, err)
	mc, err := b.build(context.Background(), messageContextBuildRequest{UserID: uuid.New(), Chat: &models.Chat{ID: uuid.New()}, CurrentMessage: next, WithoutElapsedNotes: true,
		UserPrompt: formatUserMessageWithTime(next.SentAt, "UTC", next.Message)})
	require.NoError(t, err)
	for _, s := range mc.Segments {
		if s.Kind == provider.SegmentKindHistoryTurn || s.Kind == provider.SegmentKindUserMessage {
			require.NotContains(t, s.Content, "since the last message", s.Kind)
		}
	}
}
