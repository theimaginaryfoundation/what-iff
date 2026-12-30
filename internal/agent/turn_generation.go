package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// generateAssistantForMessage runs the provider dispatch and, on success, captures the
// per-turn Context X-ray (segment/token breakdown) onto the assistant message. The
// dispatch itself lives in dispatchAssistantGeneration so this wrapper is the single place
// every provider path funnels through for that capture.
func (a *Agent) generateAssistantForMessage(ctx context.Context, userID uuid.UUID, chatJob *models.Job, chatMessage *models.ChatMessage, chatCtx *chatContext, modelContext *provider.ModelContext) (*models.ChatMessage, *provider.GenerateResponse, error) {
	start := time.Now()
	defer func() {
		a.recordTurnStage(ctx, turnStageInference, time.Since(start))
	}()

	if chatCtx.turnSettings.Advanced() && modelContext != nil {
		// Advanced turns are told how the loop works (ADR 0x026). Added to the turn's own context so
		// the Context X-ray shows it.
		modelContext.InsertBeforeLastUserMessage(provider.SegmentKindDeveloperContext, provider.RoleDeveloper, advancedLoopInstructions(chatCtx.toolAllowedThisTurn(tools.UpdatePlanToolSpec.Name)), false)
		if open, reason := a.previousRunOpenPlan(ctx, userID, chatMessage.ChatID); len(open) > 0 {
			modelContext.InsertBeforeLastUserMessage(provider.SegmentKindHistoryTurn, provider.RoleUser, openPlanContext(open, reason), false)
		}
	}
	a.recordModelContextSegmentEstimates(ctx, modelContext)

	// A chat that reads replies aloud as they arrive gets the reply's track now, so the
	// client watching the turn can claim it and hear the reply as it streams (ADR 0x052 §8).
	live := a.beginTurnSpeech(ctx, userID, chatJob, chatCtx)
	ctx = withLiveSpeech(ctx, live)
	if live != nil {
		defer func() {
			// A panic is recovered further up; the speaker still has to hear the turn is over,
			// or it waits for it as long as the process lives.
			if r := recover(); r != nil {
				live.end(context.WithoutCancel(ctx), nil)
				panic(r)
			}
		}()
	}

	agentMessage, result, err := a.dispatchAssistantGeneration(ctx, userID, chatJob, chatMessage, chatCtx, modelContext)
	if err == nil && agentMessage != nil {
		a.persistContextBreakdown(ctx, userID, agentMessage, chatCtx, modelContext, result)
	}
	if err != nil {
		live.end(ctx, nil)
	} else {
		live.end(ctx, agentMessage)
	}
	return agentMessage, result, err
}

// dispatchAssistantGeneration routes a turn to the correct provider path (mock, local,
// image ritual, or a real vendor). See generateAssistantForMessage for the surrounding
// telemetry and context-breakdown capture.
func (a *Agent) dispatchAssistantGeneration(ctx context.Context, userID uuid.UUID, chatJob *models.Job, chatMessage *models.ChatMessage, chatCtx *chatContext, modelContext *provider.ModelContext) (*models.ChatMessage, *provider.GenerateResponse, error) {
	// Branch: mock mode serves every turn in-process, so it never makes a
	// provider network call.
	if a.mockLLM {
		return a.generateAssistantForMessageMock(ctx, userID, chatJob, chatMessage, chatCtx, modelContext)
	}
	// Branch: local mode routes every turn to the real local model server
	// (ignoring the chat's chosen vendor model, since only one local model is
	// configured), same placement rationale as mock mode above.
	if a.localLLM {
		return a.generateAssistantForMessageLocal(ctx, userID, chatJob, chatMessage, chatCtx, modelContext)
	}
	// A provider connection's model goes by the API its connection speaks, never by
	// its provider name (ADR 0x027).
	if chatCtx.connection != nil {
		if chatCtx.connection.Flavor == ConnectionFlavorAnthropic {
			return a.generateAssistantForMessageClaude(ctx, userID, chatJob, chatMessage, chatCtx, modelContext)
		}
		return a.generateAssistantForMessageOpenAIChatCompletions(ctx, userID, chatJob, chatMessage, chatCtx, modelContext)
	}
	if models.IsGeminiModel(chatCtx.modelProvider, chatCtx.model) {
		return a.generateAssistantForMessageGemini(ctx, userID, chatJob, chatMessage, chatCtx, modelContext)
	}
	if models.UsesOpenAIChatCompletionsAPI(chatCtx.modelProvider, chatCtx.model) {
		return a.generateAssistantForMessageOpenAIChatCompletions(ctx, userID, chatJob, chatMessage, chatCtx, modelContext)
	}
	if models.UsesAnthropicMessagesAPI(chatCtx.modelProvider, chatCtx.model) {
		return a.generateAssistantForMessageClaude(ctx, userID, chatJob, chatMessage, chatCtx, modelContext)
	}
	return a.generateAssistantForMessageOpenAI(ctx, userID, chatJob, chatMessage, chatCtx, modelContext)
}

// generationOptions parameterizes runGeneration over the small ways the five
// generateAssistantForMessage* paths differ: the label used in error/save
// messages, an optional provider-specific tool-call merge (vendor-native web search
// results; unset when first-party web search is configured), and an optional post-save step (OpenAI's attachment persistence).
type generationOptions struct {
	provider       string
	mergeToolCalls func(toolCalls []*models.ToolCall) []*models.ToolCall
	// vendorWebSearches, when set, counts the turn's provider-native web searches across every
	// adapter it built (an Advanced run's compaction replaces the adapter); nil reads the final
	// adapter's count.
	vendorWebSearches func() int
	afterSave         func(ctx context.Context, agentMessage *models.ChatMessage)
	// rebuild builds a fresh adapter for the turn from a ModelContext, and modelContext is the
	// turn's original one: the Advanced loop compacts a long run by starting again from it
	// (ADR 0x026). Nil rebuild disables compaction.
	rebuild      func(mc *provider.ModelContext) (provider.AgentAdapter, error)
	modelContext *provider.ModelContext
}

// runGeneration drives an already-configured AgentAdapter through the shared
// draft-buffer → handleAgentLoop → tool-call merge → saveAgentResponse
// pipeline used by every assistant-generation path — OpenAI, Claude, Gemini,
// the OpenAI-compatible Chat Completions providers, and the mock adapter.
// Centralizing it here means the real and mock paths cannot drift on the
// invariants that matter (final text equals concatenated deltas, tool-call
// persistence, draft/final reconciliation, save shape): callers differ only
// in how their AgentAdapter and generationOptions are constructed.
func (a *Agent) runGeneration(ctx context.Context, userID uuid.UUID, chatJob *models.Job, chatMessage *models.ChatMessage, chatCtx *chatContext, adapter provider.AgentAdapter, opts generationOptions) (*models.ChatMessage, *provider.GenerateResponse, error) {
	if chatCtx.turnSettings.Advanced() {
		if _, ok := adapter.(provider.Continuer); ok {
			return a.runAdvancedGeneration(ctx, userID, chatJob, chatMessage, chatCtx, adapter, opts)
		}
		a.logger.Warn("adapter cannot run the Advanced loop; running the Standard loop",
			zap.String("provider", opts.provider), zap.String("model", chatCtx.model))
	}
	draftBuffer := newJobDraftDeltaBuffer(a.lifecycleCtx, a.ds, a.logger, chatJob, jobDraftDeltaFlushMinChars, jobDraftDeltaFlushMaxWait)
	liveSpeechFrom(ctx).attach(draftBuffer)
	adapter.SetTextDeltaHandler(draftBuffer.HandleDelta)
	defer draftBuffer.Flush()
	// Stream reasoning live too, so always-on reasoning models (GLM, MiMo) show
	// something while they think instead of a bare typing indicator.
	flushReasoning := func() {}
	if streamer, ok := adapter.(provider.ReasoningStreamer); ok {
		reasoningBuffer := newJobDraftReasoningBuffer(a.lifecycleCtx, a.ds, a.logger, chatJob, jobDraftDeltaFlushMinChars, jobDraftDeltaFlushMaxWait)
		streamer.SetReasoningStream(provider.ReasoningStream{
			OnDelta: reasoningBuffer.HandleDelta,
			OnReset: reasoningBuffer.ResetReasoning,
		})
		defer reasoningBuffer.Flush()
		flushReasoning = reasoningBuffer.Flush
		// Buffers flush on the next delta, not on a timer, so the reasoning tail would
		// otherwise sit unpersisted once the model switches to its reply. Flushing it on
		// each text delta is free when nothing is pending.
		adapter.SetTextDeltaHandler(func(delta string) {
			reasoningBuffer.Flush()
			draftBuffer.HandleDelta(delta)
		})
	}
	// Before each tool runs, persist whatever reasoning and reply text is still buffered so it
	// reaches the client ahead of the tool row, and start the next round's text on a new paragraph.
	chatCtx.toolProgress = a.newChatToolProgress(chatJob, func() {
		flushReasoning()
		draftBuffer.Flush()
		draftBuffer.MarkRoundBoundary()
	})
	chatCtx.toolProgress.Seed(chatCtx.memoryProgress.Entries())
	if progress := chatCtx.toolProgress; progress != nil {
		defer progress.Close()
	}

	result, toolCalls, generatedAttachments, err := a.handleAgentLoop(ctx, chatCtx, adapter)
	// Every call the loop made, for metering (cached and output tokens included), also when the
	// turn then fails: the calls were made.
	if rep, ok := adapter.(provider.UsageReporter); ok {
		chatCtx.setCalls(rep.CallUsage())
	}
	if err != nil {
		a.countTurnWebSearches(chatCtx, adapter, opts, toolCalls)
		text, roundStart, _ := draftBuffer.liveText()
		chatCtx.textBeforeCall = text[:roundStart]
		return nil, nil, fmt.Errorf("%s agent loop failed: %w", opts.provider, err)
	}
	if result == nil {
		return nil, nil, fmt.Errorf("%s agent loop returned nil response with no error", opts.provider)
	}
	if streamed, finalStart := draftBuffer.streamed(); streamed != "" {
		result.Text = streamed
		result.FinalRoundStart = finalStart
	}
	result.PreambleCommentary = result.PreambleCommentary && result.FinalRoundStart > 0
	return a.finishGeneration(ctx, userID, chatMessage, chatCtx, adapter, opts, result, toolCalls, generatedAttachments)
}

// finishGeneration is runGeneration after the loop, shared with the Advanced loop: web-search
// accounting, tool-call merge and metrics, the empty-turn guard, and the save.
func (a *Agent) finishGeneration(ctx context.Context, userID uuid.UUID, chatMessage *models.ChatMessage, chatCtx *chatContext, adapter provider.AgentAdapter, opts generationOptions, result *provider.GenerateResponse, toolCalls []*models.ToolCall, generatedAttachments []*models.FileAttachment) (*models.ChatMessage, *provider.GenerateResponse, error) {
	a.countTurnWebSearches(chatCtx, adapter, opts, toolCalls)

	if opts.mergeToolCalls != nil {
		toolCalls = opts.mergeToolCalls(toolCalls)
	}
	toolCalls = append(memoryToolCallsForChatContext(chatCtx), toolCalls...)
	a.recordToolCalls(ctx, toolCalls)

	// Checked after tool-call metrics and the web-search count: the work in this turn
	// really happened and the provider will bill for it, so it stays counted even though
	// the turn is about to fail. Only the blank assistant row is prevented.
	if err := a.assertTurnAnswered(opts.provider, chatCtx, result, toolCalls, generatedAttachments); err != nil {
		return nil, nil, err
	}

	if err := a.moderateReply(ctx, userID, chatMessage, chatCtx, result.Text); err != nil {
		return nil, nil, err
	}

	personalityName := a.resolvePersonalityName(ctx, userID, chatCtx.chat.PersonalityID)
	moodID := activeMoodID(chatCtx.activeMood)
	agentMessage, err := a.saveAgentResponse(ctx, userID, chatMessage.ChatID, result, toolCalls, generatedAttachments, chatCtx.model, personalityName, moodID, chatCtx.agentRun, chatCtx.memorySaveOff)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to save %s agent response: %w", opts.provider, err)
	}
	a.settleTurnReply(ctx, userID, chatCtx, chatMessage, agentMessage.ID)

	if opts.afterSave != nil {
		// The reply is in the thread: a Stop from here on must not cost it its files (saveTurnFiles).
		filesCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), turnFilesTimeout)
		defer cancel()
		opts.afterSave(filesCtx, agentMessage)
	}

	return agentMessage, result, nil
}

// generateAssistantForMessageMock mirrors the real provider paths but drives a
// per-request MockAdapter through the same shared runGeneration pipeline, so
// mock mode exercises the code real chat runs (streamed-text reconciliation,
// tool-call recording, personality/mood, save).
func (a *Agent) generateAssistantForMessageMock(ctx context.Context, userID uuid.UUID, chatJob *models.Job, chatMessage *models.ChatMessage, chatCtx *chatContext, modelContext *provider.ModelContext) (*models.ChatMessage, *provider.GenerateResponse, error) {
	a.prepareMockTurnTools(ctx, chatCtx, userID, chatMessage)

	build := func(*provider.ModelContext) (provider.AgentAdapter, error) {
		return provider.NewMockAdapter(provider.MockAdapterConfig{
			Mode:           a.mockLLMMode,
			EchoText:       chatMessage.Message,
			FixedResponses: a.mockFixedResponses,
			ChunkDelay:     a.mockStreamDelay,
		}), nil
	}
	adapter, _ := build(modelContext)
	return a.runGeneration(ctx, userID, chatJob, chatMessage, chatCtx, adapter, generationOptions{provider: "mock", rebuild: build, modelContext: modelContext})
}

// prepareMockTurnTools records the mock turn's offered tools. The mock adapter offers no tools to a
// model, but it records the same tool set the real paths do, so a scripted tool call is gated
// exactly like a real model's. That set includes the turn-only tools and the chat's MCP connectors
// (see below); a chat with none attached discovers nothing, so mock e2e stays hermetic.
func (a *Agent) prepareMockTurnTools(ctx context.Context, chatCtx *chatContext, userID uuid.UUID, chatMessage *models.ChatMessage) {
	policy := a.buildTurnToolPolicy(ctx, chatCtx, userID, chatMessage)
	offered := policy.offeredAgentToolNames()
	// Turn-only tools (update_plan, ask_user) and MCP tools are offered too, so the mock's echo
	// directives can drive them locally (provider/mock_directives.go).
	for _, spec := range policy.restrictToAllowlist(turnOnlyToolSpecs(chatCtx)) {
		offered[spec.Name] = struct{}{}
	}
	if policy.offersMCP() {
		for _, spec := range policy.restrictToAllowlist(a.prepareTurnMCPToolSpecs(ctx, chatCtx, userID, chatMessage.ChatID, policy.ritualIDs)) {
			offered[spec.Name] = struct{}{}
		}
	}
	chatCtx.setOfferedTools(offered)
	a.prepareTurnLoadableTools(ctx, chatCtx, offered)
}

// providerNotConfiguredError is a model whose provider has no client on this deployment, which
// adding the provider's key fixes; any other failure to pick a client is a routing bug.
type providerNotConfiguredError struct{ msg string }

func (e *providerNotConfiguredError) Error() string { return e.msg }

// providerNotConfigured formats a providerNotConfiguredError.
func providerNotConfigured(format string, args ...any) error {
	return &providerNotConfiguredError{msg: fmt.Sprintf(format, args...)}
}

// assertTurnAnswered is the check every provider path runs before saving a reply: it must have
// produced output (assertGenerationProducedOutput), unless it opened an MCP App view (ADR 0x042).
// A server that shows the person a form tells the model to wait silently, and failing that turn
// would throw the form away. No response at all is a failure either way.
func (a *Agent) assertTurnAnswered(providerName string, chatCtx *chatContext, result *provider.GenerateResponse, toolCalls []*models.ToolCall, generatedAttachments []*models.FileAttachment) error {
	if result != nil && openedMCPApp(toolCalls) {
		return nil
	}
	return a.assertGenerationProducedOutput(providerName, chatCtx, result, generatedAttachments)
}

// assertGenerationProducedOutput rejects a turn that completed without producing
// anything to show the user.
//
// A model call can return cleanly — no transport error, no API error, a well-formed
// response object — and still carry no assistant text: a stream that closes after
// message_start without emitting content blocks, a response truncated before any text
// was written, or content in a block shape the provider extractor does not recognise.
// Persisting that as an ordinary assistant message produces a turn that *looks* answered
// while being empty, which is strictly worse than a visible failure: the user sees
// nothing and no error, retry state is never offered, and the blank row is then dropped
// from history reconstruction on the next turn (AppendHistoryTurn skips empty content),
// so the fault leaves no trace in the rebuilt context either.
//
// Returning an error here routes the turn through the normal failure path, which marks
// the job failed and sets last_error_message on the user's message.
//
// Attachment-only turns are legitimate: an image ritual can answer with a generated
// image and no prose, so a turn with attachments is never treated as empty. A file the model
// only fetched to look at (ContextOnly) is not something it produced, so it does not count.
func (a *Agent) assertGenerationProducedOutput(providerName string, chatCtx *chatContext, result *provider.GenerateResponse, generatedAttachments []*models.FileAttachment) error {
	if result == nil {
		return fmt.Errorf("%s generation returned no response", providerName)
	}
	if strings.TrimSpace(result.Text) != "" {
		return nil
	}
	for _, att := range generatedAttachments {
		if att != nil && !att.ContextOnly {
			return nil
		}
	}

	stopReason := strings.TrimSpace(result.StopReason)
	if stopReason == "" {
		stopReason = "unreported"
	}

	fields := []zap.Field{
		zap.String("provider", providerName),
		zap.String("stop_reason", stopReason),
		zap.String("response_id", result.ID),
		zap.Int64("input_tokens", result.InputTokens),
		zap.Int64("output_tokens", result.OutputTokens),
	}
	if chatCtx != nil {
		fields = append(fields,
			zap.String("model", chatCtx.model),
			zap.String("model_provider", chatCtx.modelProvider),
			zap.Int("memories_count", len(chatCtx.memories)),
		)
		if chatCtx.chat != nil {
			fields = append(fields,
				zap.String("chat_id", chatCtx.chat.ID.String()),
				zap.String("user_id", chatCtx.chat.UserID.String()),
			)
		}
	}
	// output_tokens is the field that separates the two causes: non-zero means the model
	// generated text that extraction dropped; zero means nothing came back at all.
	a.logger.Error("model returned an empty response; failing the turn instead of persisting a blank assistant message", fields...)

	// A max-tokens truncation is a distinct, common cause with a distinct remedy, so it
	// gets its own user-facing message instead of the generic "empty response" dump. It
	// happens when the whole output budget is spent on non-text content — extended
	// reasoning or a long/partial tool call — and generation is cut off before any reply
	// text is emitted. There is nothing to clip (no text block was produced), and the
	// budget is a fixed cap, not a setting that can "truncate instead of fail". The
	// always-on reasoning providers (z.ai GLM, MiMo) have already retried the call once
	// with reasoning cut back before reaching here; a manual retry usually succeeds
	// because the tool-use path shortens.
	if isTruncationStopReason(stopReason) {
		return fmt.Errorf("%s response was cut off at the length limit before any reply text was produced "+
			"(the turn used its entire %d-token output budget on tool use or reasoning); please try again",
			providerName, result.OutputTokens)
	}

	return fmt.Errorf("%s model returned an empty response (stop_reason=%s, output_tokens=%d)",
		providerName, stopReason, result.OutputTokens)
}

// isTruncationStopReason reports whether a provider's verbatim stop reason indicates
// the response was cut off at the output-token limit. Anthropic (and z.ai GLM, which
// rides the Anthropic path) report "max_tokens"; the OpenAI Responses API reports
// "max_output_tokens" via IncompleteDetails.Reason; Chat Completions providers (Xiaomi
// MiMo) report finish_reason "length". Kept provider-neutral so every empty-turn path
// surfaces the same clearer message.
func isTruncationStopReason(stopReason string) bool {
	switch strings.TrimSpace(stopReason) {
	case "max_tokens", "max_output_tokens", "length":
		return true
	default:
		return false
	}
}
