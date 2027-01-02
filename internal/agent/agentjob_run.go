package agent

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/providerkeys"
	"github.com/theimaginaryfoundation/what-iff/internal/pushnotify"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

type ephemeralPromptOptions struct {
	skipQuotaCheck     bool
	skipUsageRecording bool
	// countsAsJobRun logs the turn as one of the user's agent-job runs (ADR 0x064).
	countsAsJobRun bool
	// appWritten marks a prompt the app wrote itself: moderation sees the turn, not the text.
	appWritten bool
}

// HandleAgentJobPromptAsync creates a background job and processes the prompt asynchronously.
// It returns once the handoff to background processing succeeds. This is a webhook's background
// message: it counts towards the user's agent-job run limit but is never held back by it (ADR 0x064).
// ritualIDs are the skills sent with the message, applied as in HandleAgentJobPrompt. A chat the
// user doesn't have is datastore.ErrChatNotFound.
func (a *Agent) HandleAgentJobPromptAsync(ctx context.Context, chatID uuid.UUID, prompt string, modelOverrideID *uuid.UUID, personalityOverrideID *uuid.UUID, ritualIDs []uuid.UUID) (*models.ChatMessageResponse, error) {
	return a.handleEphemeralPromptAsync(ctx, chatID, prompt, modelOverrideID, personalityOverrideID, ritualIDs, ephemeralPromptOptions{countsAsJobRun: true})
}

// HandleWelcomeMessagePromptAsync enqueues onboarding welcome generation without
// charging quota or recording usage events for the auto-generated turn.
func (a *Agent) HandleWelcomeMessagePromptAsync(ctx context.Context, chatID uuid.UUID, prompt string, modelOverrideID *uuid.UUID, personalityOverrideID *uuid.UUID) (*models.ChatMessageResponse, error) {
	return a.handleEphemeralPromptAsync(ctx, chatID, prompt, modelOverrideID, personalityOverrideID, nil, ephemeralPromptOptions{
		skipQuotaCheck:     true,
		skipUsageRecording: true,
		appWritten:         true,
	})
}

func (a *Agent) handleEphemeralPromptAsync(ctx context.Context, chatID uuid.UUID, prompt string, modelOverrideID *uuid.UUID, personalityOverrideID *uuid.UUID, ritualIDs []uuid.UUID, opts ephemeralPromptOptions) (*models.ChatMessageResponse, error) {
	// IMPORTANT: detach from request cancellation before enqueue + background execution.
	// We only copy required values (user ID, timezone, plan) into a fresh Background context.
	detachedCtx, ok := middleware.CopyUserToIDContext(ctx, context.Background())
	if !ok {
		return nil, errors.New("user ID not found in context")
	}

	userID, _ := middleware.GetUserIDFromContext(detachedCtx)
	if userID == uuid.Nil {
		return nil, errors.New("user ID not found in context")
	}
	if err := a.refuseLockedAccount(detachedCtx, userID); err != nil {
		return nil, err
	}

	if prompt == "" {
		return nil, fmt.Errorf("prompt is required")
	}

	// The caller only hears about the job, so a chat that isn't there is refused before there is one.
	if _, err := a.ds.GetChat(detachedCtx, userID, chatID); err != nil {
		return nil, fmt.Errorf("failed to get chat: %w", err)
	}

	backgroundJob, err := a.ds.CreateJob(detachedCtx, userID, models.Job{
		JobType:     JobTypeAgentJobRun,
		Reference:   chatID.String(),
		Status:      models.JobStatusPending,
		DraftDeltas: []string{},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create background job: %w", err)
	}
	discardRun := func() {}
	if opts.countsAsJobRun {
		discardRun = a.logWebhookRun(detachedCtx, userID)
	}

	// The run owns backgroundJob once it starts (its status writes replace it): read its id first.
	jobID := backgroundJob.ID
	runCtx, cancel := context.WithCancel(detachedCtx)
	a.registerRunningJobCancel(jobID, userID, cancel)
	// A Stop handled by another API instance reaches the run through the job's status, as for a
	// user's turn: without the watch it would only mark the row cancelled, and the run's own status
	// writes would later overwrite that.
	go a.watchChatJobCancel(runCtx, userID, jobID, cancel)
	go func(runCtx context.Context) {
		defer cancel()
		defer a.unregisterRunningJobCancel(jobID)
		// Registered before the panic guard so it runs after it; a panic keeps the initial outcome.
		finish := a.startJobRun(runCtx, backgroundJob)
		outcome := telemetry.JobOutcomePanic
		defer func() { finish(outcome) }()
		// Ensure unexpected panics do not leave jobs stuck in processing.
		defer func() {
			if recovered := recover(); recovered != nil {
				// A run whose reply was already saved is complete: the panic was in the work after it.
				persistCtx, persistCancel := context.WithTimeout(context.WithoutCancel(runCtx), jobTerminalPersistTimeout)
				defer persistCancel()
				status, failErr := a.ds.FinishTurnJobIfActive(persistCtx, userID, jobID, false, turnBrokeOffMessage)
				if failErr == nil && status == models.JobStatusFailed {
					// An Advanced run's work so far becomes a partial reply, as when it fails.
					_, failErr = a.ds.FinalizeAdvancedDraft(persistCtx, userID, jobID, chatID, false, turnBrokeOffMessage, "")
				}
				if failErr != nil {
					a.logger.Error("failed to end async webhook background job after panic",
						zap.String("job_id", jobID.String()),
						zap.Error(failErr),
					)
				}
				a.logger.Error("panic recovered in async webhook background processing",
					zap.String("job_id", jobID.String()),
					zap.String("chat_id", chatID.String()),
					zap.Any("panic", recovered),
					zap.ByteString("stack_trace", debug.Stack()),
				)
			}
		}()

		// A Stop can land before the run begins: this fails when it was handled here, and starts nothing
		// when another API instance cancelled the row. Either ends the job like any other stop: left
		// pending, it would hold up the thread's next turns.
		started, runErr := a.ds.StartTurnJob(runCtx, userID, jobID)
		if runErr == nil && !started {
			runErr = errQueuedTurnCancelled
		}
		if runErr == nil {
			if clearErr := a.ds.ClearJobDraftDeltas(runCtx, userID, jobID); clearErr != nil {
				a.logger.Warn("failed to clear job draft deltas before async generation",
					zap.String("job_id", jobID.String()),
					zap.Error(clearErr),
				)
			}
			_, runErr = a.handleEphemeralPrompt(
				runCtx,
				chatID,
				prompt,
				modelOverrideID,
				personalityOverrideID,
				ritualIDs,
				backgroundJob,
				models.ActionTypeJobRun,
				telemetry.CallPathAgentJob,
				opts,
			)
		}
		if RefusedByPlan(runErr) || errors.Is(runErr, ErrPromptNotChecked) || stoppedForAccount(runErr) {
			discardRun()
		}
		// As on the chat path, a cancelled run context means the job was cancelled even when the
		// error it surfaced as (a provider or datastore failure) doesn't wrap context.Canceled.
		cancelled := runErr != nil && (errors.Is(runErr, context.Canceled) || errors.Is(runCtx.Err(), context.Canceled))
		outcome = chatJobOutcome(runErr)
		if cancelled {
			outcome = telemetry.JobOutcomeCancelled
		}
		if runErr != nil {
			if cancelled {
				persistCtx, persistCancel := context.WithTimeout(context.Background(), jobTerminalPersistTimeout)
				defer persistCancel()
				_, cancelErr := a.ds.UpdateJobStatus(persistCtx, userID, jobID, models.JobStatusCancelled, "")
				if cancelErr != nil {
					a.logger.Error("failed to mark async webhook background job cancelled",
						zap.String("job_id", jobID.String()),
						zap.Error(cancelErr),
					)
				}
				a.logger.Info("async webhook background processing cancelled",
					zap.String("job_id", jobID.String()),
					zap.String("chat_id", chatID.String()),
				)
				return
			}
			failText := providerkeys.FailureText(runErr)
			if errors.Is(runErr, datastore.ErrAccountCheckFailed) {
				failText = datastore.ErrAccountCheckFailed.Error() // the cause is only logged
			}
			_, failErr := a.ds.UpdateJobStatus(runCtx, userID, jobID, models.JobStatusFailed, failText)
			if failErr == nil {
				a.recordJobFailureCode(runCtx, userID, jobID, runErr)
			}
			if failErr != nil {
				a.logger.Error("failed to mark async webhook background job failed",
					zap.String("job_id", jobID.String()),
					zap.Error(failErr),
				)
			}
			a.logger.Error("async webhook background processing failed",
				zap.String("job_id", jobID.String()),
				zap.String("chat_id", chatID.String()),
				zap.Error(runErr),
			)
			return
		}

		// Phases through inference → expression → compaction are finalized inside HandleAgentJobPrompt.
	}(runCtx)

	return &models.ChatMessageResponse{
		ID:    jobID,
		JobID: jobID.String(),
		Type:  JobTypeAgentJobRun,
	}, nil
}

// logWebhookRun logs a webhook's background run in the agent-job run log and returns how to take it
// back out. Both are best effort: the log only feeds the scheduler's run limit, which never holds a
// webhook run back, so a failure here must not either.
func (a *Agent) logWebhookRun(ctx context.Context, userID uuid.UUID) (discard func()) {
	id, err := a.ds.LogAgentJobRun(ctx, models.AgentJobRunStart{
		UserID:    userID,
		Source:    models.AgentJobRunWebhook,
		StartedAt: time.Now().UTC(),
	})
	if err != nil {
		a.logger.Warn("failed to log a webhook background run", zap.String("user_id", userID.String()), zap.Error(err))
		return func() {}
	}
	return func() {
		if err := a.ds.DiscardAgentJobRun(ctx, userID, id); err != nil {
			a.logger.Warn("failed to take a refused webhook run out of the run log", zap.String("user_id", userID.String()), zap.Error(err))
		}
	}
}

// HandleAgentJobPrompt runs the agent for a scheduled AgentJob prompt without persisting
// the injected prompt as a ChatMessage. It always persists the assistant response message.
// ritualIDs are the rituals attached to the agent job; their content is appended to the prompt
// and their MCP servers / disabled-tool overrides are applied for the duration of this run.
// When trackingJob is non-nil (e.g. async agent_job_run), job status advances through the same
// inference → expression → compaction phases as user chat jobs.
func (a *Agent) HandleAgentJobPrompt(ctx context.Context, chatID uuid.UUID, prompt string, modelOverrideID *uuid.UUID, personalityOverrideID *uuid.UUID, ritualIDs []uuid.UUID, trackingJob *models.Job) (*models.ChatMessage, error) {
	ctx, err := detachedUserContext(ctx)
	if err != nil {
		return nil, err
	}
	return a.handleEphemeralPrompt(ctx, chatID, prompt, modelOverrideID, personalityOverrideID, ritualIDs, trackingJob, models.ActionTypeJobRun, telemetry.CallPathAgentJob, ephemeralPromptOptions{})
}

// HandleEphemeralPromptSync runs a synchronous autonomous prompt against a chat
// without persisting the injected user prompt. Only the assistant response is saved.
func (a *Agent) HandleEphemeralPromptSync(ctx context.Context, chatID uuid.UUID, prompt string, modelOverrideID *uuid.UUID, personalityOverrideID *uuid.UUID) (*models.ChatMessage, error) {
	ctx, err := detachedUserContext(ctx)
	if err != nil {
		return nil, err
	}
	return a.handleEphemeralPrompt(ctx, chatID, prompt, modelOverrideID, personalityOverrideID, nil, nil, models.ActionTypeChatMessage, telemetry.CallPathUserChat, ephemeralPromptOptions{})
}

// detachedUserContext copies the caller's user ID and timezone onto a fresh Background context,
// so a synchronous run finishes even if the caller's context ends first. It returns an error
// when ctx carries no user ID.
func detachedUserContext(ctx context.Context) (context.Context, error) {
	detached, ok := middleware.CopyUserToIDContext(ctx, context.Background())
	if !ok {
		return nil, errors.New("user ID not found in context")
	}
	// An agent job's reasoning effort / agent loop (ADR 0x026) and its name (ADR 0x040) ride on
	// the context.
	return models.CopyJobRun(ctx, models.CopyJobTurnSettings(ctx, detached)), nil
}

// handleEphemeralPrompt runs the turn on ctx as given, which must carry the user ID: callers
// decide whether it is detached from their own lifetime. The async agent_job_run worker passes
// its cancellable run context, so cancelling that job stops the turn; the sync entry points
// pass a detached one (detachedUserContext).
func (a *Agent) handleEphemeralPrompt(
	ctx context.Context,
	chatID uuid.UUID,
	prompt string,
	modelOverrideID *uuid.UUID,
	personalityOverrideID *uuid.UUID,
	ritualIDs []uuid.UUID,
	trackingJob *models.Job,
	actionType string,
	callPath telemetry.CallPath,
	opts ephemeralPromptOptions,
) (_ *models.ChatMessage, retErr error) {
	userID, _ := middleware.GetUserIDFromContext(ctx)
	if userID == uuid.Nil {
		return nil, errors.New("user ID not found in context")
	}
	if err := a.refuseLockedAccount(ctx, userID); err != nil {
		return nil, err
	}

	if prompt == "" {
		return nil, fmt.Errorf("prompt is required")
	}

	assertNoTestHooksInProduction(a)
	ctx = a.withCallPath(ctx, callPath)

	// Load rituals so their content and tool config can be applied below.
	var jobRituals []*models.Ritual
	if len(ritualIDs) > 0 {
		loaded, err := a.ds.GetRitualsByIDs(ctx, userID, ritualIDs)
		if err != nil {
			a.logger.Warn("failed to load rituals for agent job run; continuing without skills",
				zap.Error(err),
				zap.String("user_id", userID.String()),
				zap.String("chat_id", chatID.String()),
				zap.Int("ritual_id_count", len(ritualIDs)),
			)
		} else {
			jobRituals = loaded
		}
	}

	// Construct an ephemeral user message to carry prompt content into the agent loop,
	// without persisting it to the database.
	ephemeralUserMessage := &models.ChatMessage{
		ID:     uuid.New(),
		ChatID: chatID,
		// Note: this message is never stored, so its exact phrasing does not affect UX.
		Message: prompt,
		Origin:  models.MessageOriginUser,
		SentAt:  time.Now(),
		// Attach rituals so EnrichUserMessageWithRituals and getChatMCPTools run for this turn.
		Rituals: jobRituals,
	}

	// Turn gate: queue behind earlier turns in this chat (#254); see beginEphemeralChatTurn.
	endTurn, ticket, err := a.beginEphemeralChatTurn(ctx, userID, chatID, trackingJob)
	if err != nil {
		return nil, err
	}
	// The thread's Stop reaches a scheduled run through its ticket (ADR 0x039).
	// A scheduled run releases the Stop and ends its ticket early, once its reply is saved (below);
	// releaseStop and endTurn are idempotent, so this cleanup covers every other exit.
	ctx, releaseStop, endRun := a.stoppableTurnTicket(ctx, userID, ticket)
	defer func() {
		retErr = stoppedTurnError(ctx, retErr)
		endRun()
		endTurn(retErr)
	}()
	// The job the turn streams its draft, reasoning and tool timeline on, and an Advanced run
	// keeps its draft on (ADR 0x026): the tracking job, or a scheduled run's queue ticket, so the
	// thread shows a scheduled run live like a reply to the user (ADR 0x039).
	draftJob := trackingJob
	if draftJob == nil {
		draftJob = ticket
	}

	// Checked once the turn is this run's: the check carries the run's id, the account's standing is
	// current after a long queue, and the cleanup above ends the ticket of a refused run.
	if err := a.moderateRunPrompt(ctx, userID, chatID, draftJob, prompt, opts.appWritten); err != nil {
		return nil, err
	}

	// Rehydration gate: stall if this thread's import summary is still in flight (no-op otherwise).
	a.WaitForThreadRehydration(ctx, userID, chatID)
	// The prompt is "sent" when the turn starts, not when it queued: its time is shown to the
	// model, and a checkpoint treats messages saved after it as unseen (checkpointWindowStart).
	ephemeralUserMessage.SentAt = time.Now()

	// A model the job names is resolved first, so the thread's own model, turned
	// off or gone, can't fail a run that doesn't use it.
	var model *models.Model
	if modelOverrideID != nil {
		if model, err = a.jobModel(ctx, *modelOverrideID); err != nil {
			return nil, err
		}
	}
	// The job's personality is read before the context is prepared, whose recall reads its memories. One
	// that is gone leaves the thread's own; any other failure ends the run, which would otherwise
	// answer as somebody else.
	var personality *models.Personality
	if personalityOverrideID != nil {
		personality, err = a.ds.GetPersonality(ctx, userID, *personalityOverrideID)
		if errors.Is(err, datastore.ErrPersonalityNotFound) {
			a.logger.Warn("job personality not found; using the thread's",
				zap.String("chat_id", chatID.String()), zap.String("personality_id", personalityOverrideID.String()))
			personality = nil
		} else if err != nil {
			return nil, fmt.Errorf("failed to load the job's personality: %w", err)
		}
	}
	// The memory load shows live on the run's ticket, as on a user's turn.
	// A job's context is what its parameters say: its turns retrieve at standard depth (ADR 0x056).
	chatCtx, err := a.prepareChatContextOn(withStandardRetrieval(ctx), userID, ephemeralUserMessage, a.newMemoryLoadProgress(draftJob), model, personality)
	if err != nil {
		return nil, err
	}

	// The job's model and personality apply only to this run; the save after inference writes
	// continuity only, so they never reach the Chat row.
	if model != nil {
		runChatOnModel(chatCtx.chat, model)
	}

	ctx = withPersonalityModel(ctx, chatCtx.chat.PersonalityBackgroundModelID)

	// Reasoning effort and agent loop: the job's (on ctx), then the thread's active mode, then
	// the thread (ADR 0x026). This path does not select a mode, so the current one is read.
	a.resolveTurnSettings(ctx, chatCtx, a.threadActiveMood(ctx, chatCtx))
	// The job's skills are this message's skills; the index and loaded skills follow the chat.
	a.prepareTurnSkills(ctx, userID, chatCtx, ephemeralUserMessage)
	if opts.skipUsageRecording {
		// An unmetered turn (the welcome message) never runs Advanced or a selected effort: it
		// would be work nobody pays for.
		chatCtx.turnSettings = models.TurnSettings{}
		chatCtx.reasoningEffort = ""
	}
	ctx = withTurnAgentLoop(ctx, chatCtx)

	// Quota gate — checked after overrides are resolved so we use the effective model tier.
	// actionType controls whether free-tier chat eligibility can apply.
	qd := metering.Decision{Allowed: true}
	if !opts.skipQuotaCheck {
		qd = a.meter.Check(ctx, userID, chatCtx.modelSubscriptionTier, actionType)
		if err := ctx.Err(); err != nil {
			// Stopped while the context was being prepared: a meter that could not read is no refusal.
			return nil, err
		}
		if !qd.Allowed {
			a.recordQuotaRejection(ctx)
			return nil, a.quotaExceeded(ctx, userID)
		}
	}
	chatCtx.meterDecision = qd
	chatCtx.actionType = actionType
	chatCtx.skipUsageRecording = opts.skipUsageRecording
	chatCtx.draftJob = draftJob
	if draftJob != nil {
		chatCtx.turnID = draftJob.ID.String()
	}

	doneBuildContext := a.timeTurnStage(ctx, turnStageBuildContext)
	modelContext, err := a.buildModelContextForChatMessage(ctx, userID, ephemeralUserMessage, chatCtx, nil)
	doneBuildContext()
	if err != nil {
		return nil, fmt.Errorf("failed to build model context: %w", err)
	}

	agentMessage, resp, err := a.generateAssistantForMessage(ctx, userID, draftJob, ephemeralUserMessage, chatCtx, modelContext)
	if err != nil {
		a.finalizeEphemeralAdvancedDraft(ctx, userID, draftJob, chatCtx, err)
		return nil, err
	}
	if resp == nil {
		return nil, fmt.Errorf("unexpected nil response")
	}
	// The reply is saved: a Stop from here on would cancel only the bookkeeping for a reply already
	// in the thread (its continuity write, the ticket's result, the usage record, the checkpoint), so
	// neither a late Stop nor a cancelled job reaches it.
	releaseStop()
	ctx = context.WithoutCancel(ctx)
	ephemeralUserMessage.Tokens = turnContextTokens(chatCtx, resp)

	// Update chat metadata for thread continuity + sorting.
	chatCtx.chat.ResponseID = &resp.ID
	lastMessageTime := resp.CreatedTime()
	chatCtx.chat.LastMessageTime = &lastMessageTime

	// Persist only thread continuity: chatCtx.chat carries this job's model/personality overrides
	// and the turn-start copy of everything else, none of which may be written back (#347).
	// Best effort, as on a user's turn: the reply is in the thread, so the run did not fail.
	if err := a.ds.UpdateChatContinuity(ctx, userID, chatCtx.chat.ID, resp.ID, &lastMessageTime); err != nil {
		a.logger.Warn("failed to update chat continuity after an agent job's reply", zap.String("chat_id", chatID.String()), zap.Error(err))
	}

	// The reply and the chat's response chain are saved, so a turn queued behind this one may start;
	// the expression pick and checkpoint below overlap it. A tracked job opens the gate through its
	// own status (advanceJobInferenceComplete). A scheduled run has no job row, so its queue ticket
	// is ended here, pointing at the reply (and with its draft cleared: the reply took the run's
	// draft tool calls) so a client following the ticket fetches the reply as it does a user turn's.
	if trackingJob == nil {
		if ticket != nil && a.ds != nil {
			if err := a.advanceJobInferenceComplete(ctx, ticket, agentMessage.ID); err != nil {
				a.logger.Warn("failed to record the reply on the turn ticket", zap.String("job_id", ticket.ID.String()), zap.Error(err))
			}
		}
		endTurn(nil)
	}
	// A phase that can't be recorded fails the job, but only after the usage record and the
	// post-processing, which the saved reply still needs.
	phaseErr := a.advanceJobInferenceComplete(ctx, trackingJob, agentMessage.ID)
	if phaseErr != nil {
		phaseErr = fmt.Errorf("failed to advance agent job after inference: %w", phaseErr)
	} else {
		// The prompt was ephemeral, so there is no saved user message to point at.
		a.fireReplyHook(userID, agentMessage, nil, trackingJob, callPath)
	}
	if !opts.skipUsageRecording {
		a.recordTurnUsage(ctx, userID, ephemeralUserMessage, agentMessage, chatCtx, actionType, qd)
	}
	if phaseErr == nil {
		if err := a.applyExpressionPhase(ctx, userID, trackingJob, chatCtx, modelContext, prompt, agentMessage); err != nil {
			phaseErr = fmt.Errorf("agent job expression phase: %w", err)
		}
	}

	donePostProcess := a.timeTurnStage(ctx, turnStagePostProcess)
	a.postMessageProcessing(ctx, userID, ephemeralUserMessage, agentMessage, chatCtx, modelContext)
	donePostProcess()

	if phaseErr != nil {
		return nil, phaseErr
	}
	if err := a.advanceChatJobStatus(ctx, trackingJob, models.JobStatusCompactionComplete); err != nil {
		return nil, fmt.Errorf("advance agent job to compaction_complete: %w", err)
	}
	if err := a.advanceChatJobStatus(ctx, trackingJob, models.JobStatusComplete); err != nil {
		return nil, fmt.Errorf("finalize agent job: %w", err)
	}

	// Notify the user of this completed reply. Gated to the agent-job path
	// (callPath) — scheduled/autonomous jobs and webhook background-mode
	// invocations, the replies that land after the app is closed; interactive
	// chat completes elsewhere (runUserChatPostInferencePhases) and is not
	// notified. Only pointers are passed; the client fetches the content.
	//
	// Runs on a detached goroutine with panic recovery so a slow or faulty
	// notifier implementation can neither stall nor crash this job goroutine.
	// a.lifecycleCtx outlives the request but is cancelled on shutdown. Skipped
	// entirely when no push implementation is wired (a.pushEnabled == false).
	if a.pushEnabled && callPath == telemetry.CallPathAgentJob {
		ev := pushnotify.Event{
			Kind:      pushnotify.EventKindAgentReply,
			UserID:    userID,
			ChatID:    agentMessage.ChatID,
			MessageID: agentMessage.ID,
		}
		go func() {
			defer func() {
				if r := recover(); r != nil {
					a.logger.Error("push notifier panicked",
						zap.Any("recover", r),
						zap.ByteString("stack", debug.Stack()))
				}
			}()
			a.pushNotifier.Notify(a.lifecycleCtx, ev)
		}()
	}

	return agentMessage, nil
}

// ErrTurnStopped is the error of a scheduled run stopped from its thread (ADR 0x039). It wraps
// context.Canceled, so the run's ticket ends cancelled like any cancelled turn, but only a Stop
// produces it: a run cut short because its caller's context ended (a worker shutting down) carries
// plain context.Canceled, and the scheduler records that as a failure, not as a stop.
var ErrTurnStopped = fmt.Errorf("stopped from its thread: %w", context.Canceled)

// stoppableTurnTicket makes a scheduled run's queue ticket stoppable like a user turn's job: the
// thread's Stop (CancelJob) cancels it directly when it runs in this process, and a Stop handled by
// another instance reaches it through the ticket's status (watchChatJobCancel). Either cancels the
// returned context with ErrTurnStopped as its cause (see stoppedTurnError).
//
// release ends both paths once the reply is saved, so a late Stop no longer cuts the run's
// post-processing short. end is for the turn's return only: it releases first, then frees the
// context, so the context's own cancellation is never reported as a stop. Both may be called more
// than once. A turn with no ticket (a tracked job, which its own worker registers, or no turn gate)
// gets ctx back with no-op functions.
func (a *Agent) stoppableTurnTicket(ctx context.Context, userID uuid.UUID, ticket *models.Job) (_ context.Context, release, end func()) {
	if ticket == nil {
		return ctx, func() {}, func() {}
	}
	runCtx, cancel := context.WithCancelCause(ctx)
	stop := func() { cancel(ErrTurnStopped) }
	watchCtx, endWatch := context.WithCancel(runCtx)
	a.registerRunningJobCancel(ticket.ID, userID, stop)
	go a.watchChatJobCancel(watchCtx, userID, ticket.ID, stop)
	release = func() {
		a.unregisterRunningJobCancel(ticket.ID)
		endWatch()
	}
	end = func() {
		release()
		cancel(nil)
	}
	return runCtx, release, end
}

// stoppedTurnError reports a turn that was stopped as stopped (ErrTurnStopped). A Stop that lands
// mid-call can surface as context.Canceled, or as the provider's or datastore's error, and the
// ticket and the scheduler must still record a stop, not a failure. A context cancelled for any
// other reason leaves err as it is.
func stoppedTurnError(ctx context.Context, err error) error {
	if err == nil || errors.Is(err, ErrTurnStopped) || !errors.Is(context.Cause(ctx), ErrTurnStopped) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrTurnStopped, err)
}

// finalizeEphemeralAdvancedDraft saves a failed or stopped agent-job Advanced run (ADR 0x026) as a
// partial reply from its draft, as a chat turn's failure path does. A turn without an Advanced
// draft is left to its caller's status handling. The files its tools made go on the partial.
func (a *Agent) finalizeEphemeralAdvancedDraft(ctx context.Context, userID uuid.UUID, draftJob *models.Job, chatCtx *chatContext, cause error) {
	if draftJob == nil || a.ds == nil {
		return
	}
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), jobTerminalPersistTimeout)
	defer cancel()
	// The notes can hold the reply moderation refused, so nothing of the run is kept, on the job
	// either. The caller still ends the job.
	if failsWithoutPartial(cause) {
		if err := a.ds.ClearJobDraftDeltas(persistCtx, userID, draftJob.ID); err != nil {
			a.logger.Warn("failed to clear the draft of a refused run", zap.String("job_id", draftJob.ID.String()), zap.Error(err))
		}
		return
	}
	cancelled := errors.Is(cause, context.Canceled) || ctx.Err() != nil
	chatID := chatCtx.chat.ID
	handled, err := a.ds.FinalizeAdvancedDraft(persistCtx, userID, draftJob.ID, chatID, cancelled, cause.Error(), failureCode(cause))
	if err != nil {
		a.logger.Warn("failed to save the Advanced run's partial reply", zap.String("job_id", draftJob.ID.String()), zap.Error(err))
		return
	}
	if !handled || failsWithoutPartial(cause) || len(chatCtx.pendingTurnFiles()) == 0 {
		return
	}
	ended, err := a.ds.GetJob(persistCtx, userID, draftJob.ID)
	if err != nil {
		a.logger.Warn("failed to find the Advanced run's partial reply for its files", zap.String("job_id", draftJob.ID.String()), zap.Error(err))
		return
	}
	a.savePartialTurnFiles(ctx, userID, chatID, ended.ResultID, chatCtx)
}

// ErrJobModelGone is returned for a job whose model no longer exists: a
// provider connection's model, deleted with its connection (ADR 0x027).
var ErrJobModelGone = errors.New("this job's model no longer exists")

// jobModel resolves a job's model override. It returns nil, with no error, for
// a catalog model that was retired, so the run uses the thread's model as it
// always has. A connection model the account turned off, or one deleted with
// its connection, fails the run instead of running it on something else.
func (a *Agent) jobModel(ctx context.Context, id uuid.UUID) (*models.Model, error) {
	model, err := a.ds.GetModel(ctx, id)
	if err == nil {
		return model, nil
	}
	if !errors.Is(err, datastore.ErrModelNotFound) {
		return nil, fmt.Errorf("failed to resolve model override: %w", err)
	}
	if disabled, derr := a.ds.GetDisabledConnectionModel(ctx, id); derr == nil {
		return disabled, nil
	}
	exists, err := a.ds.ModelRowExists(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve model override: %w", err)
	}
	if !exists {
		return nil, ErrJobModelGone
	}
	return nil, nil
}
