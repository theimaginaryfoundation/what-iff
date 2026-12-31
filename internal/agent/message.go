package agent

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// JobTypeChatMessage is the job type for chat message processing
const (
	JobTypeChatMessage  = "chat_message"
	JobTypeAgentJobRun  = "agent_job_run"
	defaultModelNameKey = "DEFAULT_MODEL_NAME"

	// defaultChatName is the placeholder name clients give a freshly created thread; the first
	// reply replaces it with a generated name. legacyDefaultChatName is what older clients sent
	// ("chat" before the app standardised on "thread") and is still auto-renamed.
	defaultChatName       = "New thread"
	legacyDefaultChatName = "New Chat"

	checkpointMaxAssistantMessagesSinceStart   = 5
	checkpointMaxAssistantMessagesSinceSummary = 20
	checkpointMaxLastInputTokens               = 30_000
	checkpointMaxEstimatedContextTokens        = 32_000
	// checkpointMinTurnsBetweenCheckpoints throttles token-triggered compaction so a
	// burst of tool-heavy turns (e.g. agent job runs with large web-search results)
	// cannot force a checkpoint every turn. Scheduled turn-count checkpointing is
	// unaffected.
	checkpointMinTurnsBetweenCheckpoints = 5

	MAX_PERSONALITY_FILES       = 40
	maxToolCallRounds           = 10
	jobDraftDeltaFlushMinChars  = 96
	jobDraftDeltaFlushMaxWait   = 250 * time.Millisecond
	jobDraftDeltaPersistTimeout = 2 * time.Second
	// Allow a short detached write window when the generation context is cancelled
	// but we still need to persist terminal job state.
	jobTerminalPersistTimeout = 5 * time.Second

	safetyViolationAssistantMessage = "⚠️ This message has triggered a safety/ethics violation and cannot be processed"
)

// Retry eligibility errors for chat message retry HTTP API.
var (
	ErrRetryChatMismatch  = errors.New("chat message does not belong to this chat")
	ErrRetryNotUserOrigin = errors.New("only user messages can be retried")
)

// HandleUserMessage handles a user message and initiates the agent processing flow
func (a *Agent) HandleUserMessage(ctx context.Context, request models.ChatMessage) (*models.ChatMessageResponse, error) {
	// The turn runs on its own context (it outlives the request); carry over where the turn was
	// started from, so the meter can tell the owner's own traffic from a plugin's or a webhook's.
	turnSource := metering.TurnSourceFromContext(ctx)
	ctx, ok := middleware.CopyUserToIDContext(ctx, context.Background())
	if !ok {
		return nil, errors.New("user ID not found in context")
	}
	ctx = metering.WithTurnSource(ctx, turnSource)
	// Extract user ID from context
	userID, _ := middleware.GetUserIDFromContext(ctx)
	if err := a.refuseLockedAccount(ctx, userID); err != nil {
		return nil, err
	}
	// A turn that names a model the sender cannot use fails here, before anything is stored
	// (ErrTurnModelUnavailable), rather than as a failed job or on the chat's model.
	if id := request.TurnOptions.TurnModelID(); id != nil {
		if _, err := a.turnModel(ctx, userID, *id); err != nil {
			return nil, err
		}
	}

	// The build's moderation check (if any) runs before anything is stored: a blocked message is
	// not saved and starts nothing (ContentBlockedError).
	if err := a.moderate(ctx, ModerationCheck{
		Stage:  ModerationStageInput,
		Path:   ModerationPathSend,
		UserID: userID,
		ChatID: request.ChatID,
		Text:   request.Message,
	}); err != nil {
		return nil, err
	}

	// A client may still send a retired system ritual; it has no row to link to.
	request.Rituals = dropRetiredRituals(request.Rituals)
	// A turn sent with memory saving off is flagged on its message, so a later checkpoint knows,
	// and a message with turn options always runs as a turn of its own, never as a steer.
	turnSendRequest(&request)

	// Create a new chat message in the database
	chatMessage, err := a.ds.CreateChatMessage(ctx, userID, request)
	if err != nil {
		return nil, fmt.Errorf("failed to create chat message: %w", err)
	}
	// Request-only, never stored: carried to the turn in memory (nil on an ordinary send).
	chatMessage.TurnOptions = request.TurnOptions
	chatMessage.ModerationChecked = moderateTurnText != nil

	// Create a job for asynchronous processing
	newJob, err := a.ds.CreateJob(ctx, userID, models.Job{
		JobType:     JobTypeChatMessage,
		Reference:   chatMessage.ID.String(),
		Status:      models.JobStatusPending,
		DraftDeltas: []string{},
		Steer:       request.Steer,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create job: %w", err)
	}

	// Start the background processing with a cancellable runtime context. The run owns newJob
	// from here on (updateJobStatus rewrites it), so the response uses the id read before.
	jobID := newJob.ID
	runCtx, cancel := context.WithCancel(ctx)
	a.registerRunningJobCancel(jobID, userID, cancel)
	go a.watchChatJobCancel(runCtx, userID, jobID, cancel)
	go a.runAsyncChatMessageJob(runCtx, cancel, newJob, chatMessage.ID, "processing", func() error {
		_, err := a.handleUserMessage(runCtx, newJob, chatMessage)
		return err
	})

	// Return response with job details
	return &models.ChatMessageResponse{
		ID:    chatMessage.ID,
		JobID: jobID.String(),
		Type:  JobTypeChatMessage,
	}, nil
}

// runAsyncChatMessageJob is the background goroutine body shared by a new send
// (HandleUserMessage) and a retry (RetryUserChatMessage): it runs turn under job telemetry and
// logs how it ended, where action ("processing", "retry") names the path in the log messages.
// An unrecovered panic in any goroutine takes down the whole process (and so the pod), so it
// recovers here and ends just that job instead — e.g. a post-inference checkpoint summary that
// a provider rejects must not crash every other in-flight chat.
func (a *Agent) runAsyncChatMessageJob(runCtx context.Context, cancel context.CancelFunc, job *models.Job, chatMessageID uuid.UUID, action string, turn func() error) {
	defer cancel()
	defer a.unregisterRunningJobCancel(job.ID)
	defer a.recoverAsyncMessageJob(runCtx, job.UserID, job.ID, chatMessageID)
	err := a.runTrackedJob(runCtx, job, turn)
	if err == nil {
		return
	}
	if errors.Is(err, context.Canceled) {
		a.logger.Info("async agent message "+action+" cancelled",
			zap.String("job_id", job.ID.String()),
			zap.String("chat_message_id", chatMessageID.String()),
		)
		return
	}
	a.logger.Error("async agent message "+action+" failed",
		zap.String("job_id", job.ID.String()),
		zap.String("chat_message_id", chatMessageID.String()),
		zap.Error(err),
	)
}

// recoverAsyncMessageJob is the deferred panic guard for async chat-message processing.
// A panic in the background goroutine would otherwise crash the whole process (the pod);
// here it is contained to the single job, ended by endPanickedTurn, and logged with its stack.
// Failing to end the job is itself logged and swallowed — recovery must never re-panic.
func (a *Agent) recoverAsyncMessageJob(runCtx context.Context, userID, jobID, chatMessageID uuid.UUID) {
	recovered := recover()
	if recovered == nil {
		return
	}
	a.logger.Error("panic recovered in async agent message processing",
		zap.String("job_id", jobID.String()),
		zap.String("chat_message_id", chatMessageID.String()),
		zap.Any("panic", recovered),
		zap.ByteString("stack_trace", debug.Stack()),
	)
	if err := a.endPanickedTurn(runCtx, userID, jobID, chatMessageID); err != nil {
		a.logger.Error("failed to end async agent message job after panic",
			zap.String("job_id", jobID.String()),
			zap.Error(err),
		)
	}
}

// endPanickedTurn ends the job of a chat turn that panicked. A turn whose reply was already saved is
// complete: the panic was in the work after it. Any other is failed like an ordinary failure: what
// it streamed is kept as a partial reply, and the user message is flagged so the thread offers a
// retry. The turn may have ended the job on its way out (finishAbandonedTurnJob), so the row decides.
func (a *Agent) endPanickedTurn(ctx context.Context, userID, jobID, chatMessageID uuid.UUID) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), jobTerminalPersistTimeout)
	defer cancel()
	if _, err := a.ds.FinishTurnJobIfActive(ctx, userID, jobID, false, turnBrokeOffMessage); err != nil {
		return err
	}
	job, err := a.ds.GetJob(ctx, userID, jobID)
	if err != nil {
		return err
	}
	if job.Status != models.JobStatusFailed || job.ResultID != nil || job.Error != turnBrokeOffMessage {
		return nil
	}
	msg, err := a.ds.GetChatMessage(ctx, userID, chatMessageID)
	if err != nil {
		return err
	}
	a.setJobStatusFailedWithPartial(ctx, job, msg, nil, errors.New(turnBrokeOffMessage))
	return nil
}

// RetryUserChatMessage enqueues another chat_message job for an existing user turn.
// When a non-terminal job already exists for that message, returns its job id without creating a duplicate.
func (a *Agent) RetryUserChatMessage(ctx context.Context, chatID, messageID uuid.UUID) (*models.ChatMessageResponse, error) {
	detachedCtx, userID, err := detachTurnContext(ctx)
	if err != nil {
		return nil, err
	}
	if err := a.refuseLockedAccount(detachedCtx, userID); err != nil {
		return nil, err
	}

	msg, err := a.ds.GetChatMessage(detachedCtx, userID, messageID)
	if err != nil {
		return nil, err
	}
	if msg.ChatID != chatID {
		return nil, ErrRetryChatMismatch
	}
	if msg.Origin != models.MessageOriginUser {
		return nil, ErrRetryNotUserOrigin
	}
	if msg.SupersededAt != nil {
		// Taken back (SupersedeTurn): hidden like a message that is not there, and its reply
		// would be superseded as it was saved.
		return nil, datastore.ErrChatMessageNotFound
	}

	active, err := a.ds.FindLatestActiveChatMessageJob(detachedCtx, userID, messageID)
	if err != nil {
		return nil, err
	}
	if active != nil {
		return &models.ChatMessageResponse{
			ID:    messageID,
			JobID: active.ID.String(),
			Type:  JobTypeChatMessage,
		}, nil
	}

	if err := a.moderateSavedUserMessage(detachedCtx, userID, msg, ModerationPathRetry); err != nil {
		return nil, err
	}
	// Checked again as the run is created: another retry may have started one since.
	run, created, err := a.ds.RetryTurn(detachedCtx, userID, messageID, time.Now())
	if err != nil {
		return nil, fmt.Errorf("failed to create job: %w", err)
	}
	if !created {
		return &models.ChatMessageResponse{ID: messageID, JobID: run.ID.String(), Type: JobTypeChatMessage}, nil
	}
	return a.startUserMessageRun(detachedCtx, userID, run, msg, "retry"), nil
}

// detachTurnContext detaches a turn started from a request from the request's cancellation: the
// user id and timezone are copied into a fresh Background context (see
// middleware.CopyUserToIDContext), and so is the turn source, as in HandleUserMessage.
func detachTurnContext(ctx context.Context) (context.Context, uuid.UUID, error) {
	turnSource := metering.TurnSourceFromContext(ctx)
	detachedCtx, ok := middleware.CopyUserToIDContext(ctx, context.Background())
	if !ok {
		return nil, uuid.Nil, errors.New("user ID not found in context")
	}
	detachedCtx = metering.WithTurnSource(detachedCtx, turnSource)
	userID, _ := middleware.GetUserIDFromContext(detachedCtx)
	return detachedCtx, userID, nil
}

// startUserMessageRun starts newJob, a chat_message job just created for the saved user message
// msg (a retry, or a regenerate with msg.TurnOptions set), in the background on detachedCtx.
func (a *Agent) startUserMessageRun(detachedCtx context.Context, userID uuid.UUID, newJob *models.Job, msg *models.ChatMessage, action string) *models.ChatMessageResponse {
	// The run owns newJob once it starts (updateJobStatus rewrites it): read its id first.
	jobID := newJob.ID
	runCtx, cancel := context.WithCancel(detachedCtx)
	a.registerRunningJobCancel(jobID, userID, cancel)
	// Like a new send, the run stops when it is cancelled from another API instance (a Stop, or
	// the turn taken back there: SupersedeTurn).
	go a.watchChatJobCancel(runCtx, userID, jobID, cancel)
	go a.runAsyncChatMessageJob(runCtx, cancel, newJob, msg.ID, action, func() error {
		_, err := a.handleUserMessage(runCtx, newJob, msg)
		return err
	})

	return &models.ChatMessageResponse{
		ID:    msg.ID,
		JobID: jobID.String(),
		Type:  JobTypeChatMessage,
	}
}

// handleUserMessage handles the agent processing flow for a user message
func (a *Agent) handleUserMessage(ctx context.Context, chatJob *models.Job, chatMessage *models.ChatMessage) (*models.ChatMessage, error) {
	assertNoTestHooksInProduction(a)
	// The sync webhook path runs agent_job_run jobs through here too; label those as jobs.
	callPath := userTurnCallPath(chatJob)
	ctx = a.withCallPath(ctx, callPath)

	started, err := a.ds.StartTurnJob(ctx, chatJob.UserID, chatJob.ID)
	if err != nil {
		a.logger.Error("failed to update job status", zap.Error(err))
		return nil, a.endTurnBeforeReply(ctx, chatJob, fmt.Errorf("failed to update job status: %w", err))
	}
	if !started {
		// The running turn took this follow-up in, or it was stopped, before this worker started.
		return nil, a.endTurnBeforeReply(ctx, chatJob, errQueuedTurnCancelled)
	}
	chatJob.Status = models.JobStatusProcessing
	// Defensive reset: guarantee each turn starts from a clean streaming buffer,
	// even if any previous run left residual draft chunks.
	if err := a.ds.ClearJobDraftDeltas(ctx, chatJob.UserID, chatJob.ID); err != nil {
		a.logger.Warn("failed to clear job draft deltas before generation",
			zap.String("job_id", chatJob.ID.String()),
			zap.Error(err),
		)
	}
	a.logger.Info("starting job for user message",
		zap.String("user_id", chatJob.UserID.String()),
		zap.String("chat_message_id", chatMessage.ID.String()))

	// A run whose start did not check its message (a scheduled or synchronous run) checks it here.
	if err := a.moderateRunInput(ctx, chatJob, chatMessage); err != nil {
		a.logger.Info("moderation refused the run's message",
			zap.String("job_id", chatJob.ID.String()), zap.Error(err))
		return nil, a.endTurnBeforeReply(ctx, chatJob, err)
	}

	// Turn gate: wait until earlier turns in this chat have finished, so this one builds its context
	// on their replies and never races their writes to shared chat/personality state (#254).
	releaseTurn, err := a.awaitUserChatTurn(ctx, chatJob, chatMessage.ChatID)
	if err != nil {
		return nil, a.endTurnBeforeReply(ctx, chatJob, err)
	}
	defer releaseTurn()

	// Rehydration gate: if this thread was just restored from import and its summary is still being
	// generated, stall here until it settles so the turn runs against the checkpoint summary + recent
	// window rather than the full (possibly huge) history. No-op for native/ready threads.
	a.WaitForThreadRehydration(ctx, chatJob.UserID, chatMessage.ChatID)

	// Prepare chat context (chat, memories, model). A turn whose options name a model runs on it.
	chatCtx, err := a.prepareUserTurnContext(ctx, chatJob.UserID, chatMessage, a.newMemoryLoadProgress(chatJob))
	if err != nil {
		a.logger.Error("failed to prepare chat context", zap.Error(err))
		return nil, a.endTurnBeforeReply(ctx, chatJob, err)
	}
	// The rest of the turn's background work, its checkpoint included, runs on the personality's
	// own model where it has one.
	ctx = withPersonalityModel(ctx, chatCtx.chat.PersonalityBackgroundModelID)
	chatCtx.promptJob = interactivePromptJob(ctx, chatJob, chatCtx)
	// Resolve active mood and load mood-driven rituals before determining action type
	// (a mood may inject image-generation rituals). Mode skills are injected into the
	// mode context segment, not the user message.
	doneMood := a.timeTurnStage(ctx, turnStageMood)
	chatCtx.activeMood = a.resolveActiveMood(ctx, chatJob.UserID, chatCtx, chatMessage.Message, chatMessage.ID)
	a.resolveTurnSettings(ctx, chatCtx, chatCtx.activeMood)
	ctx = withTurnAgentLoop(ctx, chatCtx)
	moodRituals := a.loadMoodRituals(ctx, chatJob.UserID, chatCtx.activeMood)
	if chatCtx.chat != nil && chatCtx.chat.IsSandboxed() {
		// A mood's rituals carry skill text and linked MCP servers from the owner's account; a
		// sandboxed conversation keeps the mood's own prompt but none of that.
		moodRituals = nil
	}
	chatCtx.activeMoodRituals = moodRituals
	// Skills in scope, loaded in the chat and active this turn (ADR 0x035); needs the mode's skills.
	a.prepareTurnSkills(ctx, chatJob.UserID, chatCtx, chatMessage)
	doneMood()

	turnActionType := models.ActionTypeChatMessage

	// Quota gate — checked after prepareChatContext so we know the model tier.
	// The check is fuzzy by design (see metering.Meter.Check); the meter's atomic
	// quota consumption at Record time is the precise enforcer.
	qd := a.meter.Check(ctx, chatJob.UserID, chatCtx.modelSubscriptionTier, turnActionType)
	if err := ctx.Err(); err != nil {
		// Stopped while the context was being prepared: a meter that could not read is no refusal.
		return nil, a.endTurnBeforeReply(ctx, chatJob, err)
	}
	if !qd.Allowed {
		quotaErr := a.quotaExceeded(ctx, chatJob.UserID)
		a.logger.Warn("quota check failed, rejecting message", zap.String("user_id", chatJob.UserID.String()))
		a.recordQuotaRejection(ctx)
		return nil, a.endTurnBeforeReply(ctx, chatJob, quotaErr)
	}
	chatCtx.meterDecision = qd
	chatCtx.turnID = chatJob.ID.String()
	chatCtx.actionType = turnActionType
	doneBuildContext := a.timeTurnStage(ctx, turnStageBuildContext)
	var imageBytes map[uuid.UUID][]byte
	// Every provider takes images inline (base64 bytes read from the object store); no provider
	// holds a copy of the file for us to reference.
	if chatCtx.modelVisionSupport {
		imageBytes = a.loadImageBytesForVision(ctx, chatJob.UserID, chatMessage)
	}
	modelContext, err := a.buildModelContextForChatMessage(ctx, chatJob.UserID, chatMessage, chatCtx, imageBytes)
	doneBuildContext()
	if err != nil {
		a.logger.Error("failed to build model context", zap.Error(err))
		return nil, fmt.Errorf("failed to build model context: %w", a.endTurnBeforeReply(ctx, chatJob, err))
	}

	agentMessage, result, err := a.generateAssistantForMessage(ctx, chatJob.UserID, chatJob, chatMessage, chatCtx, modelContext)
	if err != nil {
		if violation, ok := provider.IsSafetyViolationError(err); ok {
			// Recovery only succeeds when handleSafetyViolation returns nil error.
			// If it returns an error, we intentionally fail the job below.
			agentMessage, result, err = a.handleSafetyViolation(ctx, chatJob.UserID, chatMessage, chatCtx, violation)
		}
	}
	if err != nil {
		// The turn's own context may have ended with it; its values (the turn's source) still apply.
		persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), jobTerminalPersistTimeout)
		defer cancel()
		if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
			a.noteTurnFilesInDraft(persistCtx, chatJob, chatCtx)
			resultID, cerr := a.setJobStatusCancelledWithPartial(persistCtx, chatJob, chatMessage, chatCtx)
			if cerr != nil {
				a.logger.Error("failed to persist cancelled chat job state", zap.Error(cerr))
				a.setJobStatusFailed(persistCtx, chatJob, cerr)
				return nil, cerr
			}
			a.recordCancelledChatUsage(persistCtx, chatJob, chatMessage, chatCtx, modelContext, qd, err, resultID)
			a.savePartialTurnFiles(ctx, chatJob.UserID, chatMessage.ChatID, resultID, chatCtx)
			return nil, context.Canceled
		}
		if failsWithoutPartial(err) {
			// A reply moderation refused is not kept, not even the part that streamed.
			a.logger.Info("moderation refused the reply", zap.String("job_id", chatJob.ID.String()), zap.Error(err))
			a.setJobStatusFailed(persistCtx, chatJob, err)
			return nil, err
		}
		a.logger.Error("failed to generate assistant response", zap.Error(err))
		a.noteTurnFilesInDraft(persistCtx, chatJob, chatCtx)
		resultID := a.setJobStatusFailedWithPartial(persistCtx, chatJob, chatMessage, chatCtx, err)
		a.savePartialTurnFiles(ctx, chatJob.UserID, chatMessage.ChatID, resultID, chatCtx)
		return nil, err
	}
	// The reply is saved, so what records it (the job, the user turn, the chat) is written even when
	// a Stop lands now. The later phases keep ctx: a Stop still ends them.
	saveCtx, cancelSave := context.WithTimeout(context.WithoutCancel(ctx), jobTerminalPersistTimeout)
	defer cancelSave()
	// Persist inference milestone (job → inference_complete, tokens, chat metadata); expression/compaction follow only on success.
	if err := a.persistInferencePhase(saveCtx, chatJob, chatMessage, chatCtx.chat, chatCtx, result, agentMessage, true); err != nil {
		a.logger.Error("failed to persist inference phase", zap.Error(err))
		if agentMessage != nil {
			if ierr := a.advanceJobInferenceComplete(saveCtx, chatJob, agentMessage.ID); ierr != nil {
				a.logger.Error("failed to recover job after inference persist failure", zap.Error(ierr))
				a.setJobStatusFailed(saveCtx, chatJob, err)
				return nil, err
			}
			a.persistUserTurnAndChatAfterInference(saveCtx, chatJob.UserID, chatMessage, chatCtx.chat, chatCtx, result, true)
			if cerr := a.ds.SetChatMessageLastError(saveCtx, chatJob.UserID, chatMessage.ID, nil, ""); cerr != nil {
				a.logger.Warn("failed to clear user message last_error_message after inference recovery", zap.Error(cerr))
			}
			a.runUserChatPostInferencePhases(ctx, chatJob, chatMessage, agentMessage, chatCtx, modelContext, qd)
			return agentMessage, nil
		}
		a.setJobStatusFailed(saveCtx, chatJob, err)
		return nil, err
	}

	a.runUserChatPostInferencePhases(ctx, chatJob, chatMessage, agentMessage, chatCtx, modelContext, qd)
	return agentMessage, nil
}

// runUserChatPostInferencePhases tells the reply hooks about the saved reply and records the turn's usage, then runs
// expression picking, finalizeChat (checkpoints, memories) and job completion advances. Call only after
// persistInferencePhase succeeds; do not call when the job is failed.
func (a *Agent) runUserChatPostInferencePhases(
	ctx context.Context,
	chatJob *models.Job,
	chatMessage, agentMessage *models.ChatMessage,
	chatCtx *chatContext,
	modelContext *provider.ModelContext,
	qd metering.Decision,
) {
	if chatJob == nil {
		return
	}
	if chatJob.Status == models.JobStatusFailed || chatJob.Status == models.JobStatusCancelled {
		a.logger.Warn("skipping post-inference phases for terminal non-success job",
			zap.String("job_id", chatJob.ID.String()),
			zap.String("user_id", chatJob.UserID.String()),
			zap.String("status", string(chatJob.Status)),
		)
		return
	}

	a.fireReplyHook(chatJob.UserID, agentMessage, chatMessage, chatJob, userTurnCallPath(chatJob))
	a.recordTurnUsage(ctx, chatJob.UserID, chatMessage, agentMessage, chatCtx, models.ActionTypeChatMessage, qd)
	// The caller's per-turn context applied to this turn's reply only: the expression pick and
	// the checkpoint (scratchpad, memories, summary) never see it, so none of it gets stored.
	modelContext = modelContext.WithoutTurnContext()

	if err := a.applyExpressionPhase(ctx, chatJob.UserID, chatJob, chatCtx, modelContext, chatMessage.Message, agentMessage); err != nil {
		a.logger.Error("expression phase failed", zap.Error(err))
	}

	a.finalizeChat(ctx, chatJob.UserID, chatMessage, agentMessage, chatCtx, modelContext)

	if err := a.advanceChatJobStatus(ctx, chatJob, models.JobStatusCompactionComplete); err != nil {
		a.logger.Error("failed to advance job to compaction_complete", zap.Error(err))
	}
	if err := a.advanceChatJobStatus(ctx, chatJob, models.JobStatusComplete); err != nil {
		a.logger.Error("failed to finalize job", zap.Error(err))
	}
}
