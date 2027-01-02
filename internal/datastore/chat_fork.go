package datastore

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	entmood "github.com/theimaginaryfoundation/what-iff/ent/mood"
	entexpression "github.com/theimaginaryfoundation/what-iff/ent/personalityexpression"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/ent/userpreference"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// ErrForkMessageNotFound is returned when the branch-point message is missing or not in the parent thread.
var ErrForkMessageNotFound = errors.New("fork message not found in chat")

// ErrForkSandboxed is returned for a sandboxed thread: branching one is not supported until a
// sandbox can hold more than one thread, when the branch should join its parent's sandbox.
var ErrForkSandboxed = errors.New("sandboxed threads cannot be branched")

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
// sees the previous segment of shared history verbatim and everything older as summary. The range
// is picked by position in the thread, not by comparing timestamps. Any thread can be branched at any
// of its live messages, except a sandboxed one (ErrForkSandboxed).
//
// Copied: settings (model, personality, mood, tools, tags, MCP servers, context depth, turn
// settings, voice autoplay) and live message text and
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
	var branchID uuid.UUID
	result, err := inTxResult(ctx, d, func(tx *ent.Tx) (*models.ForkChatResult, error) {
		src, err := d.readForkSourceTx(ctx, tx, userID, params)
		if err != nil {
			return nil, err
		}
		failed := func(what string, err error) error {
			d.logger.Error("chat fork: "+what, zap.String("parent_chat_id", src.parent.ID.String()), zap.Error(err))
			return err
		}
		create, err := d.newBranchCreateTx(ctx, tx, userID, params, src)
		if err != nil {
			return nil, err
		}
		branch, err := create.Save(ctx)
		if err != nil {
			return nil, failed("failed to create branch", err)
		}
		branchID = branch.ID

		idMap, err := copyForkMessages(ctx, tx, src.copies, branch.ID)
		if err != nil {
			return nil, failed("failed to copy messages", err)
		}
		copiedMemories := 0
		if src.last >= 0 {
			// Memories record no message, so this cut is by time: the last message the branch shares.
			copiedMemories, err = copyForkThreadMemories(ctx, tx, userID, src.parent.ID, branch.ID, src.order[src.last].sentAt)
			if err != nil {
				return nil, failed("failed to copy thread memories", err)
			}
		}
		if hook != nil {
			// The hook gets its own copy of the map, so what it does with it cannot change the result.
			fork := forkChatCopy{ParentID: src.parent.ID, BranchID: branch.ID, MessageIDs: maps.Clone(idMap)}
			if err := hook(ctx, tx, fork); err != nil {
				return nil, failed("hook failed", err)
			}
		}

		result := &models.ForkChatResult{
			CopiedMessages: len(src.copies),
			CopiedMemories: copiedMemories,
			ContextFrom:    src.plan.source,
			MessageIDMap:   idMap,
		}
		if len(src.copies) > 0 {
			result.CopiedFromMessageID = &src.copies[0].ID
		}
		return result, nil
	})
	if err != nil {
		return nil, err
	}

	result.Chat, err = d.GetChat(ctx, userID, branchID)
	if err != nil {
		return nil, fmt.Errorf("load branch: %w", err)
	}
	return result, nil
}

// forkSource is what a branch is made from.
type forkSource struct {
	parent *ent.Chat
	// order is the parent's live messages in thread order.
	order []forkThreadMessage
	// last is the position in order of the last message the branch shares, -1 when it shares none.
	last int
	plan forkContextPlan
	// copies are the messages the branch gets copies of; the rest it knows from a summary.
	copies []*ent.ChatMessage
}

// readForkSourceTx loads the parent thread, finds the branch point in it and picks the context the
// branch starts from, or says why the thread cannot be branched there.
func (d *Datastore) readForkSourceTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, params models.ForkChatParams) (forkSource, error) {
	parent, err := tx.Chat.Query().
		Where(entchat.ID(params.ParentChatID), entchat.HasOwnerWith(user.ID(userID))).
		WithOwner().
		WithModel().
		WithPersonality().
		WithActiveMood().
		WithMcpServers().
		Only(ctx)
	if ent.IsNotFound(err) {
		return forkSource{}, ErrChatNotFound
	}
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "chat"), zap.Error(err))
		return forkSource{}, err
	}
	if parent.ContextScope == entchat.ContextScopeSandbox {
		return forkSource{}, ErrForkSandboxed
	}

	order, err := forkThreadOrder(ctx, tx, parent.ID)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "chat message"), zap.Error(err))
		return forkSource{}, err
	}
	// A superseded message is out of the conversation (and out of order), so it is not a branch
	// point either.
	last := slices.IndexFunc(order, func(m forkThreadMessage) bool { return m.id == params.MessageID })
	if last < 0 {
		return forkSource{}, ErrForkMessageNotFound
	}
	if !params.IncludeMessage {
		last--
	}

	plan, err := d.planForkContext(ctx, tx, userID, parent, order, last)
	if err != nil {
		d.logger.Error("chat fork: failed to plan branch context", zap.String("parent_chat_id", parent.ID.String()), zap.Error(err))
		return forkSource{}, err
	}
	copies, err := loadForkCopies(ctx, tx, order, plan)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "chat message"), zap.Error(err))
		return forkSource{}, err
	}
	return forkSource{parent: parent, order: order, last: last, plan: plan, copies: copies}, nil
}

// newBranchCreateTx is the branch's own row: the parent's settings, and where its context starts.
func (d *Datastore) newBranchCreateTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, params models.ForkChatParams, src forkSource) (*ent.ChatCreate, error) {
	parent := src.parent
	name, err := forkName(ctx, tx, userID, params.Name, parent.Name)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "chat"), zap.Error(err))
		return nil, err
	}

	lastMessageTime := time.Now()
	if n := len(src.copies); n > 0 {
		lastMessageTime = src.copies[n-1].SentAt
	}
	create := tx.Chat.Create().
		SetOwnerID(userID).
		SetName(name).
		SetLastMessageTime(lastMessageTime).
		SetIsAutoMood(parent.IsAutoMood).
		SetNillableContextDepth(parent.ContextDepth).
		SetNillableReasoningEffort(parent.ReasoningEffort).
		SetNillableAgentLoop(parent.AgentLoop).
		SetNillableVoiceAutoplay(parent.VoiceAutoplay).
		SetForkedFromChatID(parent.ID).
		SetForkedFromMessageID(params.MessageID).
		SetCheckpointUserMessageCount(forkCheckpointCount(src.order, src.plan))
	if src.plan.source == models.ForkContextFromCheckpoint {
		create.SetCheckpointSummary(src.plan.summary).SetLastCheckpointAt(*src.plan.lastCheckpointAt)
	}
	if src.plan.needsSummary {
		create.SetRehydrationState(models.RehydrationStateStale)
	}

	modelID, err := d.forkModelID(ctx, tx, userID, parent)
	if err != nil {
		return nil, err
	}
	if modelID != uuid.Nil {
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
	return create, nil
}

// loadForkCopies loads the parent messages at positions plan.first..plan.last of order, in that
// order, with what copyForkMessages needs.
func loadForkCopies(ctx context.Context, tx *ent.Tx, order []forkThreadMessage, plan forkContextPlan) ([]*ent.ChatMessage, error) {
	if plan.last < plan.first {
		return nil, nil
	}
	want := order[plan.first : plan.last+1]
	byID := make(map[uuid.UUID]*ent.ChatMessage, len(want))
	for start := 0; start < len(want); start += forkMessageBatchSize {
		batch := want[start:min(start+forkMessageBatchSize, len(want))]
		ids := make([]uuid.UUID, len(batch))
		for i, m := range batch {
			ids[i] = m.id
		}
		rows, err := tx.ChatMessage.Query().
			Where(chatmessage.IDIn(ids...)).
			WithGenerationMood(func(q *ent.MoodQuery) { q.Select(entmood.FieldID) }).
			WithGenerationExpression(func(q *ent.PersonalityExpressionQuery) { q.Select(entexpression.FieldID) }).
			WithToolCalls().
			All(ctx)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			byID[r.ID] = r
		}
	}
	out := make([]*ent.ChatMessage, 0, len(want))
	for _, m := range want {
		if r, ok := byID[m.id]; ok {
			out = append(out, r)
		}
	}
	return out, nil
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

// forkModelID keeps the parent's model when it is still active and usable by the user (the same
// gate CreateChat applies to an explicit model); otherwise it falls back to the user's default.
func (d *Datastore) forkModelID(ctx context.Context, tx *ent.Tx, userID uuid.UUID, parent *ent.Chat) (uuid.UUID, error) {
	if m := parent.Edges.Model; m != nil && !m.Deleted {
		if err := assertUserCanUseModelTx(ctx, tx, userID, m.ID); err == nil {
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

// forkNamePrefix matches the prefix of a generated branch name: "[fork]: " or "[fork 2]: ".
var forkNamePrefix = regexp.MustCompile(`^\[fork(?: (\d+))?\]: `)

// forkName returns the caller's name for a branch, or the next free generated one: "[fork]: <thread>",
// then "[fork 2]: <thread>" and so on. A branch of a branch is numbered with the other branches of
// the original name rather than nesting the prefix.
func forkName(ctx context.Context, tx *ent.Tx, userID uuid.UUID, requested, parentName string) (string, error) {
	if name := strings.TrimSpace(requested); name != "" {
		return truncateRunes(name, maxForkNameLength), nil
	}
	taken, err := tx.Chat.Query().
		Where(entchat.HasOwnerWith(user.ID(userID)), entchat.NameHasPrefix("[fork")).
		Select(entchat.FieldName).
		Strings(ctx)
	if err != nil {
		return "", err
	}
	return nextForkName(parentName, taken), nil
}

// nextForkName numbers a branch of parentName one past the highest-numbered name in taken.
func nextForkName(parentName string, taken []string) string {
	base := strings.TrimSpace(parentName)
	for forkNamePrefix.MatchString(base) {
		base = strings.TrimSpace(base[len(forkNamePrefix.FindString(base)):])
	}
	if base == "" {
		base = "Untitled thread"
	}
	highest := 0
	for _, name := range taken {
		// A name cut to length only matches its own number's cut, so compare whole names.
		if n := forkNumber(name); n > highest && numberedForkName(base, n) == name {
			highest = n
		}
	}
	return numberedForkName(base, highest+1)
}

// forkNumber is the number in a generated branch name; 0 for any other name.
func forkNumber(name string) int {
	m := forkNamePrefix.FindStringSubmatch(name)
	switch {
	case m == nil:
		return 0
	case m[1] == "":
		return 1
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0
	}
	return n
}

func numberedForkName(base string, n int) string {
	prefix := "[fork]: "
	if n > 1 {
		prefix = fmt.Sprintf("[fork %d]: ", n)
	}
	return truncateRunes(prefix+base, maxForkNameLength)
}

// truncateRunes cuts s to at most n characters.
func truncateRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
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

// BranchEarlierHistoryCursor is where the parent's history carries on above a branch: a cursor for
// ListChatMessagesBefore on the parent that starts at its newest live message sent before the
// branch's earliest (copies keep their times). Empty when the branch left nothing out, has no
// messages, or either thread is not the user's.
func (d *Datastore) BranchEarlierHistoryCursor(ctx context.Context, userID, branchID, parentID uuid.UUID) (string, error) {
	first, err := d.dbClient.ChatMessage.Query().
		Where(
			chatmessage.HasChatWith(entchat.ID(branchID), entchat.HasOwnerWith(user.ID(userID))),
			chatmessage.SupersededAtIsNil(),
		).
		Order(ent.Asc(chatmessage.FieldSentAt)).
		Select(chatmessage.FieldSentAt).
		First(ctx)
	if ent.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	newest, err := d.dbClient.ChatMessage.Query().
		Where(
			chatmessage.HasChatWith(entchat.ID(parentID), entchat.HasOwnerWith(user.ID(userID))),
			chatmessage.SupersededAtIsNil(),
			chatmessage.SentAtLT(first.SentAt),
		).
		Order(ent.Desc(chatmessage.FieldSentAt)).
		Select(chatmessage.FieldSentAt).
		First(ctx)
	if ent.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	// A cursor lists what comes before it; the highest id keeps every message sent at that time.
	return models.EncodeMessageCursor(newest.SentAt, uuid.Max), nil
}
