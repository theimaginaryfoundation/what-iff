package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/providerkeys"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// updateJobStatus updates the job status in the database
func (a *Agent) updateJobStatus(ctx context.Context, job *models.Job, status models.JobStatus) error {
	job.Status = status
	updatedJob, err := a.ds.UpdateJob(ctx, job.UserID, *job)
	if err != nil {
		return fmt.Errorf("failed to update job status: %w", err)
	}
	*job = *updatedJob
	return nil
}

// setJobStatusFailedWithPartial preserves already-streamed text before marking a chat turn
// failed. The user message keeps the failure banner; the partial assistant message remains
// readable rather than disappearing with the draft buffer. It returns the partial's id, or nil
// when there was nothing to keep.
func (a *Agent) setJobStatusFailedWithPartial(
	ctx context.Context,
	chatJob *models.Job,
	userMessage *models.ChatMessage,
	chatCtx *chatContext,
	cause error,
) *uuid.UUID {
	if chatJob == nil {
		a.logger.Error("cannot persist failed chat job with partial response: job is nil", zap.Error(cause))
		return nil
	}
	if cause == nil {
		a.logger.Error("cannot persist failed chat job with partial response: cause is nil",
			zap.String("job_id", chatJob.ID.String()))
		return nil
	}
	if userMessage == nil {
		a.logger.Warn("cannot preserve streamed response without the triggering user message",
			zap.String("job_id", chatJob.ID.String()))
		a.setJobStatusFailed(ctx, chatJob, cause)
		return nil
	}

	generationModel := ""
	generationPersonality := ""
	var moodID *uuid.UUID
	if chatCtx != nil {
		generationModel = chatCtx.model
		moodID = activeMoodID(chatCtx.activeMood)
		if chatCtx.chat != nil {
			generationPersonality = a.resolvePersonalityName(ctx, chatJob.UserID, chatCtx.chat.PersonalityID)
		}
	}
	failureMessage := strings.TrimSpace(providerkeys.FailureText(cause))
	updated, resultID, err := a.ds.FinalizeFailedChatJobWithPartial(
		ctx,
		chatJob.UserID,
		chatJob.ID,
		userMessage.ChatID,
		generationModel,
		generationPersonality,
		failureMessage,
		failureCode(cause),
		moodID,
	)
	if err != nil {
		a.logger.Error("failed to persist failed chat job with partial response", zap.Error(err))
		a.setJobStatusFailed(ctx, chatJob, cause)
		return nil
	}
	*chatJob = *updated
	if failureMessage == "" {
		return resultID
	}
	if err := a.ds.SetChatMessageLastError(ctx, chatJob.UserID, userMessage.ID, &failureMessage, failureCode(cause)); err != nil {
		a.logger.Warn("failed to set user message last_error_message for failed job", zap.Error(err))
	}
	return resultID
}

func (a *Agent) setJobStatusFailed(ctx context.Context, chatJob *models.Job, cause error) {
	if chatJob == nil {
		return
	}
	toSave := *chatJob
	toSave.Status = models.JobStatusFailed
	toSave.Error = providerkeys.FailureText(cause)
	toSave.ErrorCode = failureCode(cause)
	updated, uerr := a.ds.UpdateJob(ctx, chatJob.UserID, toSave)
	if uerr != nil {
		a.logger.Error("failed to update job", zap.Error(uerr))
		return
	}
	if cerr := a.ds.ClearJobDraftDeltas(ctx, chatJob.UserID, chatJob.ID); cerr != nil {
		a.logger.Warn("failed to clear job draft deltas on failed job", zap.Error(cerr))
	} else {
		updated = draftCleared(updated)
	}
	*chatJob = *updated

	if chatJob.JobType != JobTypeChatMessage || cause == nil {
		return
	}
	ref := strings.TrimSpace(chatJob.Reference)
	if ref == "" {
		return
	}
	userMsgID, perr := uuid.Parse(ref)
	if perr != nil {
		return
	}
	errText := strings.TrimSpace(providerkeys.FailureText(cause))
	if errText == "" {
		return
	}
	if serr := a.ds.SetChatMessageLastError(ctx, chatJob.UserID, userMsgID, &errText, failureCode(cause)); serr != nil {
		a.logger.Warn("failed to set user message last_error_message for failed job", zap.Error(serr))
	}
}

func (a *Agent) setJobStatusCancelledWithPartial(ctx context.Context, chatJob *models.Job, userMessage *models.ChatMessage, chatCtx *chatContext) (*uuid.UUID, error) {
	if chatJob == nil || userMessage == nil {
		return nil, nil
	}
	generationPersonality := ""
	generationModel := ""
	var moodID *uuid.UUID
	if chatCtx != nil {
		generationPersonality = a.resolvePersonalityName(ctx, chatJob.UserID, chatCtx.chat.PersonalityID)
		generationModel = chatCtx.model
		moodID = activeMoodID(chatCtx.activeMood)
	}
	updated, resultID, finalizeErr := a.ds.FinalizeCancelledChatJobWithPartial(
		ctx,
		chatJob.UserID,
		chatJob.ID,
		userMessage.ChatID,
		generationModel,
		generationPersonality,
		moodID,
	)
	if finalizeErr != nil {
		return nil, finalizeErr
	}
	*chatJob = *updated
	return resultID, nil
}

func estimateOpenAICancelUsage(modelContext *provider.ModelContext, partialOutputText string, counter *provider.TokenCounter) (inputTokens int64, outputTokens int64, ok bool) {
	if modelContext == nil || counter == nil {
		return 0, 0, false
	}
	segmentEstimates := modelContext.EstimatedTokensBySegment(counter)
	var inputEstimate int64
	for _, n := range segmentEstimates {
		if n > 0 {
			inputEstimate += int64(n)
		}
	}
	if inputEstimate <= 0 {
		return 0, 0, false
	}
	var outputEstimate int64
	if n, err := counter.CountTokens(partialOutputText); err == nil && n > 0 {
		outputEstimate = int64(n)
	}
	return inputEstimate, outputEstimate, true
}

const (
	// cancelUsageLocalEstimate is the token_source of a stopped call whose tokens are counted here,
	// because the provider reported none.
	cancelUsageLocalEstimate = "openai_local_estimate"
	// cancelUsageEarlierCall is the token_source of a stopped call whose input is taken from an
	// earlier call of the turn (minNextCallInput).
	cancelUsageEarlierCall = "earlier_call_input"
)

// minNextCallInput is the least input the turn's next model call can have: every call sends the
// input of the one before it again, with what has happened since. The first call after an Advanced
// run compacted its context starts from the turn's original context instead, which is what the
// turn's first call sent. 0 when no call has finished.
func (c *chatContext) minNextCallInput() int64 {
	n := len(c.calls)
	switch {
	case n == 0:
		return 0
	case n == c.compactedAt:
		return c.calls[0].InputTokens
	default:
		return c.calls[n-1].InputTokens
	}
}

func cancelledInputTokensForBilling(
	err error,
	chatCtx *chatContext,
	modelContext *provider.ModelContext,
	partialOutputText string,
	counter *provider.TokenCounter,
) (tokens int64, source string, outputTokens int64, outputKnown bool, providerUsageAvailable bool) {
	const fallbackInputTokens int64 = 1
	usage, ok := provider.ExtractCancelUsage(err)
	if ok && usage.InputTokens > 0 {
		return usage.InputTokens, usage.Source, usage.OutputTokens, true, usage.Available
	}
	if chatCtx != nil && !models.IsAnthropicModel(chatCtx.modelProvider, chatCtx.model) {
		if in, out, estimated := estimateOpenAICancelUsage(modelContext, partialOutputText, counter); estimated {
			return in, cancelUsageLocalEstimate, out, true, false
		}
	}
	if ok && usage.Source != "" {
		source = usage.Source
	} else {
		source = "fallback_min_1"
	}
	return fallbackInputTokens, source, 0, false, false
}

func (a *Agent) recordCancelledChatUsage(
	ctx context.Context,
	chatJob *models.Job,
	userMessage *models.ChatMessage,
	chatCtx *chatContext,
	modelContext *provider.ModelContext,
	qd metering.Decision,
	cause error,
	partialAssistantID *uuid.UUID,
) {
	if chatJob == nil || userMessage == nil || chatCtx == nil {
		return
	}
	var partialMsg *models.ChatMessage
	partialText := ""
	if partialAssistantID != nil && *partialAssistantID != uuid.Nil {
		msg, err := a.ds.GetChatMessage(ctx, chatJob.UserID, *partialAssistantID)
		if err != nil {
			a.logger.Warn("failed to load cancelled partial assistant message for billing estimate",
				zap.String("message_id", partialAssistantID.String()),
				zap.Error(err))
		} else {
			partialMsg = msg
			if msg.Message != partialTurnFilesMessage && msg.Message != datastore.PartialAgentRunMessage {
				// Those two are the app's words, not output of the model.
				partialText = msg.Message
			}
		}
	}
	inputTokens, tokenSource, outputTokens, outputKnown, providerUsageAvailable := cancelledInputTokensForBilling(
		cause,
		chatCtx,
		modelContext,
		partialText,
		a.tokenCounter,
	)
	outputEstimated := tokenSource == cancelUsageLocalEstimate
	if least := chatCtx.minNextCallInput(); chatCtx.callInFlight && !providerUsageAvailable && inputTokens < least {
		// The estimate counts only the turn's original context, without tool schemas and results,
		// and some providers have none at all.
		inputTokens, tokenSource = least, cancelUsageEarlierCall
	}
	metadata := map[string]interface{}{
		"cancelled":                true,
		"token_source":             tokenSource,
		"input_tokens":             inputTokens,
		"provider_usage_available": providerUsageAvailable,
	}
	if outputKnown {
		metadata["output_tokens"] = outputTokens
	}
	recordAction := models.ActionTypeChatMessage
	u := withTurnSettingsUsage(chatCtx, metering.Usage{
		UserID:     chatJob.UserID,
		ActionType: recordAction,
		Model:      chatCtx.model,
		ChatID:     userMessage.ChatID.String(),
		Tokens:     inputTokens,
		Source:     metering.TurnSourceFromContext(ctx),
		OwnKey:     a.ownKey(chatCtx.connection),
		Metadata:   metadata,
	})
	if chatCtx.callInFlight {
		// Adapters report only the calls that finished: add the one Stop cut short as an estimate.
		// There is none when Stop landed between calls.
		u.Tokens = inputTokens
		if chatCtx.callsReported {
			call := metering.CallUsage{Model: chatCtx.model, InputTokens: inputTokens}
			if outputKnown {
				call.OutputTokens = outputTokens
			}
			if outputEstimated {
				// Estimated from the whole partial: leave out what the finished calls wrote.
				if n, err := a.tokenCounter.CountTokens(chatCtx.textBeforeCall); err == nil {
					call.OutputTokens = max(0, call.OutputTokens-int64(n))
				}
			}
			u.Calls = append(u.Calls, call)
			metadata["in_flight_call_estimated"] = true
		}
	}
	a.meter.Record(ctx, qd, u)
	if !chatCtx.turnSettings.Advanced() {
		// An Advanced run's web searches were metered as it ended (settleUnfinishedAdvancedRun).
		if usage, ok := a.webSearchUsage(chatJob.UserID, userMessage.ChatID, chatCtx, recordAction); ok {
			a.meter.Record(ctx, qd, usage)
		}
	}
	if partialMsg == nil || !outputKnown {
		return
	}
	partialMsg.Tokens = outputTokens
	if _, err := a.ds.UpdateChatMessage(ctx, chatJob.UserID, *partialMsg); err != nil {
		a.logger.Warn("failed to update cancelled partial assistant output tokens",
			zap.String("message_id", partialMsg.ID.String()),
			zap.Error(err))
	}
}

// nonEmptyStringPtr returns a pointer to s, or nil when s is blank.
func nonEmptyStringPtr(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return &s
}
