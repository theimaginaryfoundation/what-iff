package datastore

import (
	"context"
	"fmt"
	"slices"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/buzzbinding"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/ent/discordbinding"
	"github.com/theimaginaryfoundation/what-iff/ent/discordbot"
	"github.com/theimaginaryfoundation/what-iff/ent/personality"
	"github.com/theimaginaryfoundation/what-iff/ent/slackbinding"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// chatActivitySlack widens the prefilter of ListChatActivity, whose times come from other clocks
// than sent_at does (a provider's, another server's). The exact window is checked on the messages
// themselves.
const chatActivitySlack = 24 * time.Hour

// ListChatActivity lists the user's threads that have live messages sent in [since, until], newest
// activity first, leaving out excludeChatID. Archived, sandboxed and relay threads are included and
// marked. It returns at most limit threads after skipping offset, and whether more remain.
//
// The number of queries is fixed, whatever the number of threads: one grouped count over the
// window, one read of the page's first, last and excerpt messages (with their chats and
// personalities), and one per relay platform. The count finds the user's threads by the chats owner
// index, keeps those whose last_message_time or updated_at reaches the window, and reads their
// messages by the chat_messages foreign key index, so it costs the length of the threads touched
// since the window began and not of the whole account. last_message_time alone would hide threads:
// an API client may set it to any time. Saving a message also moves the thread's updated_at, which
// no client can set back.
func (d *Datastore) ListChatActivity(ctx context.Context, userID, excludeChatID uuid.UUID, since, until time.Time, offset, limit int) ([]models.ChatActivity, bool, error) {
	if limit < 1 {
		return nil, false, nil
	}
	var counts []struct {
		ChatID     uuid.UUID `json:"chat_messages"`
		Count      int       `json:"count"`
		JobReplies int       `json:"job_replies"`
	}
	err := d.dbClient.ChatMessage.Query().
		Where(
			chatmessage.HasChatWith(
				entchat.HasOwnerWith(user.ID(userID)),
				entchat.IDNEQ(excludeChatID),
				entchat.Or(
					entchat.LastMessageTimeGTE(since.Add(-chatActivitySlack)),
					entchat.UpdatedAtGTE(since.Add(-chatActivitySlack)),
				),
			),
			chatmessage.SentAtGTE(since),
			chatmessage.SentAtLTE(until),
			chatmessage.SupersededAtIsNil(),
		).
		Order(func(s *sql.Selector) {
			s.OrderExpr(sql.Expr(sql.Desc(sql.Max(s.C(chatmessage.FieldSentAt)))), sql.Expr(s.C(chatmessage.ChatColumn)))
		}).
		Offset(max(0, offset)).
		Limit(limit+1). // one past the page tells whether more remain
		GroupBy(chatmessage.ChatColumn).
		Aggregate(
			ent.Count(),
			// COUNT(column) skips NULLs, and job_run is NULL on everything but a job's reply.
			ent.As(func(s *sql.Selector) string { return sql.Count(s.C(chatmessage.FieldJobRun)) }, "job_replies"),
		).
		Scan(ctx, &counts)
	if err != nil {
		d.logger.Error("failed to count chat activity", zap.String("user_id", userID.String()), zap.Error(err))
		return nil, false, fmt.Errorf("count chat activity: %w", err)
	}
	more := len(counts) > limit
	if more {
		counts = counts[:limit]
	}
	if len(counts) == 0 {
		return nil, false, nil
	}

	ids := make([]uuid.UUID, len(counts))
	for i, c := range counts {
		ids[i] = c.ChatID
	}
	byChat, err := d.chatActivityEdges(ctx, ids, since, until)
	if err != nil {
		d.logger.Error("failed to read chat activity", zap.String("user_id", userID.String()), zap.Error(err))
		return nil, false, err
	}
	platforms, err := d.relayPlatformsByChat(ctx, userID, ids)
	if err != nil {
		d.logger.Error("failed to read relay platforms", zap.String("user_id", userID.String()), zap.Error(err))
		return nil, false, err
	}

	out := make([]models.ChatActivity, 0, len(counts))
	for _, c := range counts {
		activity, ok := byChat[c.ChatID]
		if !ok {
			continue // the thread was deleted between the two reads
		}
		activity.MessageCount = c.Count
		activity.JobReplyCount = c.JobReplies
		activity.RelayPlatforms = platforms[c.ChatID]
		out = append(out, *activity)
	}
	return out, more, nil
}

// chatActivityEdges reads, for each chat, the messages at the edges of the window: the first, the
// last, and the newest with text from each side. The chats must already be the user's.
func (d *Datastore) chatActivityEdges(ctx context.Context, chatIDs []uuid.UUID, since, until time.Time) (map[uuid.UUID]*models.ChatActivity, error) {
	args := make([]any, len(chatIDs))
	for i, id := range chatIDs {
		args[i] = id
	}
	rows, err := d.dbClient.ChatMessage.Query().
		Where(func(s *sql.Selector) {
			// Built in the query's own dialect: a raw expression keeps the quoting it was made with.
			b := sql.Dialect(s.Dialect())
			m := b.Table(chatmessage.Table)
			sentAt, id := m.C(chatmessage.FieldSentAt), m.C(chatmessage.FieldID)
			// An empty reply (one that only called tools) is no use as an excerpt, so messages with
			// and without text are numbered apart.
			hasText := fmt.Sprintf("CASE WHEN %s = '' THEN 0 ELSE 1 END", m.C(chatmessage.FieldMessage))
			perSide := sql.Expr(fmt.Sprintf("%s, %s, %s", m.C(chatmessage.ChatColumn), m.C(chatmessage.FieldOrigin), hasText))
			ranked := b.Select(id).
				AppendSelectExprAs(sql.RowNumber().PartitionBy(m.C(chatmessage.ChatColumn)).OrderBy(sentAt, id), "from_start").
				AppendSelectExprAs(sql.RowNumber().PartitionBy(m.C(chatmessage.ChatColumn)).OrderBy(sql.Desc(sentAt), sql.Desc(id)), "from_end").
				AppendSelectExprAs(sql.RowNumber().PartitionExpr(perSide).OrderBy(sql.Desc(sentAt), sql.Desc(id)), "from_end_side").
				From(m).
				Where(sql.And(
					sql.In(m.C(chatmessage.ChatColumn), args...),
					sql.GTE(sentAt, since),
					sql.LTE(sentAt, until),
					sql.IsNull(m.C(chatmessage.FieldSupersededAt)),
				)).
				As("ranked")
			s.Where(sql.In(s.C(chatmessage.FieldID),
				b.Select(ranked.C(chatmessage.FieldID)).From(ranked).Where(sql.Or(
					sql.EQ(ranked.C("from_start"), 1),
					sql.EQ(ranked.C("from_end"), 1),
					sql.EQ(ranked.C("from_end_side"), 1),
				)),
			))
		}).
		Order(ent.Asc(chatmessage.FieldSentAt), ent.Asc(chatmessage.FieldID)).
		WithChat(func(q *ent.ChatQuery) {
			q.Select(entchat.FieldID, entchat.FieldName, entchat.FieldArchived, entchat.FieldContextScope)
			q.WithPersonality(func(p *ent.PersonalityQuery) { p.Select(personality.FieldID, personality.FieldName) })
		}).
		Select(chatmessage.FieldID, chatmessage.FieldMessage, chatmessage.FieldOrigin, chatmessage.FieldSentAt).
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("read chat activity: %w", err)
	}

	out := make(map[uuid.UUID]*models.ChatActivity, len(chatIDs))
	for _, row := range rows { // oldest first, so a later row replaces an earlier one
		c := row.Edges.Chat
		if c == nil {
			continue
		}
		activity := out[c.ID]
		if activity == nil {
			activity = &models.ChatActivity{
				ChatID:         c.ID,
				Name:           c.Name,
				Archived:       c.Archived,
				Sandboxed:      c.ContextScope == entchat.ContextScopeSandbox,
				FirstMessageAt: row.SentAt,
			}
			if c.Edges.Personality != nil {
				activity.PersonalityName = c.Edges.Personality.Name
			}
			out[c.ID] = activity
		}
		activity.LastMessageAt = row.SentAt
		if row.Message == "" {
			continue
		}
		msg := &models.ChatMessage{ID: row.ID, ChatID: c.ID, Origin: models.MessageOrigin(row.Origin), Message: row.Message, SentAt: row.SentAt}
		if row.Origin == chatmessage.OriginUser {
			activity.LastUserMessage = msg
		} else {
			activity.LastReply = msg
		}
	}
	return out, nil
}

// relayPlatformsByChat is RelayPlatformsForChat for several chats, in one query per platform.
// Chats that are not relay threads have no entry.
func (d *Datastore) relayPlatformsByChat(ctx context.Context, userID uuid.UUID, chatIDs []uuid.UUID) (map[uuid.UUID][]string, error) {
	out := map[uuid.UUID][]string{}
	add := func(chatID uuid.UUID, platform string) {
		if !slices.Contains(out[chatID], platform) {
			out[chatID] = append(out[chatID], platform)
		}
	}
	buzz, err := d.dbClient.BuzzBinding.Query().
		Where(buzzbinding.ChatIDIn(chatIDs...), buzzBindingOwnedBy(userID)).
		Select(buzzbinding.FieldID, buzzbinding.FieldChatID).All(ctx)
	if err != nil {
		return nil, fmt.Errorf("list buzz relay chats: %w", err)
	}
	for _, b := range buzz {
		add(b.ChatID, "Buzz")
	}
	slack, err := d.dbClient.SlackBinding.Query().
		Where(slackbinding.ChatIDIn(chatIDs...), slackBindingOwnedBy(userID)).
		Select(slackbinding.FieldID, slackbinding.FieldChatID).All(ctx)
	if err != nil {
		return nil, fmt.Errorf("list slack relay chats: %w", err)
	}
	for _, b := range slack {
		add(b.ChatID, "Slack")
	}
	discord, err := d.dbClient.DiscordBinding.Query().
		Where(discordbinding.ChatIDIn(chatIDs...), discordbinding.HasBotWith(discordbot.HasOwnerWith(user.ID(userID)))).
		Select(discordbinding.FieldID, discordbinding.FieldChatID, discordbinding.FieldKind).All(ctx)
	if err != nil {
		return nil, fmt.Errorf("list discord relay chats: %w", err)
	}
	for _, b := range discord {
		if b.Kind == discordbinding.KindDm {
			add(b.ChatID, models.RelayPlatformDiscordDM)
			continue
		}
		add(b.ChatID, "Discord")
	}
	return out, nil
}

// PreviousMessageTime is when a thread was last spoken in before the turn that asks. When the turn
// answers a saved user message (answering), that is the user's message before it, and userTurn is
// true. Any other turn (a scheduled job or webhook, whose prompt is never saved) gets the thread's
// newest message, whoever wrote it. The time is nil when there is no such message.
func (d *Datastore) PreviousMessageTime(ctx context.Context, userID, chatID, answering uuid.UUID) (at *time.Time, userTurn bool, err error) {
	inChat := chatmessage.HasChatWith(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID)))
	previous := d.dbClient.ChatMessage.Query().Where(inChat, chatmessage.SupersededAtIsNil())

	if answering != uuid.Nil {
		current, err := d.dbClient.ChatMessage.Query().
			Where(chatmessage.ID(answering), inChat, chatmessage.OriginEQ(chatmessage.OriginUser)).
			Select(chatmessage.FieldID, chatmessage.FieldSentAt).
			Only(ctx)
		if err != nil && !ent.IsNotFound(err) {
			return nil, false, fmt.Errorf("find the message being answered: %w", err)
		}
		if current != nil {
			userTurn = true
			previous = previous.Where(chatmessage.OriginEQ(chatmessage.OriginUser), chatmessage.SentAtLT(current.SentAt))
		}
	}
	row, err := previous.
		Order(ent.Desc(chatmessage.FieldSentAt)).
		Select(chatmessage.FieldID, chatmessage.FieldSentAt).
		First(ctx)
	if ent.IsNotFound(err) {
		return nil, userTurn, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("find the thread's previous message: %w", err)
	}
	return &row.SentAt, userTurn, nil
}
