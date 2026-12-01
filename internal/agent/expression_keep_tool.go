package agent

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// keepExpressionsOutcome is what happened to one candidate keep_expressions was given.
type keepExpressionsOutcome struct {
	CandidateID uuid.UUID `json:"candidate_id"`
	Expression  string    `json:"expression,omitempty"`
	// Status: kept, already_kept (the user kept it on the card), discarded, or refused.
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

type keepExpressionsResult struct {
	Results []keepExpressionsOutcome `json:"results"`
	Note    string                   `json:"note,omitempty"`
}

// expressionCandidateRef is a candidate resolved to the run that generated it.
type expressionCandidateRef struct {
	key       string
	requested bool
}

// keepExpressionsTool saves chosen candidates as the thread personality's expressions and deletes
// the ones the person turned down. With nobody present (a scheduled run, a relay), it keeps only
// what it was explicitly asked for (requested names, unrenamed, into empty slots) and deletes
// nothing: anything else waits on the card for the person.
func (a *Agent) keepExpressionsTool(ctx context.Context, chatCtx *chatContext, input []byte) (string, error) {
	if chatCtx == nil || chatCtx.chat == nil {
		return "", fmt.Errorf("keep_expressions requires a chat")
	}
	chat := chatCtx.chat
	if chat.IsSandboxed() {
		return "", fmt.Errorf("keep_expressions is not available in a sandboxed conversation")
	}
	args, err := agenttools.ParseKeepExpressionsArgs(input)
	if err != nil {
		return "", err
	}
	if chat.PersonalityID == uuid.Nil {
		return "", fmt.Errorf("this thread has no personality to keep expressions for")
	}
	userID, personalityID := chat.UserID, chat.PersonalityID
	personPresent := chatCtx.promptJob != nil
	store := a.expressionStore()

	person, err := store.GetPersonality(ctx, userID, personalityID)
	if err != nil {
		return "", fmt.Errorf("load personality: %w", err)
	}
	existing, err := store.ListPersonalityExpressions(ctx, userID, personalityID)
	if err != nil {
		return "", fmt.Errorf("list expressions: %w", err)
	}
	slots := expressionKeysWithImages(existing)

	var res keepExpressionsResult
	jobs := map[uuid.UUID]ExpressionCandidatesProgress{}
	resolve := func(id uuid.UUID) (expressionCandidateRef, string, error) {
		return a.resolveExpressionCandidate(ctx, store, userID, personalityID, id, jobs)
	}

	// Resolve every keep first, so two candidates landing on one name are refused before
	// anything is saved.
	type plannedKeep struct {
		item agenttools.KeepExpressionItem
		ref  expressionCandidateRef
		key  string
	}
	planned := make([]plannedKeep, 0, len(args.Keep))
	targets := map[string]uuid.UUID{}
	for _, item := range args.Keep {
		ref, reason, err := resolve(item.CandidateID)
		if err != nil {
			return "", err
		}
		if reason != "" {
			res.Results = append(res.Results, keepExpressionsOutcome{CandidateID: item.CandidateID, Status: "refused", Reason: reason})
			continue
		}
		key := item.Key
		if key == "" {
			key = ref.key
		}
		if other, dup := targets[key]; dup {
			return "", fmt.Errorf("candidates %s and %s would both be kept as %q; an expression has one image", other, item.CandidateID, key)
		}
		targets[key] = item.CandidateID
		planned = append(planned, plannedKeep{item: item, ref: ref, key: key})
	}

	for _, p := range planned {
		out := keepExpressionsOutcome{CandidateID: p.item.CandidateID, Expression: p.key}
		current, hasImage := slots[p.key]
		switch {
		case hasImage && current == p.item.CandidateID:
			out.Status = "already_kept"
		case !personPresent && p.key != p.ref.key:
			out.Status, out.Reason = "refused", "nobody is here to confirm a rename; keep it under the name it was generated for or leave it for the user"
		case !personPresent && !p.ref.requested:
			out.Status, out.Reason = "refused", "this one only filled the grid and nobody asked for it; leave it for the user to decide on the card"
		case !personPresent && hasImage:
			out.Status, out.Reason = "refused", "the expression already has an image and nobody is here to confirm replacing it; leave it for the user"
		default:
			if _, err := store.UpsertPersonalityExpression(ctx, userID, personalityID, p.key, models.UpdatePersonalityExpressionRequest{ImageSet: true, ImageID: &p.item.CandidateID}); err != nil {
				return "", fmt.Errorf("keep %s as %q: %w", p.item.CandidateID, p.key, err)
			}
			slots[p.key] = p.item.CandidateID
			out.Status = "kept"
		}
		res.Results = append(res.Results, out)
	}

	inUse := map[uuid.UUID]struct{}{}
	for _, id := range slots {
		inUse[id] = struct{}{}
	}
	if person.CoverImageID != nil {
		inUse[*person.CoverImageID] = struct{}{}
	}
	var toDelete []uuid.UUID
	for _, id := range args.Discard {
		out := keepExpressionsOutcome{CandidateID: id}
		ref, reason, err := resolve(id)
		switch {
		case err != nil:
			return "", err
		case reason != "":
			out.Status, out.Reason = "refused", reason
		case !personPresent:
			out.Status, out.Reason = "refused", "nobody is here to confirm deleting it; unkept candidates are cleaned up automatically after a few days"
		default:
			out.Expression = ref.key
			if _, used := inUse[id]; used {
				out.Status, out.Reason = "refused", "it is in use as an expression or the cover image, so it was not deleted"
			} else {
				out.Status = "discarded"
				toDelete = append(toDelete, id)
			}
		}
		res.Results = append(res.Results, out)
	}
	if len(toDelete) > 0 {
		store.DeleteCandidates(ctx, userID, toDelete)
	}
	if !person.ExpressionsEnabled {
		res.Note = "Expressions are switched off for this personality, so they won't show in chat until the user turns them on (on the personality's page)."
	}
	a.logger.Info("keep_expressions",
		zap.String("personality_id", personalityID.String()),
		zap.Int("keep", len(args.Keep)),
		zap.Int("discarded", len(toDelete)),
		zap.Bool("person_present", personPresent))
	return marshalToolJSON(res)
}

// resolveExpressionCandidate checks that id is a candidate generated for personalityID and returns
// the expression it was generated for. A non-empty reason is a refusal the model reads (gone, or not
// a candidate); an error is an operational failure. jobs caches decoded runs by job id.
func (a *Agent) resolveExpressionCandidate(ctx context.Context, store expressionToolStore, userID, personalityID, id uuid.UUID, jobs map[uuid.UUID]ExpressionCandidatesProgress) (expressionCandidateRef, string, error) {
	att, err := store.GetFileAttachment(ctx, userID, id)
	if errors.Is(err, datastore.ErrFileAttachmentNotFound) || (err == nil && att == nil) {
		return expressionCandidateRef{}, "this candidate is gone: the user discarded it or it expired. Generate again if they still want it.", nil
	}
	if err != nil {
		return expressionCandidateRef{}, "", fmt.Errorf("load candidate %s: %w", id, err)
	}
	if att.PersonalityID == nil || *att.PersonalityID != personalityID {
		return expressionCandidateRef{}, "not an expression candidate of this thread's personality", nil
	}
	for _, p := range jobs {
		if ref, ok := findExpressionCandidate(p, id); ok {
			return ref, "", nil
		}
	}
	j, err := store.FindExpressionCandidateJob(ctx, userID, personalityID, id)
	if err != nil {
		return expressionCandidateRef{}, "", fmt.Errorf("find candidate %s: %w", id, err)
	}
	if j != nil {
		if p, ok := ParseExpressionCandidatesProgress(j.Progress); ok {
			jobs[j.ID] = p
			if ref, ok := findExpressionCandidate(p, id); ok {
				return ref, "", nil
			}
		}
	}
	return expressionCandidateRef{}, "not a candidate from generate_expressions; pass a candidate_id it returned", nil
}

func findExpressionCandidate(p ExpressionCandidatesProgress, id uuid.UUID) (expressionCandidateRef, bool) {
	for i, c := range p.Candidates {
		if c.ImageID == id {
			return expressionCandidateRef{key: c.ExpressionKey, requested: candidateRequested(p, i)}, true
		}
	}
	return expressionCandidateRef{}, false
}
