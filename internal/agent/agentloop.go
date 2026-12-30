package agent

import (
	"context"
	"errors"
	"fmt"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
	"go.uber.org/zap"
)

// handleAgentLoop drives the multi-turn tool-calling loop for any provider.
// It accepts a pre-configured AgentAdapter (which holds all SDK-specific state)
// and iterates until the model produces a final text response or maxToolCallRounds
// is exhausted.
func (a *Agent) handleAgentLoop(
	ctx context.Context,
	chatCtx *chatContext,
	adapter provider.AgentAdapter,
) (*provider.GenerateResponse, []*models.ToolCall, []*models.FileAttachment, error) {
	opts := toolRoundsOptions{}
	if chatCtx != nil {
		// A call that failed was cut short, so it stays in flight for a Stop's usage record.
		opts.beforeCall = func() error { chatCtx.callInFlight = true; return nil }
		opts.afterCall = func(err error) { chatCtx.callInFlight = err != nil }
	}
	result, toolCalls, attachments, _, err := a.runToolRounds(ctx, chatCtx, adapter, opts)
	return result, toolCalls, attachments, err
}

// toolRoundsOptions are how the Advanced loop (ADR 0x026) runs the tool loop as one of its
// steps. The zero value is the Standard loop.
type toolRoundsOptions struct {
	// step tags the tool calls with the Advanced step they ran in (0 on Standard turns).
	step int
	// endStepAtCap ends the rounds when maxToolCallRounds is reached, leaving the last tool
	// results appended for the next step's first call, instead of forcing a final answer.
	endStepAtCap bool
	// skipPostAttachments leaves appendPostToolLoopGeneratedAttachments to the caller, which
	// runs the rounds many times but finishes the turn once.
	skipPostAttachments bool
	// beforeCall and afterCall run around every model call, afterCall with the call's error. An
	// error from beforeCall stops the rounds before that call: runToolRounds returns it with the
	// tool calls already made.
	beforeCall func() error
	afterCall  func(err error)
	// onToolCalls runs after each round's tools have run, with that round's tool calls (step
	// already set), in the order the model asked for them.
	onToolCalls func(calls []*models.ToolCall)
}

// runToolRounds is the tool loop: it calls the model until it answers without requesting tools,
// at most maxToolCallRounds rounds. capped reports that endStepAtCap stopped it at the cap (no
// final answer; the last tool results are pending).
func (a *Agent) runToolRounds(
	ctx context.Context,
	chatCtx *chatContext,
	adapter provider.AgentAdapter,
	opts toolRoundsOptions,
) (result *provider.GenerateResponse, toolCalls []*models.ToolCall, attachments []*models.FileAttachment, capped bool, err error) {
	var allToolCalls []*models.ToolCall
	var allGeneratedAttachments []*models.FileAttachment
	finishAttachments := func() []*models.FileAttachment {
		if opts.skipPostAttachments {
			return allGeneratedAttachments
		}
		return a.appendPostToolLoopGeneratedAttachments(ctx, chatCtx, allGeneratedAttachments)
	}

	// A connector turned on mid-turn (enable_connectors) adds its tools to this adapter.
	if chatCtx != nil {
		chatCtx.addLateTools = lateToolAdder(adapter)
	}
	for round := 0; round < maxToolCallRounds; round++ {
		// Send only the tools loaded so far: a load_tools call in the previous round shows its
		// tools in this one (see provider.ToolScoper). A tool that kept failing this turn is left
		// out too (toolFailureGuard).
		if scoper, ok := adapter.(provider.ToolScoper); ok {
			if hidden := chatCtx.toolRoundFilter(); hidden != nil {
				scoper.ScopeTools(hidden)
			}
		}
		logInferenceCall(ctx, a.logger, chatCtx, adapter, round)
		if opts.beforeCall != nil {
			if err := opts.beforeCall(); err != nil {
				return nil, allToolCalls, allGeneratedAttachments, false, err
			}
		}
		result, toolUses, err := adapter.Call(ctx)
		if opts.afterCall != nil {
			opts.afterCall(err)
		}
		if err != nil {
			// Return what the earlier rounds did with the error: an Advanced run saves those tool
			// calls with its partial (Stop mid-step is the common case), and their web searches
			// are metered.
			return nil, allToolCalls, allGeneratedAttachments, false, err
		}
		if result != nil && len(toolUses) > 0 {
			return nil, nil, nil, false, fmt.Errorf("adapter invariant violated: Call returned both a result and tool uses")
		}
		logInferenceResult(a.logger, chatCtx, round, result, toolUses)

		if len(toolUses) == 0 {
			// Model produced a final answer — no tool calls requested.
			return result, allToolCalls, finishAttachments(), false, nil
		}

		toolResults, modelToolCalls, generatedAttachments := a.executeToolUses(ctx, chatCtx, round, toolUses)
		for _, tc := range modelToolCalls {
			tc.Step = opts.step
		}
		if opts.onToolCalls != nil {
			opts.onToolCalls(modelToolCalls)
		}
		allToolCalls = append(allToolCalls, modelToolCalls...)
		allGeneratedAttachments = append(allGeneratedAttachments, generatedAttachments...)
		// Follow-ups the person sent meanwhile go in after this round's results (ADR 0x042).
		appendToolResultsWithSteering(adapter, toolResults, a.takeSteering(ctx, chatCtx))

		// A question went unanswered (ADR 0x042): stop calling tools and have the model ask in its
		// reply, as at the round cap. An Advanced step ends here with the results pending, and the
		// run wraps up (advancedRun.loop).
		if round == maxToolCallRounds-1 || (chatCtx != nil && chatCtx.awaitingUser) {
			if opts.endStepAtCap {
				return nil, allToolCalls, allGeneratedAttachments, true, nil
			}
			// Max rounds reached — strip tools and force a prose response.
			if opts.beforeCall != nil {
				if err := opts.beforeCall(); err != nil {
					return nil, allToolCalls, allGeneratedAttachments, false, err
				}
			}
			final, err := adapter.ForceFinalResponse(ctx)
			if opts.afterCall != nil {
				opts.afterCall(err)
			}
			if err != nil {
				return nil, allToolCalls, allGeneratedAttachments, false, fmt.Errorf("failed to force final response: %w", err)
			}
			return final, allToolCalls, finishAttachments(), false, nil
		}
	}

	return nil, nil, nil, false, fmt.Errorf("agent loop ended without a final response after %d rounds", maxToolCallRounds)
}

func (a *Agent) appendPostToolLoopGeneratedAttachments(ctx context.Context, chatCtx *chatContext, existing []*models.FileAttachment) []*models.FileAttachment {
	if chatCtx == nil || chatCtx.chat == nil || additionalGeneratedAttachmentsForChat == nil {
		return existing
	}
	load := additionalGeneratedAttachmentsForChat(a, chatCtx.chat)
	if load == nil {
		return existing
	}
	extra := load(ctx)
	if len(extra) == 0 {
		return existing
	}
	return append(existing, extra...)
}

// executeToolUses executes all tool uses and returns provider-agnostic results
// plus the model-level ToolCall records for DB persistence.
func (a *Agent) executeToolUses(ctx context.Context, chatCtx *chatContext, round int, uses []provider.ToolUse) ([]provider.ToolResult, []*models.ToolCall, []*models.FileAttachment) {
	// progress may be nil (no job to report to); jobToolProgress methods are nil-receiver safe,
	// so the calls below need no guard.
	var progress *jobToolProgress
	if chatCtx != nil {
		progress = chatCtx.toolProgress
	}
	results := make([]provider.ToolResult, len(uses))
	toolErrs := make([]error, len(uses))
	generatedAttachments := make([][]*models.FileAttachment, len(uses))
	// guardNotes are added to the model-facing results only after the saved calls are built, so
	// the saved output stays what the tool returned.
	guardNotes := make([]string, len(uses))
	for i, use := range uses {
		progress.Started(round, use)
		if chatCtx.toolWithdrawn(use.Name) {
			// Switched off after failing again and again this turn (what-iff#763): the model was
			// told, and the tool is no longer offered, but a model can still name it.
			results[i] = withdrawnToolRefusal(use)
		} else {
			results[i], generatedAttachments[i], toolErrs[i] = a.executeToolUseWithRecovery(ctx, chatCtx, use)
		}
		guardNotes[i] = a.recordToolOutcome(chatCtx, use, results[i])
		progress.Finished(results[i])
		chatCtx.rememberToolRead(use.Name, results[i].Output)
		// What the tool made is not stored until the reply is; later calls this turn still reach it
		// (reference_images, find_context fetch: what-iff#547).
		chatCtx.rememberTurnFiles(generatedAttachments[i])
		a.notifyToolUseGeneratedAttachments(chatCtx, use, generatedAttachments[i])
		if chatCtx != nil && chatCtx.modelVisionSupport {
			results[i].Images = append(results[i].Images, toolResultImagesFromAttachments(generatedAttachments[i])...)
		}
	}

	modelToolCalls := make([]*models.ToolCall, len(results))
	for i, r := range results {
		if r.IsErr {
			a.logToolFailure(chatCtx, round, uses[i], r, toolErrs[i])
		}
		tc := &models.ToolCall{
			ToolName:  uses[i].Name,
			ToolInput: string(uses[i].Input),
			// Kept on an errored call too: it may be a form waiting for the person (dispatchMCPToolUse).
			App: chatCtx.takeMCPApp(uses[i].ID),
		}
		if toolResultFailed(r.IsErr, r.Output) {
			// A tool that answers a bad argument with {"error": ...} (most built-in tools) failed
			// too: saved as a failed call, the person sees it as one, and later turns' replay and
			// metering treat it as one (what-iff#763).
			tc.ToolError = r.Output
		} else {
			tc.ToolOutput = r.Output
		}
		modelToolCalls[i] = tc
	}
	for i, note := range guardNotes {
		if note != "" {
			results[i].Output += "\n\n" + note
		}
	}

	// Files a tool only fetched for the model to look at (ContextOnly) ride along too, so the
	// person sees what the model saw: saveAgentResponse links them to the reply as reference rows
	// instead of saving copies, which keeps them out of the gallery and the Discord relay.
	flatAttachments := make([]*models.FileAttachment, 0)
	for _, perTool := range generatedAttachments {
		flatAttachments = append(flatAttachments, perTool...)
	}
	return results, modelToolCalls, flatAttachments
}

func (a *Agent) notifyToolUseGeneratedAttachments(chatCtx *chatContext, use provider.ToolUse, attachments []*models.FileAttachment) {
	if chatCtx == nil || chatCtx.chat == nil || onToolUseGeneratedAttachmentsForChat == nil || len(attachments) == 0 {
		return
	}
	onToolUseGeneratedAttachmentsForChat(a, chatCtx.chat, use, attachments)
}

// errToolPanicked stands in for a tool call that panicked, for its error.type label.
var errToolPanicked = errors.New("tool panicked")

// logToolFailure records one failed tool call.
//
// A failure an MCP server reported itself (isError: true) is the model's to read and recover
// from, not a fault here, so it is a Warn and carries only metadata that helps debug a customer's
// report: which tool, which round, which chat, and how big the exchange was. Never its text or
// its input: both come from the server or the user and can hold personal data. (The text is still
// stored on the tool call's ToolError, which is how the person sees what happened.)
//
// Every other failure (dispatch refusals, handler errors, transport errors) is unchanged.
//
// err is the call's toolErr from executeToolUseWithRecovery, which is dispatchToolUse's error. For
// an MCP tool that reported a failure, that is the *mcpclient.ToolReportedError from
// CallToolResult.Err() (dispatchMCPToolUse), so errors.As finds it here
// (TestToolReportedFailureIsLoggedAsWarnWithoutItsText drives that path end to end).
func (a *Agent) logToolFailure(chatCtx *chatContext, round int, use provider.ToolUse, r provider.ToolResult, err error) {
	var reported *mcpclient.ToolReportedError
	if !errors.As(err, &reported) {
		a.logger.Error("tool call failed",
			zap.String("tool_id", r.ID),
			zap.String("tool_name", use.Name),
			zap.String("error", r.Output),
		)
		return
	}
	fields := []zap.Field{
		zap.String("tool_id", r.ID),
		zap.String("tool_name", use.Name),
		zap.Int("round", round),
		zap.Int("input_bytes", len(use.Input)),
		zap.Int("error_bytes", len(reported.Message)),
	}
	if chatCtx != nil && chatCtx.chat != nil {
		fields = append(fields,
			zap.String("chat_id", chatCtx.chat.ID.String()),
			zap.String("user_id", chatCtx.chat.UserID.String()))
	}
	a.logger.Warn("mcp tool reported a failure", fields...)
}

// executeToolUseWithRecovery executes a single tool use with panic recovery, timing it on
// telemetry.ToolDuration under a bounded tool label (see toolMetricName). toolErr is why the call
// failed (nil on success): dispatchToolUse's error as returned, so its type survives (an MCP
// tool's own failure stays a *mcpclient.ToolReportedError), or errToolPanicked. The result carries
// the model-facing text.
func (a *Agent) executeToolUseWithRecovery(ctx context.Context, chatCtx *chatContext, use provider.ToolUse) (result provider.ToolResult, attachments []*models.FileAttachment, toolErr error) {
	result.ID = use.ID
	done := a.metrics().Time(ctx, telemetry.ToolDuration, telemetry.AttrTool.String(toolMetricName(use.Name)))
	defer func() { done(toolErr) }()

	func() {
		defer func() {
			if r := recover(); r != nil {
				toolErr = errToolPanicked
				result.IsErr = true
				// Expose only a stable, opaque message to the model — full panic
				// detail stays in the log to avoid leaking internal stack info.
				result.Output = fmt.Sprintf("tool %q encountered an internal error (id: %s)", use.Name, use.ID)
				a.logger.Error("tool call panicked",
					zap.String("tool_id", use.ID),
					zap.String("tool_name", use.Name),
					zap.Any("panic", r),
				)
			}
		}()

		callCtx, shown := tools.WithResultImages(withToolUseID(ctx, use.ID))
		output, generatedAttachments, err := a.dispatchToolUse(callCtx, chatCtx, use)
		toolErr = err
		if err != nil {
			result.IsErr = true
			result.Output = err.Error()
		} else {
			result.Output = output
			attachments = generatedAttachments
			result.Images = shownToolImages(chatCtx, shown.Images())
		}
	}()

	return result, attachments, toolErr
}

func logInferenceCall(ctx context.Context, logger *zap.Logger, chatCtx *chatContext, adapter provider.AgentAdapter, round int) {
	var chatMessageID, userID, personalityID, model string
	memoriesCount := 0
	if chatCtx != nil {
		model = chatCtx.model
		memoriesCount = len(chatCtx.memories)
	}
	if chatCtx != nil && chatCtx.chat != nil {
		chatMessageID = chatCtx.chat.ID.String()
		userID = chatCtx.chat.UserID.String()
		personalityID = chatCtx.chat.PersonalityID.String()
	}
	fields := []zap.Field{
		zap.String("chat_message_id", chatMessageID),
		zap.String("user_id", userID),
		zap.String("personality_id", personalityID),
		zap.String("model", model),
		zap.Int("memories_count", memoriesCount),
		zap.Int("round", round),
	}
	if chatCtx != nil && chatCtx.toolsLoadGated {
		// What this round sends of the loadable built-in tools (see loadedToolFilter).
		fields = append(fields,
			zap.Strings("loadable_builtin_tools", sortedSetKeys(chatCtx.loadableTools)),
			zap.Strings("loaded_builtin_tools", sortedSetKeys(chatCtx.loadedTools)))
	}
	logger.Info("making inference call", fields...)
}

// logInferenceResult records how a round ended: the tools it asked for, or the final answer's
// stop reason. A turn that announces a tool call in its text but ends without one is otherwise
// indistinguishable from a model that changed its mind.
func logInferenceResult(logger *zap.Logger, chatCtx *chatContext, round int, result *provider.GenerateResponse, toolUses []provider.ToolUse) {
	if logger == nil {
		return
	}
	fields := []zap.Field{zap.Int("round", round)}
	if chatCtx != nil && chatCtx.chat != nil {
		fields = append(fields, zap.String("chat_id", chatCtx.chat.ID.String()))
	}
	if len(toolUses) > 0 {
		names := make([]string, 0, len(toolUses))
		for _, use := range toolUses {
			names = append(names, use.Name)
		}
		logger.Info("inference call requested tools", append(fields, zap.Strings("tools", names))...)
		return
	}
	if result != nil {
		fields = append(fields, zap.String("stop_reason", result.StopReason), zap.Int("text_length", len(result.Text)))
	}
	logger.Info("inference call finished", fields...)
}
