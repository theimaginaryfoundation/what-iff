package agent

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/imageutil"
	"github.com/theimaginaryfoundation/what-iff/internal/memoryutil"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
	"go.uber.org/zap"
)

const (
	carryOverMaxTurns  = 3
	carryOverMaxTokens = 500
	// defaultHistoryPageSize is the number of post-checkpoint history messages
	// replayed per turn under the fixed default budget. Routed through
	// resolveContextBudget so the overlay can vary it per conversation.
	defaultHistoryPageSize = 50
)

// messageContextBuilder is the single owner of request-context construction for chat turns.
// It builds provider-specific request payloads from shared chat state, history, and user input.
type messageContextBuilder struct {
	ds                  *datastore.Datastore
	fileStore           storage.FileStore
	telemetry           *telemetry.Telemetry
	tokenCounter        *provider.TokenCounter
	loadHistoryOverride func(ctx context.Context, userID, chatID, excludeMessageID uuid.UUID, pageSize int, minDate *time.Time, logContext string) []*models.ChatMessage
	// recentMessagesOverride replaces the datastore read of recent messages (newest first, the
	// filters' MinDate and MaxDate applied); tests only.
	recentMessagesOverride func(ctx context.Context, userID, chatID uuid.UUID, pageSize int, filters models.ChatMessageFilters) []*models.ChatMessage
	expressionThumbCache   *expressionPortraitThumbCache
	// memoryIDLookup re-checks persisted memory ids against the chat a sandboxed turn replays them
	// into; nil uses ds.
	memoryIDLookup memoryIDLookup
	// activeMemoryLookup re-checks persisted memory ids an ordinary chat replays against the
	// memories still active; nil uses ds.
	activeMemoryLookup activeMemoryLookup
	// expressionStateLookup reads where generate_expressions' candidates stand for the replay of its
	// results; nil uses ds.
	expressionStateLookup expressionStateLookup
}

// expressionLookup is expressionStateLookup, or ds, or nil when there is neither.
func (b *messageContextBuilder) expressionLookup() expressionStateLookup {
	if b.expressionStateLookup != nil {
		return b.expressionStateLookup
	}
	if b.ds == nil {
		return nil
	}
	return b.ds
}

func newMessageContextBuilder(ds *datastore.Datastore, tel *telemetry.Telemetry, fileStore storage.FileStore, loadHistoryOverride func(ctx context.Context, userID, chatID, excludeMessageID uuid.UUID, pageSize int, minDate *time.Time, logContext string) []*models.ChatMessage, expressionThumbCache *expressionPortraitThumbCache) (*messageContextBuilder, error) {
	if tel == nil || tel.Logger == nil {
		return nil, fmt.Errorf("messageContextBuilder: telemetry and telemetry.Logger must be non-nil")
	}
	return &messageContextBuilder{
		ds:                   ds,
		fileStore:            fileStore,
		telemetry:            tel,
		tokenCounter:         provider.NewTokenCounter(),
		loadHistoryOverride:  loadHistoryOverride,
		expressionThumbCache: expressionThumbCache,
	}, nil
}

// messageContextBuildRequest holds all inputs for a single chat-turn context build.
type messageContextBuildRequest struct {
	UserID         uuid.UUID
	Chat           *models.Chat
	UserPrompt     string
	CurrentMessage *models.ChatMessage
	Memories       []string
	// UserNameLine is the entry of Memories that is the user-name profile line (empty when none),
	// so it is persisted as its own context item type rather than recognised by its text.
	UserNameLine      string
	LiveMemories      []*models.Memory
	ActiveMood        *models.Mood
	ActiveMoodRituals []*models.Ritual
	// ActiveSkills are the skills whose instructions this turn injects (loaded, mode, message);
	// SkillsIndex is the rendered list of skills the model may load. Both from prepareTurnSkills.
	ActiveSkills       []*models.Ritual
	SkillsIndex        string
	IsAutoMood         bool
	MoodToolsAvailable bool
	// ModeAuthoringAvailable: update_mode is offered this turn, so the mode block asks the model
	// to keep the active mode current.
	ModeAuthoringAvailable bool
	Attachments            []*models.FileAttachment
	// ImageBytes maps attachment ID → raw image bytes for the current turn's vision input.
	ImageBytes map[uuid.UUID][]byte

	ExpressionsEnabled         bool
	IncludeAttachmentContext   bool
	AdditionalDeveloperContext string
	// SetupNote, when set, builds the turn's setup note (turnSetupNote) from the model of the
	// thread's last reply; it goes after AdditionalDeveloperContext, the last per-turn note.
	SetupNote func(previousModel string) string
	// LoadHistoryImageBytes controls whether prior-turn image attachments are inlined for
	// vision (set for every vision-capable model): the thumbnails of the most recent
	// maxHistoryImages of them.
	LoadHistoryImageBytes bool
	// PreContext and PostContext are this turn's caller-supplied context (models.TurnOptions):
	// pre at the end of the system material, post immediately before the user message. Empty
	// (every ordinary turn) adds nothing.
	PreContext  string
	PostContext string
	// BaseSystemPrompt is the base prompt the system material starts with
	// (Agent.baseSystemPromptForChat). Empty means What Iff's own, baseSystemPrompt.
	BaseSystemPrompt string
	// WithoutMemoryRecall leaves out the memories earlier turns recalled and stored on their
	// messages (models.TurnOptions.MemoryRecall false); the caller passes none of its own. False
	// (every ordinary turn) replays them as usual.
	WithoutMemoryRecall bool
	// WithoutElapsedNotes leaves the elapsed-time note (withElapsedNote) off every user message's
	// stamp this turn, history included, for a chat that turned it off (elapsedNoteForChat).
	WithoutElapsedNotes bool
	// Budget is the turn's context budget (resolveTurnContextBudget); nil resolves the chat's.
	Budget *contextBudget
	// Retrieved are this turn's retrieved items besides memories (ADR 0x056), merged and
	// rendered with the persisted ones.
	Retrieved []models.AdditionalContextItem
}

// builtTurn is what building a turn's context found out besides the context itself.
type builtTurn struct {
	// replaysExcludedTurn: the replayed conversation (carry-over and history) includes a message
	// flagged ExcludeFromMemory (turn_memory.go).
	replaysExcludedTurn bool
	// historyUnread: reading the carry-over or the history failed, so the context is missing messages.
	historyUnread bool
}

// errHistoryUnread is a failed read of the chat's messages. The turn goes on without them.
var errHistoryUnread = errors.New("could not read the chat's messages")

func (b *messageContextBuilder) build(ctx context.Context, req messageContextBuildRequest) (*provider.ModelContext, error) {
	modelCtx, _, err := b.buildTurn(ctx, req)
	return modelCtx, err
}

// buildTurn is build, also reporting what it found out about the replayed conversation.
func (b *messageContextBuilder) buildTurn(ctx context.Context, req messageContextBuildRequest) (*provider.ModelContext, builtTurn, error) {
	var excludeID *uuid.UUID
	if req.CurrentMessage != nil {
		excludeID = &req.CurrentMessage.ID
	}
	budget := resolveContextBudget(req.Chat)
	if req.Budget != nil {
		budget = *req.Budget
	}
	modelCtx, carryOver, history, historyUnread, err := b.buildHistoryContext(ctx, req.UserID, req.Chat, budget, excludeID, req.LoadHistoryImageBytes, !req.WithoutElapsedNotes, req.BaseSystemPrompt, req.PreContext)
	if err != nil {
		return nil, builtTurn{}, err
	}
	built := builtTurn{replaysExcludedTurn: replaysExcludedTurn(carryOver, history), historyUnread: historyUnread}
	// How long after the conversation's last message this one came, rendered as the history will
	// render it on the next turn (withElapsedNote).
	if req.CurrentMessage != nil && !req.WithoutElapsedNotes {
		req.UserPrompt = withElapsedNote(req.UserPrompt, req.CurrentMessage.SentAt, previousSentAt(req.CurrentMessage.SentAt, carryOver, history))
	}
	keepPersisted := b.persistedMemoryFilter(ctx, req.UserID, req.Chat, persistedAdditionalContext(carryOver, history, req.CurrentMessage)...)
	if req.WithoutMemoryRecall {
		keepPersisted = withoutRecalledMemories(keepPersisted)
	}
	appendMergedAdditionalContext(modelCtx, mergeAdditionalContextItems(carryOver, history, req.CurrentMessage, req.Memories, req.UserNameLine, req.LiveMemories, keepPersisted, req.Retrieved...))
	if req.IncludeAttachmentContext && len(req.Attachments) > 0 {
		if hint := b.buildFullAttachmentContext(ctx, req.UserID, req.Chat.ID, req.Attachments); hint != "" {
			modelCtx.Append(provider.SegmentKindAttachmentContext, provider.RoleDeveloper, hint, false)
		}
	}
	appendMoodContextForChatTurn(modelCtx, req.ActiveMood, req.ActiveMoodRituals, moodContextOptions{
		IsAutoMood:         req.IsAutoMood,
		MoodToolsAvailable: req.MoodToolsAvailable,
		AuthoringAvailable: req.ModeAuthoringAvailable,
	})
	appendSkillsContext(modelCtx, req.ActiveSkills, req.SkillsIndex)
	if req.ExpressionsEnabled {
		b.appendPriorTurnExpressionContinuity(ctx, req.UserID, modelCtx, carryOver, history)
	}
	extra := strings.TrimSpace(req.AdditionalDeveloperContext)
	if req.SetupNote != nil {
		if note := req.SetupNote(priorGenerationModel(history, carryOver)); note != "" {
			extra = strings.TrimSpace(extra + "\n\n" + note)
		}
	}
	if extra != "" {
		modelCtx.Append(provider.SegmentKindDeveloperContext, provider.RoleDeveloper, extra, false)
	}
	if strings.TrimSpace(req.PostContext) != "" {
		// Last before the user message; InsertBeforeLastUserMessage keeps it there.
		modelCtx.Append(provider.SegmentKindPostContext, provider.RoleDeveloper, req.PostContext, false)
	}
	modelCtx.AppendUserMessage(provider.RoleUser, req.UserPrompt, userMessageImagesFromAttachments(req.Attachments, req.ImageBytes), false)
	return modelCtx, built, nil
}

// userMessageImagesFromAttachments collects the image payloads for vision-capable providers:
// the bytes in imageBytes (keyed by attachment ID), which every provider sends inline.
//
// An attachment whose bytes could not be found (imageBytes is nil, or the object is missing from
// the store) is silently skipped rather than producing an empty image block that could confuse
// the model.
func userMessageImagesFromAttachments(attachments []*models.FileAttachment, imageBytes map[uuid.UUID][]byte) []provider.UserMessageImage {
	var out []provider.UserMessageImage
	for _, a := range attachments {
		if a == nil {
			continue
		}
		if !strings.HasPrefix(a.FileType, models.ImageMIMEPrefix) {
			continue
		}
		rawBytes := imageBytes[a.ID]
		hasBytes := len(rawBytes) > 0
		if !hasBytes {
			continue
		}
		out = append(out, provider.UserMessageImage{
			MediaType: a.FileType,
			RawBytes:  rawBytes,
		})
	}
	return out
}

// buildAttachmentContextHint renders the developer-facing hint about files the user
// attached to the current message. It separates images (already rendered inline as
// vision blocks) from documents, and nudges the model toward find_context for document
// content — keyed on the exact file names shown — rather than guessing keywords.
// Returns "" when there is nothing worth announcing.
func buildAttachmentContextHint(attachments []*models.FileAttachment) string {
	var images, docs []string
	for _, a := range attachments {
		if a == nil {
			continue
		}
		label := strings.TrimSpace(a.Name)
		if label == "" {
			label = "(unnamed file)"
		}
		if ft := strings.TrimSpace(a.FileType); ft != "" {
			label += " (" + ft + ")"
		}
		if a.Description != nil {
			if d := strings.TrimSpace(*a.Description); d != "" {
				label += " — " + d
			}
		}
		if strings.HasPrefix(a.FileType, models.ImageMIMEPrefix) {
			images = append(images, label)
		} else {
			docs = append(docs, label)
		}
	}

	if len(images) == 0 && len(docs) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString("The user attached the following file(s) to this message:")
	for _, l := range images {
		fmt.Fprintf(&b, "\n- %s [image]", l)
	}
	for _, l := range docs {
		fmt.Fprintf(&b, "\n- %s [document]", l)
	}
	if len(images) > 0 {
		b.WriteString("\n\nImage attachments are already visible to you inline in this message.")
	}
	if len(docs) > 0 {
		b.WriteString("\n\nDocument attachments are NOT inlined — their text lives in the file store. " +
			"To read one, call find_context with mode=\"fetch\" and the exact file name shown above. " +
			"Prefer find_context over guessing when the user asks about an attached document.")
	}
	return b.String()
}

// loadHistoryMessages returns messages in chronological (oldest-first) order for use
// as inline conversation history. It scopes the fetch to messages on or after minDate
// (pass nil to load all messages). The current message (excludeMessageID) is excluded
// since it is appended separately as the final turn. A failed read is errHistoryUnread, with no
// messages.
func (b *messageContextBuilder) loadHistoryMessages(ctx context.Context, userID, chatID uuid.UUID, excludeMessageID *uuid.UUID, pageSize int, minDate *time.Time, logContext string) ([]*models.ChatMessage, error) {
	if b.loadHistoryOverride != nil {
		id := uuid.Nil
		if excludeMessageID != nil {
			id = *excludeMessageID
		}
		return b.loadHistoryOverride(ctx, userID, chatID, id, pageSize, minDate, logContext), nil
	}
	msgs, err := b.fetchRecentMessages(ctx, userID, chatID, excludeMessageID, pageSize, models.ChatMessageFilters{MinDate: minDate}, logContext)

	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
	return msgs, err
}

// fetchRecentMessages fetches up to pageSize messages from the DB (newest-first),
// filtering out the rows a replay can't use (dropUnusableMessages).
// filters is applied directly to the DB query (e.g. MinDate, MaxDate). The page's total is never
// read here, so the count is skipped.
// logContext is included in the log on error. A failed read is errHistoryUnread with an empty slice:
// the caller can go on composing context without it, but must not take the chat for an empty one.
func (b *messageContextBuilder) fetchRecentMessages(ctx context.Context, userID, chatID uuid.UUID, excludeMessageID *uuid.UUID, pageSize int, filters models.ChatMessageFilters, logContext string) ([]*models.ChatMessage, error) {
	filters.SkipTotal = true
	if b.recentMessagesOverride != nil {
		return dropUnusableMessages(b.recentMessagesOverride(ctx, userID, chatID, pageSize, filters), excludeMessageID), nil
	}
	resp, err := b.ds.ListChatMessages(ctx, userID, chatID, 1, pageSize, filters)
	if err != nil {
		b.telemetry.Logger.Error(logContext+": failed to fetch messages", zap.Error(err),
			zap.String("user_id", userID.String()),
			zap.String("chat_id", chatID.String()),
		)
		return []*models.ChatMessage{}, fmt.Errorf("%w: %w", errHistoryUnread, err)
	}
	return dropUnusableMessages(resp.ChatMessages(), excludeMessageID), nil
}

// dropUnusableMessages keeps the messages a replay can use: not nil, not the excluded (current)
// one, with a body or an MCP App. A reply can be a form alone (finishGeneration): its text adds
// nothing to the replay, but its calls and what the form last reported do.
func dropUnusableMessages(msgs []*models.ChatMessage, excludeMessageID *uuid.UUID) []*models.ChatMessage {
	out := make([]*models.ChatMessage, 0, len(msgs))
	for _, msg := range msgs {
		if msg == nil || (excludeMessageID != nil && msg.ID == *excludeMessageID) {
			continue
		}
		if strings.TrimSpace(msg.Message) == "" && !hasMCPApp(msg.ToolCalls) {
			continue
		}
		out = append(out, msg)
	}
	return out
}

// carryOverFetchLimit is how many recent messages the carry-over selector reads: two per turn plus
// the odd unpaired one, never fewer than the 50 it has always read.
func carryOverFetchLimit(maxTurns int) int {
	return max(50, 4*maxTurns)
}

// selectCarryOverTurns is the canonical carry-over selector used across providers.
// It enforces consistent fetch and token-window behavior for checkpoint continuity.
func (b *messageContextBuilder) selectCarryOverTurns(
	ctx context.Context,
	userID, chatID uuid.UUID,
	excludeMessageID *uuid.UUID,
	maxTurns, maxTokens, maxTurnTokens int,
	lastCheckpointAt *time.Time,
	logContext string,
) ([][2]*models.ChatMessage, error) {
	if maxTurns <= 0 || maxTokens <= 0 {
		return nil, fmt.Errorf("max turns or max tokens is less than 0")
	}
	recent, err := b.fetchRecentMessages(ctx, userID, chatID, excludeMessageID, carryOverFetchLimit(maxTurns), models.ChatMessageFilters{MaxDate: lastCheckpointAt}, logContext)

	return b.tokenCounter.SelectCarryOverTurnsCapped(recent, maxTurns, maxTokens, maxTurnTokens), err
}

// buildHistoryContext starts the turn's context: the system material (base and personality
// prompt, checkpoint summary, scratchpad, then the turn's preContext, all cacheable) and the
// history after it. basePrompt "" is What Iff's own base prompt; preContext is "" on every
// ordinary turn. historyUnread reports that some of the messages could not be read and are missing.
func (b *messageContextBuilder) buildHistoryContext(ctx context.Context, userID uuid.UUID, chat *models.Chat, budget contextBudget, excludeMessageID *uuid.UUID, loadHistoryImageBytes, elapsedNotes bool, basePrompt, preContext string) (
	modelCtx *provider.ModelContext,
	carryOver [][2]*models.ChatMessage,
	history []*models.ChatMessage,
	historyUnread bool,
	err error,
) {
	modelCtx = &provider.ModelContext{}
	if basePrompt == "" {
		basePrompt = baseSystemPrompt
	}
	sysText := joinSystemPrompt(basePrompt, chat.SystemPrompt)
	modelCtx.Append(provider.SegmentKindSystemPrompt, provider.RoleDeveloper, sysText, true)

	if chat.CheckpointSummary != "" {
		modelCtx.Append(provider.SegmentKindCheckpointSummary, provider.RoleDeveloper, chat.CheckpointSummary, true)
	}
	// For a sandboxed chat this is its sandbox's scratchpad, never the personality's (GetChat).
	if chat.SharesSandbox() {
		modelCtx.Append(provider.SegmentKindScratchpad, provider.RoleDeveloper, sharedScratchpadNote+"\n\n"+cmp.Or(chat.Scratchpad, "(empty so far)"), true)
	} else if chat.Scratchpad != "" {
		modelCtx.Append(provider.SegmentKindScratchpad, provider.RoleDeveloper, chat.Scratchpad, true)
	}
	if strings.TrimSpace(preContext) != "" {
		modelCtx.Append(provider.SegmentKindPreContext, provider.RoleDeveloper, preContext, true)
	}

	if chat.LastCheckpointAt != nil {
		carryOver, err = b.selectCarryOverTurns(ctx, userID, chat.ID, excludeMessageID, budget.CarryOverMaxTurns, budget.CarryOverMaxTokens, budget.CarryOverMaxTurnTokens, chat.LastCheckpointAt, "checkpoint carry-over")
		historyUnread = errors.Is(err, errHistoryUnread)
		if err != nil && !historyUnread {
			return nil, nil, nil, false, err
		}
	}
	history, err = b.loadHistoryMessages(ctx, userID, chat.ID, excludeMessageID, budget.HistoryPageSize, chat.LastCheckpointAt, "history")
	historyUnread = historyUnread || err != nil

	tz, _ := middleware.GetClientTimezoneFromContext(ctx)
	normalizedTZ := normalizeTimezoneName(tz)

	// Only the most recent prior-turn images are inlined; with vision off there are none.
	var inlineImages historyImageSet
	if loadHistoryImageBytes {
		inlineImages = selectHistoryImages(carryOver, history, maxHistoryImages)
	}
	// previous is when the message rendered just before was sent, for each user message's elapsed
	// note (withElapsedNote).
	var previous time.Time
	appendNext := func(msg *models.ChatMessage) {
		b.appendHistoryMessage(ctx, modelCtx, userID, chat.ID, msg, previous, normalizedTZ, inlineImages)
		if msg != nil && elapsedNotes {
			previous = msg.SentAt
		}
	}
	if chat.LastCheckpointAt != nil {
		for _, t := range carryOver {
			appendNext(t[0])
			appendNext(t[1])
		}
	}
	for _, msg := range history {
		appendNext(msg)
	}

	// Carry prior-turn tool results back into context so they don't vanish the moment
	// they scroll off (redundant re-fetching, lost subagent output, images, etc.).
	// Scoped to the post-checkpoint history window: pre-checkpoint context is already
	// compressed into the checkpoint summary, so replaying old tool dumps there would
	// only add noise. Ages are measured in assistant turns within this window. Appended
	// after the (cacheable) history turns so the block never fragments the cache prefix.
	// generate_expressions results say what the person has since kept or discarded on the card.
	turns := withExpressionCandidateStates(ctx, b.expressionLookup(), userID, assistantTurnsFromHistory(history))
	appendPersistedToolResults(modelCtx, selectPersistedToolResults(turns))
	appendMCPAppModelContexts(modelCtx, mcpAppModelContexts(history))
	// What entity_get, agent_file_read and find_context read earlier in this window, kept for the
	// compaction log (#623); not rendered.
	modelCtx.LoadedContext = append(modelCtx.LoadedContext, toolLoadedContext(toolCallsOf(history))...)

	return modelCtx, carryOver, history, historyUnread, nil
}

func (b *messageContextBuilder) appendHistoryMessage(
	ctx context.Context,
	modelCtx *provider.ModelContext,
	userID, chatID uuid.UUID,
	msg *models.ChatMessage,
	previous time.Time,
	normalizedTZ string,
	inlineImages historyImageSet,
) {
	if modelCtx == nil || msg == nil {
		return
	}
	role := provider.RoleAssistant
	body := msg.Message
	if msg.Origin == models.MessageOriginUser {
		role = provider.RoleUser
		body = withElapsedNote(withFileCommentContext(formatUserMessageWithTime(msg.SentAt, normalizedTZ, msg.Message), msg), msg.SentAt, previous)
	}
	images := historyImagesForMessage(ctx, b.telemetry.Logger, b.fileStore, userID, chatID, msg, inlineImages)
	modelCtx.AppendHistoryTurn(role, body, images, true)
	// What the turn actually called, so a reply's claims can be told from its calls
	// (history_tool_calls.go). After the turn, not inside its text: see appendHistoryToolCalls.
	appendHistoryToolCalls(modelCtx, msg)
}

// assistantTurnsFromHistory returns the assistant messages from a chronological history
// slice, preserving order. Used to age persisted tool results in assistant-turn units.
func assistantTurnsFromHistory(history []*models.ChatMessage) []*models.ChatMessage {
	out := make([]*models.ChatMessage, 0, len(history))
	for _, msg := range history {
		if msg != nil && msg.Origin == models.MessageOriginAssistant {
			out = append(out, msg)
		}
	}
	return out
}

// appendPriorTurnExpressionContinuity injects developer context about the last classified expression,
// and attaches the expression portrait thumbnail when available so the model sees the same icon as the UI.
func (b *messageContextBuilder) appendPriorTurnExpressionContinuity(ctx context.Context, userID uuid.UUID, modelCtx *provider.ModelContext, carryOver [][2]*models.ChatMessage, history []*models.ChatMessage) {
	if modelCtx == nil {
		b.telemetry.Logger.Warn("appendPriorTurnExpressionContinuity: modelCtx is nil")
		return
	}
	src := priorAssistantMessageWithExpression(history, carryOver)
	if src == nil {
		return
	}
	key := strings.TrimSpace(*src.GenerationExpressionKey)
	labelText := derefTrimmed(src.GenerationExpressionLabel)
	reasoningText := derefTrimmed(src.GenerationExpressionReasoning)

	var buf strings.Builder
	fmt.Fprintf(&buf, `The previous *assistant* message was classified with the expression: %q`, key)
	if t := strings.TrimSpace(labelText); t != "" {
		fmt.Fprintf(&buf, ` (usage hint: %s)`, t)
	}
	if r := strings.TrimSpace(reasoningText); r != "" {
		// In the personality's own voice since expressionPickInstructions asks for that, in the third person before.
		fmt.Fprintf(&buf, `. Reason given for it: %s`, r)
	} else {
		fmt.Fprintf(&buf, ".")
	}
	text := buf.String()

	cacheKey := ""
	if src.GenerationExpressionImageID != nil && *src.GenerationExpressionImageID != uuid.Nil {
		cacheKey = userID.String() + "/" + src.GenerationExpressionImageID.String()
	}

	var thumbs []provider.UserMessageImage
	if cacheKey != "" && b.expressionThumbCache != nil {
		raw, mt, ok := b.expressionThumbCache.get(cacheKey)
		if ok && len(raw) > 0 {
			if mt == "" {
				mt = "image/jpeg"
			}
			thumbs = append(thumbs, provider.UserMessageImage{RawBytes: raw, MediaType: mt})
		}
	}

	if len(thumbs) == 0 && src.GenerationExpressionImageID != nil && *src.GenerationExpressionImageID != uuid.Nil && b.fileStore != nil && b.ds != nil {
		att, err := b.ds.GetFileAttachment(ctx, userID, *src.GenerationExpressionImageID)
		if err == nil && att != nil && strings.HasPrefix(att.FileType, models.ImageMIMEPrefix) {
			raw, mt, source := storage.ResolveAttachmentImage(ctx, b.telemetry.Logger, b.fileStore, userID, att, true)
			if len(raw) > 0 && source != telemetry.ImageSourceThumbnail {
				// Got the full image for want of a thumbnail; write one for later turns.
				imageutil.BackfillThumbnail(b.fileStore, b.telemetry.Logger, userID, att.ID, raw)
			}
			if len(raw) > 0 {
				if mt == "" {
					mt = "image/jpeg"
				}
				thumbs = append(thumbs, provider.UserMessageImage{RawBytes: raw, MediaType: mt})
				if cacheKey != "" && b.expressionThumbCache != nil {
					b.expressionThumbCache.put(cacheKey, raw, mt)
				}
			}
		}
	}

	if len(thumbs) > 0 {
		modelCtx.AppendExpressionPortrait(thumbs)
		body := text + provider.ExpressionPortraitContinuityPointerNote
		modelCtx.Append(provider.SegmentKindDeveloperContext, provider.RoleDeveloper, body, false)
		return
	}
	modelCtx.Append(provider.SegmentKindDeveloperContext, provider.RoleDeveloper, text, false)
}

// priorGenerationModel is the model that wrote the latest reply in the replayed conversation, or ""
// when no model wrote one (a scheduler's own messages record "none").
func priorGenerationModel(history []*models.ChatMessage, carryOver [][2]*models.ChatMessage) string {
	generated := func(m *models.ChatMessage) string {
		if m == nil || m.Origin != models.MessageOriginAssistant {
			return ""
		}
		if name := strings.TrimSpace(m.GenerationModel); name != "none" {
			return name
		}
		return ""
	}
	for i := len(history) - 1; i >= 0; i-- {
		if name := generated(history[i]); name != "" {
			return name
		}
	}
	for i := len(carryOver) - 1; i >= 0; i-- {
		if name := generated(carryOver[i][1]); name != "" {
			return name
		}
	}
	return ""
}

func priorAssistantMessageWithExpression(history []*models.ChatMessage, carryOver [][2]*models.ChatMessage) *models.ChatMessage {
	for i := len(history) - 1; i >= 0; i-- {
		m := history[i]
		if m == nil || m.Origin != models.MessageOriginAssistant {
			continue
		}
		if m.GenerationExpressionKey != nil && strings.TrimSpace(*m.GenerationExpressionKey) != "" {
			return m
		}
	}
	for i := len(carryOver) - 1; i >= 0; i-- {
		a := carryOver[i][1]
		if a == nil {
			continue
		}
		if a.GenerationExpressionKey != nil && strings.TrimSpace(*a.GenerationExpressionKey) != "" {
			return a
		}
	}
	return nil
}

func lastPriorAssistantExpressionSnapshot(history []*models.ChatMessage, carryOver [][2]*models.ChatMessage) (key string, labelText string, reasoningText string, ok bool) {
	m := priorAssistantMessageWithExpression(history, carryOver)
	if m == nil || m.GenerationExpressionKey == nil {
		return "", "", "", false
	}
	return strings.TrimSpace(*m.GenerationExpressionKey), derefTrimmed(m.GenerationExpressionLabel), derefTrimmed(m.GenerationExpressionReasoning), true
}

func derefTrimmed(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

func appendItemsFromMessage(msg *models.ChatMessage, out *[]models.AdditionalContextItem) {
	if msg == nil {
		return
	}
	for _, it := range msg.AdditionalContext {
		if strings.TrimSpace(it.Content) == "" {
			continue
		}
		*out = append(*out, it)
	}
}

// mergeAdditionalContextItems collects typed snippets from checkpoint carry-over, main history,
// the current message row, and this turn's prefetched memories, deduped by type+content.
// keepPersisted, when non-nil, filters the PERSISTED items (carry-over, history, current row): a
// sandboxed chat re-checks them against its own memories. This turn's memories were gated in SQL
// when retrieved and are not filtered again.
func mergeAdditionalContextItems(
	carryOver [][2]*models.ChatMessage,
	history []*models.ChatMessage,
	current *models.ChatMessage,
	currentMemories []string,
	userNameLine string,
	currentLive []*models.Memory,
	keepPersisted func(models.AdditionalContextItem) bool,
	currentRetrieved ...models.AdditionalContextItem,
) []models.AdditionalContextItem {
	var raw []models.AdditionalContextItem
	for _, t := range carryOver {
		appendItemsFromMessage(t[0], &raw)
		appendItemsFromMessage(t[1], &raw)
	}
	for _, msg := range history {
		appendItemsFromMessage(msg, &raw)
	}
	appendItemsFromMessage(current, &raw)
	if keepPersisted != nil {
		kept := raw[:0]
		for _, it := range raw {
			if keepPersisted(it) {
				kept = append(kept, it)
			}
		}
		raw = kept
	}
	for _, m := range currentMemories {
		if strings.TrimSpace(m) == "" {
			continue
		}
		item := models.AdditionalContextItem{Type: models.AdditionalContextTypeMemory, Content: m}
		if userNameLine != "" && m == userNameLine {
			item.Type = models.AdditionalContextTypeUserName
		} else if mem := matchLiveMemoryByFormattedContent(m, currentLive); mem != nil {
			id := mem.ID
			item.MemoryID = &id
			item.Scope = normalizeMemoryScope(mem.Scope)
		}
		raw = append(raw, item)
	}
	// This turn's retrieved items (ADR 0x056) come last, so a fresher rendering of an item already
	// replayed from an earlier turn replaces it in place.
	for _, it := range currentRetrieved {
		if strings.TrimSpace(it.Content) != "" {
			raw = append(raw, it)
		}
	}
	seen := make(map[string]int, len(raw))
	deduped := make([]models.AdditionalContextItem, 0, len(raw))
	for _, it := range raw {
		scope := normalizeMemoryScope(it.Scope)
		it.Scope = scope
		key := mergeContextType(it.Type) + "\x00" + scope + "\x00" + additionalContextDedupeIdentity(it)
		if idx, ok := seen[key]; ok {
			// Later entries are fresher: raw is assembled oldest-first (carry-over,
			// history, current row, then this turn's prefetch), so the last rendering of
			// a memory is the one whose age_days and relevance describe *now*. Keep the
			// original position — memory ordering is deliberate — but take the newer
			// rendering. Without this the surviving copy would be the stalest one.
			deduped[idx] = it
			continue
		}
		seen[key] = len(deduped)
		deduped = append(deduped, it)
	}
	return deduped
}

// additionalContextDedupeIdentity returns the part of an additional-context item that
// identifies *which* item it is, independent of how it happened to be rendered.
//
// Memory items cannot be deduped on their rendered content. FormatMemoryForContext
// appends a metadata block — age_days, relevance, reconfirmed — whose values are computed
// at render time, so the same memory rendered on two different days produces two
// different strings. Since prior turns' renderings are persisted on the user message as
// additional_context and replayed alongside a freshly rendered prefetch, keying on the
// raw string let one memory accumulate a new near-duplicate copy per turn, each carrying
// a different age_days for an identical stored_at.
//
// Stripping that block and normalising is the same identity every other memory dedupe
// site in this package uses (see loadedMemoryPoolKey and the merge-inference pass), which
// is what keeps those paths agreeing with this one about what counts as "the same
// memory". MemoryID would be a stronger key but is not populated on every item — the
// synthesised name line has none — and mixing the two would split an id-bearing copy from
// an identical id-less one.
func additionalContextDedupeIdentity(it models.AdditionalContextItem) string {
	// A retrieved item is the same item when its handle is (its snippet follows the source).
	if models.IsRetrievedContextType(it.Type) && it.Ref != "" {
		return it.Ref
	}
	if mergeContextType(it.Type) != models.AdditionalContextTypeMemory {
		return it.Content
	}
	return memoryutil.NormalizeContentForDedupe(memoryutil.StripMemoryContextMetadata(it.Content))
}

// mergeContextType is the type an item is merged and rendered under. The user-name line shares the
// memory context (it always has, before it had its own type), so it dedupes against a legacy
// MEMORY-typed copy and renders in the same segment.
func mergeContextType(t string) string {
	if t == models.AdditionalContextTypeUserName {
		return models.AdditionalContextTypeMemory
	}
	return t
}

func appendMergedAdditionalContext(modelCtx *provider.ModelContext, items []models.AdditionalContextItem) {
	if modelCtx == nil || len(items) == 0 {
		return
	}
	byType := make(map[string][]string)
	memoryRefs := make([]provider.ContextMemoryRef, 0, len(items))
	var retrieved []string
	// The retrieved items are also kept structured for the compaction log (#623).
	modelCtx.LoadedContext = append(modelCtx.LoadedContext, retrievedLoadedContext(items)...)
	for _, it := range items {
		// A document comment is rendered in its message's turn (withFileCommentContext).
		if strings.TrimSpace(it.Content) == "" || it.Type == models.AdditionalContextTypeFileComment {
			continue
		}
		// Retrieved items (ADR 0x056) share one segment, after the memories.
		if models.IsRetrievedContextType(it.Type) {
			retrieved = append(retrieved, it.Content)
			continue
		}
		if it.Type == models.AdditionalContextTypeMemory {
			ref := provider.ContextMemoryRef{
				Content: it.Content,
				Scope:   normalizeMemoryScope(it.Scope),
			}
			if it.MemoryID != nil && *it.MemoryID != uuid.Nil {
				ref.MemoryID = it.MemoryID.String()
			}
			if ref.Scope != "" {
				memoryRefs = append(memoryRefs, ref)
			}
		}
		typ := mergeContextType(it.Type)
		byType[typ] = append(byType[typ], it.Content)
	}
	if len(memoryRefs) > 0 {
		modelCtx.MemoryRefs = append(modelCtx.MemoryRefs, memoryRefs...)
	}
	types := make([]string, 0, len(byType))
	for t := range byType {
		types = append(types, t)
	}
	slices.SortFunc(types, func(a, b string) int {
		ao, bo := 1, 1
		if a == models.AdditionalContextTypeMemory {
			ao = 0
		}
		if b == models.AdditionalContextTypeMemory {
			bo = 0
		}
		if ao != bo {
			return ao - bo
		}
		return strings.Compare(a, b)
	})
	for _, typ := range types {
		joined := strings.Join(byType[typ], "\n\n")
		if typ == models.AdditionalContextTypeMemory {
			modelCtx.Append(provider.SegmentKindMemoryContext, provider.RoleDeveloper, joined, false)
		} else {
			modelCtx.Append(provider.SegmentKindDeveloperContext, provider.RoleDeveloper,
				fmt.Sprintf("Additional context (%s):\n\n%s", typ, joined), false)
		}
	}
	if len(retrieved) > 0 {
		modelCtx.Append(provider.SegmentKindRetrievedContext, provider.RoleDeveloper,
			retrievedContextHeader+"\n"+strings.Join(retrieved, "\n"), false)
	}
}

// joinSystemPrompt is the system prompt a turn or sub-agent starts with: the base prompt, then the
// personality prompt under personalityPromptHeading, then systemPromptBoundaryNote saying which
// part is which, so the model neither treats its personality prompt as fixed app rules nor thinks
// update_personality can rewrite the base. The framing is added here, where the two are joined,
// and not in the base text, so it holds when a deployment replaces the base norms. With no
// personality prompt there is nothing to tell apart, and the base is sent as it always was.
func joinSystemPrompt(base, personality string) string {
	if strings.TrimSpace(personality) == "" {
		return base + "\n\n" + personality
	}
	return base + "\n\n" + personalityPromptHeading + personality + "\n\n" + systemPromptBoundaryNote
}
