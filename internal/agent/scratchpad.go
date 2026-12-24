package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
	"go.uber.org/zap"
)

// NOTE: Some editor lint pipelines analyze single files without package context.
var (
	_ = (*Agent).updateScratchpad
	_ = buildUpdateScratchpadPrompt
)

// scratchpadMaxTokens caps the checkpoint rewrite at 1.5x the scratchpad budget: an overlong
// rewrite is then summarized back under provider.ScratchpadMaxContentLength.
const scratchpadMaxTokens = provider.ScratchpadMaxContentLength * 3 / 2

type ScratchpadUpdate struct {
	// Content is the scratchpad as saved: the rewrite, plus any notes update_scratchpad appended
	// while it was being generated.
	Content string
	// Previous is the stored scratchpad the rewrite started from (read fresh, so it includes
	// notes appended this turn); the compaction event snapshots it as the old scratchpad.
	Previous   string
	ResponseID *string
}

var scratchpadUpdateDeveloperMessage = `The current scratchpad is provided at the start of the conversation, in a developer message. Please use it as a reference while generating an updated scratchpad.
Use the conversation context to decide what to store or how to phrase it. `

func (a *Agent) shouldSummarizeScratchpad(scratchpad string) bool {
	tokenCount, err := a.OpenAIProvider.CountTokens(scratchpad)
	if err != nil {
		// if we can't count the tokens, we don't summarize
		return false
	}
	return tokenCount > provider.ScratchpadMaxContentLength
}

// updateScratchpad allows the personality to evolve by updating its own scratchpad
func (a *Agent) updateScratchpad(ctx context.Context, userID uuid.UUID, responseID *string, chatCtx *chatContext) (ScratchpadUpdate, error) {
	if responseID == nil {
		a.logger.Error("response ID is nil, cannot update scratchpad")
		return ScratchpadUpdate{}, fmt.Errorf("response ID is nil, cannot update scratchpad")
	}
	personalityModel, err := a.scratchpadPersonality(ctx, userID, chatCtx.chat)
	if err != nil {
		a.logger.Error("failed to get personality by ID", zap.Error(err))
		return ScratchpadUpdate{}, fmt.Errorf("failed to get personality by ID: %w", err)
	}
	prompt := withLatestScratchpad(buildUpdateScratchpadPrompt(personalityModel, a.defaultScratchpadUpdatePromptFor(ctx, chatCtx.chat)), personalityModel.Scratchpad, chatCtx.chat.Scratchpad)

	// callUtility rather than CallUtility: memory extraction continues from this reply's
	// stored response, so it needs the response ID.
	reply, err := a.callUtility(ctx, buildScratchpadUpdateRequest(userID, provider.UtilityRequest{
		Instructions:       chatCtx.chat.SystemPrompt,
		PreviousResponseID: *responseID,
		History:            chainedScratchpadHistory(),
	}, prompt))
	if err != nil {
		a.logger.Error("failed to update scratchpad", zap.Error(err))
		return ScratchpadUpdate{}, fmt.Errorf("failed to update scratchpad: %w", err)
	}

	updatedScratchpad := strings.TrimSpace(reply.Text)
	if updatedScratchpad == "" {
		a.logger.Warn("scratchpad update returned empty content")
		return ScratchpadUpdate{}, fmt.Errorf("scratchpad update returned empty content")
	}

	// We let OpenAI return more than our max_tokens, for cases where the scratchpad gets clipped. Then summarize it to get it under our token limit.
	if a.shouldSummarizeScratchpad(updatedScratchpad) {
		summarized, err := a.summarizeScratchpad(ctx, userID, responseID, chatCtx, updatedScratchpad)
		if err != nil {
			a.logger.Error("failed to summarize scratchpad; keeping unsummarized version", zap.Error(err))
		} else {
			updatedScratchpad = summarized
		}
	}

	// Save it: the personality's scratchpad, or a sandboxed chat's own, keeping notes appended
	// while the rewrite was being generated.
	saved, err := a.ds.RewriteChatScratchpad(ctx, userID, chatCtx.chat, personalityModel.Scratchpad, updatedScratchpad)
	if err != nil {
		a.logger.Error("failed to save updated scratchpad", zap.Error(err))
		return ScratchpadUpdate{}, fmt.Errorf("failed to save updated scratchpad: %w", err)
	}
	updatedScratchpad = saved

	a.logger.Info("successfully updated personality scratchpad",
		zap.String("personality_id", chatCtx.chat.PersonalityID.String()),
		zap.Int("scratchpad_length", len(updatedScratchpad)),
		zap.Bool("sandboxed", chatCtx.chat.IsSandboxed()))
	// Memory extraction continues from this response; with no ID it would run without the
	// conversation, so report none and let it refuse.
	update := ScratchpadUpdate{Content: updatedScratchpad, Previous: personalityModel.Scratchpad}
	if reply.ResponseID != "" {
		update.ResponseID = &reply.ResponseID
	}
	return update, nil
}

// buildScratchpadUpdateRequest is the scratchpad rewrite call over conversation, a request holding
// only what the call continues: a rebuilt Context, or a stored response with its instructions and
// chainedScratchpadHistory.
func buildScratchpadUpdateRequest(userID uuid.UUID, conversation provider.UtilityRequest, prompt string) provider.UtilityRequest {
	req := conversation
	req.Role = provider.UtilityRoleMemory
	req.CallPath = telemetry.CallPathScratchpad
	req.Input = prompt
	req.MaxOutputTokens = scratchpadMaxTokens
	req.SafetyUserID = userID.String()
	return req
}

// chainedScratchpadHistory is the developer note a scratchpad rewrite adds when it continues a
// stored response.
func chainedScratchpadHistory() []provider.UtilityMessage {
	return []provider.UtilityMessage{{Role: provider.UtilityMessageDeveloper, Text: scratchpadUpdateDeveloperMessage}}
}

// buildScratchpadSummarizeRequest is the call that compresses an overlong scratchpad.
func buildScratchpadSummarizeRequest(userID uuid.UUID, scratchpad string) provider.UtilityRequest {
	return provider.UtilityRequest{
		Role:            provider.UtilityRoleMemory,
		CallPath:        telemetry.CallPathScratchpad,
		Instructions:    fmt.Sprintf(scratchpadSummarizeInstructions+"\n\n TOKEN BUDGET: %d", provider.ScratchpadMaxContentLength),
		Input:           buildScratchpadSummarizationInput(scratchpad),
		MaxOutputTokens: provider.ScratchpadMaxContentLength,
		SafetyUserID:    userID.String(),
	}
}

func buildScratchpadSummarizationInput(scratchpad string) string {
	return fmt.Sprintf("Please compress this scratchpad to fit the token budget while preserving key identity and durable user context.\n\nSCRATCHPAD:\n%s", scratchpad)
}

// summarizeScratchpad rewrites an overlong scratchpad into a smaller form and returns it.
// The caller is responsible for persisting the result.
func (a *Agent) summarizeScratchpad(ctx context.Context, userID uuid.UUID, responseID *string, chatCtx *chatContext, scratchpad string) (string, error) {
	if responseID == nil {
		return "", fmt.Errorf("response ID is nil, cannot summarize scratchpad")
	}
	if chatCtx.chat.PersonalityID == uuid.Nil {
		return "", fmt.Errorf("scratchpad summarization not available without a personality")
	}

	// we always use the mini model for scratchpad summarization because it is faster and cheaper, should not require deep personality context.
	req := buildScratchpadSummarizeRequest(userID, scratchpad)
	req.PreviousResponseID = *responseID
	summarized, err := a.CallUtility(ctx, req)
	if err != nil {
		return "", fmt.Errorf("failed to summarize scratchpad: %w", err)
	}

	summarized = strings.TrimSpace(summarized)
	if summarized == "" {
		return "", fmt.Errorf("scratchpad summarization returned empty content")
	}
	return summarized, nil
}

// updateScratchpadClaude updates the personality scratchpad for a chat whose checkpoint
// rebuilds context from the DB (every chat not on OpenAI's own Responses API; "Claude" is
// historical), scoped to the current checkpoint period, rather than chaining off a
// PreviousResponseID. It runs on the memory role's model, like the chained path.
func (a *Agent) updateScratchpadClaude(ctx context.Context, userID uuid.UUID, chatCtx *chatContext, modelContext *provider.ModelContext) (ScratchpadUpdate, error) {

	personalityModel, err := a.scratchpadPersonality(ctx, userID, chatCtx.chat)
	if err != nil {
		a.logger.Error("failed to get personality by ID", zap.Error(err))
		return ScratchpadUpdate{}, fmt.Errorf("failed to get personality by ID: %w", err)
	}
	prompt := withLatestScratchpad(buildUpdateScratchpadPrompt(personalityModel, a.defaultScratchpadUpdatePromptFor(ctx, chatCtx.chat)), personalityModel.Scratchpad, chatCtx.chat.Scratchpad)

	reply, err := a.callUtility(ctx, buildScratchpadUpdateRequest(userID, provider.UtilityRequest{Context: modelContext}, prompt))
	// Memory extraction continues from this context, the way the chained path continues from
	// this reply's stored response, so it keeps the prompt too.
	modelContext.Append(provider.SegmentKindUserMessage, provider.RoleUser, prompt, false)
	if err != nil {
		return ScratchpadUpdate{}, fmt.Errorf("scratchpad update failed: %w", err)
	}
	updatedScratchpad := strings.TrimSpace(reply.Text)

	if updatedScratchpad == "" {
		return ScratchpadUpdate{}, fmt.Errorf("scratchpad update returned empty content")
	}
	if a.shouldSummarizeScratchpad(updatedScratchpad) {

		summarized, err := a.summarizeScratchpadClaude(ctx, userID, updatedScratchpad)
		if err != nil {
			a.logger.Error("failed to summarize Claude scratchpad; keeping unsummarized version", zap.Error(err))
		} else {
			updatedScratchpad = summarized
		}
	}

	saved, err := a.ds.RewriteChatScratchpad(ctx, userID, chatCtx.chat, personalityModel.Scratchpad, updatedScratchpad)
	if err != nil {
		return ScratchpadUpdate{}, fmt.Errorf("failed to save updated scratchpad: %w", err)
	}
	updatedScratchpad = saved

	a.logger.Info("successfully updated personality scratchpad (Claude)",
		zap.String("personality_id", chatCtx.chat.PersonalityID.String()),
		zap.Int("scratchpad_length", len(updatedScratchpad)),
		zap.Bool("sandboxed", chatCtx.chat.IsSandboxed()))
	// ResponseID is intentionally nil — the Claude path passes scratchpad content
	// explicitly to memory extraction rather than chaining via a response ID.
	return ScratchpadUpdate{Content: updatedScratchpad, Previous: personalityModel.Scratchpad}, nil
}

// summarizeScratchpadClaude compresses an overlong scratchpad for the Claude archival path.
func (a *Agent) summarizeScratchpadClaude(ctx context.Context, userID uuid.UUID, scratchpad string) (string, error) {
	summarized, err := a.CallUtility(ctx, buildScratchpadSummarizeRequest(userID, scratchpad))
	if err != nil {
		return "", fmt.Errorf("failed to summarize Claude scratchpad: %w", err)
	}
	summarized = strings.TrimSpace(summarized)
	if summarized == "" {
		return "", fmt.Errorf("scratchpad summarization returned empty content")
	}
	return summarized, nil
}

// scratchpadPersonality is chat's personality, for its scratchpad prompt settings, with
// Scratchpad set to the scratchpad chat reads and writes: the personality's own, or for a sandboxed
// chat that chat's sandbox scratchpad, so the update starts from (and the first-scratchpad prompt is
// chosen by) the sandbox's notes, never the personality's.
func (a *Agent) scratchpadPersonality(ctx context.Context, userID uuid.UUID, chat *models.Chat) (*models.Personality, error) {
	personality, err := a.ds.GetPersonality(ctx, userID, chat.PersonalityID)
	if err != nil {
		return nil, err
	}
	if !chat.IsSandboxed() {
		return personality, nil
	}
	sandboxed := *personality
	sandboxed.Scratchpad, err = a.ds.GetSandboxScratchpad(ctx, userID, chat.ID, chat.PersonalityID)
	if err != nil {
		return nil, err
	}
	sandboxed.ScratchpadHistory = nil
	return &sandboxed, nil
}

// buildUpdateScratchpadPrompt is the request for a personality's next scratchpad: the first one
// (scratchpadInitialPrompt), or an update with the personality's own prompt, else defaultPrompt
// ("" is What Iff's, scratchpadUpdatePrompt).
func buildUpdateScratchpadPrompt(personality *models.Personality, defaultPrompt string) string {
	var userMessage string
	if personality.Scratchpad != "" {
		userMessage = scratchpadPromptOrDefault(personality, defaultPrompt)
	} else {
		userMessage = scratchpadInitialPrompt
	}
	return fmt.Sprintf("%s\n\n%s", userMessage, scratchpadUpdatePostamble)
}

// withLatestScratchpad gives the scratchpad-update prompt the stored scratchpad when it differs
// from the one the conversation context was built with (seen): update_scratchpad appends notes
// during a turn, and those are otherwise visible to the rewrite only as tool calls, if at all.
func withLatestScratchpad(prompt, stored, seen string) string {
	if strings.TrimSpace(stored) == "" || stored == seen {
		return prompt
	}
	return fmt.Sprintf("Notes have been added to your scratchpad since this conversation began. Its current saved content, including those notes, is below; start your update from it, folding the notes in.\n\nCURRENT SCRATCHPAD:\n%s\n\n%s", stored, prompt)
}

func scratchpadPromptOrDefault(personality *models.Personality, defaultPrompt string) string {
	if defaultPrompt == "" {
		defaultPrompt = scratchpadUpdatePrompt
	}
	if personality == nil {
		return defaultPrompt
	}
	if personality.ScratchpadUpdatePrompt != "" {
		return personality.ScratchpadUpdatePrompt
	}
	return defaultPrompt
}
