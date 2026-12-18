package datastore

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	entmood "github.com/theimaginaryfoundation/what-iff/ent/mood"
	entexpression "github.com/theimaginaryfoundation/what-iff/ent/personalityexpression"
	"github.com/theimaginaryfoundation/what-iff/ent/sandboxscratchpad"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/ent/userpreference"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// ErrForkMessageNotFound is returned when the branch-point message is missing or not in the parent thread.
var ErrForkMessageNotFound = errors.New("fork message not found in chat")

// forkMessageBatchSize bounds each bulk insert when copying a long thread's prefix.
const forkMessageBatchSize = 500

// maxForkNameLength keeps generated branch names comfortably inside the chat-name column.
const maxForkNameLength = 200

// ForkChat creates a new thread that shares the parent's history up to a message and then diverges.
// It is the one fork implementation: the thread API's POST /chat/{id}/fork calls it, and so can any
// other surface that branches a user's thread.
//
// Context (ADR 0x063): a branch does not copy the whole thread. It starts from one of the parent's
// checkpoint summaries and copies only the messages after it (see planForkContext), so the model
// sees one segment of shared history verbatim and everything older as summary. A parent without a
// usable checkpoint log falls back to copying the full prefix, reusing the parent's summary when it
// ends at or before the branch point and otherwise asking the caller to summarize the branch
// (models.ForkChatResult.NeedsRehydration).
//
// Copied: settings (model, personality, mood, tools, tags, MCP servers, context scope and depth,
// turn settings, voice autoplay; a sandboxed parent's own scratchpads) and live message text and
// metadata (origin, sent_at, generation model/personality/mood/expression, reasoning, run records,
// memory-save flag) with each message's tool calls, so the branch renders like the original and
// history tool-call replay works. Superseded messages are never copied. The branch also gets its
// own copies of the parent's thread memories from before the branch point (copyForkThreadMemories).
// Not copied: file attachments, context items and snapshots, bookmarks and provider response IDs —
// the branch starts clean on those. The result maps each copied message to its copy
// (models.ForkChatResult.MessageIDMap).
func (d *Datastore) ForkChat(ctx context.Context, userID uuid.UUID, params models.ForkChatParams) (*models.ForkChatResult, error) {
	return d.forkChat(ctx, userID, params, nil)
}

// forkChatCopy is what a forkChatHook is told about the fork it runs in.
type forkChatCopy struct {
	ParentID uuid.UUID
	BranchID uuid.UUID
	// MessageIDs maps each copied parent message id to its copy's id.
	MessageIDs map[uuid.UUID]uuid.UUID
}

// forkChatHook runs inside ForkChat's transaction once the branch and its messages are written, so
// the rows it adds for the branch commit or roll back with it. An error rolls the whole fork back.
// For a caller in this package that keeps records of its own against a thread's messages and needs
// them in the branch from the moment it exists.
type forkChatHook func(ctx context.Context, tx *ent.Tx, fork forkChatCopy) error

// forkChat is ForkChat with an optional hook (nil for none) run before the transaction commits.
func (d *Datastore) forkChat(ctx context.Context, userID uuid.UUID, params models.ForkChatParams, hook forkChatHook) (*models.ForkChatResult, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, err
	}
	committed := false
	defer func() {
		if v := recover(); v != nil {
			_ = tx.Rollback()
			panic(v)
		}
		if !committed {
			_ = tx.Rollback()
		}
	}()

	parent, err := tx.Chat.Query().
		Where(entchat.ID(params.ParentChatID), entchat.HasOwnerWith(user.ID(userID))).
		WithOwner().
		WithModel().
		WithPersonality().
		WithActiveMood().
		WithMcpServers().
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrChatNotFound
		}
		d.logger.Error(i18n.T1("query.failed", "Entity", "chat"), zap.Error(err))
		return nil, err
	}

	// A superseded message is out of the conversation (and out of the UI's history), so it is
	// not a branch point either.
	pivot, err := tx.ChatMessage.Query().
		Where(
			chatmessage.ID(params.MessageID),
			chatmessage.HasChatWith(entchat.ID(parent.ID)),
			chatmessage.SupersededAtIsNil(),
		).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrForkMessageNotFound
		}
		d.logger.Error(i18n.T1("query.failed", "Entity", "chat message"), zap.Error(err))
		return nil, err
	}

	plan, err := d.planForkContext(ctx, tx, userID, parent, pivot, params.IncludeMessage)
	if err != nil {
		d.logger.Error("chat fork: failed to plan branch context", zap.String("parent_chat_id", parent.ID.String()), zap.Error(err))
		return nil, err
	}

	rangePredicate := chatmessage.SentAtLT(pivot.SentAt)
	if params.IncludeMessage {
		rangePredicate = chatmessage.Or(chatmessage.SentAtLT(pivot.SentAt), chatmessage.ID(pivot.ID))
	}
	copyQuery := tx.ChatMessage.Query().
		Where(chatmessage.HasChatWith(entchat.ID(parent.ID)), chatmessage.SupersededAtIsNil(), rangePredicate)
	if plan.copyAfter != nil {
		copyQuery = copyQuery.Where(chatmessage.SentAtGT(*plan.copyAfter))
	}
	msgs, err := copyQuery.
		WithGenerationMood(func(q *ent.MoodQuery) { q.Select(entmood.FieldID) }).
		WithGenerationExpression(func(q *ent.PersonalityExpressionQuery) { q.Select(entexpression.FieldID) }).
		WithToolCalls().
		Order(chatmessage.BySentAt(), chatmessage.ByID(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "chat message"), zap.Error(err))
		return nil, err
	}

	parentModel := toChatModel(parent)
	lastMessageTime := time.Now()
	if n := len(msgs); n > 0 {
		lastMessageTime = msgs[n-1].SentAt
	}

	create := tx.Chat.Create().
		SetOwnerID(userID).
		SetName(forkChatName(params.Name, parent.Name)).
		SetLastMessageTime(lastMessageTime).
		SetIsAutoMood(parent.IsAutoMood).
		SetContextScope(parent.ContextScope).
		SetNillableContextDepth(parent.ContextDepth).
		SetNillableReasoningEffort(parent.ReasoningEffort).
		SetNillableAgentLoop(parent.AgentLoop).
		SetNillableVoiceAutoplay(parent.VoiceAutoplay).
		SetForkedFromChatID(parent.ID).
		SetForkedFromMessageID(pivot.ID)
	if modelID, err := d.forkModelID(ctx, tx, userID, parent); err != nil {
		return nil, err
	} else if modelID != uuid.Nil {
		create.SetModelID(modelID)
	}
	if parent.Edges.Personality != nil {
		create.SetPersonalityID(parent.Edges.Personality.ID)
	}
	if parent.Edges.ActiveMood != nil {
		create.SetActiveMoodID(parent.Edges.ActiveMood.ID)
	}
	if len(parent.DisabledTools) > 0 {
		create.SetDisabledTools(parent.DisabledTools)
	}
	if len(parent.Tags) > 0 {
		create.SetTags(parent.Tags)
	}
	for _, server := range parent.Edges.McpServers {
		create.AddMcpServerIDs(server.ID)
	}

	needsRehydration := false
	switch plan.source {
	case models.ForkContextFromCheckpoint:
		create.SetCheckpointSummary(plan.summary).
			SetLastCheckpointAt(*plan.lastCheckpointAt).
			SetCheckpointUserMessageCount(forkCheckpointCount(msgs, plan.countThrough))
	case models.ForkContextFromThreadStart:
		create.SetCheckpointUserMessageCount(forkCheckpointCount(msgs, plan.countThrough))
	case models.ForkContextFullPrefix:
		needsRehydration = forkNeedsRehydration(parentModel, pivot.SentAt, len(msgs))
		switch {
		case needsRehydration:
			create.SetRehydrationState(models.RehydrationStatePending)
		case parentModel.LastCheckpointAt != nil:
			// The checkpoint only covers shared history: reuse it so the branch keeps the same context.
			create.SetCheckpointSummary(parentModel.CheckpointSummary).
				SetCheckpointUserMessageCount(parentModel.CheckpointUserMessageCount).
				SetLastCheckpointAt(*parentModel.LastCheckpointAt)
			if parentModel.RehydrationState != "" {
				create.SetRehydrationState(models.RehydrationStateReady)
			}
		}
	}

	branch, err := create.Save(ctx)
	if err != nil {
		d.logger.Error("chat fork: failed to create branch", zap.String("parent_chat_id", parent.ID.String()), zap.Error(err))
		return nil, err
	}

	idMap, err := copyForkMessages(ctx, tx, msgs, branch.ID)
	if err != nil {
		d.logger.Error("chat fork: failed to copy messages", zap.String("parent_chat_id", parent.ID.String()), zap.Error(err))
		return nil, err
	}
	if parent.ContextScope == entchat.ContextScopeSandbox {
		if err := copyForkSandboxScratchpads(ctx, tx, userID, parent.ID, branch.ID); err != nil {
			d.logger.Error("chat fork: failed to copy sandbox scratchpads", zap.String("parent_chat_id", parent.ID.String()), zap.Error(err))
			return nil, err
		}
	}
	copiedMemories := 0
	if lastShared, ok, err := forkLastCopiedAt(ctx, tx, parent.ID, pivot, params.IncludeMessage); err != nil {
		d.logger.Error("chat fork: failed to find the branch point", zap.String("parent_chat_id", parent.ID.String()), zap.Error(err))
		return nil, err
	} else if ok {
		copiedMemories, err = copyForkThreadMemories(ctx, tx, userID, parent.ID, branch.ID, lastShared)
		if err != nil {
			d.logger.Error("chat fork: failed to copy thread memories", zap.String("parent_chat_id", parent.ID.String()), zap.Error(err))
			return nil, err
		}
	}
	if hook != nil {
		// The hook gets its own copy of the map, so what it does with it cannot change the result.
		hookMap := make(map[uuid.UUID]uuid.UUID, len(idMap))
		for k, v := range idMap {
			hookMap[k] = v
		}
		if err := hook(ctx, tx, forkChatCopy{ParentID: parent.ID, BranchID: branch.ID, MessageIDs: hookMap}); err != nil {
			d.logger.Error("chat fork: hook failed", zap.String("parent_chat_id", parent.ID.String()), zap.Error(err))
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, err
	}
	committed = true

	out, err := d.GetChat(ctx, userID, branch.ID)
	if err != nil {
		return nil, fmt.Errorf("load branch: %w", err)
	}
	result := &models.ForkChatResult{
		Chat:             out,
		CopiedMessages:   len(msgs),
		CopiedMemories:   copiedMemories,
		ContextFrom:      plan.source,
		NeedsRehydration: needsRehydration,
		MessageIDMap:     idMap,
	}
	if len(msgs) > 0 {
		first := msgs[0].ID
		result.CopiedFromMessageID = &first
	}
	return result, nil
}

// copyForkMessages copies msgs into the branch in batches, each with its tool calls re-pointed at
// the copy, so history tool-call replay (and the tool timeline) works in the branch. It returns
// each copied message's id mapped to its copy's.
func copyForkMessages(ctx context.Context, tx *ent.Tx, msgs []*ent.ChatMessage, branchID uuid.UUID) (map[uuid.UUID]uuid.UUID, error) {
	idMap := make(map[uuid.UUID]uuid.UUID, len(msgs))
	for start := 0; start < len(msgs); start += forkMessageBatchSize {
		batch := msgs[start:min(start+forkMessageBatchSize, len(msgs))]
		ids := make([]uuid.UUID, len(batch))
		if err := tx.ChatMessage.MapCreateBulk(batch, func(c *ent.ChatMessageCreate, i int) {
			ids[i] = uuid.New()
			copyForkMessage(c.SetID(ids[i]), batch[i], branchID)
		}).Exec(ctx); err != nil {
			return nil, err
		}
		for i, m := range batch {
			idMap[m.ID] = ids[i]
		}
		var calls []*ent.ToolCallCreate
		for i, m := range batch {
			for _, tc := range m.Edges.ToolCalls {
				c := tx.ToolCall.Create().
					SetChatMessageID(ids[i]).
					SetCreatedAt(tc.CreatedAt).
					SetUpdatedAt(tc.UpdatedAt).
					SetToolName(tc.ToolName).
					SetToolInput(tc.ToolInput).
					SetToolOutput(tc.ToolOutput).
					SetToolError(tc.ToolError).
					SetStep(tc.Step)
				if tc.App != nil {
					c.SetApp(tc.App)
				}
				calls = append(calls, c)
			}
		}
		for len(calls) > 0 {
			n := min(forkMessageBatchSize, len(calls))
			if err := tx.ToolCall.CreateBulk(calls[:n]...).Exec(ctx); err != nil {
				return nil, fmt.Errorf("copy tool calls: %w", err)
			}
			calls = calls[n:]
		}
	}
	return idMap, nil
}

// copyForkSandboxScratchpads gives a sandboxed branch its parent's own scratchpads: a sandboxed
// thread keeps one per personality instead of the personality's, and the branch stays sandboxed.
func copyForkSandboxScratchpads(ctx context.Context, tx *ent.Tx, userID, parentID, branchID uuid.UUID) error {
	pads, err := tx.SandboxScratchpad.Query().
		Where(sandboxscratchpad.UserID(userID), sandboxscratchpad.ChatID(parentID)).
		All(ctx)
	if err != nil {
		return err
	}
	for _, p := range pads {
		if p.Content == "" {
			continue
		}
		if err := tx.SandboxScratchpad.Create().
			SetUserID(userID).
			SetChatID(branchID).
			SetPersonalityID(p.PersonalityID).
			SetContent(p.Content).
			Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

// forkModelID keeps the parent's model when it is still active and usable by the user (the same
// gate CreateChat applies to an explicit model); otherwise it falls back to the user's default.
func (d *Datastore) forkModelID(ctx context.Context, tx *ent.Tx, userID uuid.UUID, parent *ent.Chat) (uuid.UUID, error) {
	if m := parent.Edges.Model; m != nil && !m.Deleted {
		if err := d.assertUserCanUseModel(ctx, tx, userID, m.ID); err == nil {
			return m.ID, nil
		}
	}
	prefs, err := tx.UserPreference.Query().
		Where(userpreference.HasUserWith(user.ID(userID))).
		WithModel().
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return uuid.Nil, nil
		}
		d.logger.Error(i18n.T1("query.failed", "Entity", "user preferences"), zap.Error(err))
		return uuid.Nil, err
	}
	if prefs.Edges.Model != nil {
		return prefs.Edges.Model.ID, nil
	}
	return uuid.Nil, nil
}

// forkNeedsRehydration decides whether the branch must re-summarize its copied prefix.
func forkNeedsRehydration(parent *models.Chat, branchPoint time.Time, copied int) bool {
	if copied == 0 {
		return false
	}
	switch parent.RehydrationState {
	case models.RehydrationStatePending, models.RehydrationStateProcessing, models.RehydrationStateFailed:
		// The parent's own summary isn't usable yet; summarize the branch's prefix independently.
		return true
	}
	if parent.LastCheckpointAt == nil {
		// Unsummarized imports can be arbitrarily long; native threads without a checkpoint fit the
		// history window by construction.
		return parent.Source != nil && *parent.Source != ""
	}
	// The checkpoint window starts at LastCheckpointAt; if that is after the branch point the
	// summary includes turns the branch never had.
	return parent.LastCheckpointAt.After(branchPoint)
}

func copyForkMessage(c *ent.ChatMessageCreate, m *ent.ChatMessage, chatID uuid.UUID) {
	c.SetChatID(chatID).
		SetMessage(m.Message).
		SetOrigin(m.Origin).
		SetReadStatus(chatmessage.ReadStatusRead).
		SetSentAt(m.SentAt).
		SetGenerationModel(m.GenerationModel).
		SetGenerationPersonality(m.GenerationPersonality).
		SetNillableGenerationExpressionReasoning(m.GenerationExpressionReasoning).
		SetNillableModelReasoning(m.ModelReasoning).
		SetFinalRoundOffset(m.FinalRoundOffset).
		SetPreambleCommentary(m.PreambleCommentary).
		// The memory-save flag travels with the turn, so the branch's checkpoints skip extraction
		// from it as the parent's do.
		SetNillableExcludeFromMemory(m.ExcludeFromMemory)
	if m.AgentRun != nil {
		c.SetAgentRun(m.AgentRun)
	}
	if m.JobRun != nil {
		c.SetJobRun(m.JobRun)
	}
	if len(m.CommentRefs) > 0 {
		c.SetCommentRefs(m.CommentRefs)
	}
	if m.Tokens != 0 {
		c.SetTokens(m.Tokens)
	}
	if m.Edges.GenerationMood != nil {
		c.SetGenerationMoodID(m.Edges.GenerationMood.ID)
	}
	if m.Edges.GenerationExpression != nil {
		c.SetGenerationExpressionID(m.Edges.GenerationExpression.ID)
	}
}

// forkChatName returns the caller's name, or "What if: <parent>" trimmed to a safe length.
func forkChatName(requested, parentName string) string {
	name := strings.TrimSpace(requested)
	if name == "" {
		base := strings.TrimSpace(parentName)
		if base == "" {
			base = "Untitled thread"
		}
		name = "What if: " + base
	}
	if r := []rune(name); len(r) > maxForkNameLength {
		name = string(r[:maxForkNameLength])
	}
	return name
}

// ListChatBranches returns the user's threads branched directly from chatID, newest first.
func (d *Datastore) ListChatBranches(ctx context.Context, userID, chatID uuid.UUID) ([]models.ChatBranchSummary, error) {
	rows, err := d.dbClient.Chat.Query().
		Where(entchat.HasOwnerWith(user.ID(userID)), entchat.ForkedFromChatIDEQ(chatID)).
		Order(entchat.ByCreatedAt(sql.OrderDesc())).
		Select(entchat.FieldID, entchat.FieldName, entchat.FieldForkedFromMessageID, entchat.FieldLastMessageTime, entchat.FieldCreatedAt).
		All(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "chat"), zap.Error(err))
		return nil, err
	}
	out := make([]models.ChatBranchSummary, 0, len(rows))
	for _, r := range rows {
		out = append(out, models.ChatBranchSummary{
			ID:                  r.ID,
			Name:                r.Name,
			ForkedFromMessageID: r.ForkedFromMessageID,
			LastMessageTime:     r.LastMessageTime,
			CreatedAt:           r.CreatedAt,
		})
	}
	return out, nil
}

// GetChatName returns a chat's name when the user owns it; ErrChatNotFound otherwise.
// Used by lineage UI to label a branch's parent without loading the full chat.
func (d *Datastore) GetChatName(ctx context.Context, userID, chatID uuid.UUID) (string, error) {
	row, err := d.dbClient.Chat.Query().
		Where(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))).
		Select(entchat.FieldName).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return "", ErrChatNotFound
		}
		return "", err
	}
	return row.Name, nil
}

// BranchOmitsParentHistory reports whether a branch left out the start of its parent's history:
// the parent still has a live message sent before the branch's earliest message (copies keep their
// sent_at). That is the checkpoint path of ForkChat, where those turns are in the branch's summary
// only. False when the branch has no messages or either thread is not the user's.
func (d *Datastore) BranchOmitsParentHistory(ctx context.Context, userID, branchID, parentID uuid.UUID) (bool, error) {
	first, err := d.dbClient.ChatMessage.Query().
		Where(
			chatmessage.HasChatWith(entchat.ID(branchID), entchat.HasOwnerWith(user.ID(userID))),
			chatmessage.SupersededAtIsNil(),
		).
		Order(ent.Asc(chatmessage.FieldSentAt)).
		Select(chatmessage.FieldSentAt).
		First(ctx)
	if ent.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return d.dbClient.ChatMessage.Query().
		Where(
			chatmessage.HasChatWith(entchat.ID(parentID), entchat.HasOwnerWith(user.ID(userID))),
			chatmessage.SupersededAtIsNil(),
			chatmessage.SentAtLT(first.SentAt),
		).
		Exist(ctx)
}
