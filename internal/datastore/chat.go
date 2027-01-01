package datastore

import (
	"context"
	"fmt"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/theimaginaryfoundation/what-iff/ent"
	entagentprompt "github.com/theimaginaryfoundation/what-iff/ent/agentprompt"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	entchatmcptoolstate "github.com/theimaginaryfoundation/what-iff/ent/chatmcptoolstate"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	entchatskillstate "github.com/theimaginaryfoundation/what-iff/ent/chatskillstate"
	entfileattachment "github.com/theimaginaryfoundation/what-iff/ent/fileattachment"
	entmemory "github.com/theimaginaryfoundation/what-iff/ent/memory"
	entmodel "github.com/theimaginaryfoundation/what-iff/ent/model"
	entmood "github.com/theimaginaryfoundation/what-iff/ent/mood"
	"github.com/theimaginaryfoundation/what-iff/ent/personality"
	"github.com/theimaginaryfoundation/what-iff/ent/predicate"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/ent/userpreference"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

const maxFavoriteChatsPerUser = 10

// Convert from Ent Chat to model
func toChatModel(e *ent.Chat) *models.Chat {
	if e == nil {
		return nil
	}

	userID := uuid.Nil
	if e.Edges.Owner != nil {
		userID = e.Edges.Owner.ID
	}

	fav := e.IsFavorite
	arch := e.Archived
	chatModel := models.Chat{
		ID:              e.ID,
		UserID:          userID,
		Name:            e.Name,
		LastMessageTime: e.LastMessageTime,
		IsAutoMood:      e.IsAutoMood,
		Archived:        &arch,
		IsFavorite:      &fav,
		VoiceAutoplay:   e.VoiceAutoplay,
		CreatedAt:       e.CreatedAt,
		UpdatedAt:       e.UpdatedAt,
	}
	if e.Source != "" {
		s := e.Source
		chatModel.Source = &s
	}
	if e.ImportHash != "" {
		h := e.ImportHash
		chatModel.ImportHash = &h
	}
	chatModel.RehydrationState = e.RehydrationState
	chatModel.ForkedFromChatID = e.ForkedFromChatID
	chatModel.ForkedFromMessageID = e.ForkedFromMessageID
	chatModel.ContextScope = models.ContextScope(e.ContextScope).OrDefault()

	if e.ResponseID != "" {
		chatModel.ResponseID = &e.ResponseID
	}

	chatModel.CheckpointSummary = e.CheckpointSummary
	for _, summaryMemory := range e.Edges.Memories {
		if summaryMemory.Scope == entmemory.ScopeSummary {
			chatModel.CheckpointSummary = summaryMemory.Content
			break
		}
	}
	chatModel.CheckpointUserMessageCount = e.CheckpointUserMessageCount
	chatModel.LastCheckpointAt = e.LastCheckpointAt

	if e.Edges.Model != nil {
		chatModel.ModelID = e.Edges.Model.ID
		chatModel.ModelName = e.Edges.Model.Name
		chatModel.ToolsEnabled = e.Edges.Model.ToolSupport
	}

	chatModel.PersonalityExpressionsEnabled = true
	if e.Edges.Personality != nil {
		chatModel.PersonalityID = e.Edges.Personality.ID
		chatModel.PersonalityName = e.Edges.Personality.Name
		chatModel.SystemPrompt = e.Edges.Personality.SystemPrompt
		// The personality scratchpad is shared by all of its conversations, so a sandboxed chat is
		// never handed it: this is the one place it enters a Chat model. GetChat gives a sandboxed
		// chat its own sandbox scratchpad instead.
		if !chatModel.IsSandboxed() {
			chatModel.Scratchpad = e.Edges.Personality.Scratchpad
		}
		chatModel.PersonalityExpressionsEnabled = e.Edges.Personality.ExpressionsEnabled
		chatModel.PersonalityContextDepth = contextDepthFromEnt(e.Edges.Personality.ContextDepth)
		chatModel.PersonalityBackgroundModelID = e.Edges.Personality.BackgroundModelID
	}
	chatModel.ContextDepth = contextDepthFromEnt(e.ContextDepth)

	if len(e.DisabledTools) > 0 {
		chatModel.DisabledTools = e.DisabledTools
	}
	if len(e.Tags) > 0 {
		chatModel.Tags = e.Tags
	}

	if e.Edges.ActiveMood != nil {
		id := e.Edges.ActiveMood.ID
		chatModel.ActiveMoodID = &id
	}
	chatModel.TurnSettingValues = turnSettingsFromEnt(e.ReasoningEffort, e.AgentLoop)

	return &chatModel
}

// withChatEdges loads what toChatModel shows with a chat.
func withChatEdges(query *ent.ChatQuery) *ent.ChatQuery {
	return query.
		WithOwner().
		WithModel().
		WithPersonality().
		WithActiveMood()
}

// savedChatTx reads back a chat this transaction wrote.
func (d *Datastore) savedChatTx(ctx context.Context, tx *ent.Tx, id uuid.UUID) (*models.Chat, error) {
	row, err := withChatEdges(tx.Chat.Query().Where(entchat.ID(id))).Only(ctx)
	if err != nil {
		d.logger.Error(i18n.T("chat.owner_load_failed"), zap.Error(err))
		return nil, err
	}
	return toChatModel(row), nil
}

// CreateChat persists a new chat to the datastore
func (d *Datastore) CreateChat(ctx context.Context, userID uuid.UUID, chat models.Chat) (*models.Chat, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.Chat, error) {
		if err := d.ensureUserExistsTx(ctx, tx, userID); err != nil {
			return nil, err
		}
		if err := d.resolveNewChatModelAndPersonalityTx(ctx, tx, userID, &chat); err != nil {
			return nil, err
		}
		// SetTags replaces the tags, so every write path stores what this normalizer returns.
		tags, err := modeltypes.NormalizeAndValidateChatTags(chat.Tags)
		if err != nil {
			return nil, err
		}
		if chat.IsFavorite != nil && *chat.IsFavorite {
			if err := ensureRoomForFavoriteTx(ctx, tx, userID); err != nil {
				return nil, err
			}
		}
		// In the same transaction as the insert, so the answer holds when it lands.
		hasChats, err := tx.Chat.Query().Where(entchat.HasOwnerWith(user.ID(userID))).Exist(ctx)
		if err != nil {
			return nil, err
		}
		scope := chat.ContextScope.OrDefault()
		if !scope.Valid() {
			return nil, fmt.Errorf("%w: invalid context_scope: %s", ErrInvalidRequestBody, scope)
		}

		row, err := newChatCreate(tx, userID, chat, scope).SetTags(tags).Save(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("create.failed", "Entity", "chat"), zap.Error(err))
			return nil, err
		}
		created, err := d.savedChatTx(ctx, tx, row.ID)
		if err != nil {
			return nil, err
		}
		created.IsFirstChat = !hasChats
		return created, nil
	})
}

// resolveNewChatModelAndPersonalityTx checks the model and personality a new chat names, and fills in
// the account's defaults for those it does not.
func (d *Datastore) resolveNewChatModelAndPersonalityTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, chat *models.Chat) error {
	preferences, err := tx.UserPreference.Query().
		Where(userpreference.HasUserWith(user.ID(userID))).
		WithModel().
		WithPersonality(ownedBy(userID)).
		Only(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "user preferences"), zap.Error(err))
		return err
	}

	if chat.ModelID != uuid.Nil {
		if err := assertUserCanUseModelTx(ctx, tx, userID, chat.ModelID); err != nil {
			return err
		}
	} else if preferences.Edges.Model != nil {
		chat.ModelID = preferences.Edges.Model.ID
	}

	if chat.PersonalityID != uuid.Nil {
		return ensureUserOwnsPersonality(ctx, tx, userID, chat.PersonalityID)
	}
	if preferences.Edges.Personality != nil {
		chat.PersonalityID = preferences.Edges.Personality.ID
	}
	return nil
}

// ensureRoomForFavoriteTx returns ErrFavoriteLimitExceeded when the user has as many favorite chats
// as the sidebar is meant to hold. It takes no lock: it is a guard for the UI, not a strict limit.
func ensureRoomForFavoriteTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID) error {
	favorites, err := tx.Chat.Query().
		Where(entchat.HasOwnerWith(user.ID(userID)), entchat.IsFavorite(true), entchat.Archived(false)).
		Count(ctx)
	if err != nil {
		return err
	}
	if favorites >= maxFavoriteChatsPerUser {
		return ErrFavoriteLimitExceeded
	}
	return nil
}

// newChatCreate sets the columns a new chat starts with, apart from its tags.
func newChatCreate(tx *ent.Tx, userID uuid.UUID, chat models.Chat, scope models.ContextScope) *ent.ChatCreate {
	// Only explicit turn settings are stored on the thread (ADR 0x026); inherited ones are
	// resolved at each turn (InheritedTurnSettings).
	settings := chat.TurnSettingValues.Normalized()
	create := tx.Chat.Create().
		SetName(chat.Name).
		SetOwnerID(userID).
		SetNillableIsFavorite(chat.IsFavorite).
		SetNillableLastMessageTime(chat.LastMessageTime).
		SetIsAutoMood(true).
		SetContextScope(entchat.ContextScope(scope)).
		SetNillableReasoningEffort(entEffort[entchat.ReasoningEffort](settings.ReasoningEffort)).
		SetNillableAgentLoop(entLoop[entchat.AgentLoop](settings.AgentLoop)).
		SetNillableContextDepth(entContextDepth[entchat.ContextDepth](models.NormalizedContextDepth(chat.ContextDepth)))
	// No model means the account's default, which an account that has not
	// enabled a model yet does not have (ADR 0x027).
	if chat.ModelID != uuid.Nil {
		create.SetModelID(chat.ModelID)
	}
	if chat.PersonalityID != uuid.Nil {
		create.SetPersonalityID(chat.PersonalityID)
	}

	disabledTools := chat.DisabledTools
	if scope == models.ContextScopeSandbox && disabledTools == nil {
		// A sandbox starts with the tools that spend the owner's credits or act beyond the
		// conversation switched off (models.SandboxDefaultDisabledTools); the owner turns each one
		// on deliberately. A caller that passes its own list (a backup restore) keeps it.
		disabledTools = models.SandboxDefaultDisabledTools()
	}
	if len(disabledTools) > 0 {
		// Server-created threads (a Discord relay thread, say) start with tools switched off in the
		// same transaction, so the thread never exists with them on.
		create.SetDisabledTools(disabledTools)
	}
	return create
}

// UpdateChatContinuity records what a finished turn produced: the provider response the next turn
// chains from and the last-message time the thread list sorts by. Nothing else is written.
//
// Turns run on the chat they loaded when they started. Saving that whole copy back through
// UpdateChat rewrote every user-editable field (model, personality, pinned mode, disabled tools,
// tags, favorite, archived) to its turn-start value, so a change made while the reply was
// generating silently reverted when the turn saved (#347). A nil lastMessageTime leaves it alone.
func (d *Datastore) UpdateChatContinuity(ctx context.Context, userID, chatID uuid.UUID, responseID string, lastMessageTime *time.Time) error {
	update := d.dbClient.Chat.Update().
		Where(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))).
		SetResponseID(responseID)
	if lastMessageTime != nil {
		update.SetLastMessageTime(*lastMessageTime)
	}
	n, err := update.Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", "chat"), zap.Error(err))
		return err
	}
	if n == 0 {
		return ErrChatNotFound
	}
	return nil
}

// RenameChatIfNamed sets the chat's name only while it is still one of the given names (the
// placeholder a new thread starts with), so a generated title never overwrites a name the user
// typed while the first reply was generating. Like UpdateChatContinuity it writes nothing else.
// It reports whether the name was written.
func (d *Datastore) RenameChatIfNamed(ctx context.Context, userID, chatID uuid.UUID, name string, currentNames ...string) (bool, error) {
	if len(currentNames) == 0 {
		return false, nil
	}
	n, err := d.dbClient.Chat.Update().
		Where(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID)), entchat.NameIn(currentNames...)).
		SetName(name).
		Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", "chat"), zap.Error(err))
		return false, err
	}
	return n > 0, nil
}

// UpdateChatCheckpointStateAndClearResponseID atomically updates the stored checkpoint state and clears the
// stored OpenAI response ID so the next user message starts a new Responses thread.
//
// It writes both CheckpointUserMessageCount (used by the checkpoint decision policy to determine *when*
// to checkpoint) and LastCheckpointAt (used as a DB range cursor to scope history fetches to the current
// checkpoint period). The two fields always move together here — CheckpointUserMessageCount drives the
// "when to fire" logic while LastCheckpointAt is the actual time-based filter applied to ListChatMessages
// queries. A count alone can't serve as a DB predicate without an extra round-trip to get the current
// total, so both are kept.
//
// windowStart is the LastCheckpointAt to store: the start of the live history window, just after the
// last message the summary covers (agent.checkpointWindowStart), so a message sent while the
// checkpoint ran is not hidden behind it. A zero windowStart stores the current time.
func (d *Datastore) UpdateChatCheckpointStateAndClearResponseID(ctx context.Context, userID, chatID uuid.UUID, checkpointSummary string, checkpointUserMessageCount int, windowStart time.Time) error {
	if windowStart.IsZero() {
		windowStart = time.Now()
	}
	return d.inTx(ctx, func(tx *ent.Tx) error {
		updated, err := tx.Chat.Update().
			Where(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))).
			SetCheckpointSummary(checkpointSummary).
			SetCheckpointUserMessageCount(checkpointUserMessageCount).
			SetResponseID("").
			SetLastCheckpointAt(windowStart).
			Save(ctx)
		if err != nil {
			d.logger.Error(i18n.T("chat.checkpoint_response_id.update_failed"), zap.Error(err))
			return err
		}
		if updated == 0 {
			return ErrChatNotFound
		}
		return nil
	})
}

// GetChat retrieves a chat from the datastore by ID
func (d *Datastore) GetChat(ctx context.Context, userID, id uuid.UUID) (*models.Chat, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.Chat, error) {
		row, err := withChatEdges(tx.Chat.Query().Where(entchat.ID(id), entchat.HasOwnerWith(user.ID(userID)))).Only(ctx)
		if ent.IsNotFound(err) {
			d.logger.Error(i18n.T2("chat.not_found_or_unauthorized", "ChatID", id.String(), "UserID", userID.String()))
			return nil, ErrChatNotFound
		}
		if err != nil {
			d.logger.Error(i18n.T1("query.failed", "Entity", "chat"), zap.Error(err))
			return nil, err
		}
		if row.Edges.Personality == nil {
			row = d.assignDefaultPersonalityTx(ctx, tx, userID, row)
		}

		chat := toChatModel(row)
		// A sandboxed chat reads its own scratchpad for its personality (SandboxScratchpad), never the
		// personality's (toChatModel leaves that out).
		if chat.IsSandboxed() && row.Edges.Personality != nil {
			chat.Scratchpad, err = sandboxScratchpadTx(ctx, tx, id, row.Edges.Personality.ID)
			if err != nil {
				d.logger.Error(i18n.T1("query.failed", "Entity", "sandbox scratchpad"), zap.Error(err))
				return nil, err
			}
		}
		return chat, nil
	})
}

// assignDefaultPersonalityTx gives a chat without a personality the one from its owner's preferences
// and stores it, so every later read of the chat agrees. When there is none, or it cannot be stored,
// the chat stays as it is: that is no reason to refuse the read.
func (d *Datastore) assignDefaultPersonalityTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, chat *ent.Chat) *ent.Chat {
	preferences, err := tx.UserPreference.Query().
		Where(userpreference.HasUserWith(user.ID(userID))).
		WithPersonality(ownedBy(userID)).
		Only(ctx)
	if err != nil || preferences.Edges.Personality == nil {
		return chat
	}
	if err := tx.Chat.UpdateOneID(chat.ID).SetPersonalityID(preferences.Edges.Personality.ID).Exec(ctx); err != nil {
		d.logger.Warn(i18n.T2("chat.personality.auto_assign_failed", "ChatID", chat.ID.String(), "UserID", userID.String()), zap.Error(err))
		return chat
	}
	assigned, err := withChatEdges(tx.Chat.Query().Where(entchat.ID(chat.ID))).
		WithMemories(func(q *ent.MemoryQuery) {
			q.Where(entmemory.ScopeEQ(entmemory.ScopeSummary)).
				Order(ent.Asc(entmemory.FieldCreatedAt), ent.Asc(entmemory.FieldID)).
				Limit(1)
		}).
		Only(ctx)
	if err != nil {
		d.logger.Warn(i18n.T1("chat.personality.reload_failed", "ChatID", chat.ID.String()), zap.Error(err))
		return chat
	}
	return assigned
}

// GetChatContext returns the current scratchpad/summary for a chat.
func (d *Datastore) GetChatContext(ctx context.Context, userID, chatID uuid.UUID) (*models.ChatContext, error) {
	chat, err := d.GetChat(ctx, userID, chatID)
	if err != nil {
		return nil, err
	}

	// A sandboxed chat's context view shows its own sandbox scratchpad (GetChat), never the
	// personality's.
	return &models.ChatContext{
		ChatID:           chat.ID,
		PersonalityID:    chat.PersonalityID,
		ContextScope:     chat.ContextScope.OrDefault(),
		ActiveScratchpad: chat.Scratchpad,
		Summary:          chat.CheckpointSummary,
	}, nil
}

// chatTagMatches keeps the chats with a tag that condition holds for. condition writes a SQL test on
// tag, the expression for one lowercased tag; values must go through b.Arg.
//
// Tags are stored as JSON, not a native Postgres array. Some rows hold a scalar, which
// jsonb_array_elements_text rejects, so anything but an array counts as no tags.
func chatTagMatches(condition func(b *sql.Builder, tag string)) predicate.Chat {
	return func(selector *sql.Selector) {
		// sql.P with b.Arg gives Postgres its $n placeholders; ExprP would leave a literal "?".
		selector.Where(sql.P(func(b *sql.Builder) {
			tags := "COALESCE(" + selector.C(entchat.FieldTags) + "::jsonb, '[]'::jsonb)"
			b.WriteString("EXISTS (SELECT 1 FROM jsonb_array_elements_text(CASE WHEN jsonb_typeof(" + tags +
				") = 'array' THEN " + tags + " ELSE '[]'::jsonb END) AS _chat_tags(tag_value) WHERE ")
			condition(b, "lower(_chat_tags.tag_value)")
			b.WriteString(")")
		}))
	}
}

// ListChats returns a paginated list of chats for a user that match optional filter criteria
func (d *Datastore) ListChats(ctx context.Context, userID uuid.UUID, pageNum, pageSize int, filters models.ChatFilters) (*models.PaginatedResponse, error) {
	pageNum = max(pageNum, 1)
	if pageSize < 1 {
		pageSize = 10
	}

	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.PaginatedResponse, error) {
		// Count before the eager loads are added.
		query := tx.Chat.Query().
			Where(entchat.HasOwnerWith(user.ID(userID))).
			Where(chatFilters(filters)...)
		totalCount, err := query.Clone().Count(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("count.failed", "Entity", "chats"), zap.Error(err))
			return nil, err
		}

		rows, err := withChatEdges(query).
			Offset((pageNum-1)*pageSize).
			Limit(pageSize).
			Order(ent.Desc(entchat.FieldLastMessageTime), ent.Desc(entchat.FieldCreatedAt)).
			All(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("list.failed", "Entity", "chats"), zap.Error(err))
			return nil, err
		}
		unread, err := unreadRepliesTx(ctx, tx, rows)
		if err != nil {
			d.logger.Error("failed to query unread chat message counts", zap.Error(err))
			return nil, err
		}

		results := make([]any, len(rows))
		for i, row := range rows {
			chat := toChatModel(row)
			chat.UnreadCount = unread[row.ID]
			results[i] = chat
		}
		return &models.PaginatedResponse{
			Results:    results,
			TotalCount: totalCount,
			Page:       pageNum,
		}, nil
	})
}

func chatFilters(filters models.ChatFilters) []predicate.Chat {
	var where []predicate.Chat
	if filters.Name != nil && *filters.Name != "" {
		where = append(where, entchat.NameContainsFold(*filters.Name))
	}
	if filters.Query != nil {
		if text := strings.ToLower(strings.TrimSpace(*filters.Query)); text != "" {
			where = append(where, entchat.Or(
				entchat.NameContainsFold(text),
				entchat.CheckpointSummaryContainsFold(text),
				chatTagMatches(func(b *sql.Builder, tag string) {
					// strpos rather than LIKE, so % and _ in the search are plain characters.
					b.WriteString("strpos(" + tag + ", ").Arg(text).WriteString(") > 0")
				}),
			))
		}
	}
	if filters.Tag != nil {
		if exactTag := strings.ToLower(strings.TrimSpace(*filters.Tag)); exactTag != "" {
			where = append(where, chatTagMatches(func(b *sql.Builder, tag string) {
				b.WriteString(tag + " = ").Arg(exactTag)
			}))
		}
	}
	if filters.PersonalityID != nil {
		where = append(where, entchat.HasPersonalityWith(personality.ID(*filters.PersonalityID)))
	}
	if filters.IsFavorite != nil {
		where = append(where, entchat.IsFavorite(*filters.IsFavorite))
	}
	if filters.MinDate != nil {
		where = append(where, entchat.CreatedAtGTE(*filters.MinDate))
	}
	if filters.MaxDate != nil {
		where = append(where, entchat.CreatedAtLTE(*filters.MaxDate))
	}
	switch {
	case len(filters.IDs) > 0:
		// Explicit IDs deliberately bypass archive filtering; callers already selected
		// concrete user-owned threads.
		where = append(where, entchat.IDIn(filters.IDs...))
	case filters.IncludeArchived:
		// Explicit callers (agent discovery) may safely span both active and
		// archived threads. HTTP lists retain their archived=false default.
	default:
		where = append(where, entchat.Archived(filters.Archived != nil && *filters.Archived))
	}
	if filters.Source != nil && *filters.Source != "" {
		where = append(where, entchat.Source(*filters.Source))
	}
	if filters.HasMessages != nil && *filters.HasMessages {
		// Empty shells never get last_message_time; NULLs also float to the top of DESC sorts.
		where = append(where, entchat.LastMessageTimeNotNil())
	}
	return where
}

// unreadRepliesTx counts each chat's unread assistant messages; a chat with none is not in the map.
func unreadRepliesTx(ctx context.Context, tx *ent.Tx, chats []*ent.Chat) (map[uuid.UUID]int, error) {
	if len(chats) == 0 {
		return nil, nil
	}
	chatIDs := make([]uuid.UUID, len(chats))
	for i, chat := range chats {
		chatIDs[i] = chat.ID
	}
	var rows []struct {
		ChatID uuid.UUID `json:"chat_messages"`
		Count  int       `json:"count"`
	}
	if err := tx.ChatMessage.Query().
		Where(
			chatmessage.HasChatWith(entchat.IDIn(chatIDs...)),
			chatmessage.OriginEQ(chatmessage.Origin(models.MessageOriginAssistant)),
			chatmessage.ReadStatusEQ(chatmessage.ReadStatusUnread),
			chatmessage.SupersededAtIsNil(),
		).
		GroupBy(chatmessage.ChatColumn).
		Aggregate(ent.Count()).
		Scan(ctx, &rows); err != nil {
		return nil, err
	}
	unread := make(map[uuid.UUID]int, len(rows))
	for _, row := range rows {
		unread[row.ChatID] = row.Count
	}
	return unread, nil
}

// UpdateChat updates an existing chat.
//
// Tags semantics:
//   - chat.Tags == nil  -> preserve existing tags (no-op for tags)
//   - chat.Tags != nil  -> normalize/validate and replace tags
//
// Archived semantics:
//   - chat.Archived == nil -> do not change the archived column (PATCH omit semantics; safe for agent partial updates)
//   - chat.Archived != nil -> set archived to *chat.Archived
func (d *Datastore) UpdateChat(ctx context.Context, userID uuid.UUID, chat models.Chat) (*models.Chat, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.Chat, error) {
		if err := d.ensureUserOwnsChat(ctx, tx.Chat, userID, chat.ID); err != nil {
			return nil, err
		}
		if chat.IsFavorite != nil && *chat.IsFavorite {
			already, err := tx.Chat.Query().Where(entchat.ID(chat.ID), entchat.IsFavorite(true)).Exist(ctx)
			if err != nil {
				return nil, err
			}
			if !already {
				if err := ensureRoomForFavoriteTx(ctx, tx, userID); err != nil {
					return nil, err
				}
			}
		}

		update := tx.Chat.UpdateOneID(chat.ID).
			SetName(chat.Name).
			SetNillableIsFavorite(chat.IsFavorite).
			SetNillableLastMessageTime(chat.LastMessageTime).
			SetNillableResponseID(chat.ResponseID).
			SetIsAutoMood(chat.IsAutoMood).
			SetNillableArchived(chat.Archived)
		if chat.Tags != nil {
			// SetTags replaces the tags, so every write path stores what this normalizer returns.
			tags, err := modeltypes.NormalizeAndValidateChatTags(chat.Tags)
			if err != nil {
				return nil, err
			}
			update.SetTags(tags)
		}
		if chat.DisabledTools != nil {
			update.SetDisabledTools(chat.DisabledTools)
		} else {
			update.ClearDisabledTools()
		}
		if err := d.setChatModelTx(ctx, tx, userID, chat, update); err != nil {
			return nil, err
		}
		if err := setChatPersonalityAndMoodTx(ctx, tx, userID, chat, update); err != nil {
			return nil, err
		}
		if chat.SetContextScope {
			if err := d.setChatScopeTx(ctx, tx, chat, update); err != nil {
				return nil, err
			}
		}
		setChatTurnSettings(chat, update)

		if err := update.Exec(ctx); err != nil {
			d.logger.Error(i18n.T1("update.failed", "Entity", "chat"), zap.Error(err))
			return nil, err
		}
		return d.savedChatTx(ctx, tx, chat.ID)
	})
}

// setChatModelTx checks and writes the model only when it changes. Callers save the whole record
// back, so the chat's own model rides along with a rename or an archive, and that model may have been
// retired, or be closed to this account, since it was picked.
func (d *Datastore) setChatModelTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, chat models.Chat, update *ent.ChatUpdateOne) error {
	if chat.ModelID == uuid.Nil {
		return nil
	}
	unchanged, err := tx.Chat.Query().
		Where(entchat.ID(chat.ID), entchat.HasModelWith(entmodel.ID(chat.ModelID))).
		Exist(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "chat"), zap.Error(err))
		return err
	}
	if unchanged {
		return nil
	}
	if err := assertUserCanUseModelTx(ctx, tx, userID, chat.ModelID); err != nil {
		return err
	}
	update.SetModelID(chat.ModelID)
	return nil
}

// setChatPersonalityAndMoodTx checks and writes the chat's personality and the mode it is pinned to,
// each cleared when the chat has none.
func setChatPersonalityAndMoodTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, chat models.Chat, update *ent.ChatUpdateOne) error {
	if chat.PersonalityID != uuid.Nil {
		if err := ensureUserOwnsPersonality(ctx, tx, userID, chat.PersonalityID); err != nil {
			return err
		}
		update.SetPersonalityID(chat.PersonalityID)
	} else {
		update.ClearPersonality()
	}

	if chat.ActiveMoodID == nil || *chat.ActiveMoodID == uuid.Nil {
		update.ClearActiveMood()
		return nil
	}
	if err := ensureMoodOfPersonality(ctx, tx.Mood, userID, chat.PersonalityID, *chat.ActiveMoodID); err != nil {
		return err
	}
	update.SetActiveMoodID(*chat.ActiveMoodID)
	return nil
}

// ensureMoodOfPersonality returns ErrMoodNotFound unless the mode is the user's and attached to the
// personality: a chat only runs in modes of the personality it has.
func ensureMoodOfPersonality(ctx context.Context, moods *ent.MoodClient, userID, personalityID, moodID uuid.UUID) error {
	attached, err := moods.Query().
		Where(
			entmood.ID(moodID),
			entmood.HasOwnerWith(user.ID(userID)),
			entmood.HasPersonalitiesWith(personality.ID(personalityID)),
		).
		Exist(ctx)
	if err != nil {
		return err
	}
	if !attached {
		return ErrMoodNotFound
	}
	return nil
}

// setChatScopeTx writes the scope, which only an explicit change does (see
// models.Chat.SetContextScope): a stale copy saved by a turn that started before the user changed it
// must not write the old value back.
func (d *Datastore) setChatScopeTx(ctx context.Context, tx *ent.Tx, chat models.Chat, update *ent.ChatUpdateOne) error {
	scope := chat.ContextScope.OrDefault()
	if !scope.Valid() {
		return fmt.Errorf("%w: invalid context_scope: %s", ErrInvalidRequestBody, scope)
	}
	update.SetContextScope(entchat.ContextScope(scope))
	// A chat leaving the sandbox reads its personality's scratchpad from now on and can never
	// be sandboxed again, so its sandbox scratchpads would only be dead data.
	if scope == models.ContextScopeAccount {
		if err := deleteSandboxScratchpadsTx(ctx, tx, chat.ID); err != nil {
			d.logger.Error(i18n.T1("delete.failed", "Entity", "sandbox scratchpad"), zap.Error(err))
			return err
		}
	}
	return nil
}

// setChatTurnSettings follows the same explicit-change rule as the scope.
func setChatTurnSettings(chat models.Chat, update *ent.ChatUpdateOne) {
	if chat.SetReasoningEffort {
		setReasoningEffort[entchat.ReasoningEffort, entchat.AgentLoop](update, chat.ReasoningEffort)
	}
	if chat.SetAgentLoop {
		setAgentLoop[entchat.ReasoningEffort, entchat.AgentLoop](update, chat.AgentLoop)
	}
	if chat.SetContextDepth {
		if depth := models.NormalizedContextDepth(chat.ContextDepth); depth != nil {
			update.SetContextDepth(entchat.ContextDepth(*depth))
		} else {
			update.ClearContextDepth()
		}
	}
}

// DeleteChat deletes a chat and all its messages
func (d *Datastore) DeleteChat(ctx context.Context, userID, id uuid.UUID) error {
	return d.inTx(ctx, func(tx *ent.Tx) error {
		if err := d.ensureUserOwnsChat(ctx, tx.Chat, userID, id); err != nil {
			return err
		}

		// These carry the chat ID without a foreign key, so nothing cascades to them.
		if err := deleteUnlinkedChatRows(ctx, tx, id); err != nil {
			d.logger.Error(i18n.T1("delete.failed", "Entity", "chat state"), zap.Error(err))
			return err
		}
		// The cascade removes the chat's files and their comment sets: hand those to copies elsewhere.
		if err := handOverCopiesOf(ctx, tx, userID, entfileattachment.HasChatMessageWith(chatmessage.HasChatWith(entchat.ID(id)))); err != nil {
			d.logger.Error("failed to hand a chat's files' comments to their copies", zap.Error(err))
			return err
		}
		// Its messages go with it, by the foreign key's cascade.
		if err := tx.Chat.DeleteOneID(id).Exec(ctx); err != nil {
			d.logger.Error(i18n.T1("delete.failed", "Entity", "chat"), zap.Error(err))
			return err
		}
		return nil
	})
}

// deleteUnlinkedChatRows deletes the chat's loaded skills and tools, and the questions its agent
// asked with their answers. The compaction log (CompactionEvent and its snapshots) is kept: it is
// the account's own record and outlives the chat.
func deleteUnlinkedChatRows(ctx context.Context, tx *ent.Tx, chatID uuid.UUID) error {
	if _, err := tx.ChatSkillState.Delete().Where(entchatskillstate.ChatID(chatID)).Exec(ctx); err != nil {
		return fmt.Errorf("skill state: %w", err)
	}
	if _, err := tx.ChatMCPToolState.Delete().Where(entchatmcptoolstate.ChatID(chatID)).Exec(ctx); err != nil {
		return fmt.Errorf("tool state: %w", err)
	}
	if _, err := tx.AgentPrompt.Delete().Where(entagentprompt.ChatID(chatID)).Exec(ctx); err != nil {
		return fmt.Errorf("agent prompts: %w", err)
	}
	return nil
}

// SetChatActiveMood sets (or clears when moodID == uuid.Nil) the active mood for a chat.
// If modelID is non-nil and non-zero, the chat's model is also updated.
func (d *Datastore) SetChatActiveMood(ctx context.Context, userID, chatID uuid.UUID, moodID *uuid.UUID, modelID *uuid.UUID, isAutoMood *bool) error {
	chatRow, err := d.dbClient.Chat.Query().
		Where(
			entchat.ID(chatID),
			entchat.HasOwnerWith(user.ID(userID)),
		).
		WithPersonality().
		Only(ctx)
	if err != nil {
		return err
	}
	if chatRow.Edges.Personality == nil {
		return ErrChatNotFound
	}

	if moodID != nil && *moodID != uuid.Nil {
		if err := ensureMoodOfPersonality(ctx, d.dbClient.Mood, userID, chatRow.Edges.Personality.ID, *moodID); err != nil {
			return err
		}
	}

	if modelID != nil && *modelID != uuid.Nil {
		// The mood's model is checked like any chat model: a chat model, and one this account may use.
		if err := d.CheckUserCanUseModel(ctx, userID, *modelID); err != nil {
			return err
		}
	}

	update := d.dbClient.Chat.UpdateOneID(chatID)
	if moodID == nil || *moodID == uuid.Nil {
		update.ClearActiveMood()
	} else {
		update.SetActiveMoodID(*moodID)
	}
	if modelID != nil && *modelID != uuid.Nil {
		update.SetModelID(*modelID)
	}
	if isAutoMood != nil {
		update.SetIsAutoMood(*isAutoMood)
	}
	return update.Exec(ctx)
}
