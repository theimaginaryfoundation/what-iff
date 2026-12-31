package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/imageutil"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// saveAgentResponse saves the agent's response message and tool calls using the
// provider-agnostic GenerateResponse. OpenAI-native attachment persistence is
// handled separately by the OpenAI adapter path.
// agentRun is the structured record of an Advanced turn (nil on Standard turns, whose reasoning is
// result.Reasoning).
// excludeFromMemory flags the reply of a turn kept out of memory (chatContext.memorySaveOff).
// A generated file that cannot be stored does not fail the turn, whose text is already saved: the
// reply is given a note about it instead (noteUnsavedFiles).
func (a *Agent) saveAgentResponse(ctx context.Context, userID, chatID uuid.UUID, result *provider.GenerateResponse, toolCalls []*models.ToolCall, generatedAttachments []*models.FileAttachment, generationModel string, generationPersonality string, generationMoodID *uuid.UUID, agentRun *models.AgentRun, excludeFromMemory bool) (*models.ChatMessage, error) {
	agentMessage, err := a.ds.CreateChatMessage(ctx, userID, models.ChatMessage{
		ChatID:           chatID,
		Message:          result.Text,
		FinalRoundOffset: result.FinalRoundStart,
		// Standard turns only: an Advanced run's earlier steps end in answers of their own.
		PreambleCommentary: result.PreambleCommentary && agentRun == nil,
		Origin:             models.MessageOriginAssistant,
		ResponseID:         &result.ID,
		Tokens:             result.OutputTokens,
		ModelReasoning:     nonEmptyStringPtr(result.Reasoning),
		AgentRun:           agentRun,
		// A scheduled run's reply records its job (ADR 0x040); nil on every other turn.
		JobRun:                models.JobRunFromContext(ctx),
		GenerationModel:       generationModel,
		GenerationPersonality: generationPersonality,
		GenerationMoodID:      generationMoodID,
		ToolCalls:             toolCalls,
		// The comments the reply made on the user's files, shown as links (ADR 0x046).
		CommentRefs:       tools.CommentRefsFromCalls(toolCalls),
		ExcludeFromMemory: excludeFromMemory,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create chat message: %w", err)
	}

	// The reply is in the thread from here on, so its files are saved even if the turn is stopped.
	ctx = context.WithoutCancel(ctx)
	a.saveTurnFiles(ctx, userID, agentMessage, generatedAttachments)

	// Reload message so returned model includes attachments created post-save.
	if refreshed, err := a.ds.GetChatMessage(ctx, userID, agentMessage.ID); err == nil && refreshed != nil {
		agentMessage = refreshed
	} else if err != nil {
		a.logger.Error("failed to reload assistant message after saving attachments",
			zap.String("chat_message_id", agentMessage.ID.String()),
			zap.Error(err),
		)
	}

	return agentMessage, nil
}

// linkContextAttachment shows an existing file the model fetched to look at (ContextOnly) on the
// reply, as a reference row sharing the original's stored object rather than a fresh copy. A file
// fetched more than once in a turn is shown once. It is best effort: the reply stands without it,
// so a failure is logged and does not count against the turn's generated attachments.
func (a *Agent) linkContextAttachment(ctx context.Context, userID, replyID uuid.UUID, att *models.FileAttachment, shown map[uuid.UUID]bool) {
	if att.ID == uuid.Nil || shown[att.ID] {
		return
	}
	shown[att.ID] = true
	ref, err := a.ds.CreateContextReference(ctx, userID, att.ID, replyID)
	if err != nil {
		a.logger.Warn("failed to show a fetched file on the reply",
			zap.String("chat_message_id", replyID.String()),
			zap.String("source_attachment_id", att.ID.String()),
			zap.Error(err))
		return
	}
	if ref != nil && strings.HasPrefix(att.FileType, models.ImageMIMEPrefix) {
		// Thumbnails are stored per attachment id, so the reference needs its own.
		imageutil.CopyThumbnail(a.fileStore, a.logger, userID, att.ID, ref.ID)
	}
}

func (a *Agent) resolvePersonalityName(ctx context.Context, userID, personalityID uuid.UUID) string {
	if personalityID == uuid.Nil {
		return ""
	}
	personality, err := a.ds.GetPersonality(ctx, userID, personalityID)
	if err != nil || personality == nil {
		return ""
	}
	return strings.TrimSpace(personality.Name)
}

// isDefaultChatName reports whether name is still a client-supplied placeholder (current or legacy).
func isDefaultChatName(name string) bool {
	return name == defaultChatName || name == legacyDefaultChatName
}

// finalizeChat finalizes the chat by generating a name if needed and extracting memories
func (a *Agent) finalizeChat(ctx context.Context, userID uuid.UUID, chatMessage, agentMessage *models.ChatMessage, chatCtx *chatContext, modelContext *provider.ModelContext) {
	start := time.Now()
	defer func() {
		a.recordTurnStage(ctx, turnStagePostProcess, time.Since(start))
	}()
	// Generate chat name if it's still the default. A message with no text, such as an image
	// alone, leaves it for the next message that has some.
	if isDefaultChatName(chatCtx.chat.Name) && strings.TrimSpace(chatMessage.Message) != "" {
		doneChatName := a.timeTurnStage(ctx, turnStageChatName)
		nameCtx, cancelName := context.WithTimeout(ctx, chatNameTimeout)
		chatName, err := a.generateChatName(nameCtx, chatMessage.Message)
		cancelName()
		doneChatName()
		a.recordTurnUtility(ctx, userID, chatCtx.chat.ID, models.BackgroundStepChatName, err)
		if err != nil {
			a.logger.Error("failed to generate chat name", zap.Error(err))
		} else {
			// Write only the name, and only over the placeholder: the rest of chatCtx.chat is the
			// turn-start copy, and the user may have renamed the thread or changed its model or
			// personality while this reply generated (#347).
			renamed, err := a.ds.RenameChatIfNamed(ctx, userID, chatCtx.chat.ID, chatName, defaultChatName, legacyDefaultChatName)
			if err != nil {
				a.logger.Error("failed to update chat name", zap.Error(err))
			} else if renamed {
				chatCtx.chat.Name = chatName
			}
		}
	}

	// Perform any post-message processing (checkpointing, scratchpad updates, memory extraction, etc.)

	a.postMessageProcessing(ctx, userID, chatMessage, agentMessage, chatCtx, modelContext)
}

// recordTurnUsage meters a turn whose reply is saved. Call it as soon as the reply is, before the
// expression pick, naming and checkpoint: those can take minutes, and a Stop or a shutdown during
// them must not lose the charge for work already done. For the same reason the record is written
// on a context that Stop does not cancel (metering.Meter.Record).
//
// When the generate_image tool is invoked during a chat or job turn, this records the LLM turn
// cost (chat_message / job_run) while generateImageTool separately records per-image
// image_generation events. Both charges are intentional: the LLM call that decided to use the
// tool has its own cost, and each generated image is an additional billable action.
func (a *Agent) recordTurnUsage(ctx context.Context, userID uuid.UUID, chatMessage, agentMessage *models.ChatMessage, chatCtx *chatContext, actionType string, qd metering.Decision) {
	recordCtx := context.WithoutCancel(ctx)
	// Link this turn's primary metered event to the assistant message that owns
	// its Context X-ray, so an implementation can surface the turn's cost on the
	// X-ray later. Empty when the turn produced no assistant message.
	var messageID string
	if agentMessage != nil {
		messageID = agentMessage.ID.String()
	}
	a.meter.Record(recordCtx, qd, withTurnSettingsUsage(chatCtx, metering.Usage{
		UserID:     userID,
		ActionType: actionType,
		Model:      chatCtx.model,
		ChatID:     chatMessage.ChatID.String(),
		Tokens:     chatMessage.Tokens,
		MessageID:  messageID,
		Source:     metering.TurnSourceFromContext(ctx),
		OwnKey:     a.ownKey(chatCtx.connection),
	}))

	if usage, ok := a.webSearchUsage(userID, chatMessage.ChatID, chatCtx, actionType); ok {
		a.meter.Record(recordCtx, qd, usage)
	}
}
