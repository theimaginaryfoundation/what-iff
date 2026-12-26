package tools

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/memoryutil"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Digest mode answers "what happened elsewhere since we last talked?": the user's other
// conversations with messages in a time window. It makes no model call.

const (
	recallDefaultDigestConversations = 10
	// recallDigestExcerptRunes caps each excerpt. With two excerpts per conversation and at most
	// findContextAbsoluteMaxChunks of them, it bounds the whole result, which stays in the thread's
	// context like any find_context result.
	recallDigestExcerptRunes = 240
	recallDigestFallback     = 24 * time.Hour
)

// recallActivity is what a digest adds to a conversation: how active it was in the window, and what
// kind of conversation it is.
type recallActivity struct {
	Personality    string `json:"personality,omitempty"`
	MessageCount   int    `json:"message_count"`
	FirstMessageAt string `json:"first_message_at"`
	LastMessageAt  string `json:"last_message_at"`
	Archived       bool   `json:"archived,omitempty"`
	Sandboxed      bool   `json:"sandboxed,omitempty"`
	// ScheduledOnly marks a conversation where the only activity was scheduled jobs replying: the
	// user was not there.
	ScheduledOnly bool `json:"scheduled_only,omitempty"`
	// Relay names the services a relay thread is connected to. Provenance warns that people outside
	// the account wrote there; the owner's own DM thread has none.
	Relay      []string `json:"relay,omitempty"`
	Provenance string   `json:"provenance,omitempty"`
}

type answeringMessageKey struct{}

// WithAnsweringMessage tells find_context which message the turn answers, so a digest can start at
// the user's message before it. An id that is not a saved message (a scheduled job's prompt never
// is) makes the digest start at the thread's newest message instead.
func WithAnsweringMessage(ctx context.Context, id uuid.UUID) context.Context {
	return context.WithValue(ctx, answeringMessageKey{}, id)
}

func answeringMessageFrom(ctx context.Context) uuid.UUID {
	id, _ := ctx.Value(answeringMessageKey{}).(uuid.UUID)
	return id
}

// digest lists the other conversations with messages in the window, newest activity first.
//
// An ordinary conversation may already list and read every conversation of the account, so the
// digest shows the same set and marks the ones to read with care. A sandboxed conversation reads
// only itself and gets none. Neither does a thread relayed from a channel, even when its owner
// turned the sandbox off: others there can prompt the agent, and one call would hand them the
// whole account's recent activity. The owner's own DM thread is not shared, so it may.
func (t *RecallTool) digest(ctx context.Context, chat *models.Chat, a recallArgs) (string, []*models.Memory, []*models.FileAttachment, error) {
	if chat.IsSandboxed() {
		return t.fail(recallModeDigest, sandboxedNote("A digest of other conversations"))
	}
	platforms, err := t.store.RelayPlatformsForChat(ctx, chat.UserID, chat.ID)
	if err != nil { // fail closed: unknown is treated as shared
		t.logger.Warn("recall: digest relay lookup failed", zap.Error(err))
		return t.fail(recallModeDigest, "failed to check whether this conversation is shared; try again")
	}
	if sharedRelay(platforms) {
		return t.fail(recallModeDigest, "A digest of other conversations is not available here: other people can write in this conversation through "+strings.Join(platforms, " and ")+".")
	}

	cur, err := decodeCursor(a.NextPageToken)
	if err != nil {
		return t.fail(recallModeDigest, err.Error())
	}
	page := max(1, cur.Page)
	pageSize := t.maxChunks(a.MaxChunks, recallDefaultDigestConversations)
	if cur.PageSize != 0 {
		pageSize = t.maxChunks(cur.PageSize, recallDefaultDigestConversations)
	}
	window, windowNote, err := t.digestWindow(ctx, chat, a, cur, time.Now().UTC())
	if err != nil {
		return t.fail(recallModeDigest, err.Error())
	}

	rows, more, err := t.store.ListChatActivity(ctx, chat.UserID, chat.ID, *window.Min, *window.Max, (page-1)*pageSize, pageSize)
	if err != nil {
		t.logger.Warn("recall: digest failed", zap.Error(err))
		return t.fail(recallModeDigest, "failed to list recent activity")
	}

	res := recallResult{
		Mode:          recallModeDigest,
		Conversations: make([]recallConversation, 0, len(rows)),
		TimeScope: &recallTimeScope{
			Input:           strings.TrimSpace(a.TimeScope),
			NormalizedStart: window.Min.UTC().Format(time.RFC3339),
			NormalizedEnd:   window.Max.UTC().Format(time.RFC3339),
			Timezone:        "UTC",
		},
		Page:    page,
		HasMore: more,
		Note:    windowNote,
	}
	for _, row := range rows {
		res.Conversations = append(res.Conversations, digestConversation(row))
	}
	switch {
	case more:
		// The bounds travel in the token, so messages sent meanwhile cannot shift the pages.
		res.NextPageToken = encodeCursor(recallCursor{
			Page:      page + 1,
			PageSize:  pageSize,
			MinSentAt: window.Min.UTC().Format(time.RFC3339Nano),
			MaxSentAt: window.Max.UTC().Format(time.RFC3339Nano),
		})
		res.Note = joinRecallNotes(res.Note, "More conversations were active; pass next_page_token for the next page.")
	case len(rows) == 0:
		res.Note = joinRecallNotes(res.Note, "No other conversation had messages in it; pass a longer time_scope to look further back.")
	}
	return t.ok(res, nil, nil)
}

// sharedRelay reports whether people other than the owner can write in a thread relayed from
// platforms (none for an ordinary thread).
func sharedRelay(platforms []string) bool {
	return slices.ContainsFunc(platforms, func(p string) bool { return p != models.RelayPlatformDiscordDM })
}

// digestWindow resolves a digest's window, always with both bounds, and a note saying which one it
// is when the caller did not choose it.
func (t *RecallTool) digestWindow(ctx context.Context, chat *models.Chat, a recallArgs, cur recallCursor, now time.Time) (timeWindow, string, error) {
	if strings.TrimSpace(a.NextPageToken) != "" {
		// Another mode's token has no window, or names a conversation.
		if cur.MinSentAt == "" || cur.MaxSentAt == "" || cur.ConversationID != "" {
			return timeWindow{}, "", fmt.Errorf("invalid next_page_token")
		}
		window, err := conversationWindow("", cur, now)
		return window, "", err
	}
	if strings.TrimSpace(a.TimeScope) != "" {
		window, err := parseTimeScope(a.TimeScope, now)
		if err != nil {
			return timeWindow{}, "", err
		}
		if window.Min == nil { // "before X" alone would count every message the account ever had
			return timeWindow{}, "", fmt.Errorf(`digest needs a time_scope with a start, such as "last 7 days", "since 2025-06-01" or "between 2025-06-01 and 2025-06-08"`)
		}
		if window.Max == nil {
			window.Max = &now
		}
		return window, "", nil
	}

	since, userTurn, err := t.store.PreviousMessageTime(ctx, chat.UserID, chat.ID, answeringMessageFrom(ctx))
	if err != nil {
		t.logger.Warn("recall: digest default window failed", zap.Error(err))
		return timeWindow{}, "", fmt.Errorf(`failed to find when this conversation was last active; pass a time_scope such as "last 24 hours"`)
	}
	note := "Window: since the last message in this conversation."
	switch {
	case since == nil:
		start := now.Add(-recallDigestFallback)
		since, note = &start, "Window: the last 24 hours, as this conversation has no earlier message."
	case userTurn:
		note = "Window: since the user's previous message in this conversation."
	}
	return timeWindow{Min: since, Max: &now}, note, nil
}

func digestConversation(row models.ChatActivity) recallConversation {
	activity := &recallActivity{
		Personality:    row.PersonalityName,
		MessageCount:   row.MessageCount,
		FirstMessageAt: row.FirstMessageAt.UTC().Format(time.RFC3339),
		LastMessageAt:  row.LastMessageAt.UTC().Format(time.RFC3339),
		Archived:       row.Archived,
		Sandboxed:      row.Sandboxed,
		ScheduledOnly:  row.MessageCount > 0 && row.JobReplyCount == row.MessageCount,
		Relay:          row.RelayPlatforms,
	}
	if sharedRelay(row.RelayPlatforms) {
		platform := models.SoleRelayPlatform(row.RelayPlatforms)
		activity.Provenance = memoryutil.ExternalProvenanceNote(nil, &platform)
	}

	last := make([]*models.ChatMessage, 0, 2)
	for _, m := range []*models.ChatMessage{row.LastUserMessage, row.LastReply} {
		if m != nil && strings.TrimSpace(m.Message) != "" {
			last = append(last, m)
		}
	}
	slices.SortStableFunc(last, func(a, b *models.ChatMessage) int { return a.SentAt.Compare(b.SentAt) })
	messages := make([]recallMessage, 0, len(last))
	for _, m := range last {
		messages = append(messages, recallMessage{
			Origin: string(m.Origin),
			SentAt: m.SentAt.UTC().Format(time.RFC3339),
			Text:   TruncateRunes(strings.Join(strings.Fields(m.Message), " "), recallDigestExcerptRunes),
		})
	}
	return recallConversation{
		ConversationID:   row.ChatID.String(),
		ConversationName: row.Name,
		Messages:         messages,
		Activity:         activity,
	}
}
