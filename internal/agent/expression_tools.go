package agent

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
)

// generate_expressions: the agent side of the Generate-expressions flow. The agent starts the same
// candidate run as the modal (enqueueExpressionCandidatesJob), tagged as its own, and waits for it.
// The chat shows the candidates as a card, and the card is the only place they are kept or
// discarded: the agent has no tool for it, so it never chooses for the person and never asks over
// the card. Unlike the modal, an agent's run is billed as one image at the grid's quality, once it
// has delivered its candidates.

// liveUserOnlyTools are offered only on a turn the person is there for (an interactive web turn,
// one with a promptJob). Expression candidates need a person to act on them;
// configuration tools save account-wide behavior directly and are intentionally limited
// to attended requests, even though they do not require an approval prompt.
var liveUserOnlyTools = []string{
	agenttools.GenerateExpressionsToolSpec.Name,
	// Security policy: these persist account configuration without a confirmation card.
	// The handler also refuses unattended turns; keep both enforcement layers.
	agenttools.CreateModeToolSpec.Name,
	agenttools.UpdateModeToolSpec.Name,
	agenttools.CreateSkillToolSpec.Name,
	agenttools.UpdateSkillToolSpec.Name,
}

// disableLiveUserOnlyToolsWithoutHuman leaves liveUserOnlyTools out of a turn nobody is there for.
// The handlers refuse there too.
func disableLiveUserOnlyToolsWithoutHuman(chatCtx *chatContext, disabledTools map[string]bool) {
	if chatCtx != nil && chatCtx.promptJob != nil {
		return
	}
	for _, name := range liveUserOnlyTools {
		disabledTools[name] = true
	}
}

// Timing of generate_expressions' wait for its run. Vars so tests can shorten them.
var (
	generateExpressionsPollEvery = 1500 * time.Millisecond
	generateExpressionsMaxWait   = 5 * time.Minute
)

// expressionToolStore is what the expression tools read and change.
type expressionToolStore interface {
	GetPersonality(ctx context.Context, userID, id uuid.UUID) (*models.Personality, error)
	ListPersonalityExpressions(ctx context.Context, userID, personalityID uuid.UUID) ([]models.PersonalityExpression, error)
	GetFileAttachment(ctx context.Context, userID, id uuid.UUID) (*models.FileAttachment, error)
	GetJob(ctx context.Context, userID, id uuid.UUID) (*models.Job, error)
	EnqueueCandidates(ctx context.Context, userID, personalityID uuid.UUID, keys []string, referenceImageID *uuid.UUID, run expressionCandidatesRun) (*models.Job, error)
	// DeleteCandidates deletes candidate images, reporting any it could not delete.
	DeleteCandidates(ctx context.Context, userID uuid.UUID, imageIDs []uuid.UUID) error
	// CandidateThumbnail is a candidate's small preview (nil when it can't be read), shown to the
	// model with the result.
	CandidateThumbnail(ctx context.Context, userID, imageID uuid.UUID) ([]byte, string)
	// For the sweeper (SweepExpressionCandidates).
	ListSweepableExpressionCandidateJobs(ctx context.Context, cutoff time.Time, limit int) ([]*models.Job, error)
	UpdateJobProgress(ctx context.Context, userID, id uuid.UUID, progress string) error
}

// agentExpressionStore is the production expressionToolStore: the datastore plus the agent's
// candidate-run and cleanup paths.
type agentExpressionStore struct {
	*datastore.Datastore
	a *Agent
}

func (s agentExpressionStore) EnqueueCandidates(ctx context.Context, userID, personalityID uuid.UUID, keys []string, referenceImageID *uuid.UUID, run expressionCandidatesRun) (*models.Job, error) {
	return s.a.enqueueExpressionCandidatesJob(ctx, userID, personalityID, keys, referenceImageID, run)
}

func (s agentExpressionStore) DeleteCandidates(ctx context.Context, userID uuid.UUID, imageIDs []uuid.UUID) error {
	return s.a.deleteExpressionImages(ctx, userID, imageIDs)
}

func (s agentExpressionStore) CandidateThumbnail(ctx context.Context, userID, imageID uuid.UUID) ([]byte, string) {
	if s.a.fileStore == nil {
		return nil, ""
	}
	att, err := s.GetFileAttachment(ctx, userID, imageID)
	if err != nil || att == nil {
		return nil, ""
	}
	return storage.ResolveAttachmentImageBytes(ctx, s.a.logger, s.a.fileStore, userID, att, true)
}

func (a *Agent) expressionStore() expressionToolStore {
	if a.testHooks.ExpressionStore != nil {
		return a.testHooks.ExpressionStore
	}
	return agentExpressionStore{Datastore: a.ds, a: a}
}

// expressionToolCandidate is one candidate as the model (and the chat card) reads it.
type expressionToolCandidate struct {
	CandidateID uuid.UUID `json:"candidate_id"`
	Expression  string    `json:"expression"`
	// ReplacesExisting: the expression already has an image, which keeping this one replaces.
	ReplacesExisting bool `json:"replaces_existing,omitempty"`
}

// generateExpressionsResult is generate_expressions' result. The web app's chat card reads
// status, personality_id, job_id and candidates from it (keep in step with
// web/app expression-candidates-card).
type generateExpressionsResult struct {
	// Status: "ready" (candidates below), "pending" (still generating; the card shows them when
	// done), "failed" (nothing was made and nothing charged) or "refused" (not started).
	Status          string                    `json:"status"`
	PersonalityID   string                    `json:"personality_id,omitempty"`
	PersonalityName string                    `json:"personality_name,omitempty"`
	JobID           string                    `json:"job_id,omitempty"`
	Candidates      []expressionToolCandidate `json:"candidates,omitempty"`
	Error           string                    `json:"error,omitempty"`
	Instruction     string                    `json:"instruction,omitempty"`
}

func expressionToolRefusal(reason string) (string, error) {
	return marshalToolJSON(generateExpressionsResult{Status: "refused", Error: reason})
}

// generateExpressionsTool starts a candidate run for the thread's personality and waits for it.
func (a *Agent) generateExpressionsTool(ctx context.Context, chatCtx *chatContext, input []byte) (string, error) {
	if chatCtx == nil || chatCtx.chat == nil {
		return "", fmt.Errorf("generate_expressions requires a chat")
	}
	chat := chatCtx.chat
	if chat.IsSandboxed() {
		return expressionToolRefusal("generate_expressions is not available in a sandboxed conversation")
	}
	if chatCtx.promptJob == nil {
		return expressionToolRefusal("generate_expressions needs the user here in the chat to keep or discard the portraits; suggest it in your reply instead")
	}
	args, err := agenttools.ParseGenerateExpressionsArgs(input)
	if err != nil {
		return "", err
	}
	if chat.PersonalityID == uuid.Nil {
		return expressionToolRefusal("this thread has no personality to make expressions for")
	}
	store := a.expressionStore()
	person, err := store.GetPersonality(ctx, chat.UserID, chat.PersonalityID)
	if err != nil {
		return "", fmt.Errorf("load personality: %w", err)
	}
	if person.ImageStyle == imageStyleNone {
		return expressionToolRefusal("image generation is turned off for this personality (its image style is none); the user can change that on the personality's page")
	}
	existing, err := store.ListPersonalityExpressions(ctx, chat.UserID, person.ID)
	if err != nil {
		return "", fmt.Errorf("list expressions: %w", err)
	}
	withImage := expressionKeysWithImages(existing)
	keys := padExpressionGridKeys(args.Keys, withImage)

	ref := args.ReferenceImageID
	if ref == nil && person.CoverImageID != nil {
		ref = person.CoverImageID
	}

	// Gate before spending, like generate_image; the run is billed only once it delivers.
	var qd metering.Decision
	if a.meter != nil {
		qd = a.meter.Check(ctx, chat.UserID, "", models.ActionTypeImageGeneration)
		if !qd.Allowed {
			a.recordQuotaRejection(ctx)
			return expressionToolRefusal("not enough credits to generate expressions")
		}
	}

	chatID := chat.ID
	source := metering.TurnSourceFromContext(ctx)
	run := expressionCandidatesRun{
		origin:          ExpressionCandidatesOriginAgent,
		chatID:          &chatID,
		personalityName: person.Name,
		requested:       len(args.Keys),
		onGenerated: func(runCtx context.Context, _ []ExpressionCandidate) {
			a.billExpressionGrid(runCtx, qd, chat.UserID, chatID, person.ID, source)
		},
	}
	job, err := store.EnqueueCandidates(ctx, chat.UserID, person.ID, keys, ref, run)
	if err != nil {
		var active *ErrPersonalityMediaJobActive
		switch {
		case errors.As(err, &active):
			return expressionToolRefusal("another portrait or expression job is already running for this account; only one runs at a time. Try again when it has finished.")
		case errors.Is(err, ErrExpressionReferenceImageNotFound):
			return expressionToolRefusal("reference_image_id is not an image in the user's gallery")
		case errors.Is(err, ErrExpressionImagesDisabled):
			return expressionToolRefusal("image generation is turned off for this personality (its image style is none)")
		}
		return "", fmt.Errorf("start expression generation: %w", err)
	}

	base := generateExpressionsResult{
		PersonalityID:   person.ID.String(),
		PersonalityName: person.Name,
		JobID:           job.ID.String(),
	}
	done, err := a.awaitExpressionCandidatesJob(ctx, store, chat.UserID, job.ID)
	if err != nil {
		return "", err
	}
	switch {
	case done == nil:
		base.Status = "pending"
		base.Instruction = "The portraits are still being generated in the background. They will appear on the card in the chat when ready, where the user can keep or discard them. Don't generate again; tell the user they're on the way."
		return marshalToolJSON(base)
	case done.Status != models.JobStatusComplete:
		base.Status = "failed"
		base.Error = firstNonEmpty(done.Error, "expression generation failed")
		base.Instruction = "Nothing was generated and no credits were charged. Tell the user it failed; try again only if they want you to."
		return marshalToolJSON(base)
	}
	progress, ok := ParseExpressionCandidatesProgress(done.Progress)
	if !ok || len(progress.Candidates) == 0 {
		base.Status = "failed"
		base.Error = "the run finished without candidates"
		return marshalToolJSON(base)
	}
	base.Status = "ready"
	base.Candidates = expressionToolCandidates(progress, withImage)
	shown := a.showExpressionCandidates(ctx, store, chat.UserID, progress.Candidates)
	base.Instruction = generateExpressionsReadyInstruction(shown)
	return marshalToolJSON(base)
}

// showExpressionCandidates adds each candidate's thumbnail to the tool result for the model to look
// at (models without vision drop them), in candidate order, and reports whether any were added.
func (a *Agent) showExpressionCandidates(ctx context.Context, store expressionToolStore, userID uuid.UUID, candidates []ExpressionCandidate) bool {
	shown := false
	for _, c := range candidates {
		data, mime := store.CandidateThumbnail(ctx, userID, c.ImageID)
		if len(data) == 0 {
			continue
		}
		agenttools.AddResultImage(ctx, data, mime)
		shown = true
	}
	return shown
}

func generateExpressionsReadyInstruction(imagesShown bool) string {
	s := "The portraits are on a card in the chat, where the user keeps or discards each one. That card is how they choose: don't ask which to keep (no ask_user for it) and don't list them back. Say briefly that they're ready on the card."
	if imagesShown {
		s += " Their thumbnails follow this result, in the order of candidates, so you can say something about how they came out."
	}
	return s + " On later turns this result is updated with what the user kept or discarded."
}

// awaitExpressionCandidatesJob polls the run until it ends. It returns nil, nil when the turn is
// stopped or the wait runs out: the run carries on in the background and the card picks it up.
func (a *Agent) awaitExpressionCandidatesJob(ctx context.Context, store expressionToolStore, userID, jobID uuid.UUID) (*models.Job, error) {
	deadline := time.NewTimer(generateExpressionsMaxWait)
	defer deadline.Stop()
	tick := time.NewTicker(generateExpressionsPollEvery)
	defer tick.Stop()
	for {
		j, err := store.GetJob(ctx, userID, jobID)
		if err != nil {
			if ctx.Err() != nil {
				return nil, nil
			}
			return nil, fmt.Errorf("read expression job: %w", err)
		}
		switch j.Status {
		case models.JobStatusComplete, models.JobStatusFailed, models.JobStatusCancelled:
			return j, nil
		}
		select {
		case <-ctx.Done():
			return nil, nil
		case <-deadline.C:
			return nil, nil
		case <-tick.C:
		}
	}
}

// billExpressionGrid records an agent run's one grid image through the same meter path as
// generate_image: an image_generation event at the grid's quality, from the vendor that drew it.
func (a *Agent) billExpressionGrid(ctx context.Context, qd metering.Decision, userID, chatID, personalityID uuid.UUID, source string) {
	if a.meter == nil {
		return
	}
	a.meter.Record(ctx, qd, metering.Usage{
		UserID:        userID,
		ActionType:    models.ActionTypeImageGeneration,
		ChatID:        chatID.String(),
		ImageQuality:  string(expressionGridImageQuality),
		ImageProvider: string(models.ModelProviderOpenAI),
		Source:        source,
		Metadata: map[string]interface{}{
			"path":           "expression_grid_tool",
			"provider":       string(models.ModelProviderOpenAI),
			"personality_id": personalityID.String(),
			"image_index":    1,
		},
	})
}

// expressionKeysWithImages is the set of the personality's expression keys that have an image.
func expressionKeysWithImages(rows []models.PersonalityExpression) map[string]uuid.UUID {
	out := make(map[string]uuid.UUID, len(rows))
	for _, r := range rows {
		if r.ImageID != nil {
			out[r.ExpressionKey] = *r.ImageID
		}
	}
	return out
}

// padExpressionGridKeys fills a request of fewer than nine keys up to the grid's nine, which the
// grid prompt needs: first with default expressions the personality has no image for, then with the
// other defaults. The requested keys stay first, in order. The padding cells are drawn but never
// uploaded (expressionCandidatesRun.uploadCount), so the person only sees what the agent asked for.
func padExpressionGridKeys(requested []string, withImage map[string]uuid.UUID) []string {
	keys := append([]string(nil), requested...)
	used := make(map[string]struct{}, agenttools.ExpressionGridSize)
	for _, k := range keys {
		used[k] = struct{}{}
	}
	for pass := 0; pass < 2 && len(keys) < agenttools.ExpressionGridSize; pass++ {
		for _, k := range ExpressionGridKeys {
			if len(keys) == agenttools.ExpressionGridSize {
				break
			}
			if _, ok := used[k]; ok {
				continue
			}
			if _, has := withImage[k]; has && pass == 0 {
				continue
			}
			used[k] = struct{}{}
			keys = append(keys, k)
		}
	}
	return keys
}

// expressionToolCandidates lists a run's candidates for the model.
func expressionToolCandidates(p ExpressionCandidatesProgress, withImage map[string]uuid.UUID) []expressionToolCandidate {
	out := make([]expressionToolCandidate, 0, len(p.Candidates))
	for _, c := range p.Candidates {
		_, has := withImage[c.ExpressionKey]
		out = append(out, expressionToolCandidate{
			CandidateID:      c.ImageID,
			Expression:       c.ExpressionKey,
			ReplacesExisting: has,
		})
	}
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
