package datastore

import (
	"context"
	"fmt"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	entchatgroup "github.com/theimaginaryfoundation/what-iff/ent/chatgroup"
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
	chatModel.GroupID = e.GroupID
	if e.Edges.Group != nil {
		chatModel.GroupContextScope = models.ContextScope(e.Edges.Group.ContextScope).OrDefault()
	}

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
		// chat its sandbox's scratchpad instead.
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

// CreateChat persists a new chat to the datastore
func (d *Datastore) CreateChat(ctx context.Context, userID uuid.UUID, chat models.Chat) (*models.Chat, error) {
	// Start transaction
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, err
	}

	// Rollback in case of error
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	// Check if user exists
	userExists, err := tx.User.Query().
		Where(user.ID(userID)).
		Exist(ctx)

	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "user"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	if !userExists {
		d.logger.Error(i18n.T1("user.not_found", "UserID", userID.String()))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, ErrUnauthorized
	}

	// Get user preferences
	userPreferences, err := tx.UserPreference.Query().
		Where(userpreference.HasUserWith(user.ID(userID))).
		WithModel().
		WithPersonality(ownedBy(userID)).
		Only(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "user preferences"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	if chat.ModelID == uuid.Nil {
		if userPreferences.Edges.Model != nil {
			chat.ModelID = userPreferences.Edges.Model.ID
		}
	} else {
		// Validate the explicitly-supplied model exists and is active.
		modelExists, modelErr := tx.Model.Query().
			Where(entmodel.ID(chat.ModelID), entmodel.Deleted(false)).
			Exist(ctx)
		if modelErr != nil {
			d.logger.Error(i18n.T1("query.failed", "Entity", "model"), zap.Error(modelErr))
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, modelErr
		}
		if !modelExists {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, ErrModelNotFound
		}
		if err := d.assertUserCanUseModel(ctx, tx, userID, chat.ModelID); err != nil {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, err
		}
	}

	if chat.PersonalityID == uuid.Nil {
		if userPreferences.Edges.Personality != nil {
			chat.PersonalityID = userPreferences.Edges.Personality.ID
		}
	} else {
		// Validate the user owns the explicitly-supplied personality.
		ownsPersonality, ownErr := tx.Personality.Query().
			Where(personality.ID(chat.PersonalityID), personality.HasUserWith(user.ID(userID))).
			Exist(ctx)
		if ownErr != nil {
			d.logger.Error(i18n.T1("query.failed", "Entity", "personality"), zap.Error(ownErr))
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, ownErr
		}
		if !ownsPersonality {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, ErrPersonalityNotFound
		}
	}

	// Only explicit turn settings are stored on the thread (ADR 0x026); inherited ones are
	// resolved at each turn (InheritedTurnSettings).
	chat.TurnSettingValues = chat.TurnSettingValues.Normalized()
	chat.ContextDepth = models.NormalizedContextDepth(chat.ContextDepth)

	normalizedTags, err := modeltypes.NormalizeAndValidateChatTags(chat.Tags)
	if err != nil {
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}
	// Best-effort UI guard for favorite volume.
	// This count check is intentionally non-locking and not a strict invariant.
	creatingFavorite := chat.IsFavorite != nil && *chat.IsFavorite
	if creatingFavorite {
		favoriteCount, countErr := tx.Chat.Query().
			Where(entchat.HasOwnerWith(user.ID(userID)), entchat.IsFavorite(true), entchat.Archived(false)).
			Count(ctx)
		if countErr != nil {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, countErr
		}
		if favoriteCount >= maxFavoriteChatsPerUser {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, ErrFavoriteLimitExceeded
		}
	}

	// Track whether this is the user's first chat in the same transaction to keep
	// the decision atomic with insertion.
	existingChatCount, err := tx.Chat.Query().
		Where(entchat.HasOwnerWith(user.ID(userID))).
		Count(ctx)
	if err != nil {
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}
	isFirstChat := existingChatCount == 0

	scope, err := newChatScopeTx(ctx, tx, userID, chat.ContextScope, chat.GroupID)
	if err != nil {
		return nil, rollbackWith(tx, d.logger, err)
	}
	disabledTools := append([]string(nil), chat.DisabledTools...)
	if scope == models.ContextScopeSandbox && chat.DisabledTools == nil {
		// A sandbox starts with the tools that spend the owner's credits or act beyond the
		// conversation switched off (models.SandboxDefaultDisabledTools); the owner turns each one
		// on deliberately. A caller that passes its own list (a backup restore) keeps it.
		disabledTools = models.SandboxDefaultDisabledTools()
	}

	// Create chat.
	// Use SetTags (replace semantics) rather than Ent AppendTags to keep validation
	// consistent with schema + shared normalizer across all write paths.
	create := tx.Chat.Create().
		SetName(chat.Name).
		SetOwnerID(userID).
		SetTags(normalizedTags).
		SetNillableIsFavorite(chat.IsFavorite).
		SetIsAutoMood(true).
		SetContextScope(entchat.ContextScope(scope)).
		SetNillableGroupID(chat.GroupID).
		SetNillableReasoningEffort(entEffort[entchat.ReasoningEffort](chat.ReasoningEffort)).
		SetNillableAgentLoop(entLoop[entchat.AgentLoop](chat.AgentLoop)).
		SetNillableContextDepth(entContextDepth[entchat.ContextDepth](chat.ContextDepth))
	// No model means the account's default, which an account that has not
	// enabled a model yet does not have (ADR 0x027).
	if chat.ModelID != uuid.Nil {
		create.SetModelID(chat.ModelID)
	}
	if len(disabledTools) > 0 {
		// Server-created threads (a Discord relay thread, say) start with tools switched off in the
		// same transaction, so the thread never exists with them on.
		create.SetDisabledTools(disabledTools)
	}

	if chat.LastMessageTime != nil {
		create.SetLastMessageTime(*chat.LastMessageTime)
	}

	if chat.PersonalityID != uuid.Nil {
		create.SetPersonalityID(chat.PersonalityID)
	}

	entChat, err := create.Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("create.failed", "Entity", "chat"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	// Load owner relationship needed for model conversion
	entChat, err = tx.Chat.Query().
		Where(entchat.ID(entChat.ID)).
		WithOwner().
		WithModel().
		WithPersonality().
		WithActiveMood().
		WithGroup().
		WithMemories(func(q *ent.MemoryQuery) {
			q.Where(entmemory.ScopeEQ(entmemory.ScopeSummary)).
				Order(ent.Asc(entmemory.FieldCreatedAt), ent.Asc(entmemory.FieldID)).
				Limit(1)
		}).
		Only(ctx)

	if err != nil {
		d.logger.Error(i18n.T("chat.owner_load_failed"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, err
	}

	chatModel := toChatModel(entChat)
	if chatModel != nil {
		chatModel.IsFirstChat = isFirstChat
	}
	return chatModel, nil
}

// UpdateChatCheckpointState updates the stored checkpoint summary and checkpoint counter for a chat.
// This is intentionally separate from UpdateChat to avoid accidental overwrites of checkpoint state.
func (d *Datastore) UpdateChatCheckpointState(ctx context.Context, userID, chatID uuid.UUID, checkpointSummary string, checkpointUserMessageCount int) error {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return err
	}

	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	// Authorization: chat must belong to user.
	exists, err := tx.Chat.Query().
		Where(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))).
		Exist(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "chat"), zap.Error(err))
		tx.Rollback()
		return err
	}
	if !exists {
		tx.Rollback()
		return ErrChatNotFound
	}

	_, err = tx.Chat.UpdateOneID(chatID).
		SetCheckpointSummary(checkpointSummary).
		SetCheckpointUserMessageCount(checkpointUserMessageCount).
		Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T("chat.checkpoint.update_failed"), zap.Error(err))
		tx.Rollback()
		return err
	}

	return tx.Commit()
}

// ClearChatResponseID clears the stored OpenAI response ID so the next user message starts a new Responses thread.
func (d *Datastore) ClearChatResponseID(ctx context.Context, userID, chatID uuid.UUID) error {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return err
	}

	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	exists, err := tx.Chat.Query().
		Where(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))).
		Exist(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "chat"), zap.Error(err))
		tx.Rollback()
		return err
	}
	if !exists {
		tx.Rollback()
		return ErrChatNotFound
	}

	_, err = tx.Chat.UpdateOneID(chatID).
		SetResponseID("").
		Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T("chat.response_id.clear_failed"), zap.Error(err))
		tx.Rollback()
		return err
	}

	return tx.Commit()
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
//
// This combines UpdateChatCheckpointState and ClearChatResponseID into a single transaction to avoid
// transient inconsistent state and reduce database round trips.
func (d *Datastore) UpdateChatCheckpointStateAndClearResponseID(ctx context.Context, userID, chatID uuid.UUID, checkpointSummary string, checkpointUserMessageCount int, windowStart time.Time) error {
	if windowStart.IsZero() {
		windowStart = time.Now()
	}
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return err
	}

	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	updated, err := tx.Chat.Update().
		Where(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))).
		SetCheckpointSummary(checkpointSummary).
		SetCheckpointUserMessageCount(checkpointUserMessageCount).
		SetResponseID("").
		SetLastCheckpointAt(windowStart).
		Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T("chat.checkpoint_response_id.update_failed"), zap.Error(err))
		tx.Rollback()
		return err
	}
	if updated == 0 {
		tx.Rollback()
		return ErrChatNotFound
	}

	return tx.Commit()
}

// GetChat retrieves a chat from the datastore by ID
func (d *Datastore) GetChat(ctx context.Context, userID, id uuid.UUID) (*models.Chat, error) {
	// Start transaction
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, err
	}

	// Rollback in case of error
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	// Query chat with authorization check
	entChat, err := tx.Chat.Query().
		Where(
			entchat.ID(id),
			entchat.HasOwnerWith(
				user.ID(userID),
			),
		).
		WithOwner().
		WithModel().
		WithPersonality().
		WithActiveMood().
		WithGroup().
		Only(ctx)

	if err != nil {
		if ent.IsNotFound(err) {
			d.logger.Error(i18n.T2("chat.not_found_or_unauthorized", "ChatID", id.String(), "UserID", userID.String()))
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, ErrChatNotFound
		}

		d.logger.Error(i18n.T1("query.failed", "Entity", "chat"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	// Lazy personality migration: if this chat has no personality but the user has a
	// default personality in their preferences, assign it now and persist it so that
	// all subsequent reads (agent processing, PATCH load, etc.) see the correct value.
	if entChat.Edges.Personality == nil {
		userPrefs, prefsErr := tx.UserPreference.Query().
			Where(userpreference.HasUserWith(user.ID(userID))).
			WithPersonality(ownedBy(userID)).
			Only(ctx)
		if prefsErr == nil && userPrefs.Edges.Personality != nil {
			_, updateErr := tx.Chat.UpdateOneID(id).
				SetPersonalityID(userPrefs.Edges.Personality.ID).
				Save(ctx)
			if updateErr != nil {
				d.logger.Warn(i18n.T2("chat.personality.auto_assign_failed", "ChatID", id.String(), "UserID", userID.String()), zap.Error(updateErr))
			} else {
				// Re-load so the returned model carries the personality edges.
				reloaded, reloadErr := tx.Chat.Query().
					Where(entchat.ID(id)).
					WithOwner().
					WithModel().
					WithPersonality().
					WithActiveMood().
					WithGroup().
					WithMemories(func(q *ent.MemoryQuery) {
						q.Where(entmemory.ScopeEQ(entmemory.ScopeSummary)).
							Order(ent.Asc(entmemory.FieldCreatedAt), ent.Asc(entmemory.FieldID)).
							Limit(1)
					}).
					Only(ctx)
				if reloadErr != nil {
					d.logger.Warn(i18n.T1("chat.personality.reload_failed", "ChatID", id.String()), zap.Error(reloadErr))
				} else {
					entChat = reloaded
				}
			}
		}
	}

	// A sandboxed chat reads its sandbox's scratchpad for its personality (sandboxPad: its own, or the
	// one its shared sandbox keeps), never the personality's (toChatModel leaves that out).
	var sandboxScratchpad string
	if entChat.ContextScope == entchat.ContextScopeSandbox && entChat.Edges.Personality != nil {
		pad := sandboxPad{userID: userID, chatID: id, personalityID: entChat.Edges.Personality.ID}
		if group := entChat.Edges.Group; group != nil && group.ContextScope == entchatgroup.ContextScopeSandbox {
			pad.sharedID = group.ID
		}
		sandboxScratchpad, err = pad.read(ctx, tx.Client())
		if err != nil {
			d.logger.Error(i18n.T1("query.failed", "Entity", "sandbox scratchpad"), zap.Error(err))
			return nil, rollbackWith(tx, d.logger, err)
		}
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, err
	}

	chatModel := toChatModel(entChat)
	if chatModel.IsSandboxed() {
		chatModel.Scratchpad = sandboxScratchpad
	}
	return chatModel, nil
}

// GetChatContext returns the current scratchpad/summary for a chat.
func (d *Datastore) GetChatContext(ctx context.Context, userID, chatID uuid.UUID) (*models.ChatContext, error) {
	chat, err := d.GetChat(ctx, userID, chatID)
	if err != nil {
		return nil, err
	}

	// A sandboxed chat's context view shows its sandbox's scratchpad (GetChat), never the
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
	// Start transaction
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, err
	}

	// Rollback in case of error
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	// Build query with user authorization (avoid eager-load edges before Count()).
	query := tx.Chat.Query().
		Where(
			entchat.HasOwnerWith(
				user.ID(userID),
			),
		)

	// Apply filters if provided
	if filters.Name != nil && *filters.Name != "" {
		query = query.Where(entchat.NameContainsFold(*filters.Name))
	}

	if filters.Query != nil && *filters.Query != "" {
		queryValue := strings.ToLower(strings.TrimSpace(*filters.Query))
		if queryValue != "" {
			query = query.Where(entchat.Or(
				entchat.NameContainsFold(queryValue),
				entchat.CheckpointSummaryContainsFold(queryValue),
				chatTagMatches(func(b *sql.Builder, tag string) {
					// strpos rather than LIKE, so % and _ in the search are plain characters.
					b.WriteString("strpos(" + tag + ", ").Arg(queryValue).WriteString(") > 0")
				}),
			))
		}
	}

	if filters.Tag != nil && *filters.Tag != "" {
		exactTag := strings.ToLower(strings.TrimSpace(*filters.Tag))
		if exactTag != "" {
			query = query.Where(chatTagMatches(func(b *sql.Builder, tag string) {
				b.WriteString(tag + " = ").Arg(exactTag)
			}))
		}
	}

	if filters.PersonalityID != nil {
		query = query.Where(entchat.HasPersonalityWith(personality.ID(*filters.PersonalityID)))
	}

	if filters.IsFavorite != nil {
		query = query.Where(entchat.IsFavorite(*filters.IsFavorite))
	}

	if filters.MinDate != nil {
		query = query.Where(entchat.CreatedAtGTE(*filters.MinDate))
	}

	if filters.MaxDate != nil {
		query = query.Where(entchat.CreatedAtLTE(*filters.MaxDate))
	}

	// Explicit IDs deliberately bypass archive filtering; callers already selected
	// concrete user-owned threads.
	if len(filters.IDs) > 0 {
		query = query.Where(entchat.IDIn(filters.IDs...))
	} else if filters.IncludeArchived {
		// Explicit callers (agent discovery) may safely span both active and
		// archived threads. HTTP lists retain their archived=false default.
	} else if filters.Archived != nil && *filters.Archived {
		query = query.Where(entchat.Archived(true))
	} else {
		query = query.Where(entchat.Archived(false))
	}

	if filters.Source != nil && *filters.Source != "" {
		query = query.Where(entchat.Source(*filters.Source))
	}

	if filters.GroupID != nil {
		query = query.Where(entchat.GroupID(*filters.GroupID))
	} else if filters.Ungrouped {
		query = query.Where(entchat.GroupIDIsNil())
	}

	if filters.HasMessages != nil && *filters.HasMessages {
		// Empty shells never get last_message_time; NULLs also float to the top of DESC sorts.
		query = query.Where(entchat.LastMessageTimeNotNil())
	}

	// Get total count
	totalCount, err := query.Clone().Count(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("count.failed", "Entity", "chats"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	// Apply pagination
	if pageNum < 1 {
		pageNum = 1
	}
	if pageSize < 1 {
		pageSize = 10
	}

	offset := (pageNum - 1) * pageSize
	query = query.
		WithOwner().
		WithModel().
		WithPersonality().
		WithActiveMood().
		WithGroup().
		Offset(offset).
		Limit(pageSize).
		Order(ent.Desc(entchat.FieldLastMessageTime), ent.Desc(entchat.FieldCreatedAt))

	// Execute query
	entChats, err := query.All(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("list.failed", "Entity", "chats"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	unreadCountByChatID := make(map[uuid.UUID]int, len(entChats))
	if len(entChats) > 0 {
		chatIDs := make([]uuid.UUID, len(entChats))
		for i, entChat := range entChats {
			chatIDs[i] = entChat.ID
		}

		var unreadRows []struct {
			ChatID uuid.UUID `json:"chat_messages"`
			Count  int       `json:"count"`
		}

		err = tx.ChatMessage.Query().
			Where(
				chatmessage.HasChatWith(entchat.IDIn(chatIDs...)),
				chatmessage.OriginEQ(chatmessage.Origin(models.MessageOriginAssistant)),
				chatmessage.ReadStatusEQ(chatmessage.ReadStatusUnread),
				chatmessage.SupersededAtIsNil(),
			).
			GroupBy(chatmessage.ChatColumn).
			Aggregate(ent.Count()).
			Scan(ctx, &unreadRows)
		if err != nil {
			d.logger.Error("failed to query unread chat message counts", zap.Error(err))
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error("failed to rollback transaction", zap.Error(rerr))
			}
			return nil, err
		}

		for _, row := range unreadRows {
			unreadCountByChatID[row.ChatID] = row.Count
		}
	}

	// Convert to model types
	chatModels := make([]any, len(entChats))
	for i, entChat := range entChats {
		chatModel := toChatModel(entChat)
		if chatModel != nil {
			chatModel.UnreadCount = unreadCountByChatID[entChat.ID]
		}
		chatModels[i] = chatModel
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, err
	}

	return &models.PaginatedResponse{
		Results:    chatModels,
		TotalCount: totalCount,
		Page:       pageNum,
	}, nil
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
//
// Group semantics (folders and shared sandboxes, ADR 0x069):
//   - chat.SetGroup == false -> keep the group, except that a chat leaving the sandbox also leaves
//     its shared sandbox
//   - chat.SetGroup == true  -> move the chat to the folder chat.GroupID, or out of its folder when
//     nil. ErrChatGroupNotFound, ErrChatGroupSandboxJoin and ErrChatGroupSandboxLeave say why not.
func (d *Datastore) UpdateChat(ctx context.Context, userID uuid.UUID, chat models.Chat) (*models.Chat, error) {
	// Start transaction
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, err
	}

	// Rollback in case of error
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	// Check if chat exists and belongs to the user
	exists, err := tx.Chat.Query().
		Where(
			entchat.ID(chat.ID),
			entchat.HasOwnerWith(
				user.ID(userID),
			),
		).
		Exist(ctx)

	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "chat"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	if !exists {
		d.logger.Error(i18n.T2("chat.not_found_or_unauthorized", "ChatID", chat.ID.String(), "UserID", userID.String()))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, ErrChatNotFound
	}

	settingFavorite := chat.IsFavorite != nil && *chat.IsFavorite
	if settingFavorite {
		existingChat, existingErr := tx.Chat.Query().
			Where(
				entchat.ID(chat.ID),
				entchat.HasOwnerWith(user.ID(userID)),
			).
			Only(ctx)
		if existingErr != nil {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, existingErr
		}
		// Best-effort UI guard for favorite volume.
		// This count check is intentionally non-locking and not a strict invariant.
		if !existingChat.IsFavorite {
			favoriteCount, countErr := tx.Chat.Query().
				Where(entchat.HasOwnerWith(user.ID(userID)), entchat.IsFavorite(true), entchat.Archived(false)).
				Count(ctx)
			if countErr != nil {
				if rerr := tx.Rollback(); rerr != nil {
					d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
				}
				return nil, countErr
			}
			if favoriteCount >= maxFavoriteChatsPerUser {
				if rerr := tx.Rollback(); rerr != nil {
					d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
				}
				return nil, ErrFavoriteLimitExceeded
			}
		}
	}

	// Update chat.
	// Use SetTags (replace semantics) rather than Ent AppendTags to keep validation
	// consistent with schema + shared normalizer across all write paths.
	update := tx.Chat.UpdateOneID(chat.ID).
		SetName(chat.Name)
	if chat.Tags != nil {
		normalizedTags, err := modeltypes.NormalizeAndValidateChatTags(chat.Tags)
		if err != nil {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, err
		}
		update.SetTags(normalizedTags)
	}
	update.SetNillableIsFavorite(chat.IsFavorite)

	if chat.LastMessageTime != nil {
		update.SetLastMessageTime(*chat.LastMessageTime)
	}

	if chat.ResponseID != nil {
		update.SetResponseID(*chat.ResponseID)
	}

	// Only a change of model is checked and written. Callers save the whole record back, so the
	// chat's own model rides along with a rename or an archive, and that model may have been
	// retired, or be closed to this account, since it was picked.
	modelChanged := false
	if chat.ModelID != uuid.Nil {
		unchanged, modelErr := tx.Chat.Query().
			Where(entchat.ID(chat.ID), entchat.HasModelWith(entmodel.ID(chat.ModelID))).
			Exist(ctx)
		if modelErr != nil {
			d.logger.Error(i18n.T1("query.failed", "Entity", "chat"), zap.Error(modelErr))
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, modelErr
		}
		modelChanged = !unchanged
	}
	if modelChanged {
		modelExists, modelErr := tx.Model.Query().
			Where(entmodel.ID(chat.ModelID), entmodel.Deleted(false)).
			Exist(ctx)
		if modelErr != nil {
			d.logger.Error(i18n.T1("query.failed", "Entity", "model"), zap.Error(modelErr))
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, modelErr
		}
		if !modelExists {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, ErrModelNotFound
		}
		if err := d.assertUserCanUseModel(ctx, tx, userID, chat.ModelID); err != nil {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, err
		}
		update.SetModelID(chat.ModelID)
	}

	if chat.PersonalityID != uuid.Nil {
		if err := ensureUserOwnsPersonality(ctx, tx, userID, chat.PersonalityID); err != nil {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, err
		}
		update.SetPersonalityID(chat.PersonalityID)
	} else {
		update.ClearPersonality()
	}

	if chat.DisabledTools != nil {
		update.SetDisabledTools(chat.DisabledTools)
	} else {
		update.ClearDisabledTools()
	}

	if chat.ActiveMoodID != nil && *chat.ActiveMoodID != uuid.Nil {
		// Keep mood invariants consistent with SetChatActiveMood:
		// active mood must be owned by user and attached to the chat personality.
		if chat.PersonalityID == uuid.Nil {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, ErrMoodNotFound
		}
		moodExists, moodErr := tx.Mood.Query().
			Where(
				entmood.ID(*chat.ActiveMoodID),
				entmood.HasOwnerWith(user.ID(userID)),
				entmood.HasPersonalitiesWith(personality.ID(chat.PersonalityID)),
			).
			Exist(ctx)
		if moodErr != nil {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, moodErr
		}
		if !moodExists {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, ErrMoodNotFound
		}
		update.SetActiveMoodID(*chat.ActiveMoodID)
	} else {
		update.ClearActiveMood()
	}
	update.SetIsAutoMood(chat.IsAutoMood)
	update.SetNillableArchived(chat.Archived)
	leavingSandbox := chat.SetContextScope && chat.ContextScope.OrDefault() == models.ContextScopeAccount
	if chat.SetGroup || leavingSandbox {
		var target *ent.ChatGroup
		if chat.SetGroup && chat.GroupID != nil {
			if target, err = lockOwnedChatGroupTx(ctx, tx, userID, *chat.GroupID); err != nil {
				return nil, rollbackWith(tx, d.logger, err)
			}
		}
		// The row lock keeps the group read here the chat's group until this commits.
		current, err := tx.Chat.Query().
			Where(entchat.ID(chat.ID)).
			WithGroup().
			Modify(lockRowForUpdate).
			Only(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("query.failed", "Entity", "chat"), zap.Error(err))
			return nil, rollbackWith(tx, d.logger, err)
		}
		group := current.Edges.Group
		if chat.SetGroup {
			if err := checkChatGroupMove(group, target, leavingSandbox); err != nil {
				return nil, rollbackWith(tx, d.logger, err)
			}
			if chat.GroupID != nil {
				update.SetGroupID(*chat.GroupID)
			} else {
				update.ClearGroupID()
			}
		} else if group != nil && group.ContextScope == entchatgroup.ContextScopeSandbox {
			update.ClearGroupID()
		}
		// Not for a chat outside a sandbox: "account" said again of it changes nothing.
		if leavingSandbox && current.ContextScope == entchat.ContextScopeSandbox {
			if err := withdrawRelayAcknowledgementsTx(ctx, tx, chat.ID); err != nil {
				d.logger.Error(i18n.T1("update.failed", "Entity", "channel binding"), zap.Error(err))
				return nil, rollbackWith(tx, d.logger, err)
			}
		}
	}
	// Only an explicit change writes the scope (see models.Chat.SetContextScope): a stale copy saved
	// by a turn that started before the user changed it must not write the old value back.
	if chat.SetContextScope {
		scope := chat.ContextScope.OrDefault()
		if !scope.Valid() {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, fmt.Errorf("%w: invalid context_scope: %s", ErrInvalidRequestBody, scope)
		}
		update.SetContextScope(entchat.ContextScope(scope))
		// A chat leaving the sandbox reads its personality's scratchpad from now on and can never
		// be sandboxed again, so scratchpads of its own would only be dead data.
		if scope == models.ContextScopeAccount {
			if err := deleteSandboxScratchpadsTx(ctx, tx, chat.ID); err != nil {
				d.logger.Error(i18n.T1("delete.failed", "Entity", "sandbox scratchpad"), zap.Error(err))
				return nil, rollbackWith(tx, d.logger, err)
			}
		}
	}
	// Turn settings follow the same explicit-change rule as the scope.
	if chat.SetReasoningEffort {
		setReasoningEffort[entchat.ReasoningEffort, entchat.AgentLoop](update, chat.ReasoningEffort)
	}
	if chat.SetAgentLoop {
		setAgentLoop[entchat.ReasoningEffort, entchat.AgentLoop](update, chat.AgentLoop)
	}
	if chat.SetContextDepth {
		if d := models.NormalizedContextDepth(chat.ContextDepth); d != nil {
			update.SetContextDepth(entchat.ContextDepth(*d))
		} else {
			update.ClearContextDepth()
		}
	}

	entChat, err := update.Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", "chat"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	// Load the owner relationship
	entChat, err = tx.Chat.Query().
		Where(entchat.ID(entChat.ID)).
		WithOwner().
		WithModel().
		WithPersonality().
		WithActiveMood().
		WithGroup().
		Only(ctx)

	if err != nil {
		d.logger.Error(i18n.T("chat.owner_load_failed"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, err
	}

	return toChatModel(entChat), nil
}

// DeleteChat deletes a chat and all its messages
func (d *Datastore) DeleteChat(ctx context.Context, userID, id uuid.UUID) error {
	// Start transaction
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return err
	}

	// Rollback in case of error
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	// Check if chat exists and belongs to the user
	exists, err := tx.Chat.Query().
		Where(
			entchat.ID(id),
			entchat.HasOwnerWith(
				user.ID(userID),
			),
		).
		Exist(ctx)

	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "chat"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return err
	}

	if !exists {
		d.logger.Error(i18n.T2("chat.not_found_or_unauthorized", "ChatID", id.String(), "UserID", userID.String()))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return ErrChatNotFound
	}

	// Skill states carry the chat ID without a foreign key, so nothing cascades to them.
	if _, err := tx.ChatSkillState.Delete().Where(entchatskillstate.ChatID(id)).Exec(ctx); err != nil {
		d.logger.Error(i18n.T1("delete.failed", "Entity", "chat skill state"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return err
	}

	// Loaded-tool states carry the chat ID without a foreign key too.
	if _, err := tx.ChatMCPToolState.Delete().Where(entchatmcptoolstate.ChatID(id)).Exec(ctx); err != nil {
		d.logger.Error(i18n.T1("delete.failed", "Entity", "chat tool state"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return err
	}

	// The cascade removes the chat's files and their comment sets: hand those to copies elsewhere.
	if err := handOverCopiesOf(ctx, tx, userID, entfileattachment.HasChatMessageWith(chatmessage.HasChatWith(entchat.ID(id)))); err != nil {
		d.logger.Error("failed to hand a chat's files' comments to their copies", zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return err
	}

	// Delete chat (this will cascade delete messages due to FK constraint)
	err = tx.Chat.DeleteOneID(id).Exec(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("delete.failed", "Entity", "chat"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return err
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return err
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
	chatPersonalityID := chatRow.Edges.Personality.ID

	if moodID != nil && *moodID != uuid.Nil {
		exists, moodErr := d.dbClient.Mood.Query().
			Where(
				entmood.ID(*moodID),
				entmood.HasOwnerWith(user.ID(userID)),
				entmood.HasPersonalitiesWith(personality.ID(chatPersonalityID)),
			).
			Exist(ctx)
		if moodErr != nil {
			return moodErr
		}
		if !exists {
			return ErrMoodNotFound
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
