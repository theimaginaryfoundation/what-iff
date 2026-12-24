package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/memoryutil"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

var memoryExtractionSchema = provider.GenerateSchema[models.ExtractedMemoryResponse]()

// memoryExtractionSchemaMapForClaude returns the memory extraction JSON Schema as
// map[string]any for anthropic.JSONOutputFormatParam.Schema (same shape as OpenAI).
func memoryExtractionSchemaMapForClaude() map[string]any {
	return extractionSchemaCopy(memoryExtractionSchema)
}

// extractionSchemaCopy deep-copies an extraction schema, so a provider request can never mutate the
// shared value.
func extractionSchemaCopy(schema map[string]interface{}) map[string]any {
	b, err := json.Marshal(schema)
	if err != nil {
		panic("memory extraction schema: " + err.Error())
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		panic("memory extraction schema: " + err.Error())
	}
	return out
}

type ChatMessage struct {
	Role    string `json:"role"`
	Message string `json:"message"`
}

var memoryQuerySchema = provider.GenerateSchema[models.MemoryQuery]()

// memoryExtractionDeveloperMessageNoScratchpad replaces memoryExtractionDeveloperMessage in
// sandboxed chats, whose extraction also runs when their own scratchpad step failed, so it may
// have no scratchpad delta to read.
var memoryExtractionDeveloperMessageNoScratchpad = `Use the recent conversation to decide what should be written to long-term memory.
Prefer information that will remain useful later. `

// memoryExtractionDeveloperMessageFor picks the extraction developer message for a chat.
func memoryExtractionDeveloperMessageFor(chatCtx *chatContext) string {
	if chatCtx != nil && chatCtx.chat.IsSandboxed() {
		return memoryExtractionDeveloperMessageNoScratchpad
	}
	return memoryExtractionDeveloperMessage
}

var memoryExtractionDeveloperMessage = `You can see the previous scratchpad in the earlier developer message and the updated scratchpad in the latest assistant message.
Use both, along with the recent conversation, to decide what should be written to long-term memory.
Prefer information that will remain useful after it falls out of the scratchpad.
Use the conversation and scratchpad context to decide what to store or how to phrase it. `

// memoryDedupNote is the developer note for memory extraction: what to weigh,
// and the memories already stored, which must not be extracted again.
// With none stored, the note says only what to weigh.
func memoryDedupNote(chatCtx *chatContext) string {
	note := memoryExtractionDeveloperNote(chatCtx)
	if chatCtx == nil || len(chatCtx.memories) == 0 {
		return note
	}
	return fmt.Sprintf("%s\n\nDO NOT extract memories that would be duplicative of the following memories:\n\n %s",
		note, strings.Join(chatCtx.memories, "\n\n"))
}

func (a *Agent) extractMemoriesWithScratchpadDelta(ctx context.Context, userID uuid.UUID, chatID uuid.UUID, responseID *string, inferenceModelContext *provider.ModelContext, chatCtx *chatContext, compactionEventID *uuid.UUID) error {
	if responseID == nil {
		a.logger.Error("response ID is nil. cannot extract memories from conversation.")
		return errors.New("no stored response to extract memories from")
	}
	prompt := a.memoryWritePromptFor(ctx, chatCtx.chat)
	conversation := provider.UtilityRequest{
		Role:               provider.UtilityRoleMemory,
		Instructions:       chatCtx.chat.SystemPrompt,
		PreviousResponseID: *responseID,
	}

	// The extraction loop (ADR 0x058), when on, continues the same stored response with tools.
	if handled, err := a.extractMemoriesAgentic(ctx, userID, chatID, conversation, inferenceModelContext, chatCtx, compactionEventID); handled {
		return err
	}

	out, err := a.CallUtility(ctx, buildMemoryExtractionRequest(userID, conversation, prompt, chatCtx))
	if err != nil {
		a.logger.Error("failed to extract memories with scratchpad delta", zap.Error(err))
		return err
	}

	extracted, err := decodeExtractedMemories(chatCtx, []byte(out))
	if err != nil {
		a.logger.Error("failed to unmarshal extracted memories", zap.Error(err))
		return err
	}

	a.logger.Info("extracted memories (scratchpad delta)", zap.Any("count", len(extracted)))
	pages, err := a.compactMemoriesFromCheckpoint(ctx, userID, chatID, chatCtx.chat.PersonalityID, inferenceModelContext, chatCtx, extracted, compactionEventID)
	a.recordOneShotPages(ctx, userID, compactionEventID, pages)
	return err
}

// buildMemoryExtractionRequest is the one-shot extraction call over conversation, a request holding
// only what the call continues: a rebuilt Context, or a stored response with its instructions.
func buildMemoryExtractionRequest(userID uuid.UUID, conversation provider.UtilityRequest, prompt string, chatCtx *chatContext) provider.UtilityRequest {
	req := conversation
	req.CallPath = telemetry.CallPathMemory
	req.History = []provider.UtilityMessage{{Role: provider.UtilityMessageDeveloper, Text: memoryDedupNote(chatCtx)}}
	req.Input = prompt
	req.MaxOutputTokens = provider.DefaultMaxContentLength
	req.SafetyUserID = userID.String()
	req.Schema = &provider.UtilitySchema{
		Name:        "MemoryExtraction",
		Description: "Memory Extraction JSON",
		Schema:      extractionSchemaCopy(memoryExtractionSchemaFor(chatCtx)),
	}
	return req
}

// extractMemoriesWithScratchpadDeltaClaude extracts long-term memories for chats whose
// checkpoint rebuilds context from the DB (every chat not on OpenAI's own Responses API;
// "Claude" is historical). It builds context from DB history instead of PreviousResponseID
// chaining, makes the scratchpad delta (old → new) explicit via context blocks, and runs on
// the memory role's model, like the chained path.
func (a *Agent) extractMemoriesWithScratchpadDeltaClaude(ctx context.Context, userID, chatID uuid.UUID, modelContext *provider.ModelContext, inferenceModelContext *provider.ModelContext, chatCtx *chatContext, compactionEventID *uuid.UUID) error {
	prompt := a.memoryWritePromptFor(ctx, chatCtx.chat)
	conversation := provider.UtilityRequest{
		Role:    provider.UtilityRoleMemory,
		Context: modelContext,
	}

	// The extraction loop (ADR 0x058), when on, runs over the same rebuilt context with tools.
	if handled, err := a.extractMemoriesAgentic(ctx, userID, chatID, conversation, inferenceModelContext, chatCtx, compactionEventID); handled {
		if err != nil {
			return fmt.Errorf("memory extraction loop failed: %w", err)
		}
		return nil
	}

	reply, err := a.callUtility(ctx, buildMemoryExtractionRequest(userID, conversation, prompt, chatCtx))
	if err != nil {
		a.logger.Error("rebuilt-context memory extraction failed", zap.Error(err))
		return fmt.Errorf("memory extraction failed: %w", err)
	}
	extracted, err := decodeExtractedMemories(chatCtx, []byte(reply.Text))
	if err != nil {
		a.logger.Error("failed to unmarshal rebuilt-context memory extraction", zap.Error(err))
		return fmt.Errorf("failed to unmarshal memory extraction: %w", err)
	}

	a.logger.Info("extracted memories (rebuilt-context scratchpad delta)", zap.Int("count", len(extracted)))
	pages, err := a.compactMemoriesFromCheckpoint(ctx, userID, chatID, chatCtx.chat.PersonalityID, inferenceModelContext, chatCtx, extracted, compactionEventID)
	a.recordOneShotPages(ctx, userID, compactionEventID, pages)

	return err
}

// buildMemoryQueryRequest is the memory query call for userMessage.
func buildMemoryQueryRequest(userID uuid.UUID, prompt, userMessage string) provider.UtilityRequest {
	return provider.UtilityRequest{
		Role:            provider.UtilityRoleSimple,
		CallPath:        telemetry.CallPathMemory,
		Instructions:    prompt,
		Input:           userMessage,
		MaxOutputTokens: provider.DefaultMaxContentLength,
		SafetyUserID:    userID.String(),
		Schema: &provider.UtilitySchema{
			Name:        "MemoryQuery",
			Description: "Memory Query JSON",
			Schema:      memoryQuerySchema,
		},
	}
}

// getMemoryQuery asks whether the user's message calls for memories, and what to search for.
// A message with no text, such as an image alone, has nothing to search with, so it doesn't.
func (a *Agent) getMemoryQuery(ctx context.Context, userID uuid.UUID, prompt string, userMessage string) (models.MemoryQuery, error) {
	if strings.TrimSpace(userMessage) == "" {
		return models.MemoryQuery{}, nil
	}

	out, err := a.CallUtility(ctx, buildMemoryQueryRequest(userID, prompt, userMessage))
	if err != nil {
		a.logger.Error("failed to get memory query", zap.Error(err))
		return models.MemoryQuery{}, err
	}

	memoryQuery := models.MemoryQuery{}
	err = json.Unmarshal([]byte(out), &memoryQuery)
	if err != nil {
		a.logger.Error("failed to unmarshal memory query", zap.Error(err))
		return models.MemoryQuery{}, err
	}

	return memoryQuery, nil
}

// userNameContextPrefix starts the first-message line naming the user.
const userNameContextPrefix = "The user's name is "

// userNameContextLine is the first-message line naming the user.
func userNameContextLine(username string) string {
	return userNameContextPrefix + username
}

// initialTurnContextLines are the lines a turn's memory context starts with: the user-name line on
// a chat's first request only (so it does not spam the context), and never in a sandboxed chat
// (strangers may be talking in it; see userNameLineAllowed).
func initialTurnContextLines(username string, hasUserMessages bool, sandboxed bool) []string {
	if !hasUserMessages && userNameLineAllowed(sandboxed) {
		return []string{userNameContextLine(username)}
	}
	return []string{}
}

// turnUserNameLines are the lines a turn's memory context starts with (initialTurnContextLines):
// the user-name line on a chat's first message (with the name contextUserName gives), else none.
func (a *Agent) turnUserNameLines(ctx context.Context, userID, chatID uuid.UUID, sandboxed bool) ([]string, error) {
	chatUser, err := a.ds.GetUserByID(ctx, userID)
	if err != nil {
		a.logger.Error("failed to get chat user", zap.Error(err))
		return nil, err
	}
	hasUserMessages, err := a.ds.ChatHasMessages(ctx, userID, chatID, models.MessageOriginFilterUser)
	if err != nil {
		a.logger.Error("failed to check for user messages", zap.Error(err))
		return nil, err
	}
	return initialTurnContextLines(a.contextUserName(ctx, chatUser), hasUserMessages, sandboxed), nil
}

// firstUserNameLine is the user-name line lines (from turnUserNameLines) start with, or "".
func firstUserNameLine(lines []string) string {
	if len(lines) > 0 {
		return lines[0]
	}
	return ""
}

// getMemories prefetches the memories relevant to userMessage for one turn. A sandboxed chat gets
// only the memories created in it (scoped in the retrieval SQL) and no user-name line. Once the
// turn's own lines are built, a failed search returns them, and userNameLine, with the error, so a
// best-effort caller can keep them.
//
// userNameLine is the user-name line it put first in memories ("" when it added none). The caller
// records exactly this line as chatContext.userNameLine instead of rebuilding it from the profile,
// so the line the model saw is the one persisted as the user-name context item even if the name
// changes meanwhile. It is never recognised by its text: a memory line always ends in a metadata
// block, but a memory could still start with the same words.
func (a *Agent) getMemories(ctx context.Context, userID uuid.UUID, chatID uuid.UUID, personalityID uuid.UUID, userMessage string, sandboxed bool) (memories []string, liveMemories []*models.Memory, userNameLine string, err error) {
	memories, err = a.turnUserNameLines(ctx, userID, chatID, sandboxed)
	if err != nil {
		return nil, nil, "", err
	}
	userNameLine = firstUserNameLine(memories)
	liveMemories = []*models.Memory{}
	prompt := MemoryQueryPrompt
	memoryQuery, err := a.getMemoryQuery(ctx, userID, prompt, userMessage)
	a.recordTurnUtility(ctx, userID, chatID, models.BackgroundStepMemoryQuery, err)
	if errors.Is(err, ErrUtilityRoleOff) || errors.Is(err, ErrUtilityRoleNotSet) {
		// No model to search with, by choice or not yet: the turn goes on with what it has, not
		// as a failed memory load.
		return memories, liveMemories, userNameLine, nil
	}
	// From here on a failure costs the turn its memories, not its own lines: they go back with
	// the error, and the best-effort caller keeps them.
	if err != nil {
		a.logger.Error("failed to get memory query", zap.Error(err))
		return memories, nil, userNameLine, err
	}

	if memoryQuery.ShouldEnrich {
		memoryQueryEmbedding, err := a.memoryTool.CreateEmbedding(ctx, memoryQuery.Query)
		if err != nil {
			a.logger.Error("failed to create memory query embedding", zap.Error(err))
			return memories, nil, userNameLine, err
		}

		dbMemories, err := a.retrievalStore().GetRelatedMemories(ctx, userID, chatID, memoryQueryEmbedding, personalityID, sandboxed, models.RelatedMemoryFilter{})
		if err != nil {
			a.logger.Error("failed to get related memories", zap.Error(err))
			return memories, nil, userNameLine, err
		}

		liveMemories = dbMemories
		if len(dbMemories) > 0 {
			memories = append(memories, memoryStalenessNote)
		}
		for _, dbMemory := range dbMemories {
			memories = append(memories, formatMemoryForContext(dbMemory))
		}
	}

	return memories, liveMemories, userNameLine, nil
}

// memoryWritePromptText is What Iff's own memory extraction prompt: its guidance, then the postamble.
func memoryWritePromptText() string {
	return composeMemoryWritePrompt("")
}

// composeMemoryWritePrompt is the memory extraction prompt with guidance in place of What Iff's
// (memoryExtractionPrompt), always followed by memoryExtractionPostamble. Blank guidance gives
// What Iff's prompt byte for byte.
func composeMemoryWritePrompt(guidance string) string {
	guidance = strings.TrimSpace(guidance)
	if guidance == "" {
		guidance = memoryExtractionPrompt
	}
	return fmt.Sprintf("%s\n\n%s", guidance, memoryExtractionPostamble)
}

// compactMemoriesFromCheckpoint merges a checkpoint's extracted memories into the store, then files
// the new ones under the entity pages of their subjects (memory_pages.go). It returns one log entry
// per page, for the caller's extraction log, and errMemoriesNotStored when some of what was extracted
// could not be stored; the rest is. If ctx ended first, the error is the plain cause.
func (a *Agent) compactMemoriesFromCheckpoint(
	ctx context.Context,
	userID uuid.UUID,
	chatID uuid.UUID,
	activePersonalityID uuid.UUID,
	inferenceModelContext *provider.ModelContext,
	chatCtx *chatContext,
	memories []models.ExtractedMemory,
	compactionEventID *uuid.UUID,
) ([]models.ExtractionLogEntry, error) {
	sandboxed := chatCtx != nil && chatCtx.chat.IsSandboxed()
	var liveMemories []*models.Memory
	if chatCtx != nil {
		liveMemories = chatCtx.liveMemories
	}
	if sandboxed {
		// A sandboxed chat is one a stranger may be talking in: its merge may only touch memories
		// this chat created (see sandboxedCompactionLiveMemories), never fold, rewrite or retire the
		// owner's other memories. The datastore enforces the same rule on write, and anything it
		// creates is Chat-scoped.
		liveMemories = sandboxedCompactionLiveMemories(chatID, liveMemories)
		inferenceModelContext = nil // its memory refs are the owner's wider memories; none are ours to fold
	}
	// The platform an external checkpoint's memories came from; a turn without a chat context has none.
	memoryPlatform := ""
	if chatCtx != nil {
		memoryPlatform = chatCtx.memoryPlatform
	}
	collapsed := stampExtractedProvenance(memoryutil.CollapseExtractedMemories(memories), chatCtx.externalMemoryChat(), memoryPlatform)

	// DO NOT bail when nothing was freshly extracted. A checkpoint that only
	// loaded already-stored duplicates (e.g. a cluster surfaced via prefetch/find_context)
	// must still collapse — this is the roll-forward that compacts old duplication as it
	// resurfaces. buildMemoryMergeCandidates draws from the loaded set too, and
	// inferMemoryMergeGroups skips the LLM call when there is <=1 candidate, so an empty or
	// singleton segment costs nothing.

	// chatCtx.liveMemories is the complete set of memories actually loaded this turn — prefetched
	// AND anything the agent pulled in via find_context() — so it catches memories the frozen
	// MemoryRefs snapshot misses.
	candidates := a.refreshStoredCandidates(ctx, userID, buildMemoryMergeCandidates(inferenceModelContext, liveMemories, collapsed))
	if len(candidates) == 0 {
		return nil, nil
	}
	// POV consistency: judge merges from the agent's own persona — the same voice that formed
	// these memories (mirrors extraction, which uses chatCtx.chat.SystemPrompt as Instructions).
	personaInstructions := ""
	if chatCtx != nil {
		personaInstructions = chatCtx.chat.SystemPrompt
	}

	// Relaxed trigger (premise: operate on the already-loaded set): we no longer require a
	// freshly-extracted member in a group, so a cluster of already-loaded duplicates may
	// collapse on its own. This stays idempotent because folded members go status=inactive and
	// are not retrieved again, so a settled cluster reduces to a singleton next checkpoint.
	groups := a.inferMemoryMergeGroups(ctx, userID, personaInstructions, candidates)
	plan := planMemoryCompaction(groups, candidates)
	stored, err := a.applyMemoryCompactionPlan(ctx, userID, chatID, activePersonalityID, plan, compactionEventID, sandboxed)
	if err != nil && ctx.Err() == nil {
		// Once the checkpoint itself is over nothing is lost: it saves no summary, so the messages
		// stay in the window for the next one.
		err = fmt.Errorf("%w: %w", errMemoriesNotStored, err)
	}
	return a.fileFactsUnderPages(ctx, userID, chatID, activePersonalityID, sandboxed, stored), err
}

// errMemoriesNotStored is a checkpoint that lost memories it had extracted: the conversation they
// came from leaves the window, so a later checkpoint does not extract them again.
var errMemoriesNotStored = errors.New("some extracted memories were not stored")

// refreshStoredCandidates brings the stored candidates up to date with the database and drops those
// that are no longer active. They were loaded when the turn's context was built, or replayed from
// earlier turns, and a memory may have been archived, edited or folded since: by this turn's tools,
// the extraction loop, another chat or the user. Folding a new fact into an archived memory would
// lose it, and working from old text would undo the edit. If the read fails they are used as loaded.
func (a *Agent) refreshStoredCandidates(ctx context.Context, userID uuid.UUID, candidates []memoryMergeCandidate) []memoryMergeCandidate {
	var ids []uuid.UUID
	for _, c := range candidates {
		if c.MemoryID != nil {
			ids = append(ids, *c.MemoryID)
		}
	}
	if len(ids) == 0 || a.ds == nil {
		return candidates
	}
	current, err := a.ds.ActiveMemories(ctx, userID, ids)
	if err != nil {
		a.logger.Warn("could not re-read the loaded memories before merging; using them as loaded", zap.Error(err))
		return candidates
	}
	out := make([]memoryMergeCandidate, 0, len(candidates))
	for _, c := range candidates {
		if c.MemoryID != nil {
			mem := current[*c.MemoryID]
			if mem == nil || normalizeMemoryScope(mem.Scope) == "" {
				continue
			}
			c.Content = strings.TrimSpace(mem.Content)
			c.Scope = normalizeMemoryScope(mem.Scope)
			c.Starred = mem.Starred
			c.Confidence = models.MemoryConfidenceFromFloat(mem.Confidence)
		}
		out = append(out, c)
	}
	return out
}

// sandboxedCompactionLiveMemories narrows a sandboxed chat's loaded memories to the ones this chat
// created: the owner's and other chats' memories cannot be folded, rewritten or retired from here.
// The input is not mutated.
func sandboxedCompactionLiveMemories(chatID uuid.UUID, live []*models.Memory) []*models.Memory {
	own := make([]*models.Memory, 0, len(live))
	for _, mem := range live {
		if mem != nil && chatID != uuid.Nil && mem.ChatID == chatID {
			own = append(own, mem)
		}
	}
	return own
}

// mergeOptions are the datastore options for a link group: a sandboxed chat's is confined to
// memories that chat created (datastore.WithChatMemoriesOnly).
func mergeOptions(sandboxed bool) []datastore.MergeGroupOption {
	if sandboxed {
		return []datastore.MergeGroupOption{datastore.WithChatMemoriesOnly()}
	}
	return nil
}

// foldMemberOptions is mergeOptions plus the new members' combined origin. A group with no new
// member passes no origin, leaving the stored members' origins to decide the survivor's.
func foldMemberOptions(fold memoryFoldPlan, sandboxed bool) []datastore.MergeGroupOption {
	opts := mergeOptions(sandboxed)
	if fold.NewOrigin != nil {
		opts = append(opts, datastore.WithNewMemberOrigin(*fold.NewOrigin))
	}
	return opts
}

// applyMemoryCompactionPlan embeds where needed and writes fold/link plans to the datastore.
// Decision logic (no-op guards, survivor selection, link eligibility) lives in planMemoryCompaction.
// Plans treat Group as immutable — do not mutate fold.Group / link.Group before persistence.
// It returns the facts stored as new memories; one folded into a memory already stored is not new.
// A group that fails does not stop the others; the error joins the failures that lost a new fact.
func (a *Agent) applyMemoryCompactionPlan(
	ctx context.Context,
	userID, chatID, activePersonalityID uuid.UUID,
	plan memoryCompactionPlan,
	compactionEventID *uuid.UUID,
	sandboxed bool,
) ([]storedFact, error) {
	var stored []storedFact
	var lost []error
	folds := slices.Clone(plan.Folds)
	for i := 0; i < len(folds); i++ {
		fold := folds[i]
		var embedding []float32
		var rewriteErr error // why the survivor keeps its wording although the fold would change it
		if fold.NeedsEmbedding {
			vec, err := a.memoryTool.CreateEmbedding(ctx, fold.Group.CanonicalContent)
			switch {
			case err != nil && fold.SurvivorID == nil:
				a.logger.Error("failed to create embedding for merged memory group", zap.Error(err))
				lost = append(lost, err)
				continue
			case err != nil:
				// A survivor fold still consolidates without the embedding; it just keeps the
				// survivor's wording, since content and embedding must change together.
				a.logger.Warn("failed to embed canonical content; folding without rewriting the survivor", zap.Error(err))
				rewriteErr = err
			default:
				embedding = vec
			}
		}
		// PersistMemoryMergeGroup: folds into an existing survivor emit fold_live merge events (and
		// adopt the canonical phrasing when embedding is set and the survivor is not starred);
		// new-only groups (no survivor) create the row and attach it to compaction.created_memories
		// with no merge event — collapsing brand-new extractions does not change existing agent state.
		mem, err := a.ds.PersistMemoryMergeGroup(
			ctx,
			userID,
			chatID,
			fold.Group,
			fold.DuplicatesFolded,
			fold.SurvivorID,
			fold.AbsorbIDs,
			embedding,
			activePersonalityID,
			fold.SourceMembers,
			compactionEventID,
			foldMemberOptions(fold, sandboxed)...,
		)
		if errors.Is(err, datastore.ErrMemoryNotFound) && len(fold.NewMembersAlone) > 0 {
			// The survivor was archived after refreshStoredCandidates read it.
			a.logger.Info("memory to fold into is gone; storing the new ones on their own")
			folds = append(folds, fold.NewMembersAlone...)
			continue
		}
		if err != nil {
			a.logger.Error("failed to persist memory merge group", zap.Error(err))
			if fold.NewOrigin != nil {
				lost = append(lost, err)
			}
			continue
		}
		if rewriteErr != nil && fold.NewOrigin != nil {
			// The survivor's old wording doesn't say what the new members add.
			lost = append(lost, rewriteErr)
		}
		if fold.SurvivorID == nil && mem != nil {
			fact := storedFact{content: fold.Group.CanonicalContent, scope: fold.Group.Scope, about: fold.NewAbout, merged: fold.NewAboutFacts, memoryID: mem.ID}
			if fold.NewOrigin != nil {
				fact.origin = *fold.NewOrigin
			}
			stored = append(stored, fact)
		}
	}

	for _, link := range plan.Links {
		newMembers := make([]datastore.LinkGroupNewMember, 0, len(link.NewMembers))
		var facts []storedFact
		for _, member := range link.NewMembers {
			vec, err := a.memoryTool.CreateEmbedding(ctx, member.Content)
			if err != nil {
				a.logger.Error("failed to embed link-group member", zap.Error(err))
				lost = append(lost, err)
				continue
			}
			newMembers = append(newMembers, datastore.LinkGroupNewMember{
				Content:    member.Content,
				Confidence: member.Confidence,
				Embedding:  vec,
				Origin:     member.Origin,
			})
			facts = append(facts, storedFact{content: member.Content, scope: link.Scope, about: member.About, origin: member.Origin})
		}
		if len(newMembers) == 0 && len(link.ExistingIDs) < 2 {
			continue
		}
		// A new member left without a partner is stored too, as an ordinary memory.
		if _, err := a.ds.PersistMemoryLinkGroup(
			ctx,
			userID,
			chatID,
			link.Scope,
			link.Group.CanonicalContent,
			link.ExistingIDs,
			newMembers,
			link.SourceMembers,
			compactionEventID,
			activePersonalityID,
			mergeOptions(sandboxed)...,
		); err != nil {
			a.logger.Error("failed to persist memory link group", zap.Error(err))
			if len(newMembers) > 0 {
				lost = append(lost, err)
			}
			continue
		}
		stored = append(stored, facts...)
	}
	return stored, errors.Join(lost...)
}
