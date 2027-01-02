package agent

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/openai/openai-go/v3/responses"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/memoryutil"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// This file exposes the background prompts' requests to offline tooling (cmd/prompt-evals and
// cmd/summarizer-eval), so an eval measures exactly the request the live code sends rather than a
// copy of it. Each function calls the builder the live call site calls (build…Request). Nothing in the
// server calls it.
//
// The checkpoint requests continue a conversation. On OpenAI's own Responses API a live checkpoint
// continues the stored response (PreviousResponseID); an eval has none, so it sends the same
// conversation in place of the stored one, and everything else in the call as the chained path has
// it (EvalConversation.Chained). Otherwise it builds what the context-rebuild path sends.

// The live context builder's defaults for what a checkpoint turn replays, so the eval slices
// history the same way and follows any change to them.
const (
	SummaryEvalHistoryPageSize    = defaultHistoryPageSize
	SummaryEvalCarryOverMaxTurns  = carryOverMaxTurns
	SummaryEvalCarryOverMaxTokens = carryOverMaxTokens
)

// CheckpointSummaryInstructions is What Iff's own checkpoint summary prompt: the one a chat's
// summary is written with when no per-chat override is installed.
func CheckpointSummaryInstructions() string {
	return checkpointConversationSummaryInstructions
}

// EvalTurn is one message of an eval conversation. Role is "user", "assistant" or "tool"; a tool
// turn is a carried-forward tool result, the way a live turn sees earlier tool output.
type EvalTurn struct {
	Role string
	Text string
	// SentAt, when set, stamps a user turn with its time ([sys:…], in UTC), as live history does.
	SentAt time.Time
}

// EvalConversation is the state of a chat a background call works from.
type EvalConversation struct {
	// PersonalityPrompt is the chat's own system prompt, appended to the base prompt.
	PersonalityPrompt string
	// ExistingSummary is the summary the previous checkpoint wrote; "" for a chat's first.
	ExistingSummary string
	// Scratchpad is the scratchpad the turn carried.
	Scratchpad string
	// CarryOver is the few turns from before the previous checkpoint a live turn replays.
	CarryOver []EvalTurn
	// History is the conversation since the previous checkpoint, oldest first. Its last assistant
	// turn is the reply that triggered the checkpoint.
	History []EvalTurn
	// Memories are the stored memories the turn loaded; Now dates their ages.
	Memories []*models.Memory
	Now      time.Time
	// Chained builds the scratchpad and extraction calls as the chained path sends them.
	Chained bool
}

// SummaryEvalInput is the state of a chat at one checkpoint.
type SummaryEvalInput struct {
	// Instructions is the summary prompt under test; "" is CheckpointSummaryInstructions.
	Instructions string
	EvalConversation
}

// NewCheckpointSummaryEvalRequest builds the request a checkpoint on the context-rebuild path
// (runCheckpointClaude) sends for in: the same context layout buildHistoryContext produces (base
// and personality prompt, the existing summary, the scratchpad, carry-over, then history), the
// just-completed reply appended, and the same update prompt and limits.
func NewCheckpointSummaryEvalRequest(in SummaryEvalInput) (provider.UtilityRequest, error) {
	mc, reply := in.modelContext()
	return buildCheckpointSummaryRequest(uuid.Nil, in.Instructions, in.ExistingSummary, checkpointSummarySource{
		ModelContext:   mc,
		AssistantReply: reply,
	})
}

// modelContext is the inference context the last turn ran on, and the reply it got.
func (in EvalConversation) modelContext() (mc *provider.ModelContext, reply string) {
	mc = &provider.ModelContext{}
	mc.Append(provider.SegmentKindSystemPrompt, provider.RoleDeveloper, joinSystemPrompt(baseSystemPrompt, in.PersonalityPrompt), true)
	if in.ExistingSummary != "" {
		mc.Append(provider.SegmentKindCheckpointSummary, provider.RoleDeveloper, in.ExistingSummary, true)
	}
	if in.Scratchpad != "" {
		mc.Append(provider.SegmentKindScratchpad, provider.RoleDeveloper, in.Scratchpad, true)
	}

	history := in.History
	if n := len(history); n > 0 && history[n-1].Role == "assistant" {
		reply = history[n-1].Text
		history = history[:n-1]
	}
	// With memories loaded, the turn's own message comes after them, as a live turn's does.
	var current []EvalTurn
	if n := len(history); n > 0 && len(in.Memories) > 0 && history[n-1].Role == "user" {
		history, current = history[:n-1], history[n-1:]
	}
	var toolResults []string
	for _, t := range in.CarryOver {
		appendEvalTurn(mc, t, &toolResults)
	}
	for _, t := range history {
		appendEvalTurn(mc, t, &toolResults)
	}
	// A live turn appends carried-forward tool results after the history turns.
	appendPersistedToolResults(mc, toolResults)
	appendMergedAdditionalContext(mc, mergeAdditionalContextItems(nil, nil, nil, in.memoryLines(), "", in.Memories, nil))
	for _, t := range current {
		appendEvalTurn(mc, t, nil)
	}
	return mc, reply
}

// memoryLines are the loaded memories as the turn's context shows them.
func (in EvalConversation) memoryLines() []string {
	if len(in.Memories) == 0 {
		return nil
	}
	lines := []string{memoryStalenessNote}
	for _, m := range in.Memories {
		lines = append(lines, memoryutil.FormatMemoryForContextAt(m, in.Now))
	}
	return lines
}

func appendEvalTurn(mc *provider.ModelContext, t EvalTurn, toolResults *[]string) {
	text := strings.TrimSpace(t.Text)
	if text == "" {
		return
	}
	switch t.Role {
	case "user":
		mc.AppendHistoryTurn(provider.RoleUser, formatUserMessageWithTime(t.SentAt, "UTC", text), nil, true)
	case "assistant":
		mc.AppendHistoryTurn(provider.RoleAssistant, text, nil, true)
	case "tool":
		*toolResults = append(*toolResults, text)
	}
}

// ScratchpadEvalInput is a checkpoint's scratchpad rewrite.
type ScratchpadEvalInput struct {
	EvalConversation
	// Stored is the saved scratchpad when notes were appended to it during the turn; "" when it is
	// still the one the conversation carried.
	Stored string
}

// NewScratchpadUpdateEvalRequest is the scratchpad rewrite call; with no scratchpad it asks for the
// first one.
func NewScratchpadUpdateEvalRequest(in ScratchpadEvalInput) (provider.UtilityRequest, error) {
	if in.Chained && strings.TrimSpace(in.PersonalityPrompt) == "" {
		return provider.UtilityRequest{}, errChainedEvalPersonality
	}
	archival, prompt := in.scratchpadStep()
	return buildScratchpadUpdateRequest(uuid.Nil, in.continuing(archival, chainedScratchpadHistory()), prompt), nil
}

// errChainedEvalPersonality: the chained calls send the personality prompt as their instructions, so
// a request without one would fall back to the conversation's system prompt, which live calls don't.
var errChainedEvalPersonality = errors.New("a chained eval conversation needs a personality prompt")

func (in ScratchpadEvalInput) scratchpadStep() (archival *provider.ModelContext, prompt string) {
	stored := in.Stored
	if stored == "" {
		stored = in.Scratchpad
	}
	archival = checkpointArchivalContext(in.modelContext())
	prompt = withLatestScratchpad(buildUpdateScratchpadPrompt(&models.Personality{Scratchpad: stored}, ""), stored, in.Scratchpad)
	return archival, prompt
}

// continuing is a call's conversation part over mc: the rebuilt context alone, or on the chained path
// the conversation with the personality as instructions and the call's developer history.
func (in EvalConversation) continuing(mc *provider.ModelContext, chainedHistory []provider.UtilityMessage) provider.UtilityRequest {
	req := provider.UtilityRequest{Role: provider.UtilityRoleMemory, Context: mc}
	if in.Chained {
		req.Instructions = in.PersonalityPrompt
		req.History = chainedHistory
	}
	return req
}

// NewScratchpadSummarizeEvalRequest is the call that compresses an overlong scratchpad.
func NewScratchpadSummarizeEvalRequest(scratchpad string) provider.UtilityRequest {
	return buildScratchpadSummarizeRequest(uuid.Nil, scratchpad)
}

// ExtractionEvalInput is a checkpoint's memory extraction, which runs after the scratchpad rewrite.
type ExtractionEvalInput struct {
	ScratchpadEvalInput
	// NewScratchpad is the rewrite the extraction compares with the old scratchpad.
	NewScratchpad string
	// RelayPlatform names the service a relay thread is relayed from ("Discord"); "" is an
	// ordinary chat.
	RelayPlatform string
	// Sandboxed is a chat walled off from the account.
	Sandboxed bool
}

func (in ExtractionEvalInput) build() (*chatContext, provider.UtilityRequest, error) {
	if in.Chained && strings.TrimSpace(in.PersonalityPrompt) == "" {
		return nil, provider.UtilityRequest{}, errChainedEvalPersonality
	}
	chat := &models.Chat{SystemPrompt: in.PersonalityPrompt, Scratchpad: in.Scratchpad}
	if in.Sandboxed {
		chat.ContextScope = models.ContextScopeSandbox
	}
	chatCtx := &chatContext{chat: chat, memories: in.memoryLines(), liveMemories: in.Memories, relayPlatform: in.RelayPlatform}
	if in.RelayPlatform != "" {
		chatCtx.memoryProvenance = models.MemoryProvenanceExternal
		chatCtx.memoryPlatform = models.SoleRelayPlatform([]string{in.RelayPlatform})
	}

	// What the scratchpad step leaves behind: its ask, then the new scratchpad.
	mc, prompt := in.scratchpadStep()
	if in.Chained {
		mc.Append(provider.SegmentKindDeveloperContext, provider.RoleDeveloper, scratchpadUpdateDeveloperMessage, false)
		mc.Append(provider.SegmentKindUserMessage, provider.RoleUser, prompt, false)
		mc.Append(provider.SegmentKindHistoryTurn, provider.RoleAssistant, in.NewScratchpad, false)
	} else {
		mc.Append(provider.SegmentKindUserMessage, provider.RoleUser, prompt, false)
		mc.Append(provider.SegmentKindScratchpad, provider.RoleDeveloper, in.NewScratchpad, false)
	}
	return chatCtx, in.continuing(mc, nil), nil
}

// NewMemoryExtractionEvalRequest is the one-shot memory extraction call.
func NewMemoryExtractionEvalRequest(in ExtractionEvalInput) (provider.UtilityRequest, error) {
	chatCtx, conversation, err := in.build()
	if err != nil {
		return provider.UtilityRequest{}, err
	}
	return buildMemoryExtractionRequest(uuid.Nil, conversation, memoryWritePromptText(), chatCtx), nil
}

// NewExtractionLoopEvalRequest is the extraction loop's first call and the tools it offers. The
// loop makes at most ExtractionLoopEvalMaxRounds calls.
func NewExtractionLoopEvalRequest(in ExtractionEvalInput) (provider.UtilityRequest, []tools.FunctionToolSpec, error) {
	chatCtx, conversation, err := in.build()
	if err != nil {
		return provider.UtilityRequest{}, nil, err
	}
	a := &Agent{}
	prompt := a.extractionLoopPrompt(context.Background(), chatCtx.chat)
	return buildExtractionLoopRequest(uuid.Nil, conversation, prompt, chatCtx, in.Now), a.newExtractionToolbox(chatCtx).specs(), nil
}

// ExtractionLoopEvalMaxRounds is the live loop's round cap.
const ExtractionLoopEvalMaxRounds = maxExtractionRounds

// UtilityToolEvalParams renders a tool-using utility call for the Responses API, as the live loop's
// adapter does.
func UtilityToolEvalParams(model string, req provider.UtilityRequest, specs []tools.FunctionToolSpec) responses.ResponseNewParams {
	return utilityResponsesToolParams(model, req, specs)
}

// NewMemoryQueryEvalRequest is the memory query a standard turn starts with.
func NewMemoryQueryEvalRequest(userMessage string) provider.UtilityRequest {
	return buildMemoryQueryRequest(uuid.Nil, MemoryQueryPrompt, userMessage)
}

// NewRetrievalPlanEvalRequest is the retrieval plan an extended-depth turn starts with.
func NewRetrievalPlanEvalRequest(userMessage string) provider.UtilityRequest {
	return buildRetrievalPlanRequest(uuid.Nil, userMessage)
}

// MergeEvalCandidate is one memory the merge pass judges.
type MergeEvalCandidate struct {
	Content string
	Scope   string
	// ID is the stored memory's; uuid.Nil marks a freshly extracted one.
	ID uuid.UUID
}

// NewMemoryMergeEvalRequest is the merge grouping call, judged as the personality with the given
// system prompt ("" for none).
func NewMemoryMergeEvalRequest(personalityPrompt string, candidates []MergeEvalCandidate) provider.UtilityRequest {
	in := make([]memoryMergeCandidate, len(candidates))
	for i, c := range candidates {
		in[i] = memoryMergeCandidate{Content: c.Content, Scope: normalizeMemoryScope(c.Scope), IsNew: c.ID == uuid.Nil}
		if c.ID != uuid.Nil {
			id := c.ID
			in[i].MemoryID = &id
		}
	}
	return buildMemoryMergeRequest(uuid.Nil, personalityPrompt, in)
}

// NewChatNameEvalRequest is the call that names a chat.
func NewChatNameEvalRequest(userMessage string) provider.UtilityRequest {
	return buildChatNameRequest(userMessage)
}

// NewRecallDistillEvalRequest is the call that answers a question from retrieved material.
func NewRecallDistillEvalRequest(question, material string) provider.UtilityRequest {
	return buildRecallDistillRequest(question, material)
}

// NewExpressionPickEvalRequest is the call that picks the portrait for the conversation's last reply.
func NewExpressionPickEvalRequest(in EvalConversation, slots []models.PersonalityExpression) provider.UtilityRequest {
	mc, reply := in.modelContext()
	return buildExpressionPickRequest(uuid.Nil, mc, slots, "", reply)
}

// evalTranscript is an imported thread's transcript.
func evalTranscript(turns []EvalTurn) string {
	msgs := make([]models.ChatMessage, 0, len(turns))
	for _, t := range turns {
		origin := models.MessageOriginUser
		if t.Role == "assistant" {
			origin = models.MessageOriginAssistant
		}
		msgs = append(msgs, models.ChatMessage{Origin: origin, Message: t.Text, SentAt: t.SentAt})
	}
	return buildTranscript(msgs, "UTC")
}

// NewRehydrationChunkEvalRequest is the call that summarizes one section of a long imported thread.
func NewRehydrationChunkEvalRequest(turns []EvalTurn) provider.UtilityRequest {
	return buildSummarizeTextRequest(uuid.Nil, rehydrationChunkInstructions, evalTranscript(turns), rehydrationChunkMaxTokens)
}

// NewImportMemoryEvalRequest is the call that mines memories from an imported thread.
func NewImportMemoryEvalRequest(turns []EvalTurn) provider.UtilityRequest {
	return buildImportMemoryRequest(uuid.Nil, evalTranscript(turns))
}
