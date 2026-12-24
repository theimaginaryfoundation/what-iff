package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
	"go.uber.org/zap"
)

// ExpressionCandidatesMode tags Job.Progress payloads for candidate runs so clients can tell them
// apart from default-grid runs (both use JobTypeExpressionGrid and share the media-job slot).
const ExpressionCandidatesMode = "candidates"

// ErrExpressionReferenceImageNotFound is returned when the requested reference image is missing,
// owned by another user, or not an image.
var ErrExpressionReferenceImageNotFound = errors.New("reference image not found")

// ErrExpressionCandidateKeyCount is returned when a candidate run is not given exactly nine keys.
var ErrExpressionCandidateKeyCount = errors.New("expression candidates need exactly 9 keys")

// ErrExpressionImagesDisabled is returned when the personality's image style is "none".
var ErrExpressionImagesDisabled = errors.New("image generation is disabled for this personality (image style is none)")

// IsExpressionCandidatesProgress reports whether a Job.Progress payload belongs to a candidate run.
func IsExpressionCandidatesProgress(progress string) bool {
	if progress == "" {
		return false
	}
	var p struct {
		Mode string `json:"mode"`
	}
	return json.Unmarshal([]byte(progress), &p) == nil && p.Mode == ExpressionCandidatesMode
}

// ExpressionCandidate is one generated portrait that has been uploaded to the gallery
// (pinned to the personality) but not assigned to an expression slot.
type ExpressionCandidate struct {
	ExpressionKey string    `json:"expression_key"`
	ImageID       uuid.UUID `json:"image_id"`
}

// ExpressionCandidatesProgress is the Job.Progress payload for a candidate run. It is written at
// enqueue (mode + request) and rewritten with Candidates just before the job completes.
type ExpressionCandidatesProgress struct {
	Mode             string                `json:"mode"`
	Expressions      []string              `json:"expressions"`
	ReferenceImageID *uuid.UUID            `json:"reference_image_id,omitempty"`
	Candidates       []ExpressionCandidate `json:"candidates,omitempty"`
	// Origin is ExpressionCandidatesOriginAgent for a run generate_expressions started and
	// ExpressionCandidatesOriginModal for the Generate modal's ("" on modal runs from before
	// tagging). An agent run's candidates are shown on a chat card, not in the modal. The ones
	// nobody keeps from a tagged run are swept (SweepExpressionCandidates); untagged runs never are.
	Origin string `json:"origin,omitempty"`
	// ChatID is the thread an agent run was started from.
	ChatID *uuid.UUID `json:"chat_id,omitempty"`
	// PersonalityName names the personality an agent run was for, for the chat card's heading.
	PersonalityName string `json:"personality_name,omitempty"`
	// Requested is how many leading Expressions the agent asked for; the rest only padded the
	// grid's prompt, and those cells are never uploaded, so Candidates holds the requested ones.
	Requested int `json:"requested,omitempty"`
	// SweptAt is set once the sweeper has deleted the run's unkept candidates.
	SweptAt *time.Time `json:"swept_at,omitempty"`
}

// ExpressionCandidatesOriginAgent tags a candidate run an agent started (generate_expressions).
const ExpressionCandidatesOriginAgent = models.ExpressionRunOriginAgent

// ExpressionCandidatesOriginModal tags a candidate run the Generate modal started.
const ExpressionCandidatesOriginModal = models.ExpressionRunOriginModal

// ParseExpressionCandidatesProgress decodes a candidate run's Job.Progress; ok is false for any
// other payload.
func ParseExpressionCandidatesProgress(progress string) (ExpressionCandidatesProgress, bool) {
	var p ExpressionCandidatesProgress
	if progress == "" || json.Unmarshal([]byte(progress), &p) != nil || p.Mode != ExpressionCandidatesMode {
		return ExpressionCandidatesProgress{}, false
	}
	return p, true
}

// expressionCandidatesRun is what an agent-started run adds to a candidate job.
type expressionCandidatesRun struct {
	origin          string
	chatID          *uuid.UUID
	personalityName string
	requested       int
	// onGenerated runs once, after the candidates are recorded on the job (the run succeeded and
	// the person can see them). generate_expressions bills there, so a failed run costs nothing.
	onGenerated func(ctx context.Context, candidates []ExpressionCandidate)
}

// uploadCount is how many of the grid's keys become candidates: the requested leading ones for an
// agent run, all of them for the modal's.
func (r expressionCandidatesRun) uploadCount(keys int) int {
	if r.requested > 0 && r.requested < keys {
		return r.requested
	}
	return keys
}

// progress is the run's Job.Progress payload; candidates are nil until the run completes.
func (r expressionCandidatesRun) progress(keys []string, referenceImageID *uuid.UUID, candidates []ExpressionCandidate) ExpressionCandidatesProgress {
	return ExpressionCandidatesProgress{
		Mode:             ExpressionCandidatesMode,
		Expressions:      keys,
		ReferenceImageID: referenceImageID,
		Candidates:       candidates,
		Origin:           r.origin,
		ChatID:           r.chatID,
		PersonalityName:  r.personalityName,
		Requested:        r.requested,
	}
}

// EnqueueExpressionCandidatesJob starts a background expression_grid job that generates nine
// portraits for caller-chosen keys (row-major) without assigning them. referenceImageID, when set,
// grounds both the likeness pass and the image model. The caller reviews the candidates and assigns
// the keepers through the regular expression upsert endpoint.
func (a *Agent) EnqueueExpressionCandidatesJob(ctx context.Context, userID, personalityID uuid.UUID, keys []string, referenceImageID *uuid.UUID) (*models.Job, error) {
	return a.enqueueExpressionCandidatesJob(ctx, userID, personalityID, keys, referenceImageID, expressionCandidatesRun{origin: ExpressionCandidatesOriginModal})
}

// enqueueExpressionCandidatesJob is EnqueueExpressionCandidatesJob with the run's origin and hooks.
func (a *Agent) enqueueExpressionCandidatesJob(ctx context.Context, userID, personalityID uuid.UUID, keys []string, referenceImageID *uuid.UUID, run expressionCandidatesRun) (*models.Job, error) {
	if a == nil || a.ds == nil {
		return nil, fmt.Errorf("expression candidates job: agent not configured")
	}
	if len(keys) != 9 {
		return nil, fmt.Errorf("%w: got %d", ErrExpressionCandidateKeyCount, len(keys))
	}

	person, err := a.ds.GetPersonality(ctx, userID, personalityID)
	if err != nil {
		return nil, err
	}
	if person.ImageStyle == imageStyleNone {
		return nil, ErrExpressionImagesDisabled
	}
	if referenceImageID != nil {
		// Only a genuine miss (absent or another user's) maps to not-found; a datastore failure
		// is surfaced as-is so it reads as a server error rather than a bad request.
		att, err := a.ds.GetFileAttachment(ctx, userID, *referenceImageID)
		if err != nil && !errors.Is(err, datastore.ErrFileAttachmentNotFound) {
			return nil, fmt.Errorf("load reference image: %w", err)
		}
		if att == nil || !strings.HasPrefix(strings.ToLower(att.FileType), "image/") {
			return nil, ErrExpressionReferenceImageNotFound
		}
	}

	active, err := a.ds.FindActivePersonalityMediaJob(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("find active personality media job: %w", err)
	}
	if active != nil {
		return nil, &ErrPersonalityMediaJobActive{Job: active}
	}

	keys = append([]string(nil), keys...)
	progress, err := json.Marshal(run.progress(keys, referenceImageID, nil))
	if err != nil {
		return nil, fmt.Errorf("encode expression candidates progress: %w", err)
	}

	newJob, err := a.ds.CreateJob(ctx, userID, models.Job{
		JobType:   JobTypeExpressionGrid,
		Reference: personalityID.String(),
		Status:    models.JobStatusPending,
		Progress:  string(progress),
	})
	if err != nil {
		return nil, fmt.Errorf("create expression candidates job: %w", err)
	}

	detachedCtx, ok := middleware.CopyUserToIDContext(ctx, context.Background())
	if !ok {
		return nil, errors.New("user ID not found in context")
	}

	jobID := newJob.ID
	go a.runPersonalityMediaJob(detachedCtx, newJob, func(runCtx context.Context) (uuid.UUID, error) {
		return a.runExpressionCandidatesJob(runCtx, userID, jobID, personalityID, keys, referenceImageID, run)
	})

	return newJob, nil
}

// runExpressionCandidatesJob is the background body of a candidate run: generate, then record the
// candidates on the job's progress. If recording fails the uploads are deleted, since nothing
// else would ever point at them.
func (a *Agent) runExpressionCandidatesJob(ctx context.Context, userID, jobID, personalityID uuid.UUID, keys []string, referenceImageID *uuid.UUID, run expressionCandidatesRun) (uuid.UUID, error) {
	upload := run.uploadCount(len(keys))
	var candidates []ExpressionCandidate
	var err error
	if hook := a.testHooks.GenerateExpressionCandidates; hook != nil {
		candidates, err = hook(ctx, userID, personalityID, keys, referenceImageID)
		if len(candidates) > upload {
			candidates = candidates[:upload]
		}
	} else {
		candidates, err = a.generateExpressionCandidates(ctx, userID, personalityID, keys, referenceImageID, upload)
	}
	if err != nil {
		return uuid.Nil, err
	}
	done, err := json.Marshal(run.progress(keys, referenceImageID, candidates))
	if err == nil {
		err = a.ds.UpdateJobProgress(ctx, userID, jobID, string(done))
	}
	if err != nil {
		a.deleteExpressionCandidates(ctx, userID, candidates)
		return uuid.Nil, fmt.Errorf("record expression candidates: %w", err)
	}
	if run.onGenerated != nil {
		run.onGenerated(ctx, candidates)
	}
	return personalityID, nil
}

// GenerateExpressionCandidates generates a 3×3 grid for nine row-major keys and uploads each cell
// as a personality-pinned gallery image (generateExpressionCandidates with every cell uploaded), without touching expression slots. When referenceImageID
// is set, the image is sent to both the likeness pass and the image model (falling back to
// prompt-only generation if the reference call is rejected). On a mid-upload failure the
// already-uploaded candidates are deleted so a failed run leaves nothing behind.
// Cost matches GenerateDefaultExpressionGrid (~nano chat + one image at expressionGridImageQuality).
// Not metered here: the Generate modal is free; generate_expressions bills its runs (onGenerated).
func (a *Agent) GenerateExpressionCandidates(ctx context.Context, userID, personalityID uuid.UUID, keys []string, referenceImageID *uuid.UUID) ([]ExpressionCandidate, error) {
	return a.generateExpressionCandidates(ctx, userID, personalityID, keys, referenceImageID, len(keys))
}

// generateExpressionCandidates renders the grid for all nine keys but uploads only the first
// upload cells. An agent that asks for fewer than nine expressions gets just those: the grid needs
// nine labels to draw, and the cells that only filled it are dropped rather than stored.
func (a *Agent) generateExpressionCandidates(ctx context.Context, userID, personalityID uuid.UUID, keys []string, referenceImageID *uuid.UUID, upload int) ([]ExpressionCandidate, error) {
	if upload <= 0 || upload > len(keys) {
		upload = len(keys)
	}
	if err := a.checkExpressionGridConfigured(); err != nil {
		return nil, err
	}

	person, err := a.ds.GetPersonality(ctx, userID, personalityID)
	if err != nil {
		return nil, fmt.Errorf("get personality: %w", err)
	}
	if person == nil {
		return nil, fmt.Errorf("personality not found")
	}
	if person.ImageStyle == imageStyleNone {
		return nil, ErrExpressionImagesDisabled
	}

	ctx = telemetry.WithCallPath(ctx, telemetry.CallPathExpressionGrid)

	ref := expressionGridReference{sendToImageModel: true}
	if referenceImageID != nil {
		ref.bytes, ref.mime = a.loadExpressionReferenceImage(ctx, userID, *referenceImageID)
	}

	cells, err := a.generateExpressionGridCells(ctx, person, keys, ref)
	if err != nil {
		return nil, err
	}

	folder := models.ExpressionFolder(person.Name)
	out := make([]ExpressionCandidate, 0, upload)
	for i, key := range keys[:upload] {
		imgID, err := a.uploadExpressionCellAttachment(ctx, userID, personalityID, folder, key, cells[i])
		if err != nil {
			a.deleteExpressionCandidates(ctx, userID, out)
			return nil, fmt.Errorf("expression %q: %w", key, err)
		}
		out = append(out, ExpressionCandidate{ExpressionKey: key, ImageID: imgID})
	}
	return out, nil
}

// expressionCandidateCleanupTimeout bounds deleting a failed run's candidates.
const expressionCandidateCleanupTimeout = time.Minute

// deleteExpressionCandidates best-effort removes uploaded candidate images (stored objects + row).
// It runs on past ctx's deadline: the run may have failed because its time ran out.
func (a *Agent) deleteExpressionCandidates(ctx context.Context, userID uuid.UUID, candidates []ExpressionCandidate) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), expressionCandidateCleanupTimeout)
	defer cancel()
	ids := make([]uuid.UUID, 0, len(candidates))
	for _, c := range candidates {
		ids = append(ids, c.ImageID)
	}
	if err := a.deleteExpressionImages(ctx, userID, ids); err != nil {
		a.logger.Warn("expression candidates: failed to delete candidates after failure", zap.Error(err))
	}
}

// deleteExpressionImages deletes candidate images (stored object, thumbnail and row) and reports
// every one it could not delete. An image already gone counts as deleted. When the stored object
// can't be deleted the row is kept, so a later attempt still finds it; when the row can't be read,
// the row delete is still tried (the object may then be left behind) and the failure reported.
func (a *Agent) deleteExpressionImages(ctx context.Context, userID uuid.UUID, imageIDs []uuid.UUID) error {
	var errs []error
	for _, id := range imageIDs {
		att, err := a.ds.GetFileAttachment(ctx, userID, id)
		switch {
		case errors.Is(err, datastore.ErrFileAttachmentNotFound) || (err == nil && att == nil):
			continue
		case err != nil:
			// The stored object can't be found without the row; still try the row, as before, and
			// report the failure.
			errs = append(errs, fmt.Errorf("load %s: %w", id, err))
			if err := a.ds.DeleteFileAttachment(ctx, userID, id); err != nil {
				errs = append(errs, fmt.Errorf("delete %s: %w", id, err))
			}
			continue
		}
		if a.fileStore != nil {
			if att.S3Key != "" {
				if err := a.fileStore.DeleteFile(ctx, att.S3Key); err != nil {
					errs = append(errs, fmt.Errorf("delete object of %s: %w", id, err))
					continue
				}
			}
			// The thumbnail is derived and may never have been made; a miss is not a failure.
			_ = a.fileStore.DeleteFile(ctx, storage.FileKeyForImageThumbnail(userID, id))
		}
		if err := a.ds.DeleteFileAttachment(ctx, userID, id); err != nil {
			errs = append(errs, fmt.Errorf("delete %s: %w", id, err))
		}
	}
	return errors.Join(errs...)
}
