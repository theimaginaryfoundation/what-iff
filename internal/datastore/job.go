package datastore

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	entchatmessage "github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/ent/job"
	"github.com/theimaginaryfoundation/what-iff/ent/predicate"
	"github.com/theimaginaryfoundation/what-iff/ent/toolcall"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// toJobModel converts an ent Job entity to a Job model
func toJobModel(e *ent.Job) *models.Job {
	var resultID *uuid.UUID
	if e.ResultID != nil {
		id := *e.ResultID
		resultID = &id
	}

	return &models.Job{
		ID:             e.ID,
		UserID:         e.Edges.Owner.ID,
		JobType:        e.JobType,
		Reference:      e.Reference,
		Status:         models.JobStatus(e.Status),
		Error:          e.Error,
		ErrorCode:      e.ErrorCode,
		ResultID:       resultID,
		SpeechTrackID:  e.SpeechTrackID,
		DraftDeltas:    append([]string(nil), e.DraftDeltas...),
		DraftReasoning: append([]string(nil), e.DraftReasoning...),
		Progress:       e.Progress,
		JobRun:         e.JobRun,
		Steer:          e.Steer,
		CreatedAt:      e.CreatedAt,
		UpdatedAt:      e.UpdatedAt,
	}
}

// CreateJob creates a new background job for a user
func (d *Datastore) CreateJob(ctx context.Context, userID uuid.UUID, jobModel models.Job) (*models.Job, error) {
	// Start transaction
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, err
	}

	// Rollback in case of error
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	entJob, err := d.insertJobTx(ctx, tx, userID, jobModel)
	if err != nil {
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, err
	}

	d.metrics.Add(ctx, telemetry.JobsEnqueued, 1, telemetry.AttrJobType.String(entJob.JobType))
	return toJobModel(entJob), nil
}

// insertJobTx inserts a job for userID and returns it with its owner loaded.
func (d *Datastore) insertJobTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, jobModel models.Job) (*ent.Job, error) {
	jobCreate := tx.Job.Create().
		SetJobType(jobModel.JobType).
		SetReference(jobModel.Reference).
		SetStatus(job.Status(jobModel.Status)).
		SetOwnerID(userID).
		SetSteer(jobModel.Steer)

	if jobModel.Error != "" {
		jobCreate.SetError(jobModel.Error)
	}

	if jobModel.ResultID != nil {
		jobCreate.SetNillableResultID(jobModel.ResultID)
	}

	if jobModel.DraftDeltas != nil {
		jobCreate.SetDraftDeltas(jobModel.DraftDeltas)
	}

	if jobModel.Progress != "" {
		jobCreate.SetProgress(jobModel.Progress)
	}

	if jobModel.JobRun != nil {
		jobCreate.SetJobRun(jobModel.JobRun)
	}

	entJob, err := jobCreate.Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("create.failed", "Entity", "job"), zap.Error(err))
		return nil, err
	}

	// Load the owner relationship
	entJob, err = tx.Job.Query().
		Where(job.ID(entJob.ID)).
		WithOwner().
		Only(ctx)
	if err != nil {
		d.logger.Error(i18n.T("job.owner_load_failed"), zap.Error(err))
		return nil, err
	}
	return entJob, nil
}

// recordJobStatusChange records how old a job was when it moved to a new status
// (telemetry.JobAgeAtStatus). Call it after the change commits, and only when the status
// actually changed, so repeated writes of the same status don't count twice.
func (d *Datastore) recordJobStatusChange(ctx context.Context, jobType string, createdAt time.Time, from, to job.Status) {
	if from == to || createdAt.IsZero() {
		return
	}
	d.metrics.RecordDuration(ctx, telemetry.JobAgeAtStatus, time.Since(createdAt),
		telemetry.AttrJobType.String(jobType), telemetry.AttrStatus.String(string(to)))
}

// loadOwnedJobStatusTx returns the current status of a job owned by userID, or ErrJobNotFound.
// It replaces a plain existence check so status writers can tell whether the status changed.
func (d *Datastore) loadOwnedJobStatusTx(ctx context.Context, tx *ent.Tx, userID, id uuid.UUID) (job.Status, error) {
	st, err := tx.Job.Query().
		Where(job.ID(id), job.HasOwnerWith(user.ID(userID))).
		Select(job.FieldStatus).
		String(ctx)
	if ent.IsNotFound(err) {
		return "", ErrJobNotFound
	}
	return job.Status(st), err
}

// ListJobs returns a paginated list of jobs filtered by the provided criteria
func (d *Datastore) ListJobs(ctx context.Context, userID uuid.UUID, pageNum, pageSize int, filters models.JobFilters) (*models.PaginatedResponse, error) {
	// Start transaction
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, err
	}

	// Rollback in case of error
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	// Build query with user authorization
	query := tx.Job.Query().
		Where(
			job.HasOwnerWith(
				user.ID(userID),
			),
		).
		WithOwner()

	// Apply filters if provided
	if filters.JobType != nil && *filters.JobType != "" {
		query = query.Where(job.JobTypeEQ(*filters.JobType))
	}

	if filters.Reference != nil && *filters.Reference != "" {
		query = query.Where(job.ReferenceEQ(*filters.Reference))
	}

	if filters.Status != nil {
		query = query.Where(job.StatusEQ(job.Status(*filters.Status)))
	}

	// Get total count
	totalCount, err := query.Count(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("count.failed", "Entity", "jobs"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	// Apply pagination
	if pageNum < 1 {
		pageNum = 1
	}
	if pageSize < 1 {
		pageSize = 10
	}

	offset := (pageNum - 1) * pageSize
	query = query.
		Offset(offset).
		Limit(pageSize).
		Order(ent.Desc(job.FieldCreatedAt))

	// Execute query
	entJobs, err := query.All(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "job"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	// Convert to model types
	jobModels := make([]any, len(entJobs))
	for i, entJob := range entJobs {
		jobModels[i] = toJobModel(entJob)
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, err
	}

	return &models.PaginatedResponse{
		Results:    jobModels,
		TotalCount: totalCount,
		Page:       pageNum,
	}, nil
}

// GetJob retrieves a single job by ID
// jobReadColumns are the job columns the API returns: every column except an Advanced run's
// internal draft (draft_agent_run, ADR 0x026), which can be large and is only read by the
// finalize paths, inside their own transactions.
var jobReadColumns = func() []string {
	cols := make([]string, 0, len(job.Columns))
	for _, c := range job.Columns {
		if c != job.FieldDraftAgentRun {
			cols = append(cols, c)
		}
	}
	return cols
}()

func (d *Datastore) GetJob(ctx context.Context, userID, id uuid.UUID) (*models.Job, error) {
	// Start transaction
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, err
	}

	// Rollback in case of error
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	// Query job with authorization check. The client polls this every second while a turn
	// runs, so it reads only what the API returns (jobReadColumns).
	entJob, err := tx.Job.Query().
		Where(
			job.ID(id),
			job.HasOwnerWith(
				user.ID(userID),
			),
		).
		WithOwner().
		Select(jobReadColumns...).
		Only(ctx)

	if err != nil {
		if ent.IsNotFound(err) {
			d.logger.Error(i18n.T2("job.not_found_or_unauthorized", "JobID", id.String(), "UserID", userID.String()))
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, ErrJobNotFound
		}

		d.logger.Error(i18n.T1("query.failed", "Entity", "job"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, err
	}

	return toJobModel(entJob), nil
}

// UpdateJob updates an existing job
func (d *Datastore) UpdateJob(ctx context.Context, userID uuid.UUID, jobModel models.Job) (*models.Job, error) {
	// Start transaction
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, err
	}

	// Rollback in case of error
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	// Check the job exists and belongs to the user, keeping its status to spot a change.
	prevStatus, err := d.loadOwnedJobStatusTx(ctx, tx, userID, jobModel.ID)
	if errors.Is(err, ErrJobNotFound) {
		d.logger.Error(i18n.T2("job.not_found_or_unauthorized", "JobID", jobModel.ID.String(), "UserID", userID.String()))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, ErrJobNotFound
	}
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "job"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	// Update job
	jobUpdate := tx.Job.UpdateOneID(jobModel.ID).
		SetJobType(jobModel.JobType).
		SetReference(jobModel.Reference).
		SetStatus(job.Status(jobModel.Status))

	if jobModel.Error != "" {
		jobUpdate.SetError(jobModel.Error)
	} else {
		jobUpdate.ClearError()
	}
	if jobModel.ErrorCode != "" {
		jobUpdate.SetErrorCode(jobModel.ErrorCode)
	} else {
		jobUpdate.ClearErrorCode()
	}

	if jobModel.ResultID != nil {
		jobUpdate.SetNillableResultID(jobModel.ResultID)
	} else {
		jobUpdate.ClearResultID()
	}

	// Preserve draft_deltas unless explicitly set by caller.
	if len(jobModel.DraftDeltas) > 0 {
		jobUpdate.SetDraftDeltas(jobModel.DraftDeltas)
	}

	entJob, err := jobUpdate.Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", "job"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	// Load the owner relationship
	entJob, err = tx.Job.Query().
		Where(job.ID(entJob.ID)).
		WithOwner().
		Only(ctx)

	if err != nil {
		d.logger.Error(i18n.T("job.owner_load_failed"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, err
	}

	d.recordJobStatusChange(ctx, entJob.JobType, entJob.CreatedAt, prevStatus, entJob.Status)
	return toJobModel(entJob), nil
}

// UpdateJobStatus updates just the status of a job
func (d *Datastore) UpdateJobStatus(ctx context.Context, userID, id uuid.UUID, status models.JobStatus, errorMsg string) (*models.Job, error) {
	// Start transaction
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, err
	}

	// Rollback in case of error
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	// Check the job exists and belongs to the user, keeping its status to spot a change.
	prevStatus, err := d.loadOwnedJobStatusTx(ctx, tx, userID, id)
	if errors.Is(err, ErrJobNotFound) {
		d.logger.Error(i18n.T2("job.not_found_or_unauthorized", "JobID", id.String(), "UserID", userID.String()))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, ErrJobNotFound
	}
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "job"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	// Update job status
	jobUpdate := tx.Job.UpdateOneID(id).
		SetStatus(job.Status(status))

	if errorMsg != "" {
		jobUpdate.SetError(errorMsg)
	} else {
		jobUpdate.ClearError()
	}

	entJob, err := jobUpdate.Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", "job status"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	// Load the owner relationship
	entJob, err = tx.Job.Query().
		Where(job.ID(entJob.ID)).
		WithOwner().
		Only(ctx)

	if err != nil {
		d.logger.Error(i18n.T("job.owner_load_failed"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, err
	}

	d.recordJobStatusChange(ctx, entJob.JobType, entJob.CreatedAt, prevStatus, entJob.Status)
	return toJobModel(entJob), nil
}

// FailInterruptedJobs marks non-terminal (pending/processing) jobs of the given types, not updated
// since olderThan, as failed. The server runs it at startup and every minute after: these jobs run in
// detached in-process workers, so one left non-terminal after a restart is orphaned — its worker died
// with the previous process — and would otherwise stay "processing" forever (and be re-polled by a
// client that resumes progress).
//
// The olderThan (staleness) bound keeps this safe when more than one API instance runs: an import
// that is genuinely in flight on another instance refreshes updated_at as it writes progress, so it
// stays newer than olderThan and is never clobbered. Callers should pass a threshold comfortably past
// the longest a live job goes without a write. Returns the number of jobs reconciled.
func (d *Datastore) FailInterruptedJobs(ctx context.Context, jobTypes []string, olderThan time.Time, message string) (int, error) {
	if d == nil || d.dbClient == nil || len(jobTypes) == 0 {
		return 0, nil
	}
	return d.dbClient.Job.Update().
		Where(
			job.JobTypeIn(jobTypes...),
			job.StatusIn(job.Status(string(models.JobStatusPending)), job.Status(string(models.JobStatusProcessing))),
			job.UpdatedAtLT(olderThan),
		).
		SetStatus(job.Status(string(models.JobStatusFailed))).
		SetError(message).
		Save(ctx)
}

// UpdateJobProgress writes an opaque JSON progress payload for a job owned by the user.
// It is intentionally a single scoped UPDATE (no transaction / owner pre-check round trip) because
// long-running jobs may call it frequently; ownership is enforced in the WHERE clause so a mismatched
// user simply updates zero rows.
func (d *Datastore) UpdateJobProgress(ctx context.Context, userID, id uuid.UUID, progress string) error {
	_, err := d.dbClient.Job.Update().
		Where(job.ID(id), job.HasOwnerWith(user.ID(userID))).
		SetProgress(progress).
		Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", "job progress"), zap.Error(err))
		return err
	}
	return nil
}

// AppendJobDraftDeltas appends one or more incremental text chunks to a job's draft_deltas.
// This path is intentionally scoped to a single owner-authorized row update and avoids generic
// full-row writes because streaming may flush frequently.
func (d *Datastore) AppendJobDraftDeltas(ctx context.Context, userID, id uuid.UUID, deltas []string) error {
	if len(deltas) == 0 {
		return nil
	}
	if _, err := d.dbClient.Job.Update().
		Where(job.ID(id), job.HasOwnerWith(user.ID(userID))).
		AppendDraftDeltas(deltas).
		Save(ctx); err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", "job draft_deltas"), zap.Error(err))
		return err
	}
	return nil
}

// AppendJobDraftReasoning appends incremental reasoning chunks to a job's draft_reasoning.
// Same single-row, owner-scoped shape as AppendJobDraftDeltas.
func (d *Datastore) AppendJobDraftReasoning(ctx context.Context, userID, id uuid.UUID, chunks []string) error {
	if len(chunks) == 0 {
		return nil
	}
	if _, err := d.dbClient.Job.Update().
		Where(job.ID(id), job.HasOwnerWith(user.ID(userID))).
		AppendDraftReasoning(chunks).
		Save(ctx); err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", "job draft_reasoning"), zap.Error(err))
		return err
	}
	return nil
}

// ResetJobDraftReasoning empties a job's draft_reasoning without touching its text
// draft. Used when a truncated call is discarded and retried, so the abandoned
// attempt's reasoning stops showing.
func (d *Datastore) ResetJobDraftReasoning(ctx context.Context, userID, id uuid.UUID) error {
	if _, err := d.dbClient.Job.Update().
		Where(job.ID(id), job.HasOwnerWith(user.ID(userID))).
		ClearDraftReasoning().
		Save(ctx); err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", "job draft_reasoning"), zap.Error(err))
		return err
	}
	return nil
}

// ClearJobDraftDeltas removes any in-progress draft from a job: text, reasoning, an Advanced
// run's draft, and draft tool calls no message took (the reply, saved first, has taken its own).
func (d *Datastore) ClearJobDraftDeltas(ctx context.Context, userID, id uuid.UUID) error {
	n, err := d.dbClient.Job.Update().
		Where(job.ID(id), job.HasOwnerWith(user.ID(userID))).
		ClearDraftDeltas().
		ClearDraftReasoning().
		ClearDraftAgentRun().
		Save(ctx)
	if err == nil && n > 0 {
		_, err = d.dbClient.ToolCall.Delete().Where(toolcall.HasDraftJobWith(job.ID(id)), toolcall.Not(toolcall.HasChatMessage())).Exec(ctx)
	}
	if err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", "job draft_deltas"), zap.Error(err))
		return err
	}
	return nil
}

// FinalizeCancelledChatJobWithPartial atomically persists a partial assistant message (when present),
// marks the job cancelled, updates result_id, and clears draft_deltas.
func (d *Datastore) FinalizeCancelledChatJobWithPartial(
	ctx context.Context,
	userID, jobID, chatID uuid.UUID,
	generationModel, generationPersonality string,
	generationMoodID *uuid.UUID,
) (*models.Job, *uuid.UUID, error) {
	return d.finalizeChatJobWithPartial(
		ctx, userID, jobID, chatID, generationModel, generationPersonality, generationMoodID,
		partialEnding{status: job.StatusCancelled},
	)
}

// FinalizeFailedChatJobWithPartial atomically preserves streamed assistant text (when present),
// marks the job failed with failureMessage and failureCode (empty when the failure has no
// stable code), updates result_id, and clears draft_deltas.
func (d *Datastore) FinalizeFailedChatJobWithPartial(
	ctx context.Context,
	userID, jobID, chatID uuid.UUID,
	generationModel, generationPersonality, failureMessage, failureCode string,
	generationMoodID *uuid.UUID,
) (*models.Job, *uuid.UUID, error) {
	return d.finalizeChatJobWithPartial(
		ctx, userID, jobID, chatID, generationModel, generationPersonality, generationMoodID,
		partialEnding{status: job.StatusFailed, message: failureMessage, code: failureCode},
	)
}

// partialEnding is how a turn job that keeps its partial reply ends: cancelled, or failed with a
// message and, when the failure has one, a stable code.
type partialEnding struct {
	status        job.Status
	message, code string
	// openDraftOnly is for a caller that is not the turn's worker, or cannot know what became of
	// the turn meanwhile: the job is only ended when its row still holds an Advanced draft and no
	// reply (errNoOpenDraft otherwise), and a cancelled or failed status already there is kept.
	openDraftOnly bool
}

// errNoOpenDraft reports that a job has no Advanced draft left to turn into a partial reply.
var errNoOpenDraft = errors.New("job has no unanswered Advanced draft")

func (d *Datastore) finalizeChatJobWithPartial(
	ctx context.Context,
	userID, jobID, chatID uuid.UUID,
	generationModel, generationPersonality string,
	generationMoodID *uuid.UUID,
	end partialEnding,
) (*models.Job, *uuid.UUID, error) {
	terminalStatus := end.status
	if terminalStatus != job.StatusCancelled && terminalStatus != job.StatusFailed {
		return nil, nil, fmt.Errorf("unsupported partial-response terminal status %q", terminalStatus)
	}
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, nil, err
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	if err := d.ensureOwnedChatExistsTx(ctx, tx, userID, chatID); err != nil {
		d.rollbackTx(tx)
		return nil, nil, err
	}

	entJob, err := d.loadOwnedJobTx(ctx, tx, userID, jobID)
	if err != nil {
		d.rollbackTx(tx)
		return nil, nil, err
	}
	// The partial reply is settled with its turn (settlePartialReplyTx) under the turn's user
	// message lock, taken first, before this writes the chat row: the lock order SupersedeTurn and
	// RegenerateTurn take too (see chatmessage_supersede.go).
	if _, err := lockTurnOfRunTx(ctx, tx, userID, chatID, entJob); err != nil {
		d.rollbackTx(tx)
		return nil, nil, err
	}
	// Read again under the job's own lock: the worker may have settled its reply, or a Stop ended
	// the job, before the locks were held. Nothing changes the row from here to the commit.
	entJob, err = d.loadOwnedJobTx(ctx, tx, userID, jobID, lockRowForUpdate)
	if err != nil {
		d.rollbackTx(tx)
		return nil, nil, err
	}
	if end.openDraftOnly {
		if entJob.DraftAgentRun == nil || entJob.ResultID != nil || entJob.Status == job.StatusComplete {
			d.rollbackTx(tx)
			return nil, nil, errNoOpenDraft
		}
		if entJob.Status == job.StatusCancelled || entJob.Status == job.StatusFailed {
			terminalStatus = entJob.Status
		}
	}

	// Phase 1: idempotency fast-path for already-terminal jobs. A draft that no message took yet
	// (Stop handled by another instance, MarkChatJobCancelled) still becomes the partial here.
	if entJob.Status == terminalStatus {
		resultID, iErr := d.finalizeTerminalPartialIdempotentTx(ctx, tx, entJob, chatID, generationModel, generationPersonality, generationMoodID)
		if iErr == nil {
			iErr = settlePartialReplyTx(ctx, tx, userID, chatID, entJob, resultID)
		}
		if iErr != nil {
			d.rollbackTx(tx)
			return nil, nil, iErr
		}
		updatedJob, qErr := d.loadJobWithOwnerTx(ctx, tx, jobID)
		if qErr != nil {
			d.rollbackTx(tx)
			return nil, nil, qErr
		}
		if err := tx.Commit(); err != nil {
			d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
			return nil, nil, err
		}
		return toJobModel(updatedJob), resultID, nil
	}

	// Phase 2: turn the job's current draft into a partial assistant message (if any).
	resultID, err := d.consumeJobDraftToMessageTx(ctx, tx, entJob, chatID, terminalStatus,
		generationModel, generationPersonality, generationMoodID)
	if err == nil {
		err = settlePartialReplyTx(ctx, tx, userID, chatID, entJob, resultID)
	}
	if err != nil {
		d.rollbackTx(tx)
		return nil, nil, err
	}

	// Phase 3: mark job terminal + clear deltas.
	if err := d.updateJobToTerminalTx(ctx, tx, userID, jobID, resultID, terminalStatus, end.message, end.code); err != nil {
		d.rollbackTx(tx)
		return nil, nil, err
	}

	updatedJob, err := d.loadJobWithOwnerTx(ctx, tx, jobID)
	if err != nil {
		d.rollbackTx(tx)
		return nil, nil, err
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, nil, err
	}

	d.recordJobStatusChange(ctx, entJob.JobType, entJob.CreatedAt, entJob.Status, terminalStatus)
	return toJobModel(updatedJob), resultID, nil
}

// settlePartialReplyTx is SettleTurnReply for the partial reply a stopped or failed turn run
// saved, in the same transaction: a turn taken back while it ran, or regenerated since (a newer
// run), leaves no live partial behind. A job that is not a turn's run (a scheduled run's reference
// is its chat), and a job that saved nothing, are left alone.
func settlePartialReplyTx(ctx context.Context, tx *ent.Tx, userID, chatID uuid.UUID, entJob *ent.Job, resultID *uuid.UUID) error {
	if resultID == nil {
		return nil
	}
	userMessageID, ok := turnRunUserMessageID(entJob)
	if !ok {
		return nil
	}
	return settleTurnReplyTx(ctx, tx, userID, chatID, userMessageID, entJob.ID, *resultID, time.Now())
}

// turnRunUserMessageID is the user message a turn job's reference names, when it may name one
// (a chat_message job, or an agent_job_run on the synchronous path; a scheduled run's reference is
// its chat, which names no user message).
func turnRunUserMessageID(entJob *ent.Job) (uuid.UUID, bool) {
	if !slices.Contains(turnJobTypes, entJob.JobType) {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(entJob.Reference)
	return id, err == nil
}

// lockTurnOfRunTx locks the user message of the turn entJob runs (lockTurnUserMessageTx), when it
// runs one in chatID; it returns nil otherwise.
func lockTurnOfRunTx(ctx context.Context, tx *ent.Tx, userID, chatID uuid.UUID, entJob *ent.Job) (*ent.ChatMessage, error) {
	userMessageID, ok := turnRunUserMessageID(entJob)
	if !ok {
		return nil, nil
	}
	return lockTurnUserMessageTx(ctx, tx, userID, chatID, userMessageID)
}

func (d *Datastore) ensureOwnedChatExistsTx(ctx context.Context, tx *ent.Tx, userID, chatID uuid.UUID) error {
	chatExists, err := tx.Chat.Query().
		Where(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))).
		Exist(ctx)
	if err != nil {
		return err
	}
	if !chatExists {
		return ErrChatNotFound
	}
	return nil
}

// loadOwnedJobTx reads a job of userID, or returns ErrJobNotFound. Pass lockRowForUpdate to hold the
// row until tx ends.
func (d *Datastore) loadOwnedJobTx(ctx context.Context, tx *ent.Tx, userID, jobID uuid.UUID, modifiers ...func(*sql.Selector)) (*ent.Job, error) {
	q := tx.Job.Query().Where(job.ID(jobID), job.HasOwnerWith(user.ID(userID)))
	if len(modifiers) > 0 {
		q.Modify(modifiers...)
	}
	entJob, err := q.Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrJobNotFound
		}
		return nil, err
	}
	return entJob, nil
}

func (d *Datastore) finalizeTerminalPartialIdempotentTx(ctx context.Context, tx *ent.Tx, entJob *ent.Job, chatID uuid.UUID, generationModel, generationPersonality string, generationMoodID *uuid.UUID) (*uuid.UUID, error) {
	resultID := entJob.ResultID
	if resultID == nil {
		id, err := d.consumeJobDraftToMessageTx(ctx, tx, entJob, chatID, entJob.Status,
			generationModel, generationPersonality, generationMoodID)
		if err != nil {
			return nil, err
		}
		resultID = id
	}
	if len(entJob.DraftDeltas) > 0 || len(entJob.DraftReasoning) > 0 || entJob.DraftAgentRun != nil || resultID != entJob.ResultID {
		update := tx.Job.UpdateOneID(entJob.ID).SetDraftDeltas([]string{}).ClearDraftReasoning().ClearDraftAgentRun()
		if resultID != nil && entJob.ResultID == nil {
			update.SetResultID(*resultID)
		}
		if _, err := update.Save(ctx); err != nil {
			return nil, err
		}
	}
	if err := dropJobDraftToolCallsTx(ctx, tx, entJob.ID); err != nil {
		return nil, err
	}
	if resultID == nil {
		return nil, nil
	}
	id := *resultID
	return &id, nil
}

// consumeJobDraftToMessageTx turns the draft on a job into a partial assistant message and returns
// its id, or nil when the draft holds nothing to keep. An Advanced run (ADR 0x026) keeps everything
// it wrote in its structured draft; any other turn has the text and reasoning it streamed.
func (d *Datastore) consumeJobDraftToMessageTx(
	ctx context.Context,
	tx *ent.Tx,
	entJob *ent.Job,
	chatID uuid.UUID,
	terminalStatus job.Status,
	generationModel, generationPersonality string,
	generationMoodID *uuid.UUID,
) (*uuid.UUID, error) {
	if entJob.DraftAgentRun != nil {
		return d.consumeDraftAgentRunToMessageTx(ctx, tx, chatID, entJob.ID, entJob.DraftAgentRun, terminalStatus,
			generationModel, generationPersonality, generationMoodID, entJob.JobRun)
	}
	return d.consumeDraftDeltasToMessageTx(ctx, tx, chatID,
		strings.Join(entJob.DraftDeltas, ""), strings.Join(entJob.DraftReasoning, ""),
		generationModel, generationPersonality, generationMoodID)
}

func (d *Datastore) consumeDraftDeltasToMessageTx(
	ctx context.Context,
	tx *ent.Tx,
	chatID uuid.UUID,
	partialText, partialReasoning, generationModel, generationPersonality string,
	generationMoodID *uuid.UUID,
) (*uuid.UUID, error) {
	if strings.TrimSpace(partialText) == "" {
		return nil, nil
	}
	createMsg := tx.ChatMessage.Create().
		SetMessage(partialText).
		SetOrigin(entchatmessage.OriginAssistant).
		SetReadStatus(entchatmessage.ReadStatusUnread).
		SetChatID(chatID)
	if generationModel != "" {
		createMsg.SetGenerationModel(generationModel)
	}
	if generationPersonality != "" {
		createMsg.SetGenerationPersonality(generationPersonality)
	}
	if generationMoodID != nil && *generationMoodID != uuid.Nil {
		createMsg.SetGenerationMoodID(*generationMoodID)
	}
	// Keep the reasoning that led up to the partial reply (e.g. the user hit Stop).
	if r := strings.TrimSpace(partialReasoning); r != "" {
		createMsg.SetModelReasoning(r)
	}
	entMsg, err := createMsg.Save(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Chat.UpdateOneID(chatID).SetLastMessageTime(entMsg.SentAt).Save(ctx); err != nil {
		return nil, err
	}
	msgID := entMsg.ID
	return &msgID, nil
}

func (d *Datastore) updateJobToTerminalTx(
	ctx context.Context,
	tx *ent.Tx,
	userID, jobID uuid.UUID,
	resultID *uuid.UUID,
	terminalStatus job.Status,
	failureMessage, failureCode string,
) error {
	if err := dropJobDraftToolCallsTx(ctx, tx, jobID); err != nil {
		return err
	}
	jobUpdate := tx.Job.Update().
		Where(job.ID(jobID), job.HasOwnerWith(user.ID(userID))).
		SetStatus(terminalStatus).
		SetDraftDeltas([]string{}).
		ClearDraftReasoning().
		ClearDraftAgentRun()
	switch terminalStatus {
	case job.StatusFailed:
		jobUpdate.SetError(failureMessage)
		if failureCode != "" {
			jobUpdate.SetErrorCode(failureCode)
		} else {
			jobUpdate.ClearErrorCode()
		}
	case job.StatusCancelled:
		jobUpdate.SetError("")
		jobUpdate.ClearErrorCode()
	default:
		return fmt.Errorf("unsupported partial-response terminal status %q", terminalStatus)
	}
	if resultID != nil {
		jobUpdate.SetNillableResultID(resultID)
	} else {
		jobUpdate.ClearResultID()
	}
	_, err := jobUpdate.Save(ctx)
	return err
}

func (d *Datastore) loadJobWithOwnerTx(ctx context.Context, tx *ent.Tx, jobID uuid.UUID) (*ent.Job, error) {
	return tx.Job.Query().
		Where(job.ID(jobID)).
		WithOwner().
		Only(ctx)
}

func (d *Datastore) rollbackTx(tx *ent.Tx) {
	if rerr := tx.Rollback(); rerr != nil {
		d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
	}
}

// SetJobResult sets the result ID for a completed job
func (d *Datastore) SetJobResult(ctx context.Context, userID, id uuid.UUID, resultID uuid.UUID) (*models.Job, error) {
	// Start transaction
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, err
	}

	// Rollback in case of error
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	// Check the job exists and belongs to the user, keeping its status to spot a change.
	prevStatus, err := d.loadOwnedJobStatusTx(ctx, tx, userID, id)
	if errors.Is(err, ErrJobNotFound) {
		d.logger.Error(i18n.T2("job.not_found_or_unauthorized", "JobID", id.String(), "UserID", userID.String()))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, ErrJobNotFound
	}
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "job"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	// Update job result and set status to complete
	resultIDPtr := &resultID
	entJob, err := tx.Job.UpdateOneID(id).
		SetNillableResultID(resultIDPtr).
		SetStatus(job.StatusComplete).
		Save(ctx)

	if err != nil {
		d.logger.Error(i18n.T("job.set_result_failed"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	// Load the owner relationship
	entJob, err = tx.Job.Query().
		Where(job.ID(entJob.ID)).
		WithOwner().
		Only(ctx)

	if err != nil {
		d.logger.Error(i18n.T("job.owner_load_failed"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, err
	}

	d.recordJobStatusChange(ctx, entJob.JobType, entJob.CreatedAt, prevStatus, entJob.Status)
	return toJobModel(entJob), nil
}

// DeleteJob deletes a job by ID
func (d *Datastore) DeleteJob(ctx context.Context, userID, id uuid.UUID) error {
	// Start transaction
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return err
	}

	// Rollback in case of error
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	// Check if job exists and belongs to the user
	exists, err := tx.Job.Query().
		Where(
			job.ID(id),
			job.HasOwnerWith(
				user.ID(userID),
			),
		).
		Exist(ctx)

	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "job"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return err
	}

	if !exists {
		d.logger.Error(i18n.T2("job.not_found_or_unauthorized", "JobID", id.String(), "UserID", userID.String()))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return ErrJobNotFound
	}

	// Delete job
	err = tx.Job.DeleteOneID(id).Exec(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("delete.failed", "Entity", "job"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return err
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return err
	}

	return nil
}

// PersonalityMediaJobStaleAfter is how long an unfinished personality background job may go without
// a write before its worker is taken as dead. Its worker sends the same heartbeat as a chat turn's
// (TouchJob), so the bound is the same: four missed heartbeats.
const PersonalityMediaJobStaleAfter = TurnJobStaleAfter

// livePersonalityJob matches a personality background job whose worker is still running: not
// finished, and written within PersonalityMediaJobStaleAfter. A server that stops takes its workers
// with it, so without the time bound a job it left behind would count as running forever.
func livePersonalityJob() predicate.Job {
	return job.And(
		job.StatusNotIn(job.StatusComplete, job.StatusCancelled, job.StatusFailed),
		job.UpdatedAtGTE(time.Now().Add(-PersonalityMediaJobStaleAfter)),
	)
}

// FindActivePersonalityMediaJob returns the user's newest running personality
// background job, if any.
func (d *Datastore) FindActivePersonalityMediaJob(ctx context.Context, userID uuid.UUID) (*models.Job, error) {
	return activePersonalityMediaJob(ctx, d.dbClient.Job, userID)
}

func activePersonalityMediaJob(ctx context.Context, jobs *ent.JobClient, userID uuid.UUID) (*models.Job, error) {
	j, err := jobs.Query().
		Where(
			job.HasOwnerWith(user.ID(userID)),
			job.JobTypeIn(
				"expression_grid",
				"personality_portrait",
				"personality_generation",
			),
			livePersonalityJob(),
		).
		Order(job.ByCreatedAt(sql.OrderDesc())).
		WithOwner().
		First(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return toJobModel(j), nil
}

// FindLatestActiveChatMessageJob returns the newest non-terminal chat_message job for the given user message id, if any.
func (d *Datastore) FindLatestActiveChatMessageJob(ctx context.Context, userID, userMessageID uuid.UUID) (*models.Job, error) {
	ref := userMessageID.String()
	j, err := d.dbClient.Job.Query().
		Where(
			job.HasOwnerWith(user.ID(userID)),
			job.JobTypeEQ("chat_message"),
			job.ReferenceEQ(ref),
			job.StatusNotIn(job.StatusComplete, job.StatusCancelled, job.StatusFailed),
		).
		Order(job.ByCreatedAt(sql.OrderDesc())).
		WithOwner().
		// First, not Only: a stale non-terminal job left behind (e.g. by a restart) must not
		// turn the lookup into a NotSingular error and hide the newest job.
		First(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return toJobModel(j), nil
}

// LatestTurnJob returns the newest chat_message job of a saved user message whatever its status, or
// nil when it never had one. It checks no owner: it is for a relay's own turns.
func (d *Datastore) LatestTurnJob(ctx context.Context, userMessageID uuid.UUID) (*models.Job, error) {
	row, err := d.dbClient.Job.Query().
		Where(job.JobType("chat_message"), job.Reference(userMessageID.String())).
		Order(ent.Desc(job.FieldCreatedAt)).
		WithOwner().
		First(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find the newest turn job: %w", err)
	}
	return toJobModel(row), nil
}

// FindActiveTurnJobForChat returns the turn job (chat_message or agent_job_run, see turnJobTypes)
// a client showing chatID should follow, or nil when none is in flight. That is the oldest live
// turn still before its reply (pending or processing): the one generating now, since the turn gate
// runs a chat's turns in job order, with any later ones queued behind it. A turn without a write
// for TurnJobStaleAfter is skipped, as the gate skips it: its worker died, and a ticket it left
// behind must not pin the thread. When every live turn has replied, it is the newest one still in
// its post-inference phases. Unlike
// FindLatestActiveChatMessageJob it needs no message id, so a client returning to a thread, or
// watching one, finds a running turn whoever started it: the user, a scheduled job (keyed by the
// chat id), a webhook. A chat_message job's Reference is the user message id.
func (d *Datastore) FindActiveTurnJobForChat(ctx context.Context, userID, chatID uuid.UUID) (*models.Job, error) {
	// The generating turn is found the way the turn gate finds the turns ahead of a new one
	// (ListPendingTurnJobsForChat, then blockingTurnJobs): oldest first, skipping stale ones, so
	// the two agree on it.
	generating, err := d.activeTurnJobsInChat(ctx, userID, chatID, true)
	if err != nil {
		return nil, err
	}
	if len(generating) > 0 {
		return toJobModel(generating[0]), nil
	}
	// Post-inference turns are scanned newest first, so ones a dead worker left behind age out of
	// the scan instead of crowding out the turn that just replied.
	replied, err := d.activeTurnJobsInChat(ctx, userID, chatID, false)
	if err != nil || len(replied) == 0 {
		return nil, err
	}
	return toJobModel(replied[0]), nil
}

// activeTurnJobsInChat returns chatID's turn jobs among the user's turnJobScanLimit non-terminal
// ones: those before their reply (pending or processing) and written within TurnJobStaleAfter,
// oldest first, or those in their post-inference phases newest first. The status filter keeps the
// read on the status index.
func (d *Datastore) activeTurnJobsInChat(ctx context.Context, userID, chatID uuid.UUID, beforeReply bool) ([]*ent.Job, error) {
	where := []predicate.Job{job.JobTypeIn(turnJobTypes...), ownedByUser(userID)}
	order := []job.OrderOption{job.ByCreatedAt(sql.OrderDesc()), job.ByID(sql.OrderDesc())}
	if beforeReply {
		where = append(where, job.StatusIn(job.StatusPending, job.StatusProcessing),
			job.UpdatedAtGTE(time.Now().Add(-TurnJobStaleAfter)))
		order = []job.OrderOption{job.ByCreatedAt(), job.ByID()}
	} else {
		where = append(where, job.StatusIn(job.StatusInferenceComplete, job.StatusExpressionComplete, job.StatusCompactionComplete))
	}
	candidates, err := d.dbClient.Job.Query().
		Where(where...).
		Order(order...).
		Limit(turnJobScanLimit).
		WithOwner().
		All(ctx)
	if err != nil || len(candidates) == 0 {
		return nil, err
	}
	return d.turnJobsInChat(ctx, userID, chatID, candidates)
}

// ListActiveChatJobIDsForChat returns the ids of every non-terminal turn job in chatID (chat_message
// and agent_job_run, see turnJobTypes), newest first. Stop uses it to clear a whole thread,
// including jobs left non-terminal by a worker that died (a restart) or that run on another API
// instance.
func (d *Datastore) ListActiveChatJobIDsForChat(ctx context.Context, userID, chatID uuid.UUID) ([]uuid.UUID, error) {
	candidates, err := d.dbClient.Job.Query().
		Where(
			job.HasOwnerWith(user.ID(userID)),
			job.JobTypeIn(turnJobTypes...),
			job.StatusNotIn(job.StatusComplete, job.StatusCancelled, job.StatusFailed),
		).
		Order(job.ByCreatedAt(sql.OrderDesc())).
		Limit(turnJobScanLimit).
		All(ctx)
	if err != nil || len(candidates) == 0 {
		return nil, err
	}
	jobs, err := d.turnJobsInChat(ctx, userID, chatID, candidates)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(jobs))
	for _, j := range jobs {
		ids = append(ids, j.ID)
	}
	return ids, nil
}

// Turn jobs are the jobs that run a chat turn: chat_message (Reference = the user message id) and
// agent_job_run (Reference = the chat id for webhook background and scheduled runs, or the user
// message id for the sync path).
var turnJobTypes = []string{"chat_message", "agent_job_run"}

// turnJobScanLimit bounds how many of a user's turn jobs one turn-job query inspects.
const turnJobScanLimit = 100

// TurnJobStaleAfter is how long a pending or processing turn job may go without a write before
// its worker is taken as dead: four missed heartbeats (every live turn heartbeats its job row,
// queued or running). The chat turn gate stops waiting on such a job, and FindActiveTurnJobForChat
// skips it.
const TurnJobStaleAfter = 2 * time.Minute

// ownedByUser filters jobs on the owner foreign key column directly, rather than through the
// users-table subquery HasOwnerWith builds.
func ownedByUser(userID uuid.UUID) predicate.Job {
	return predicate.Job(func(s *sql.Selector) {
		s.Where(sql.EQ(s.C(job.OwnerColumn), userID))
	})
}

// ListPendingTurnJobsForChat returns the turn jobs in chatID that have not reached
// inference_complete yet (pending or processing), oldest first (created_at, then id), leaving out
// excludeJobID. These are the turns a new turn in the chat queues behind (the agent's turn gate
// polls this; it reads only and takes no lock). The status filter keeps the read on the status
// index, since few jobs are ever pending or processing, and in the common case (no other live
// turn for the user) it is a single query. Only the fields the gate needs are populated:
// ID, UserID, JobType, Reference, Status, CreatedAt and UpdatedAt.
func (d *Datastore) ListPendingTurnJobsForChat(ctx context.Context, userID, chatID, excludeJobID uuid.UUID) ([]*models.Job, error) {
	jobs, err := d.dbClient.Job.Query().
		Where(
			job.StatusIn(job.StatusPending, job.StatusProcessing),
			job.JobTypeIn(turnJobTypes...),
			ownedByUser(userID),
			job.IDNEQ(excludeJobID),
		).
		Order(job.ByCreatedAt(), job.ByID()).
		Limit(turnJobScanLimit).
		Select(job.FieldID, job.FieldCreatedAt, job.FieldUpdatedAt, job.FieldJobType, job.FieldReference, job.FieldStatus).
		All(ctx)
	if err != nil || len(jobs) == 0 {
		return nil, err
	}
	inChat, err := d.turnJobsInChat(ctx, userID, chatID, jobs)
	if err != nil {
		return nil, err
	}
	out := make([]*models.Job, 0, len(inChat))
	for _, j := range inChat {
		out = append(out, &models.Job{
			ID:        j.ID,
			UserID:    userID,
			JobType:   j.JobType,
			Reference: j.Reference,
			Status:    models.JobStatus(j.Status),
			CreatedAt: j.CreatedAt,
			UpdatedAt: j.UpdatedAt,
		})
	}
	return out, nil
}

// turnJobsInChat keeps the jobs (of userID) whose turn is in chatID, preserving their order: a
// Reference equal to the chat id, or naming a user message in the chat. The message lookup runs
// only when some job is keyed by a message.
func (d *Datastore) turnJobsInChat(ctx context.Context, userID, chatID uuid.UUID, jobs []*ent.Job) ([]*ent.Job, error) {
	chatRef := chatID.String()
	var msgRefs []uuid.UUID
	for _, j := range jobs {
		if j.Reference == chatRef {
			continue
		}
		if id, perr := uuid.Parse(j.Reference); perr == nil {
			msgRefs = append(msgRefs, id)
		}
	}
	inChat := make(map[string]struct{})
	if len(msgRefs) > 0 {
		ids, err := d.dbClient.ChatMessage.Query().
			Where(
				entchatmessage.IDIn(msgRefs...),
				entchatmessage.HasChatWith(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))),
			).
			IDs(ctx)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			inChat[id.String()] = struct{}{}
		}
	}
	out := make([]*ent.Job, 0, len(jobs))
	for _, j := range jobs {
		if _, ok := inChat[j.Reference]; ok || j.Reference == chatRef {
			out = append(out, j)
		}
	}
	return out, nil
}

// TouchJob refreshes a job's updated_at: the heartbeat a live turn sends so the turn gate on any
// instance can tell it from one whose worker died. A job of another user updates zero rows.
func (d *Datastore) TouchJob(ctx context.Context, userID, id uuid.UUID) error {
	_, err := d.dbClient.Job.Update().
		Where(job.ID(id), ownedByUser(userID)).
		SetUpdatedAt(time.Now()).
		Save(ctx)
	return err
}

// ChatIDForChatJob resolves the chat a chat_message job belongs to, via its Reference (the user
// message id). Returns ErrJobNotFound when the job is not the user's or is not a chat job.
func (d *Datastore) ChatIDForChatJob(ctx context.Context, userID, jobID uuid.UUID) (uuid.UUID, error) {
	j, err := d.dbClient.Job.Query().
		Where(job.ID(jobID), job.HasOwnerWith(user.ID(userID)), job.JobTypeIn(turnJobTypes...)).
		Only(ctx)
	if ent.IsNotFound(err) {
		return uuid.Nil, ErrJobNotFound
	}
	if err != nil {
		return uuid.Nil, err
	}
	// An agent_job_run job may be keyed by its chat directly.
	if refID, perr := uuid.Parse(j.Reference); perr == nil && j.JobType == "agent_job_run" {
		owned, cerr := d.dbClient.Chat.Query().
			Where(entchat.ID(refID), entchat.HasOwnerWith(user.ID(userID))).
			Exist(ctx)
		if cerr != nil {
			return uuid.Nil, cerr
		}
		if owned {
			return refID, nil
		}
	}
	msgID, err := uuid.Parse(j.Reference)
	if err != nil {
		return uuid.Nil, ErrJobNotFound
	}
	chatID, err := d.dbClient.ChatMessage.Query().
		Where(entchatmessage.ID(msgID), entchatmessage.HasChatWith(entchat.HasOwnerWith(user.ID(userID)))).
		QueryChat().
		OnlyID(ctx)
	if ent.IsNotFound(err) {
		return uuid.Nil, ErrJobNotFound
	}
	return chatID, err
}

// MarkChatJobCancelled moves a non-terminal turn job straight to cancelled, for a job with no
// worker in this process to cancel it: either it runs on another API instance, whose worker sees
// the status via JobStatus and stops, or its worker died (a restart left it orphaned).
//
// The draft stays on the job, so the worker can save what it streamed as a partial reply as it
// winds down (the idempotent path of finalizeChatJobWithPartial). Nobody will do that for a job not
// written for TurnJobStaleAfter, so its streamed text is dropped with the status change. Reports
// whether the job was changed; an already-terminal job is left alone.
func (d *Datastore) MarkChatJobCancelled(ctx context.Context, userID, jobID uuid.UUID) (bool, error) {
	cancelWhere := func(where ...predicate.Job) *ent.JobUpdate {
		return d.dbClient.Job.Update().
			Where(
				job.ID(jobID),
				job.HasOwnerWith(user.ID(userID)),
				job.JobTypeIn(turnJobTypes...),
				job.StatusNotIn(job.StatusComplete, job.StatusCancelled, job.StatusFailed),
			).
			Where(where...).
			SetStatus(job.StatusCancelled)
	}
	n, err := cancelWhere(job.UpdatedAtLT(time.Now().Add(-TurnJobStaleAfter))).
		SetDraftDeltas([]string{}).
		SetDraftReasoning([]string{}).
		Save(ctx)
	if err == nil && n == 0 {
		n, err = cancelWhere().Save(ctx)
	}
	if err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", "job status"), zap.Error(err))
		return false, err
	}
	if n > 0 && d.metrics != nil {
		// The bulk update doesn't return the row; this rare path (a cancel with no local
		// worker) can afford one extra read for the job's type and age.
		if row, qerr := d.dbClient.Job.Query().Where(job.ID(jobID)).Select(job.FieldJobType, job.FieldCreatedAt).Only(ctx); qerr == nil {
			d.recordJobStatusChange(ctx, row.JobType, row.CreatedAt, "", job.StatusCancelled)
		}
	}
	return n > 0, nil
}

// StartTurnJob marks a turn job processing, unless it has already ended, and reports whether it did.
// A follow-up can be taken in by the running turn (ClaimSteerMessages), or stopped, before its own
// worker starts; an unconditional write would undo that and answer the message a second time.
func (d *Datastore) StartTurnJob(ctx context.Context, userID, jobID uuid.UUID) (bool, error) {
	n, err := d.dbClient.Job.Update().
		Where(
			job.ID(jobID),
			job.HasOwnerWith(user.ID(userID)),
			job.StatusNotIn(job.StatusComplete, job.StatusCancelled, job.StatusFailed),
		).
		SetStatus(job.StatusProcessing).
		Save(ctx)
	if err != nil {
		return false, err
	}
	if n == 0 {
		_, err := d.JobStatus(ctx, userID, jobID) // ErrJobNotFound when there is no such job
		return false, err
	}
	if d.metrics != nil {
		if row, qerr := d.dbClient.Job.Query().Where(job.ID(jobID)).Select(job.FieldJobType, job.FieldCreatedAt).Only(ctx); qerr == nil {
			d.recordJobStatusChange(ctx, row.JobType, row.CreatedAt, "", job.StatusProcessing)
		}
	}
	return true, nil
}

// FinishTurnJobIfActive makes a turn job that its worker left non-terminal terminal, deciding from
// the row, not the worker's copy: complete when it produced its reply (replied, a result_id on the
// row, or a status past inference_complete), failed with failMsg otherwise. Each write is
// conditional on the job still being non-terminal, so a status another instance wrote meanwhile
// (Stop, the reaper) is never overwritten. Returns the status written, or "" when the job was
// already terminal.
func (d *Datastore) FinishTurnJobIfActive(ctx context.Context, userID, jobID uuid.UUID, replied bool, failMsg string) (models.JobStatus, error) {
	active := []predicate.Job{
		job.ID(jobID),
		job.HasOwnerWith(user.ID(userID)),
		job.StatusNotIn(job.StatusComplete, job.StatusCancelled, job.StatusFailed),
	}
	completeWhere := active
	if !replied {
		completeWhere = append(append([]predicate.Job{}, active...), job.Or(
			job.ResultIDNotNil(),
			job.StatusIn(job.StatusInferenceComplete, job.StatusExpressionComplete, job.StatusCompactionComplete),
		))
	}
	write := func(where []predicate.Job, status job.Status, errorMsg string) (bool, error) {
		upd := d.dbClient.Job.Update().Where(where...).SetStatus(status)
		if errorMsg != "" {
			upd.SetError(errorMsg)
		} else {
			upd.ClearError()
		}
		n, err := upd.Save(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("update.failed", "Entity", "job status"), zap.Error(err))
			return false, err
		}
		if n > 0 && d.metrics != nil {
			if row, qerr := d.dbClient.Job.Query().Where(job.ID(jobID)).Select(job.FieldJobType, job.FieldCreatedAt).Only(ctx); qerr == nil {
				d.recordJobStatusChange(ctx, row.JobType, row.CreatedAt, "", status)
			}
		}
		return n > 0, nil
	}
	if ok, err := write(completeWhere, job.StatusComplete, ""); err != nil {
		return "", err
	} else if ok {
		return models.JobStatusComplete, nil
	}
	if ok, err := write(active, job.StatusFailed, failMsg); err != nil || !ok {
		return "", err
	}
	return models.JobStatusFailed, nil
}

// JobStatus returns just a job's status: a cheap single-column read for a running worker that
// polls for a cancel requested on another API instance.
func (d *Datastore) JobStatus(ctx context.Context, userID, jobID uuid.UUID) (models.JobStatus, error) {
	st, err := d.dbClient.Job.Query().
		Where(job.ID(jobID), job.HasOwnerWith(user.ID(userID))).
		Select(job.FieldStatus).
		String(ctx)
	if ent.IsNotFound(err) {
		return "", ErrJobNotFound
	}
	if err != nil {
		return "", err
	}
	return models.JobStatus(st), nil
}

// FindActivePersonalityGenerationJob returns the newest running personality_generation
// job for the given flow and user, if any.
func (d *Datastore) FindActivePersonalityGenerationJob(ctx context.Context, userID, flowID uuid.UUID) (*models.Job, error) {
	ref := flowID.String()
	j, err := d.dbClient.Job.Query().
		Where(
			job.HasOwnerWith(user.ID(userID)),
			job.JobTypeEQ("personality_generation"),
			job.ReferenceEQ(ref),
			livePersonalityJob(),
		).
		Order(job.ByCreatedAt(sql.OrderDesc())).
		WithOwner().
		// First, not Only: more than one running job must not turn the lookup into an error.
		First(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return toJobModel(j), nil
}

// SetJobErrorCode records a stable code for a job's failure, alongside the error
// text already recorded by UpdateJobStatus. An empty code clears it.
func (d *Datastore) SetJobErrorCode(ctx context.Context, userID, jobID uuid.UUID, code string) error {
	upd := d.dbClient.Job.Update().Where(job.ID(jobID), job.HasOwnerWith(user.ID(userID)))
	if code == "" {
		upd.ClearErrorCode()
	} else {
		upd.SetErrorCode(code)
	}
	n, err := upd.Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrJobNotFound
	}
	return nil
}
