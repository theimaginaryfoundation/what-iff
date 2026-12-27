package datastore

import (
	"context"
	"fmt"
	"runtime/debug"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	entmood "github.com/theimaginaryfoundation/what-iff/ent/mood"
	"github.com/theimaginaryfoundation/what-iff/ent/personality"
	"github.com/theimaginaryfoundation/what-iff/ent/predicate"
	entuser "github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// importHashIndex is the DB index name for the (owner_id, import_hash) unique constraint.
// Matching by index name in the driver error string is intentional: it lets us distinguish a
// dedup-race violation on this specific index from any other constraint error on the chats table.
// If the index is renamed in a future migration this constant must be updated to match.
const importHashIndex = "chat_import_hash_user_chats"

// PostgreSQL timestamps are stored at microsecond resolution. Using a smaller adjustment can be
// collapsed back into an equal timestamp at persistence time, restoring UUID-based tie ordering.
const importedMessageOrderStep = time.Microsecond

// importMessageBatchSize bounds each bulk insert of a conversation's messages: Postgres accepts at
// most 65,535 parameters in one statement, which a thread of several thousand messages would pass.
const importMessageBatchSize = 500

// ImportChats persists parsed conversations (from any supported export source) for the user, one
// transaction per conversation. Imports are intentionally sequential; result is shared across
// iterations and not goroutine-safe.
// TODO: for very large exports consider a bounded worker pool once contention on the unique index is understood.
// On context cancellation the function returns early with a non-nil error and a partial ImportResult
// containing whatever was committed before cancellation. Per-conversation failures are recorded in result.Errors.
// onProgress, when non-nil, is invoked after each conversation with the running imported/skipped counts
// so callers can surface progress; it must not block for long as it runs inline with the import loop.
func (d *Datastore) ImportChats(ctx context.Context, userID uuid.UUID, convs []models.ImportConversation, onProgress func(imported, skipped int)) (*models.ImportResult, error) {
	result := &models.ImportResult{Errors: []string{}}

	for i := range convs {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		d.importOneConversation(ctx, userID, convs[i], result)
		if onProgress != nil {
			onProgress(result.Imported, result.Skipped)
		}
	}

	return result, nil
}

// importOneConversation attempts to persist a single conversation in its own transaction.
// All per-conversation failures are logged with full detail server-side and appended as redacted
// messages to result; the function always returns so the caller continues to the next conversation.
func (d *Datastore) importOneConversation(ctx context.Context, userID uuid.UUID, conv models.ImportConversation, result *models.ImportResult) {
	if conv.ImportHash == "" {
		result.Errors = append(result.Errors, fmt.Sprintf("conversation %q: empty import hash; skipping", models.TruncateImportTitle(conv.Title)))
		return
	}

	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error("chat import: failed to start transaction",
			zap.String("title", conv.Title), zap.Error(err))
		result.Errors = append(result.Errors, fmt.Sprintf("conversation %q: failed to start transaction", models.TruncateImportTitle(conv.Title)))
		return
	}

	// Contain panics to this conversation: roll back its transaction and record a redacted error,
	// then return normally so the outer loop continues. A single malformed conversation must not be
	// able to abort the entire import batch (the job's top-level recover would fail the whole import).
	// The persist call is a single expression so that, after recover(), we can check panicked and
	// return before any post-panic logic (e.g. Imported++) runs.
	panicked := false
	defer func() {
		if v := recover(); v != nil {
			d.logger.Error("chat import: panic during conversation; rolling back and skipping",
				zap.String("title", conv.Title),
				zap.Any("panic", v),
				zap.ByteString("stack", debug.Stack()))
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			result.Errors = append(result.Errors, fmt.Sprintf("conversation %q: unexpected error; skipped", models.TruncateImportTitle(conv.Title)))
			panicked = true
		}
	}()

	committed := d.persistImportedConversation(ctx, tx, userID, conv, result)
	if panicked {
		return
	}
	if committed {
		result.Imported++
	}
}

// normalizeImportedMessageTimes preserves archive transcript order under the datastore's
// (sent_at, id) retrieval key. Every persisted imported message after the first must be at least one
// datastore-supported precision step later than the previous normalized message. Source timestamps
// that already satisfy that invariant are preserved exactly; equal, regressing, fallback, or
// sub-precision values are advanced to previousNormalized + importedMessageOrderStep. The comparison
// deliberately uses the prior normalized value so corrections remain monotonic across a sequence.
//
// A timestamp JSON can't encode (see importedTimeInRange) is treated as missing: the first message
// takes fallback, and a later one is advanced like a regressing value. The result is a copy that
// never aliases messages, except that an empty input is returned as is (and fallback is unused).
func normalizeImportedMessageTimes(messages []models.ChatMessage, fallback time.Time) []models.ChatMessage {
	if len(messages) == 0 {
		return messages
	}

	normalized := append([]models.ChatMessage(nil), messages...)
	var previous time.Time
	for i := range normalized {
		candidate := normalized[i].SentAt.UTC()
		switch {
		case i == 0:
			if !importedTimeInRange(candidate) {
				candidate = fallback.UTC()
			}
		case !importedTimeInRange(candidate) || candidate.Before(previous.Add(importedMessageOrderStep)):
			candidate = previous.Add(importedMessageOrderStep)
		}
		normalized[i].SentAt = candidate
		previous = candidate
	}
	return normalized
}

// importedTimeInRange reports whether an archive timestamp can be served back. encoding/json rejects
// years outside [0, 9999], so one such message time fails every response that includes it (the admin
// user list's last-message column among them).
func importedTimeInRange(t time.Time) bool {
	year := t.Year()
	return year >= 0 && year <= 9999
}

// persistImportedConversation runs dedup, create, bulk messages, and commit inside an open tx.
// Returns true only when the conversation was committed. Skip and error paths update result in place.
func (d *Datastore) persistImportedConversation(ctx context.Context, tx *ent.Tx, userID uuid.UUID, conv models.ImportConversation, result *models.ImportResult) (committed bool) {
	// rollback is safe to call multiple times in pre-commit error paths; ent.Tx.Rollback is idempotent.
	rollback := func() {
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
	}

	// Dedup check: skip if this user already has a chat that matches either the import hash (a
	// prior import of the same source conversation) or, for account exports, the source chat's own
	// id (a round-trip into the origin account, where the native chat has no import_hash to match).
	dedup := []predicate.Chat{entchat.ImportHashEQ(conv.ImportHash)}
	if conv.SourceID != nil {
		dedup = append(dedup, entchat.ID(*conv.SourceID))
	}
	exists, err := tx.Chat.Query().
		Where(
			entchat.HasOwnerWith(entuser.ID(userID)),
			entchat.Or(dedup...),
		).
		Exist(ctx)
	if err != nil {
		rollback()
		if ctx.Err() != nil {
			// Context was canceled; don't append a per-conversation error — the outer loop
			// will detect cancellation on the next iteration and return early.
			return false
		}
		d.logger.Error("chat import: dedup check failed",
			zap.String("title", conv.Title), zap.Error(err))
		result.Errors = append(result.Errors, fmt.Sprintf("conversation %q: database error during dedup check", models.TruncateImportTitle(conv.Title)))
		return false
	}
	if exists {
		rollback()
		result.Skipped++
		return false
	}

	// Normalize imported timestamps before both metadata calculation and persistence so the archive's
	// transcript sequence remains the authoritative ordering even when source timestamps tie/regress.
	if !importedTimeInRange(conv.CreatedAt) {
		conv.CreatedAt = time.Now().UTC()
	}
	messages := normalizeImportedMessageTimes(conv.Messages, conv.CreatedAt)

	lastMsgTime := conv.CreatedAt
	for _, msg := range messages {
		if msg.SentAt.After(lastMsgTime) {
			lastMsgTime = msg.SentAt
		}
	}

	source := conv.Source
	if source == "" {
		source = models.ChatSourceOpenAI
	}

	create := tx.Chat.Create().
		SetName(conv.Title).
		SetOwnerID(userID).
		SetSource(source).
		SetImportHash(conv.ImportHash).
		SetCreatedAt(conv.CreatedAt).
		SetLastMessageTime(lastMsgTime)
	if conv.AccountExport {
		archived := !conv.RestoreReady
		if conv.Archived != nil {
			archived = *conv.Archived
		}
		create.SetArchived(archived).
			SetNillableVoiceAutoplay(conv.VoiceAutoplay).
			SetNillableContextDepth(entContextDepth[entchat.ContextDepth](conv.ContextDepth)).
			SetNillableModelID(conv.ModelID).
			SetIsAutoMood(conv.IsAutoMood).
			SetIsFavorite(conv.IsFavorite)
		if conv.ContextScope != "" {
			create.SetContextScope(entchat.ContextScope(conv.ContextScope))
		}
		create.SetNillableReasoningEffort(entEffort[entchat.ReasoningEffort](conv.TurnSettings.ReasoningEffort)).
			SetNillableAgentLoop(entLoop[entchat.AgentLoop](conv.TurnSettings.AgentLoop))
		if conv.RestoreReady {
			create.SetRehydrationState(models.RehydrationStateReady)
			create.SetCheckpointSummary(conv.CheckpointSummary)
			create.SetCheckpointUserMessageCount(conv.CheckpointUserMessageCount)
			if conv.LastCheckpointAt != nil {
				create.SetLastCheckpointAt(*conv.LastCheckpointAt)
			}
		}
		if conv.PersonalityID != nil {
			create.SetPersonalityID(*conv.PersonalityID)
			if conv.ActiveMoodID != nil {
				attached, err := tx.Mood.Query().
					Where(
						entmood.ID(*conv.ActiveMoodID),
						entmood.HasOwnerWith(entuser.ID(userID)),
						entmood.HasPersonalitiesWith(personality.ID(*conv.PersonalityID)),
					).
					Exist(ctx)
				if err != nil {
					rollback()
					d.logger.Error("chat import: mode check failed", zap.String("title", conv.Title), zap.Error(err))
					result.Errors = append(result.Errors, fmt.Sprintf("conversation %q: database error reading its mode", models.TruncateImportTitle(conv.Title)))
					return false
				}
				if attached {
					create.SetActiveMoodID(*conv.ActiveMoodID)
				}
			}
		}
		if conv.DisabledTools != nil {
			create.SetDisabledTools(conv.DisabledTools)
		}
		if conv.Tags != nil {
			create.SetTags(conv.Tags)
		}
	} else {
		create.SetArchived(true).SetIsAutoMood(true)
	}
	var group *ent.ChatGroup
	if conv.AccountExport && conv.Folder != nil {
		if group, err = importedChatGroupTx(ctx, tx, userID, *conv.Folder, conv.ContextScope.OrDefault()); err != nil {
			rollback()
			d.logger.Error("chat import: failed to restore a folder", zap.String("title", conv.Title), zap.Error(err))
			result.Errors = append(result.Errors, fmt.Sprintf("conversation %q: database error restoring its folder", models.TruncateImportTitle(conv.Title)))
			return false
		}
		if group != nil {
			create.SetGroupID(group.ID)
		}
	}
	entChat, err := create.Save(ctx)
	if err != nil {
		rollback()
		// Only treat the specific import-hash uniqueness violation as a dedup race;
		// other constraint errors (e.g. on future unique indexes) surface as real failures.
		// String matching on the index name is intentional — see importHashIndex comment.
		if ent.IsConstraintError(err) && strings.Contains(err.Error(), importHashIndex) {
			result.Skipped++
			return false
		}
		d.logger.Error("chat import: failed to create chat",
			zap.String("title", conv.Title), zap.Error(err))
		result.Errors = append(result.Errors, fmt.Sprintf("conversation %q: database error creating chat", models.TruncateImportTitle(conv.Title)))
		return false
	}

	for start := 0; start < len(messages); start += importMessageBatchSize {
		batch := messages[start:min(start+importMessageBatchSize, len(messages))]
		err = tx.ChatMessage.MapCreateBulk(batch, func(c *ent.ChatMessageCreate, i int) {
			msg := batch[i]
			c.SetMessage(msg.Message).
				SetOrigin(chatmessage.Origin(msg.Origin)).
				SetReadStatus(chatmessage.ReadStatusRead).
				SetSentAt(msg.SentAt).
				SetChatID(entChat.ID).
				SetNillableGenerationMoodID(msg.GenerationMoodID).
				SetFinalRoundOffset(msg.FinalRoundOffset).
				SetPreambleCommentary(msg.PreambleCommentary).
				SetBookmarked(msg.Bookmarked)
			if msg.GenerationModel != "" {
				c.SetGenerationModel(msg.GenerationModel)
			}
			if msg.GenerationPersonality != "" {
				c.SetGenerationPersonality(msg.GenerationPersonality)
			}
			if msg.ExcludeFromMemory {
				c.SetExcludeFromMemory(true)
			}
		}).Exec(ctx)
		if err != nil {
			rollback()
			d.logger.Error("chat import: failed to bulk create messages",
				zap.String("title", conv.Title), zap.Error(err))
			result.Errors = append(result.Errors, fmt.Sprintf("conversation %q: database error creating messages", models.TruncateImportTitle(conv.Title)))
			return false
		}
	}

	// A sandboxed chat's scratchpads come with it (account export only).
	if conv.AccountExport && conv.ContextScope == models.ContextScopeSandbox {
		if err := importSandboxScratchpadsTx(ctx, tx, userID, entChat.ID, group, conv.SandboxScratchpads); err != nil {
			rollback()
			d.logger.Error("chat import: failed to create sandbox scratchpad",
				zap.String("title", conv.Title), zap.Error(err))
			result.Errors = append(result.Errors, fmt.Sprintf("conversation %q: database error creating its scratchpad", models.TruncateImportTitle(conv.Title)))
			return false
		}
	}

	// tx.Commit() transitions the transaction to a terminal state; do not call rollback after this
	// regardless of outcome — a second operation on an already-closed transaction will itself error.
	if err := tx.Commit(); err != nil {
		d.logger.Error("chat import: failed to commit transaction",
			zap.String("title", conv.Title), zap.Error(err))
		result.Errors = append(result.Errors, fmt.Sprintf("conversation %q: database error committing", models.TruncateImportTitle(conv.Title)))
		return false
	}

	result.ImportedIDs = append(result.ImportedIDs, entChat.ID)
	return true
}
