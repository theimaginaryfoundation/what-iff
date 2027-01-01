package datastore

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessagecontextitem"
	"github.com/theimaginaryfoundation/what-iff/ent/personality"
	"github.com/theimaginaryfoundation/what-iff/ent/personalityexpression"
	"github.com/theimaginaryfoundation/what-iff/ent/predicate"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

const maxChronologicalMessagePageSize = 32

const (
	// defaultMessagePageSize is used when a non-positive batch size is requested.
	defaultMessagePageSize = 10
	// maxMessagePageSize bounds the descending (UI) keyset batch so a large or malicious `limit`
	// can't request an unbounded page. Matches the OpenAPI documented maximum for
	// GET /chat/{id}/chat-message.
	maxMessagePageSize = 500
)

// clampMessagePageSize bounds a requested descending-view batch size to [1, maxMessagePageSize],
// substituting the default for a non-positive request. Unlike the chronological agent path (which
// errors on an oversized page), the cursor path is user-facing via the `limit` query param, so it
// clamps rather than failing the request.
func clampMessagePageSize(pageSize int) int {
	if pageSize < 1 {
		return defaultMessagePageSize
	}
	if pageSize > maxMessagePageSize {
		return maxMessagePageSize
	}
	return pageSize
}

// Convert from Ent ChatMessage to model
func toChatMessageModel(e *ent.ChatMessage) *models.ChatMessage {
	if e == nil {
		return nil
	}

	chatMessage := models.ChatMessage{
		ID:                    e.ID,
		Message:               e.Message,
		Origin:                models.MessageOrigin(e.Origin),
		ReadStatus:            models.MessageReadStatus(e.ReadStatus),
		GenerationModel:       e.GenerationModel,
		GenerationPersonality: e.GenerationPersonality,
		SentAt:                e.SentAt,
		Tokens:                e.Tokens,
		Bookmarked:            e.Bookmarked,
		ExcludeFromMemory:     e.ExcludeFromMemory != nil && *e.ExcludeFromMemory,
		SupersededAt:          e.SupersededAt,
		SupersededBy:          e.SupersededBy,
		FinalRoundOffset:      e.FinalRoundOffset,
		PreambleCommentary:    e.PreambleCommentary,
	}

	if e.Edges.GenerationMood != nil {
		moodID := e.Edges.GenerationMood.ID
		chatMessage.GenerationMoodID = &moodID
		if n := strings.TrimSpace(e.Edges.GenerationMood.Name); n != "" {
			chatMessage.GenerationMoodName = n
		}
		if len(e.Edges.GenerationMood.ThumbnailData) > 0 {
			chatMessage.GenerationMoodThumbnail = base64.StdEncoding.EncodeToString(e.Edges.GenerationMood.ThumbnailData)
		}
	}

	if e.ResponseID != "" {
		chatMessage.ResponseID = &e.ResponseID
	}

	if e.Edges.Chat != nil {
		chatMessage.ChatID = e.Edges.Chat.ID
	}

	for _, attachment := range e.Edges.FileAttachments {
		chatMessage.Attachments = append(chatMessage.Attachments, toFileAttachmentModel(attachment))
	}

	for _, ritual := range e.Edges.Rituals {
		ritual.Content = ""
		ritual.Hotkeys = ""
		chatMessage.Rituals = append(chatMessage.Rituals, toRitualModel(ritual))
	}

	for _, toolCall := range e.Edges.ToolCalls {
		toolCall.Edges.ChatMessage = e
		chatMessage.ToolCalls = append(chatMessage.ToolCalls, toToolCallModel(toolCall))
	}

	for _, item := range e.Edges.ContextItems {
		chatMessage.AdditionalContext = append(chatMessage.AdditionalContext, models.AdditionalContextItem{
			Type:     item.Type,
			Content:  item.Content,
			MemoryID: item.MemoryID,
			Scope:    item.Scope,
			Ref:      item.Ref,
		})
	}

	if exp := e.Edges.GenerationExpression; exp != nil {
		k := exp.ExpressionKey
		chatMessage.GenerationExpressionKey = &k
		if exp.Label != nil {
			l := strings.TrimSpace(*exp.Label)
			if l != "" {
				chatMessage.GenerationExpressionLabel = &l
			}
		}
		if img := exp.Edges.Image; img != nil {
			id := img.ID
			chatMessage.GenerationExpressionImageID = &id
			u := personalityExpressionImageURL(&img.ID)
			chatMessage.GenerationExpressionImageURL = u
		}
	}
	if e.GenerationExpressionReasoning != nil {
		r := trimGenerationExpressionReasoning(*e.GenerationExpressionReasoning)
		if r != "" {
			chatMessage.GenerationExpressionReasoning = &r
		}
	}

	if e.ModelReasoning != nil {
		if r := strings.TrimSpace(*e.ModelReasoning); r != "" {
			chatMessage.ModelReasoning = &r
		}
	}

	if e.LastErrorMessage != nil {
		msg := strings.TrimSpace(*e.LastErrorMessage)
		if msg != "" {
			chatMessage.LastErrorMessage = &msg
			if e.LastErrorCode != nil && *e.LastErrorCode != "" {
				code := *e.LastErrorCode
				chatMessage.LastErrorCode = &code
			}
		}
	}

	if e.CheckpointCompletedAt != nil && !e.CheckpointCompletedAt.IsZero() {
		t := e.CheckpointCompletedAt.UTC()
		chatMessage.CheckpointCompletedAt = &t
	}

	// context_breakdown is a typed jsonb column; ent unmarshals it for us. Only surface
	// snapshots that actually carry segments (defends against an empty/legacy row).
	if e.AgentRun != nil {
		chatMessage.AgentRun = e.AgentRun
	}
	if e.JobRun != nil {
		chatMessage.JobRun = e.JobRun
	}
	if len(e.CommentRefs) > 0 {
		chatMessage.CommentRefs = e.CommentRefs
	}
	if e.ContextBreakdown != nil && len(e.ContextBreakdown.Segments) > 0 {
		chatMessage.ContextBreakdown = e.ContextBreakdown
	}

	return &chatMessage
}

// trimGenerationExpressionReasoning normalizes classifier text for API exposure (bounded length).
func trimGenerationExpressionReasoning(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	const maxRunes = 512
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(r[:maxRunes]))
}

func trimChatMessageLastError(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	const maxRunes = 4096
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes])
}

// SetChatMessageLastError sets or clears the user-visible generation error on a chat message
// (user-owned), with code, a stable code for it when it has one. Clearing the message clears
// the code.
func (d *Datastore) SetChatMessageLastError(ctx context.Context, userID, messageID uuid.UUID, msg *string, code string) error {
	upd := d.dbClient.ChatMessage.Update().
		Where(ownedMessage(userID, messageID))
	t := ""
	if msg != nil {
		t = trimChatMessageLastError(*msg)
	}
	switch {
	case t == "":
		upd.ClearLastErrorMessage()
		upd.ClearLastErrorCode()
	case code == "":
		upd.SetLastErrorMessage(t)
		upd.ClearLastErrorCode()
	default:
		upd.SetLastErrorMessage(t)
		upd.SetLastErrorCode(code)
	}
	affected, err := upd.Save(ctx)
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrChatMessageNotFound
	}
	return nil
}

// AppendToChatMessage adds text to the end of a user-owned message, as a paragraph of its own.
func (d *Datastore) AppendToChatMessage(ctx context.Context, userID, messageID uuid.UUID, text string) error {
	owned := []predicate.ChatMessage{
		chatmessage.ID(messageID),
		chatmessage.HasChatWith(entchat.HasOwnerWith(user.ID(userID))),
	}
	return d.inTx(ctx, func(tx *ent.Tx) error {
		// Locked, so that an edit or another append at the same moment is not overwritten.
		q := tx.ChatMessage.Query().Where(owned...)
		q.Modify(lockRowForUpdate)
		msg, err := q.Only(ctx)
		if ent.IsNotFound(err) {
			return ErrChatMessageNotFound
		}
		if err != nil {
			return err
		}
		if msg.Message != "" {
			text = msg.Message + "\n\n" + text
		}
		return tx.ChatMessage.UpdateOneID(messageID).SetMessage(text).Exec(ctx)
	})
}

// createContextItemsBulk inserts context items for a chat message within an existing transaction.
// Callers must treat a non-nil error as fatal for the transaction (message row alone is not enough
// to rebuild prefetched context on later turns).
func (d *Datastore) createContextItemsBulk(ctx context.Context, tx *ent.Tx, msgID uuid.UUID, items []models.AdditionalContextItem, operation string) error {
	if len(items) == 0 {
		return nil
	}
	builders := make([]*ent.ChatMessageContextItemCreate, 0, len(items))
	for _, item := range items {
		builders = append(builders, tx.ChatMessageContextItem.Create().
			SetType(item.Type).
			SetContent(item.Content).
			SetNillableMemoryID(item.MemoryID).
			SetScope(item.Scope).
			SetRef(item.Ref).
			SetChatMessageID(msgID))
	}
	if _, err := tx.ChatMessageContextItem.CreateBulk(builders...).Save(ctx); err != nil {
		d.metrics.Add(ctx, telemetry.ChatContextItemsPersistFailures, 1, telemetry.AttrOperation.String(operation))
		d.logger.Error("failed to persist chat message context items",
			zap.String("chat_message_id", msgID.String()),
			zap.String("operation", operation),
			zap.Int("item_count", len(items)),
			zap.Error(err),
		)
		return fmt.Errorf("persist chat message context items (%s): %w", operation, err)
	}
	return nil
}

// errToolCallsNotSaved is why CreateChatMessage gives up on a message's tool calls.
var errToolCallsNotSaved = errors.New("tool calls not saved")

// CreateChatMessage persists a new chat message to the datastore
func (d *Datastore) CreateChatMessage(ctx context.Context, userID uuid.UUID, chatMessage models.ChatMessage) (*models.ChatMessage, error) {
	created, err := inTxResult(ctx, d, func(tx *ent.Tx) (*models.ChatMessage, error) {
		return d.createChatMessageTx(ctx, tx, userID, chatMessage)
	})
	if errors.Is(err, errToolCallsNotSaved) {
		// A reply is worth keeping without its tool calls. Postgres refuses everything after a
		// failed statement, so that transaction is over: save the message again on its own.
		chatMessage.ToolCalls = nil
		return d.CreateChatMessage(ctx, userID, chatMessage)
	}
	return created, err
}

func (d *Datastore) createChatMessageTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, chatMessage models.ChatMessage) (*models.ChatMessage, error) {
	if err := d.ensureUserOwnsChat(ctx, tx.Chat, userID, chatMessage.ChatID); err != nil {
		return nil, err
	}

	create := newChatMessageCreate(tx, chatMessage)
	if ids := attachmentIDs(chatMessage.Attachments); len(ids) > 0 {
		if err := ensureUserOwnsFiles(ctx, tx, userID, ids); err != nil {
			return nil, err
		}
		create.AddFileAttachmentIDs(ids...)
	}
	if len(chatMessage.Rituals) > 0 {
		ritualIDs := make([]uuid.UUID, len(chatMessage.Rituals))
		for i, ritual := range chatMessage.Rituals {
			ritualIDs[i] = ritual.ID
		}
		if err := d.validateUserOwnsRitualIDs(ctx, tx, userID, ritualIDs); err != nil {
			return nil, err
		}
		create.AddRitualIDs(ritualIDs...)
	}
	saved, err := create.Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("create.failed", "Entity", "chat message"), zap.Error(err))
		return nil, err
	}

	if err := tx.Chat.UpdateOneID(chatMessage.ChatID).SetLastMessageTime(saved.SentAt).Exec(ctx); err != nil {
		d.logger.Error(i18n.T("chat.message.last_message_time_failed"), zap.Error(err))
		return nil, err
	}
	if len(chatMessage.ToolCalls) > 0 {
		if err := d.createToolCallsBulk(ctx, tx, saved.ID, chatMessage.ToolCalls); err != nil {
			d.logger.Error(i18n.T2("chat.message.tool_calls_create_failed", "ChatMessageID", saved.ID.String(), "ToolCallCount", len(chatMessage.ToolCalls)), zap.Error(err))
			return nil, errToolCallsNotSaved
		}
	}
	if err := d.createContextItemsBulk(ctx, tx, saved.ID, chatMessage.AdditionalContext, "create"); err != nil {
		return nil, err
	}
	return d.savedChatMessageTx(ctx, tx, saved.ID)
}

// newChatMessageCreate sets the columns a new message starts with. A reply starts unread and
// anything else read.
func newChatMessageCreate(tx *ent.Tx, chatMessage models.ChatMessage) *ent.ChatMessageCreate {
	create := tx.ChatMessage.Create().
		SetMessage(chatMessage.Message).
		SetOrigin(chatmessage.Origin(chatMessage.Origin)).
		SetChatID(chatMessage.ChatID).
		SetTokens(chatMessage.Tokens).
		SetReadStatus(chatmessage.ReadStatusRead)
	if chatMessage.Origin == models.MessageOriginAssistant {
		create.SetReadStatus(chatmessage.ReadStatusUnread)
	}
	if !chatMessage.SentAt.IsZero() {
		create.SetSentAt(chatMessage.SentAt)
	}
	if chatMessage.ResponseID != nil {
		create.SetResponseID(*chatMessage.ResponseID)
	}
	if chatMessage.GenerationModel != "" {
		create.SetGenerationModel(chatMessage.GenerationModel)
	}
	if chatMessage.GenerationPersonality != "" {
		create.SetGenerationPersonality(chatMessage.GenerationPersonality)
	}
	if chatMessage.GenerationMoodID != nil && *chatMessage.GenerationMoodID != uuid.Nil {
		create.SetGenerationMoodID(*chatMessage.GenerationMoodID)
	}
	if chatMessage.AgentRun != nil {
		create.SetAgentRun(chatMessage.AgentRun)
	}
	if chatMessage.JobRun != nil {
		create.SetJobRun(chatMessage.JobRun)
	}
	if chatMessage.ExcludeFromMemory {
		// Only ever set, never stored false: NULL is every ordinary message.
		create.SetExcludeFromMemory(true)
	}
	if len(chatMessage.CommentRefs) > 0 {
		create.SetCommentRefs(chatMessage.CommentRefs)
	}
	if off := chatMessage.FinalRoundOffset; off > 0 && off <= len(chatMessage.Message) {
		create.SetFinalRoundOffset(off)
		if chatMessage.PreambleCommentary {
			create.SetPreambleCommentary(true)
		}
	}
	if chatMessage.ModelReasoning != nil {
		if r := strings.TrimSpace(*chatMessage.ModelReasoning); r != "" {
			create.SetModelReasoning(r)
		}
	}
	return create
}

func attachmentIDs(attachments []*models.FileAttachment) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(attachments))
	for _, attachment := range attachments {
		if attachment != nil && attachment.ID != uuid.Nil {
			ids = append(ids, attachment.ID)
		}
	}
	return ids
}

// withChatMessageEdges loads everything toChatMessageModel shows with a message, so a message looks
// the same whichever call returned it.
func withChatMessageEdges(query *ent.ChatMessageQuery) *ent.ChatMessageQuery {
	return query.
		WithChat().
		WithFileAttachments().
		WithRituals().
		WithToolCalls().
		WithContextItems().
		WithGenerationMood().
		WithGenerationExpression(func(q *ent.PersonalityExpressionQuery) {
			q.WithImage()
		})
}

// savedChatMessageTx reads back a message this transaction wrote.
func (d *Datastore) savedChatMessageTx(ctx context.Context, tx *ent.Tx, id uuid.UUID) (*models.ChatMessage, error) {
	row, err := withChatMessageEdges(tx.ChatMessage.Query().Where(chatmessage.ID(id))).Only(ctx)
	if err != nil {
		d.logger.Error(i18n.T("chat.message.relationship_load_failed"), zap.Error(err))
		return nil, err
	}
	return toChatMessageModel(row), nil
}

// UpdateChatMessage saves a message's token count, response id and context items, which replace the
// ones it had.
func (d *Datastore) UpdateChatMessage(ctx context.Context, userID uuid.UUID, chatMessage models.ChatMessage) (*models.ChatMessage, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.ChatMessage, error) {
		exists, err := tx.ChatMessage.Query().Where(ownedMessage(userID, chatMessage.ID)).Exist(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("query.failed", "Entity", "chat message"), zap.Error(err))
			return nil, err
		}
		if !exists {
			d.logger.Error(i18n.T2("chat.message.not_found_or_unauthorized", "ChatMessageID", chatMessage.ID.String(), "UserID", userID.String()))
			return nil, ErrChatMessageNotFound
		}

		update := tx.ChatMessage.UpdateOneID(chatMessage.ID).
			SetTokens(chatMessage.Tokens).
			SetNillableResponseID(chatMessage.ResponseID)
		if err := update.Exec(ctx); err != nil {
			d.logger.Error(i18n.T1("update.failed", "Entity", "chat message"), zap.Error(err))
			return nil, err
		}

		if _, err := tx.ChatMessageContextItem.Delete().
			Where(chatmessagecontextitem.HasChatMessageWith(chatmessage.ID(chatMessage.ID))).
			Exec(ctx); err != nil {
			d.logger.Error("failed to clear context items for chat message update",
				zap.String("chat_message_id", chatMessage.ID.String()),
				zap.Error(err),
			)
			return nil, err
		}
		if err := d.createContextItemsBulk(ctx, tx, chatMessage.ID, chatMessage.AdditionalContext, "update"); err != nil {
			return nil, err
		}
		return d.savedChatMessageTx(ctx, tx, chatMessage.ID)
	})
}

// ownedMessage matches one message in a chat of the user's.
func ownedMessage(userID, messageID uuid.UUID) predicate.ChatMessage {
	return chatmessage.And(
		chatmessage.ID(messageID),
		chatmessage.HasChatWith(entchat.HasOwnerWith(user.ID(userID))),
	)
}

// MarkChatMessagesRead marks all unread assistant messages in a chat as read.
func (d *Datastore) MarkChatMessagesRead(ctx context.Context, userID, chatID uuid.UUID) (int, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (int, error) {
		if err := d.ensureUserOwnsChat(ctx, tx.Chat, userID, chatID); err != nil {
			return 0, err
		}
		updated, err := tx.ChatMessage.Update().
			Where(
				chatmessage.HasChatWith(entchat.ID(chatID)),
				chatmessage.OriginEQ(chatmessage.Origin(models.MessageOriginAssistant)),
				chatmessage.ReadStatusEQ(chatmessage.ReadStatusUnread),
			).
			SetReadStatus(chatmessage.ReadStatusRead).
			Save(ctx)
		if err != nil {
			d.logger.Error("failed to mark chat messages read",
				zap.Error(err),
				zap.String("chat_id", chatID.String()),
				zap.String("user_id", userID.String()))
		}
		return updated, err
	})
}

// MarkAllChatMessagesRead marks every unread assistant message in every chat
// the user owns (archived included) as read, in a single UPDATE so the result
// is all-or-nothing. Chats owned by other users are never touched.
func (d *Datastore) MarkAllChatMessagesRead(ctx context.Context, userID uuid.UUID) (int, error) {
	updated, err := d.dbClient.ChatMessage.Update().
		Where(
			chatmessage.HasChatWith(entchat.HasOwnerWith(user.ID(userID))),
			chatmessage.OriginEQ(chatmessage.Origin(models.MessageOriginAssistant)),
			chatmessage.ReadStatusEQ(chatmessage.ReadStatusUnread),
		).
		SetReadStatus(chatmessage.ReadStatusRead).
		Save(ctx)
	if err != nil {
		d.logger.Error("failed to mark all chat messages read",
			zap.Error(err),
			zap.String("user_id", userID.String()))
		return 0, err
	}
	return updated, nil
}

// GetChatMessage retrieves a chat message from the datastore by ID
func (d *Datastore) GetChatMessage(ctx context.Context, userID, id uuid.UUID) (*models.ChatMessage, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.ChatMessage, error) {
		row, err := withChatMessageEdges(tx.ChatMessage.Query().Where(ownedMessage(userID, id))).Only(ctx)
		if ent.IsNotFound(err) {
			d.logger.Error(i18n.T2("chat.message.not_found_or_unauthorized", "ChatMessageID", id.String(), "UserID", userID.String()))
			return nil, ErrChatMessageNotFound
		}
		if err != nil {
			d.logger.Error(i18n.T1("query.failed", "Entity", "chat message"), zap.Error(err))
			return nil, err
		}
		return toChatMessageModel(row), nil
	})
}

// messageCursor is a place in a chat between two messages. The id tells messages sent at the same
// moment apart, as imported ones often are.
type messageCursor struct {
	SentAt time.Time
	ID     uuid.UUID
}

// newMessageCursor returns nil for the zero values, which mean the end the page starts from. Only one
// of the two is a mistake.
func newMessageCursor(sentAt time.Time, id uuid.UUID) (cursor *messageCursor, ok bool) {
	if sentAt.IsZero() != (id == uuid.Nil) {
		return nil, false
	}
	if id == uuid.Nil {
		return nil, true
	}
	return &messageCursor{SentAt: sentAt, ID: id}, true
}

// messagePage is which of a chat's messages to list: oldest first after From when Chronological,
// otherwise newest first before From. Number counts pages of Size from there.
type messagePage struct {
	Number, Size  int
	Chronological bool
	From          *messageCursor // nil starts at the chat's oldest or newest message
}

// ListChatMessages returns a newest-first, offset-paginated list of chat messages for a specific
// chat. It backs the chat UI, which displays the newest messages first while loading history.
func (d *Datastore) ListChatMessages(ctx context.Context, userID, chatID uuid.UUID, pageNum, pageSize int, filters models.ChatMessageFilters) (*models.PaginatedResponse, error) {
	return d.listChatMessages(ctx, userID, chatID, messagePage{Number: pageNum, Size: pageSize}, filters)
}

// ListChatMessagesBefore returns the descending (newest-first) page of messages strictly older
// than the (sent_at, id) cursor. It powers scroll-back and jump-to-bookmark: keyset pagination
// lets the caller vary the batch size freely (e.g. a large jump fetch) without the offset math
// that page-number pagination couples to a fixed page size. The response's NextCursor continues
// the walk. Passing zero cursor values fetches the newest page (same as page 1).
func (d *Datastore) ListChatMessagesBefore(ctx context.Context, userID, chatID uuid.UUID, beforeSentAt time.Time, beforeID uuid.UUID, pageSize int, filters models.ChatMessageFilters) (*models.PaginatedResponse, error) {
	before, ok := newMessageCursor(beforeSentAt, beforeID)
	if !ok {
		return nil, fmt.Errorf("message cursor requires both sent time and message ID")
	}
	return d.listChatMessages(ctx, userID, chatID, messagePage{Number: 1, Size: clampMessagePageSize(pageSize), From: before}, filters)
}

// ListChatMessagesAfter returns the next chronological page after (afterSentAt, afterID).
// Passing zero values fetches the beginning of the conversation. The (sent_at, id) cursor gives
// imports and live threads a stable ordering even when multiple messages share a timestamp.
func (d *Datastore) ListChatMessagesAfter(ctx context.Context, userID, chatID uuid.UUID, afterSentAt time.Time, afterID uuid.UUID, pageSize int, filters models.ChatMessageFilters) (*models.PaginatedResponse, error) {
	after, ok := newMessageCursor(afterSentAt, afterID)
	if !ok {
		return nil, fmt.Errorf("chronological message cursor requires both sent time and message ID")
	}
	if pageSize > maxChronologicalMessagePageSize {
		return nil, fmt.Errorf("chronological message page size must not exceed %d", maxChronologicalMessagePageSize)
	}
	return d.listChatMessages(ctx, userID, chatID, messagePage{Number: 1, Size: pageSize, Chronological: true, From: after}, filters)
}

// listChatMessages shares authorization, filters, and exact totals for the two message views.
// Newest-first pages fetch one row past the page size so NextCursor is set only when older rows
// remain, which lets a caller that sets filters.SkipTotal page without counting the whole chat.
func (d *Datastore) listChatMessages(ctx context.Context, userID, chatID uuid.UUID, page messagePage, filters models.ChatMessageFilters) (*models.PaginatedResponse, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.PaginatedResponse, error) {
		page.Number = max(page.Number, 1)
		if page.Size < 1 {
			page.Size = defaultMessagePageSize
		}

		if err := d.ensureUserOwnsChat(ctx, tx.Chat, userID, chatID); err != nil {
			return nil, err
		}
		query := withChatMessageEdges(tx.ChatMessage.Query()).
			Where(chatmessage.HasChatWith(entchat.ID(chatID))).
			Where(chatMessageFilters(filters)...)

		totalCount := 0
		if !filters.SkipTotal {
			var err error
			if totalCount, err = query.Count(ctx); err != nil {
				d.logger.Error(i18n.T1("count.failed", "Entity", "chat messages"), zap.Error(err))
				return nil, err
			}
		}

		rows, err := pageMessages(query, page).All(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("query.failed", "Entity", "chat message"), zap.Error(err))
			return nil, err
		}
		var nextCursor string
		if !page.Chronological && len(rows) > page.Size {
			rows = rows[:page.Size]
			oldest := rows[len(rows)-1]
			nextCursor = models.EncodeMessageCursor(oldest.SentAt, oldest.ID)
		}

		results := make([]any, len(rows))
		for i, row := range rows {
			results[i] = toChatMessageModel(row)
		}
		return &models.PaginatedResponse{
			Results:    results,
			TotalCount: totalCount,
			Page:       page.Number,
			NextCursor: nextCursor,
		}, nil
	})
}

func chatMessageFilters(filters models.ChatMessageFilters) []predicate.ChatMessage {
	var where []predicate.ChatMessage
	// A superseded message is a past version: hidden unless the caller asks for it. This is the
	// one listing the model's history (and carry-over), the message routes and find_context's
	// thread reads all go through.
	if !filters.IncludeSuperseded {
		where = append(where, chatmessage.SupersededAtIsNil())
	}
	if filters.Origin != nil {
		where = append(where, chatmessage.OriginEQ(chatmessage.Origin(*filters.Origin)))
	}
	if filters.Query != nil {
		where = append(where, chatmessage.MessageContainsFold(*filters.Query))
	}
	if filters.MinDate != nil {
		where = append(where, chatmessage.SentAtGTE(*filters.MinDate))
	}
	if filters.MaxDate != nil {
		where = append(where, chatmessage.SentAtLTE(*filters.MaxDate))
	}
	return where
}

// pageMessages orders and bounds the query. A cursor rather than an offset lets the batch size vary,
// and a message inserted earlier in the thread cannot make a walk skip or repeat one.
func pageMessages(query *ent.ChatMessageQuery, page messagePage) *ent.ChatMessageQuery {
	from := page.From
	if page.Chronological {
		if from != nil {
			query = query.Where(chatmessage.Or(
				chatmessage.SentAtGT(from.SentAt),
				chatmessage.And(chatmessage.SentAtEQ(from.SentAt), chatmessage.IDGT(from.ID)),
			))
		}
		return query.
			Order(ent.Asc(chatmessage.FieldSentAt), ent.Asc(chatmessage.FieldID)).
			Limit(page.Size)
	}

	query = query.
		Order(ent.Desc(chatmessage.FieldSentAt), ent.Desc(chatmessage.FieldID)).
		Limit(page.Size + 1)
	if from == nil {
		return query.Offset((page.Number - 1) * page.Size)
	}
	return query.Where(chatmessage.Or(
		chatmessage.SentAtLT(from.SentAt),
		chatmessage.And(chatmessage.SentAtEQ(from.SentAt), chatmessage.IDLT(from.ID)),
	))
}

// FirstChatMessageSentAtSince returns the sent_at of the earliest message in chatID (owned by
// userID) sent at or after since, leaving out excludeIDs, or nil when there is none. A checkpoint
// uses it to find a message its summary did not see (agent.checkpointWindowStart).
func (d *Datastore) FirstChatMessageSentAtSince(ctx context.Context, userID, chatID uuid.UUID, since time.Time, excludeIDs ...uuid.UUID) (*time.Time, error) {
	query := d.dbClient.ChatMessage.Query().
		Where(
			chatmessage.HasChatWith(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))),
			chatmessage.SentAtGTE(since),
			chatmessage.SupersededAtIsNil(),
		)
	if len(excludeIDs) > 0 {
		query = query.Where(chatmessage.IDNotIn(excludeIDs...))
	}
	row, err := query.
		Order(chatmessage.BySentAt()).
		Select(chatmessage.FieldSentAt).
		First(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row.SentAt, nil
}

// GetChatMessageCount returns the count of messages in a chat, optionally filtered by origin
func (d *Datastore) GetChatMessageCount(ctx context.Context, userID, chatID uuid.UUID, originFilter models.MessageOriginFilter) (int, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (int, error) {
		query, err := d.messagesByOriginTx(ctx, tx, userID, chatID, originFilter)
		if err != nil {
			return 0, err
		}
		n, err := query.Count(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("count.failed", "Entity", "chat messages"), zap.Error(err))
		}
		return n, err
	})
}

// ChatHasMessages reports whether a chat has any message matching originFilter. It stops at the
// first match, where GetChatMessageCount reads every message in the chat.
func (d *Datastore) ChatHasMessages(ctx context.Context, userID, chatID uuid.UUID, originFilter models.MessageOriginFilter) (bool, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (bool, error) {
		query, err := d.messagesByOriginTx(ctx, tx, userID, chatID, originFilter)
		if err != nil {
			return false, err
		}
		exists, err := query.Exist(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("count.failed", "Entity", "chat messages"), zap.Error(err))
		}
		return exists, err
	})
}

// messagesByOriginTx selects the messages of one of the user's chats; an empty filter means all.
//
// A superseded message is left out: it is out of the conversation. So when a chat's only turn was
// taken back, ChatHasMessages reports no user message and the next turn gets the first message's
// user-name line again, which is right: the superseded message that carried it is no longer replayed
// into the model's context.
func (d *Datastore) messagesByOriginTx(ctx context.Context, tx *ent.Tx, userID, chatID uuid.UUID, originFilter models.MessageOriginFilter) (*ent.ChatMessageQuery, error) {
	query := tx.ChatMessage.Query().
		Where(chatmessage.HasChatWith(entchat.ID(chatID)), chatmessage.SupersededAtIsNil())
	switch originFilter {
	case "", models.MessageOriginFilterAll:
	case models.MessageOriginFilterUser:
		query.Where(chatmessage.OriginEQ(chatmessage.Origin(models.MessageOriginUser)))
	case models.MessageOriginFilterAssistant:
		query.Where(chatmessage.OriginEQ(chatmessage.Origin(models.MessageOriginAssistant)))
	default:
		d.logger.Error(i18n.T1("chat.message.origin_filter.invalid", "OriginFilter", string(originFilter)))
		return nil, ErrInvalidMessageOriginFilter
	}
	if err := d.ensureUserOwnsChat(ctx, tx.Chat, userID, chatID); err != nil {
		return nil, err
	}
	return query, nil
}

// UpdateChatMessageGenerationExpression sets or clears the personality expression chosen for an assistant message
// and optionally persists classifier reasoning (trimmed; empty string clears).
func (d *Datastore) UpdateChatMessageGenerationExpression(ctx context.Context, userID, messageID uuid.UUID, expressionID *uuid.UUID, reasoning string) (*models.ChatMessage, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.ChatMessage, error) {
		message, err := tx.ChatMessage.Query().
			Where(ownedMessage(userID, messageID), chatmessage.OriginEQ(chatmessage.OriginAssistant)).
			WithChat(func(cq *ent.ChatQuery) {
				cq.WithPersonality()
			}).
			Only(ctx)
		if ent.IsNotFound(err) {
			return nil, ErrChatMessageNotFound
		}
		if err != nil {
			d.logger.Error(i18n.T1("query.failed", "Entity", "chat message"), zap.Error(err))
			return nil, err
		}

		update := tx.ChatMessage.UpdateOneID(messageID)
		if expressionID == nil || *expressionID == uuid.Nil {
			update.ClearGenerationExpression().ClearGenerationExpressionReasoning()
		} else {
			if err := d.ensureExpressionOfChatTx(ctx, tx, userID, message.Edges.Chat, *expressionID); err != nil {
				return nil, err
			}
			update.SetGenerationExpressionID(*expressionID)
			if r := trimGenerationExpressionReasoning(reasoning); r != "" {
				update.SetGenerationExpressionReasoning(r)
			} else {
				update.ClearGenerationExpressionReasoning()
			}
		}
		if err := update.Exec(ctx); err != nil {
			d.logger.Error(i18n.T1("update.failed", "Entity", "chat message"), zap.Error(err))
			return nil, err
		}
		return d.savedChatMessageTx(ctx, tx, messageID)
	})
}

// ensureExpressionOfChatTx returns ErrGenerationExpressionPersonalityMismatch unless the expression
// is one of the personality the chat has now.
func (d *Datastore) ensureExpressionOfChatTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, chat *ent.Chat, expressionID uuid.UUID) error {
	if chat == nil || chat.Edges.Personality == nil {
		return ErrGenerationExpressionPersonalityMismatch
	}
	ok, err := tx.PersonalityExpression.Query().
		Where(
			personalityexpression.ID(expressionID),
			personalityexpression.HasPersonalityWith(
				personality.ID(chat.Edges.Personality.ID),
				personality.HasUserWith(user.ID(userID)),
			),
		).
		Exist(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "personality expression"), zap.Error(err))
		return err
	}
	if !ok {
		return ErrGenerationExpressionPersonalityMismatch
	}
	return nil
}

// SetChatMessageBookmarked toggles the bookmark flag on a chat message the user owns and
// returns the updated message. Either origin (user or assistant) may be bookmarked.
func (d *Datastore) SetChatMessageBookmarked(ctx context.Context, userID, messageID uuid.UUID, bookmarked bool) (*models.ChatMessage, error) {
	n, err := d.dbClient.ChatMessage.Update().
		Where(ownedMessage(userID, messageID)).
		SetBookmarked(bookmarked).
		Save(ctx)
	if err != nil {
		d.logger.Error("failed to set bookmarked on chat message", zap.Error(err))
		return nil, err
	}
	if n == 0 {
		return nil, ErrChatMessageNotFound
	}
	return d.GetChatMessage(ctx, userID, messageID)
}

// ListChatMessageBookmarks returns every bookmarked message in a chat the user owns, oldest
// first (thread order), independent of message-list pagination so the navigator always sees
// the complete set. Bodies are trimmed to a snippet by the caller/handler if needed.
func (d *Datastore) ListChatMessageBookmarks(ctx context.Context, userID, chatID uuid.UUID) ([]*models.ChatMessage, error) {
	rows, err := d.dbClient.ChatMessage.Query().
		Where(
			chatmessage.Bookmarked(true),
			// A superseded (taken back) message is out of the conversation: no bookmark leads to it.
			chatmessage.SupersededAtIsNil(),
			chatmessage.HasChatWith(
				entchat.ID(chatID),
				entchat.HasOwnerWith(user.ID(userID)),
			),
		).
		Order(ent.Asc(chatmessage.FieldSentAt)).
		All(ctx)
	if err != nil {
		d.logger.Error("failed to list chat message bookmarks", zap.Error(err))
		return nil, err
	}
	out := make([]*models.ChatMessage, 0, len(rows))
	for _, row := range rows {
		out = append(out, toChatMessageModel(row))
	}
	return out, nil
}

// ListChatMessageBookmarksPage returns bookmark navigation metadata in stable thread order.
// Unlike ListChatMessageBookmarks (the complete UI navigator feed), this is bounded for
// agent-tool responses.
func (d *Datastore) ListChatMessageBookmarksPage(ctx context.Context, userID, chatID uuid.UUID, pageNum, pageSize int) (*models.PaginatedResponse, error) {
	query := d.dbClient.ChatMessage.Query().
		Where(
			chatmessage.Bookmarked(true),
			// A superseded (taken back) message is out of the conversation: no bookmark leads to it.
			chatmessage.SupersededAtIsNil(),
			chatmessage.HasChatWith(
				entchat.ID(chatID),
				entchat.HasOwnerWith(user.ID(userID)),
			),
		)

	totalCount, err := query.Count(ctx)
	if err != nil {
		d.logger.Error("failed to count chat message bookmarks", zap.Error(err))
		return nil, err
	}
	if pageNum < 1 {
		pageNum = 1
	}
	if pageSize < 1 {
		pageSize = models.BookmarkPageDefault
	}
	rows, err := query.
		Offset((pageNum-1)*pageSize).
		Limit(pageSize).
		Order(ent.Asc(chatmessage.FieldSentAt), ent.Asc(chatmessage.FieldID)).
		All(ctx)
	if err != nil {
		d.logger.Error("failed to list chat message bookmark page", zap.Error(err))
		return nil, err
	}
	results := make([]any, 0, len(rows))
	for _, row := range rows {
		results = append(results, toChatMessageModel(row))
	}
	return &models.PaginatedResponse{Results: results, TotalCount: totalCount, Page: pageNum}, nil
}

// SetChatMessageCheckpointCompletedAt records a successful scratchpad/memory/summary checkpoint on an assistant message.
func (d *Datastore) SetChatMessageCheckpointCompletedAt(ctx context.Context, userID, messageID uuid.UUID, completedAt time.Time) error {
	n, err := d.dbClient.ChatMessage.Update().
		Where(ownedMessage(userID, messageID), chatmessage.OriginEQ(chatmessage.OriginAssistant)).
		SetCheckpointCompletedAt(completedAt.UTC()).
		Save(ctx)
	if err != nil {
		d.logger.Error("failed to set checkpoint_completed_at on chat message", zap.Error(err))
		return err
	}
	if n == 0 {
		return ErrChatMessageNotFound
	}
	return nil
}

// SetChatMessageContextBreakdown persists the model-context X-ray snapshot on an assistant
// message. Best-effort by contract: callers log and move on rather than failing the turn.
func (d *Datastore) SetChatMessageContextBreakdown(ctx context.Context, userID, messageID uuid.UUID, breakdown *modeltypes.ContextBreakdown) error {
	if breakdown == nil || len(breakdown.Segments) == 0 {
		return nil
	}
	n, err := d.dbClient.ChatMessage.Update().
		Where(ownedMessage(userID, messageID), chatmessage.OriginEQ(chatmessage.OriginAssistant)).
		SetContextBreakdown(breakdown).
		Save(ctx)
	if err != nil {
		d.logger.Error("failed to set context_breakdown on chat message", zap.Error(err))
		return err
	}
	if n == 0 {
		return ErrChatMessageNotFound
	}
	return nil
}
