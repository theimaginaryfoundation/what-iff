package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// expressionCandidateRetention is how long an agent run's unkept candidates wait on their chat
// card before the sweeper deletes them. The Generate modal cleans up its own when it closes; an
// agent's run has nobody to do that.
const expressionCandidateRetention = 7 * 24 * time.Hour

// expressionSweepBatch bounds one sweep pass.
const expressionSweepBatch = 100

// SweepExpressionCandidates deletes, every interval, the candidates of agent-started expression
// runs that nobody kept within expressionCandidateRetention. It runs until ctx ends.
func (a *Agent) SweepExpressionCandidates(ctx context.Context, every time.Duration) {
	if every <= 0 {
		every = time.Hour
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		a.sweepExpressionCandidatesOnce(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (a *Agent) sweepExpressionCandidatesOnce(ctx context.Context, now time.Time) {
	defer func() {
		if r := recover(); r != nil {
			a.logger.Error("expression candidate sweeper panicked", zap.Any("panic", r), zap.ByteString("stack", debug.Stack()))
		}
	}()
	if a == nil || (a.ds == nil && a.testHooks.ExpressionStore == nil) {
		return
	}
	store := a.expressionStore()
	jobs, err := store.ListSweepableExpressionCandidateJobs(ctx, now.Add(-expressionCandidateRetention), expressionSweepBatch)
	if err != nil {
		a.logger.Warn("couldn't list expression candidates to sweep", zap.Error(err))
		return
	}
	for _, j := range jobs {
		if err := a.sweepExpressionCandidateJob(ctx, store, j.UserID, j.ID, j.Reference, j.Progress, now); err != nil {
			a.logger.Warn("couldn't sweep expression candidates",
				zap.String("job_id", j.ID.String()),
				zap.Error(err))
		}
	}
}

// sweepExpressionCandidateJob deletes one run's unkept candidates, then marks the run swept. A
// candidate stays when it is an expression's image or the cover, or when the person has moved or
// renamed it (they want it in their gallery).
func (a *Agent) sweepExpressionCandidateJob(ctx context.Context, store expressionToolStore, userID, jobID uuid.UUID, reference, progress string, now time.Time) error {
	p, ok := ParseExpressionCandidatesProgress(progress)
	if !ok {
		return fmt.Errorf("not a candidates run")
	}
	personalityID, err := uuid.Parse(reference)
	if err != nil {
		return fmt.Errorf("bad personality reference %q", reference)
	}
	person, err := store.GetPersonality(ctx, userID, personalityID)
	switch {
	case errors.Is(err, datastore.ErrPersonalityNotFound):
		// The personality is gone; its pinned images went with it or are the user's now.
		person = nil
	case err != nil:
		return fmt.Errorf("load personality: %w", err)
	}

	var toDelete []uuid.UUID
	if person != nil {
		existing, err := store.ListPersonalityExpressions(ctx, userID, personalityID)
		if err != nil {
			return fmt.Errorf("list expressions: %w", err)
		}
		inUse := map[uuid.UUID]struct{}{}
		for _, id := range expressionKeysWithImages(existing) {
			inUse[id] = struct{}{}
		}
		if person.CoverImageID != nil {
			inUse[*person.CoverImageID] = struct{}{}
		}
		folder := models.ExpressionFolder(person.Name)
		for _, c := range p.Candidates {
			if _, used := inUse[c.ImageID]; used {
				continue
			}
			att, err := store.GetFileAttachment(ctx, userID, c.ImageID)
			if errors.Is(err, datastore.ErrFileAttachmentNotFound) || (err == nil && att == nil) {
				continue
			}
			if err != nil {
				return fmt.Errorf("load candidate %s: %w", c.ImageID, err)
			}
			if att.Folder != folder || att.Name != expressionCellFileName(c.ExpressionKey) || att.ChatMessageID != nil {
				continue
			}
			toDelete = append(toDelete, c.ImageID)
		}
	}
	if len(toDelete) > 0 {
		if err := store.DeleteCandidates(ctx, userID, toDelete); err != nil {
			// Not marked swept: the next pass retries, and finds only what is still there.
			return fmt.Errorf("delete unkept candidates (run left unswept for a retry): %w", err)
		}
	}

	swept := now.UTC()
	p.SweptAt = &swept
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if err := store.UpdateJobProgress(ctx, userID, jobID, string(b)); err != nil {
		return fmt.Errorf("mark swept: %w", err)
	}
	a.logger.Info("swept unkept expression candidates",
		zap.String("job_id", jobID.String()),
		zap.Int("deleted", len(toDelete)),
		zap.Int("candidates", len(p.Candidates)))
	return nil
}
