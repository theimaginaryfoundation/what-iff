package datastore

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/agentjob"
	entmodel "github.com/theimaginaryfoundation/what-iff/ent/model"
	"github.com/theimaginaryfoundation/what-iff/ent/personality"
	"github.com/theimaginaryfoundation/what-iff/ent/predicate"
	entritual "github.com/theimaginaryfoundation/what-iff/ent/ritual"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/agentjobs/params"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

func normalizeAgentJobDatastoreUnexpectedError(err error) error {
	if err == nil {
		return nil
	}

	// Never leak raw Ent/DB errors past the datastore boundary.
	// We still log the original error at the call site for observability.
	return ErrInternalDatastore
}

// agentJobStorageError logs a database error under message and returns the one callers get instead.
func (d *Datastore) agentJobStorageError(message string, err error) error {
	d.logger.Error(message, zap.Error(err))
	return normalizeAgentJobDatastoreUnexpectedError(err)
}

// inAgentJobTx is inTx for the job methods. fn returns errors that are fit for the caller (a sentinel,
// or what agentJobStorageError made of a database error); a transaction that would not start or
// commit is turned into one of those here.
func (d *Datastore) inAgentJobTx(ctx context.Context, fn func(tx *ent.Tx) error) error {
	var fnErr error
	err := d.inTx(ctx, func(tx *ent.Tx) error {
		fnErr = fn(tx)
		return fnErr
	})
	if fnErr != nil {
		return fnErr
	}
	return normalizeAgentJobDatastoreUnexpectedError(err)
}

// writeAgentJob is inAgentJobTx for a write that ends with the job as it then stands.
func (d *Datastore) writeAgentJob(ctx context.Context, write func(tx *ent.Tx) (*models.AgentJob, error)) (*models.AgentJob, error) {
	var saved *models.AgentJob
	err := d.inAgentJobTx(ctx, func(tx *ent.Tx) (err error) {
		saved, err = write(tx)
		return err
	})
	if err != nil {
		return nil, err
	}
	return saved, nil
}

func toAgentJobModel(e *ent.AgentJob) *models.AgentJob {
	if e == nil {
		return nil
	}

	userID := uuid.Nil
	if e.Edges.Owner != nil {
		userID = e.Edges.Owner.ID
	}

	var chatID *uuid.UUID
	if e.Edges.Chat != nil {
		id := e.Edges.Chat.ID
		chatID = &id
	}
	personalityID := e.PersonalityID
	modelID := e.ModelID

	title := e.Title
	schedule := e.Schedule
	runAt := e.RunAt
	nextRunAt := e.NextRunAt
	lastRunAt := e.LastRunAt

	lastError := ""
	if e.LastError != nil {
		lastError = *e.LastError
	}

	var rituals []*models.Ritual
	if len(e.Edges.Rituals) > 0 {
		rituals = make([]*models.Ritual, len(e.Edges.Rituals))
		for i, r := range e.Edges.Rituals {
			rituals[i] = toRitualModel(r)
		}
	}

	// A job that follows its owner runs in the owner's last-reported timezone once one is known.
	effectiveTZ := e.Timezone
	if e.FollowUserTimezone && e.Edges.Owner != nil {
		if tz := strings.TrimSpace(e.Edges.Owner.CurrentTimezone); tz != "" {
			effectiveTZ = tz
		}
	}

	parameters := e.Parameters
	if parameters == nil {
		parameters = []modeltypes.JobParameter{}
	}
	values := e.ParameterValues
	if values == nil {
		values = modeltypes.JobParameterValues{}
	}
	missing := params.Missing(parameters, values)
	if missing == nil {
		missing = []string{}
	}

	return &models.AgentJob{
		ID:                    e.ID,
		UserID:                userID,
		ChatID:                chatID,
		PersonalityID:         personalityID,
		ModelID:               modelID,
		Title:                 title,
		Prompt:                e.Prompt,
		ScheduleInput:         e.ScheduleInput,
		ScheduleType:          models.AgentJobScheduleType(e.ScheduleType),
		Schedule:              schedule,
		RunAt:                 runAt,
		Timezone:              e.Timezone,
		FollowUserTimezone:    e.FollowUserTimezone,
		EffectiveTimezone:     effectiveTZ,
		LastRunTimezone:       e.LastRunTimezone,
		Status:                models.AgentJobStatus(e.Status),
		NextRunAt:             nextRunAt,
		LastRunAt:             lastRunAt,
		LastError:             lastError,
		RunCount:              e.RunCount,
		RepeatIntervalMinutes: e.RepeatIntervalMinutes,
		RepeatMaxRuns:         e.RepeatMaxRuns,
		RepeatRunCount:        e.RepeatRunCount,
		Parameters:            parameters,
		ParameterValues:       values,
		MissingParameters:     missing,
		Rituals:               rituals,
		TurnSettingValues:     turnSettingsFromEnt(e.ReasoningEffort, e.AgentLoop),
		CreatedAt:             e.CreatedAt,
		UpdatedAt:             e.UpdatedAt,
	}
}

// isOwnedAgentJob matches the job when it is the user's.
func isOwnedAgentJob(userID, id uuid.UUID) predicate.AgentJob {
	return agentjob.And(agentjob.ID(id), agentjob.HasOwnerWith(user.ID(userID)))
}

// ownedAgentJobTx reads one of the user's jobs without its edges, to decide what a write may do.
func (d *Datastore) ownedAgentJobTx(ctx context.Context, tx *ent.Tx, userID, id uuid.UUID) (*ent.AgentJob, error) {
	entJob, err := tx.AgentJob.Query().Where(isOwnedAgentJob(userID, id)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrAgentJobNotFound
	}
	if err != nil {
		return nil, d.agentJobStorageError(i18n.T1("query.failed", "Entity", "agent job"), err)
	}
	return entJob, nil
}

// loadAgentJobTx reads a job back after a write, with every edge toAgentJobModel maps. A model
// returned without one of them reads as a job that has none (no thread, no skills).
func loadAgentJobTx(ctx context.Context, tx *ent.Tx, id uuid.UUID) (*ent.AgentJob, error) {
	return tx.AgentJob.Query().
		Where(agentjob.ID(id)).
		WithOwner().
		WithChat().
		WithRituals().
		Only(ctx)
}

// savedAgentJobTx is the job a write ends with: the stored row and its edges, as the caller gets it.
func (d *Datastore) savedAgentJobTx(ctx context.Context, tx *ent.Tx, id uuid.UUID) (*models.AgentJob, error) {
	entJob, err := loadAgentJobTx(ctx, tx, id)
	if err != nil {
		return nil, d.agentJobStorageError(i18n.T("agentjob.relationships_load_failed"), err)
	}
	return toAgentJobModel(entJob), nil
}

// CreateAgentJob creates a new AgentJob for a user.
func (d *Datastore) CreateAgentJob(ctx context.Context, userID uuid.UUID, jobModel models.AgentJob) (*models.AgentJob, error) {
	return d.writeAgentJob(ctx, func(tx *ent.Tx) (*models.AgentJob, error) {
		userExists, err := tx.User.Query().Where(user.ID(userID)).Exist(ctx)
		if err != nil {
			return nil, d.agentJobStorageError(i18n.T1("query.failed", "Entity", "user"), err)
		}
		if !userExists {
			return nil, ErrUnauthorized
		}

		defs, values, err := params.Prepare(jobModel.Prompt, jobModel.Parameters, jobModel.ParameterValues)
		if err != nil {
			return nil, err
		}
		jobModel.Parameters, jobModel.ParameterValues = defs, values
		jobModel.Status = params.StatusAfterSave(jobModel.Status, len(params.Missing(defs, values)) > 0)

		if jobModel.ChatID != nil {
			if err := d.checkAgentJobChatTx(ctx, tx, userID, *jobModel.ChatID); err != nil {
				return nil, err
			}
		}
		if err := d.checkAgentJobOverridesTx(ctx, tx, userID, models.SetAgentJobOverridesPatch{
			UpdatePersonality: jobModel.PersonalityID != nil,
			PersonalityID:     jobModel.PersonalityID,
			UpdateModel:       jobModel.ModelID != nil,
			ModelID:           jobModel.ModelID,
		}); err != nil {
			return nil, err
		}

		entJob, err := newAgentJobCreate(tx, userID, jobModel).Save(ctx)
		if err != nil {
			return nil, d.agentJobStorageError(i18n.T1("create.failed", "Entity", "agent job"), err)
		}
		return d.savedAgentJobTx(ctx, tx, entJob.ID)
	})
}

// newAgentJobCreate sets every column a new job starts with from jobModel.
func newAgentJobCreate(tx *ent.Tx, userID uuid.UUID, jobModel models.AgentJob) *ent.AgentJobCreate {
	create := tx.AgentJob.Create().
		SetOwnerID(userID).
		SetNillableChatID(jobModel.ChatID).
		SetNillablePersonalityID(jobModel.PersonalityID).
		SetNillableModelID(jobModel.ModelID).
		SetNillableTitle(jobModel.Title).
		SetPrompt(jobModel.Prompt).
		SetParameters(jobModel.Parameters).
		SetParameterValues(jobModel.ParameterValues).
		SetScheduleInput(jobModel.ScheduleInput).
		SetScheduleType(agentjob.ScheduleType(jobModel.ScheduleType)).
		SetNillableSchedule(jobModel.Schedule).
		SetNillableRunAt(jobModel.RunAt).
		SetNillableNextRunAt(jobModel.NextRunAt).
		SetNillableLastRunAt(jobModel.LastRunAt).
		SetTimezone(jobModel.Timezone).
		SetFollowUserTimezone(jobModel.FollowUserTimezone).
		SetStatus(agentjob.Status(jobModel.Status)).
		SetRunCount(jobModel.RunCount).
		SetNillableRepeatIntervalMinutes(jobModel.RepeatIntervalMinutes).
		SetNillableRepeatMaxRuns(jobModel.RepeatMaxRuns).
		SetNillableReasoningEffort(entEffort[agentjob.ReasoningEffort](jobModel.ReasoningEffort)).
		SetNillableAgentLoop(entLoop[agentjob.AgentLoop](jobModel.AgentLoop))
	if strings.TrimSpace(jobModel.LastError) != "" {
		create.SetLastError(jobModel.LastError)
	}
	return create
}

// ListAgentJobs returns a paginated list of AgentJobs filtered by the provided criteria.
func (d *Datastore) ListAgentJobs(ctx context.Context, userID uuid.UUID, pageNum, pageSize int, filters models.AgentJobFilters) (*models.PaginatedResponse, error) {
	query := d.dbClient.AgentJob.Query().
		Where(agentjob.HasOwnerWith(user.ID(userID))).
		WithOwner().
		WithChat()

	if len(filters.Statuses) > 0 {
		statuses := make([]agentjob.Status, len(filters.Statuses))
		for i, s := range filters.Statuses {
			statuses[i] = agentjob.Status(s)
		}
		query = query.Where(agentjob.StatusIn(statuses...))
	}
	if filters.ScheduleType != nil {
		query = query.Where(agentjob.ScheduleTypeEQ(agentjob.ScheduleType(*filters.ScheduleType)))
	}
	if filters.Query != nil && strings.TrimSpace(*filters.Query) != "" {
		q := strings.TrimSpace(*filters.Query)
		query = query.Where(
			agentjob.Or(
				agentjob.PromptContainsFold(q),
				agentjob.ScheduleInputContainsFold(q),
				agentjob.TitleContainsFold(q),
			),
		)
	}

	totalCount, err := query.Count(ctx)
	if err != nil {
		return nil, d.agentJobStorageError(i18n.T1("count.failed", "Entity", "agent jobs"), err)
	}

	if pageNum < 1 {
		pageNum = 1
	}
	if pageSize < 1 {
		pageSize = 10
	}
	offset := (pageNum - 1) * pageSize

	entJobs, err := query.
		Offset(offset).
		Limit(pageSize).
		Order(ent.Desc(agentjob.FieldCreatedAt)).
		All(ctx)
	if err != nil {
		return nil, d.agentJobStorageError(i18n.T1("query.failed", "Entity", "agent job"), err)
	}

	results := make([]any, len(entJobs))
	for i, e := range entJobs {
		results[i] = toAgentJobModel(e)
	}

	return &models.PaginatedResponse{
		Results:    results,
		TotalCount: totalCount,
		Page:       pageNum,
	}, nil
}

// GetAgentJob retrieves a single AgentJob by ID.
func (d *Datastore) GetAgentJob(ctx context.Context, userID, id uuid.UUID) (*models.AgentJob, error) {
	entJob, err := d.dbClient.AgentJob.Query().
		Where(isOwnedAgentJob(userID, id)).
		WithOwner().
		WithChat().
		WithRituals().
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrAgentJobNotFound
	}
	if err != nil {
		return nil, d.agentJobStorageError(i18n.T1("query.failed", "Entity", "agent job"), err)
	}
	return toAgentJobModel(entJob), nil
}

// shouldReactivateAgentJobAfterScheduleSave returns true when a terminal job is given a new
// schedule that still has an upcoming run, so the scheduler (which only tracks active jobs)
// should pick it up again.
func shouldReactivateAgentJobAfterScheduleSave(prev agentjob.Status, nextRunAt *time.Time) bool {
	if nextRunAt == nil {
		return false
	}
	switch prev {
	case agentjob.StatusComplete, agentjob.StatusFailed:
		return true
	default:
		return false
	}
}

// UpdateAgentJobSchedule updates schedule-related fields for an AgentJob.
//
// A repeat schedule saved over a repeat series that is under way keeps the runs it has done (ADR
// 0x060): the new number of runs must be more than that (ErrAgentJobRepeatRunsDone otherwise).
// Any other save starts a new series: over a finished series, or over a job that wasn't a repeat
// job. A schedule that isn't a repeat clears the repeat fields.
func (d *Datastore) UpdateAgentJobSchedule(ctx context.Context, userID, id uuid.UUID, sched models.AgentJobScheduleUpdate) (*models.AgentJob, error) {
	return d.updateAgentJob(ctx, userID, id, i18n.T1("update.failed", "Entity", "agent job schedule"), func(tx *ent.Tx, update *ent.AgentJobUpdate) error {
		existing, err := d.ownedAgentJobTx(ctx, tx, userID, id)
		if err != nil {
			return err
		}
		setAgentJobSchedule(update, sched)
		if err := setAgentJobRepeat(update, existing, sched); err != nil {
			return err
		}
		if shouldReactivateAgentJobAfterScheduleSave(existing.Status, sched.NextRunAt) {
			// A job missing a parameter value waits for it instead (ADR 0x044).
			status := params.StatusAfterSave(models.AgentJobStatusActive, len(params.Missing(existing.Parameters, existing.ParameterValues)) > 0)
			update.SetStatus(agentjob.Status(status)).ClearLastError()
		}
		return nil
	})
}

// setAgentJobSchedule writes when a job runs. A column gets either a set or a clear, never both in
// one UPDATE: Postgres rejects multiple assignments to the same column.
func setAgentJobSchedule(update *ent.AgentJobUpdate, sched models.AgentJobScheduleUpdate) {
	update.SetScheduleInput(sched.ScheduleInput).
		SetScheduleType(agentjob.ScheduleType(sched.ScheduleType)).
		SetTimezone(sched.Timezone)
	if sched.Schedule == nil || strings.TrimSpace(*sched.Schedule) == "" {
		update.ClearSchedule()
	} else {
		update.SetSchedule(strings.TrimSpace(*sched.Schedule))
	}
	if sched.RunAt == nil {
		update.ClearRunAt()
	} else {
		update.SetRunAt(*sched.RunAt)
	}
	if sched.NextRunAt == nil {
		update.ClearNextRunAt()
	} else {
		update.SetNextRunAt(*sched.NextRunAt)
	}
}

// setAgentJobRepeat writes the repeat series the new schedule leaves the job in (ADR 0x060).
func setAgentJobRepeat(update *ent.AgentJobUpdate, existing *ent.AgentJob, sched models.AgentJobScheduleUpdate) error {
	if sched.ScheduleType != models.AgentJobScheduleTypeRepeat {
		update.ClearRepeatIntervalMinutes().ClearRepeatMaxRuns().SetRepeatRunCount(0)
		return nil
	}
	if sched.RepeatIntervalMinutes == nil || sched.RepeatMaxRuns == nil {
		return ErrInvalidAgentSchedule
	}
	done, err := repeatRunsKept(existing, sched)
	if err != nil {
		return err
	}
	update.SetRepeatIntervalMinutes(*sched.RepeatIntervalMinutes).
		SetRepeatMaxRuns(*sched.RepeatMaxRuns).
		SetRepeatRunCount(done)
	return nil
}

// repeatSeriesUnderWay reports whether a job is a repeat job whose series has not finished, so a
// new repeat schedule continues it.
func repeatSeriesUnderWay(e *ent.AgentJob) bool {
	return e.ScheduleType == agentjob.ScheduleTypeRepeat && e.Status != agentjob.StatusComplete && e.Status != agentjob.StatusFailed
}

// repeatRunsKept is how many runs of the job's series a new repeat schedule keeps, or a
// *RepeatRunsDoneError when the schedule asks for no more than those.
func repeatRunsKept(e *ent.AgentJob, sched models.AgentJobScheduleUpdate) (int, error) {
	done := 0
	if repeatSeriesUnderWay(e) {
		done = e.RepeatRunCount
	}
	if sched.RepeatMaxRuns != nil && *sched.RepeatMaxRuns <= done {
		return 0, &RepeatRunsDoneError{Done: done}
	}
	return done, nil
}

// CheckAgentJobUpdate reports why the datastore would refuse part of a job update, and writes
// nothing. An update is stored one field at a time, so a caller checks the whole of it first. It
// returns the errors the writes themselves return: ErrAgentJobNotFound, ErrChatNotFound,
// ErrInvalidRequestBody, ErrExperimentalModelNotAllowed or a *RepeatRunsDoneError.
func (d *Datastore) CheckAgentJobUpdate(ctx context.Context, userID, id uuid.UUID, check models.AgentJobUpdateCheck) error {
	return d.inAgentJobTx(ctx, func(tx *ent.Tx) error {
		return d.checkAgentJobUpdateTx(ctx, tx, userID, id, check)
	})
}

func (d *Datastore) checkAgentJobUpdateTx(ctx context.Context, tx *ent.Tx, userID, id uuid.UUID, check models.AgentJobUpdateCheck) error {
	existing, err := d.ownedAgentJobTx(ctx, tx, userID, id)
	if err != nil {
		return err
	}
	if check.ChatID != nil {
		if err := d.checkAgentJobChatTx(ctx, tx, userID, *check.ChatID); err != nil {
			return err
		}
	}
	if err := d.checkAgentJobOverridesTx(ctx, tx, userID, check.Overrides); err != nil {
		return err
	}
	if check.Schedule != nil && check.Schedule.ScheduleType == models.AgentJobScheduleTypeRepeat {
		if _, err := repeatRunsKept(existing, *check.Schedule); err != nil {
			return err
		}
	}
	return nil
}

// UpdateAgentJobStatus updates the status of an AgentJob. A job that still needs a parameter value
// cannot be made active (ErrAgentJobNeedsValues).
func (d *Datastore) UpdateAgentJobStatus(ctx context.Context, userID, id uuid.UUID, status models.AgentJobStatus, lastError string) (*models.AgentJob, error) {
	return d.updateAgentJob(ctx, userID, id, i18n.T1("update.failed", "Entity", "agent job status"), func(tx *ent.Tx, update *ent.AgentJobUpdate) error {
		if status == models.AgentJobStatusActive {
			existing, err := d.ownedAgentJobTx(ctx, tx, userID, id)
			if err != nil {
				return err
			}
			if missing := params.Missing(existing.Parameters, existing.ParameterValues); len(missing) > 0 {
				return fmt.Errorf("%w: %w", ErrAgentJobNeedsValues, &params.MissingError{Names: missing})
			}
		}
		update.SetStatus(agentjob.Status(status))
		setAgentJobLastError(update, lastError)
		return nil
	})
}

// setAgentJobLastError stores what the jobs page shows as the job's last error; blank clears it.
func setAgentJobLastError(update *ent.AgentJobUpdate, lastError string) {
	if strings.TrimSpace(lastError) == "" {
		update.ClearLastError()
	} else {
		update.SetLastError(lastError)
	}
}

// UpdateAgentJobTitle updates the title of an AgentJob (or clears it when empty/nil).
func (d *Datastore) UpdateAgentJobTitle(ctx context.Context, userID, id uuid.UUID, title *string) (*models.AgentJob, error) {
	return d.updateAgentJob(ctx, userID, id, i18n.T1("update.failed", "Entity", "agent job title"), func(_ *ent.Tx, update *ent.AgentJobUpdate) error {
		if title == nil || strings.TrimSpace(*title) == "" {
			update.ClearTitle()
		} else {
			update.SetTitle(strings.TrimSpace(*title))
		}
		return nil
	})
}

// SetAgentJobFollowUserTimezone sets whether the job's recurring schedule follows the owner's
// current timezone.
func (d *Datastore) SetAgentJobFollowUserTimezone(ctx context.Context, userID, id uuid.UUID, follow bool) (*models.AgentJob, error) {
	return d.updateAgentJob(ctx, userID, id, i18n.T1("update.failed", "Entity", "agent job follow_user_timezone"), func(_ *ent.Tx, update *ent.AgentJobUpdate) error {
		update.SetFollowUserTimezone(follow)
		return nil
	})
}

// SetAgentJobNextRunAt stores the scheduler's preview of the job's next run (nil clears it).
func (d *Datastore) SetAgentJobNextRunAt(ctx context.Context, userID, id uuid.UUID, nextRunAt *time.Time) (*models.AgentJob, error) {
	return d.updateAgentJob(ctx, userID, id, i18n.T1("update.failed", "Entity", "agent job next_run_at"), func(_ *ent.Tx, update *ent.AgentJobUpdate) error {
		if nextRunAt == nil {
			update.ClearNextRunAt()
		} else {
			update.SetNextRunAt(*nextRunAt)
		}
		return nil
	})
}

// updateAgentJob changes one of the user's jobs in a transaction and returns the job as it then
// stands. set fills in the update, after any check that has to read first; an error from it stops the
// write and is returned as is. failure is what a failed update is logged as.
func (d *Datastore) updateAgentJob(ctx context.Context, userID, id uuid.UUID, failure string, set func(tx *ent.Tx, update *ent.AgentJobUpdate) error) (*models.AgentJob, error) {
	return d.writeAgentJob(ctx, func(tx *ent.Tx) (*models.AgentJob, error) {
		update := tx.AgentJob.Update().Where(isOwnedAgentJob(userID, id))
		if err := set(tx, update); err != nil {
			return nil, err
		}
		affected, err := update.Save(ctx)
		if err != nil {
			return nil, d.agentJobStorageError(failure, err)
		}
		if affected == 0 {
			return nil, ErrAgentJobNotFound
		}
		return d.savedAgentJobTx(ctx, tx, id)
	})
}

// UpdateAgentJobParameters updates a job's prompt, parameter definitions and parameter values
// together (ADR 0x044), since each is only valid against the others. Nil fields keep their stored
// value. The result is checked with params.Prepare (a *params.ValidationError is returned as is)
// and the job's status follows params.StatusAfterSave.
func (d *Datastore) UpdateAgentJobParameters(ctx context.Context, userID, id uuid.UUID, patch models.AgentJobParametersPatch) (*models.AgentJob, error) {
	return d.updateAgentJob(ctx, userID, id, i18n.T1("update.failed", "Entity", "agent job parameters"), func(tx *ent.Tx, update *ent.AgentJobUpdate) error {
		existing, err := d.ownedAgentJobTx(ctx, tx, userID, id)
		if err != nil {
			return err
		}
		prompt, defs, values := existing.Prompt, existing.Parameters, existing.ParameterValues
		if patch.Prompt != nil {
			prompt = *patch.Prompt
		}
		if patch.Parameters != nil {
			defs = *patch.Parameters
		}
		if patch.ParameterValues != nil {
			values = *patch.ParameterValues
		}
		defs, values, err = params.Prepare(prompt, defs, values)
		if err != nil {
			return err
		}
		status := params.StatusAfterSave(models.AgentJobStatus(existing.Status), len(params.Missing(defs, values)) > 0)
		update.SetPrompt(prompt).
			SetParameters(defs).
			SetParameterValues(values).
			SetStatus(agentjob.Status(status))
		return nil
	})
}

// SetAgentJobChat sets (or clears) the associated chat for an AgentJob.
func (d *Datastore) SetAgentJobChat(ctx context.Context, userID, id uuid.UUID, chatID *uuid.UUID) (*models.AgentJob, error) {
	return d.updateAgentJob(ctx, userID, id, i18n.T("agentjob.set_chat_failed"), func(tx *ent.Tx, update *ent.AgentJobUpdate) error {
		if chatID == nil {
			update.ClearChat()
			return nil
		}
		if err := d.checkAgentJobChatTx(ctx, tx, userID, *chatID); err != nil {
			return err
		}
		update.SetChatID(*chatID)
		return nil
	})
}

// checkAgentJobChatTx returns ErrChatNotFound unless the chat is the user's.
func (d *Datastore) checkAgentJobChatTx(ctx context.Context, tx *ent.Tx, userID, chatID uuid.UUID) error {
	err := d.ensureUserOwnsChat(ctx, tx.Chat, userID, chatID)
	if err == nil || errors.Is(err, ErrChatNotFound) {
		return err
	}
	return normalizeAgentJobDatastoreUnexpectedError(err)
}

// checkAgentJobOverridesTx is validateAgentJobOverrideIDs with a database error logged and hidden.
func (d *Datastore) checkAgentJobOverridesTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, patch models.SetAgentJobOverridesPatch) error {
	err := validateAgentJobOverrideIDs(ctx, tx, userID, patch)
	if err == nil || errors.Is(err, ErrInvalidRequestBody) || errors.Is(err, ErrExperimentalModelNotAllowed) {
		return err
	}
	return d.agentJobStorageError("failed to validate agent job overrides", err)
}

// validateAgentJobOverrideIDs checks a job's personality and model against what its owner may use:
// ErrInvalidRequestBody for one they do not have, ErrExperimentalModelNotAllowed for a model their
// account has not enabled.
func validateAgentJobOverrideIDs(ctx context.Context, tx *ent.Tx, userID uuid.UUID, patch models.SetAgentJobOverridesPatch) error {
	if patch.UpdatePersonality && patch.PersonalityID != nil {
		ok, err := tx.Personality.Query().
			Where(
				personality.ID(*patch.PersonalityID),
				personality.HasUserWith(user.ID(userID)),
			).
			Exist(ctx)
		if err != nil {
			return err
		}
		if !ok {
			return ErrInvalidRequestBody
		}
	}
	if patch.UpdateModel && patch.ModelID != nil {
		ok, err := tx.Model.Query().
			Where(
				entmodel.ID(*patch.ModelID),
				entmodel.Deleted(false),
			).
			Exist(ctx)
		if err != nil {
			return err
		}
		if !ok {
			return ErrInvalidRequestBody
		}
		err = assertUserCanUseModelTx(ctx, tx, userID, *patch.ModelID)
		if errors.Is(err, ErrModelNotFound) {
			return ErrInvalidRequestBody
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// SetAgentJobOverrides changes the personality, model or turn settings a job runs with, only those
// patch names; a nil id goes back to the default.
func (d *Datastore) SetAgentJobOverrides(ctx context.Context, userID, id uuid.UUID, patch models.SetAgentJobOverridesPatch) (*models.AgentJob, error) {
	if !patch.UpdatePersonality && !patch.UpdateModel && !patch.UpdateReasoningEffort && !patch.UpdateAgentLoop {
		return nil, ErrInvalidRequestBody
	}
	if err := patch.TurnSettings.Validate(); err != nil {
		return nil, ErrInvalidRequestBody
	}

	return d.updateAgentJob(ctx, userID, id, "failed to set agent job overrides", func(tx *ent.Tx, update *ent.AgentJobUpdate) error {
		if err := d.checkAgentJobOverridesTx(ctx, tx, userID, patch); err != nil {
			return err
		}
		if patch.UpdatePersonality {
			if patch.PersonalityID != nil {
				update.SetPersonalityID(*patch.PersonalityID)
			} else {
				update.ClearPersonalityID()
			}
		}
		if patch.UpdateModel {
			if patch.ModelID != nil {
				update.SetModelID(*patch.ModelID)
			} else {
				update.ClearModelID()
			}
		}
		if patch.UpdateReasoningEffort {
			setReasoningEffort[agentjob.ReasoningEffort, agentjob.AgentLoop](update, patch.TurnSettings.ReasoningEffort)
		}
		if patch.UpdateAgentLoop {
			setAgentLoop[agentjob.ReasoningEffort, agentjob.AgentLoop](update, patch.TurnSettings.AgentLoop)
		}
		return nil
	})
}

// DeleteAgentJob deletes an AgentJob by ID.
func (d *Datastore) DeleteAgentJob(ctx context.Context, userID, id uuid.UUID) error {
	affected, err := d.dbClient.AgentJob.Delete().Where(isOwnedAgentJob(userID, id)).Exec(ctx)
	if err != nil {
		return d.agentJobStorageError(i18n.T1("delete.failed", "Entity", "agent job"), err)
	}
	if affected == 0 {
		return ErrAgentJobNotFound
	}
	return nil
}

// ListAgentJobsForScheduler returns every user's active jobs, the ones the scheduler keeps a trigger for.
// This is intended for internal scheduler reconciliation only (no user scoping).
func (d *Datastore) ListAgentJobsForScheduler(ctx context.Context) ([]*models.AgentJob, error) {
	entJobs, err := d.dbClient.AgentJob.Query().
		Where(agentjob.StatusEQ(agentjob.StatusActive)).
		WithOwner().
		WithChat().
		All(ctx)
	if err != nil {
		return nil, d.agentJobStorageError(i18n.T("agentjob.query_for_scheduler_failed"), err)
	}
	out := make([]*models.AgentJob, 0, len(entJobs))
	for _, e := range entJobs {
		out = append(out, toAgentJobModel(e))
	}
	return out, nil
}

// RecordAgentJobSkip stores why a scheduled run was skipped and when the job runs next, without
// counting a run: the job's run count, last run and repeat series stay as they were. reason is kept
// in last_error, which the jobs page shows; the next run that works clears it. job is the job as it
// was when the run started: nextRunAt was worked out from its schedule, so it is stored only while
// the job still has that schedule.
func (d *Datastore) RecordAgentJobSkip(ctx context.Context, userID uuid.UUID, job models.AgentJob, nextRunAt *time.Time, reason string) error {
	return d.inAgentJobTx(ctx, func(tx *ent.Tx) error {
		err := d.recordAgentJobOutcomeTx(ctx, tx, userID, job.ID, func(update *ent.AgentJobUpdate) {
			update.SetLastError(reason)
		})
		if err != nil || nextRunAt == nil {
			return err
		}
		stored, err := d.recordedAgentJobTx(ctx, tx, job.ID)
		if err != nil {
			return err
		}
		if !job.SameSchedule(*stored) {
			return nil
		}
		if err := tx.AgentJob.UpdateOneID(job.ID).SetNextRunAt(*nextRunAt).Exec(ctx); err != nil {
			return d.agentJobStorageError(i18n.T("agentjob.record_run_failed"), err)
		}
		return nil
	})
}

// RecordAgentJobRun stores how a run of a job ended. The run itself (when, how it went, the run
// count) is always stored. The next run and status it leads to are stored only when the job still has
// the schedule the run had: a schedule saved while the job was running has set its own.
func (d *Datastore) RecordAgentJobRun(ctx context.Context, userID uuid.UUID, run models.AgentJobRunRecord) (*models.AgentJob, error) {
	id := run.Job.ID
	return d.writeAgentJob(ctx, func(tx *ent.Tx) (*models.AgentJob, error) {
		err := d.recordAgentJobOutcomeTx(ctx, tx, userID, id, func(update *ent.AgentJobUpdate) {
			update.SetLastRunAt(run.RunAt).AddRunCount(1)
			if tz := strings.TrimSpace(run.Timezone); tz != "" {
				update.SetLastRunTimezone(tz)
			}
			setAgentJobLastError(update, run.Error)
		})
		if err != nil {
			return nil, err
		}
		stored, err := d.recordedAgentJobTx(ctx, tx, id)
		if err != nil {
			return nil, err
		}

		after := tx.AgentJob.UpdateOneID(id)
		applyRunToSchedule(after, run, *stored)
		if err := after.Exec(ctx); err != nil {
			return nil, d.agentJobStorageError(i18n.T("agentjob.record_run_failed"), err)
		}
		return d.recordedAgentJobTx(ctx, tx, id)
	})
}

// recordAgentJobOutcomeTx writes what became of a scheduled run on the job's row.
func (d *Datastore) recordAgentJobOutcomeTx(ctx context.Context, tx *ent.Tx, userID, id uuid.UUID, set func(*ent.AgentJobUpdate)) error {
	update := tx.AgentJob.Update().Where(isOwnedAgentJob(userID, id))
	set(update)
	affected, err := update.Save(ctx)
	if err != nil {
		return d.agentJobStorageError(i18n.T("agentjob.record_run_failed"), err)
	}
	if affected == 0 {
		return ErrAgentJobNotFound
	}
	return nil
}

// recordedAgentJobTx reads the job back after recordAgentJobOutcomeTx, and only after it: that
// update holds the row, so the schedule compared with the run's cannot change before the commit.
func (d *Datastore) recordedAgentJobTx(ctx context.Context, tx *ent.Tx, id uuid.UUID) (*models.AgentJob, error) {
	entJob, err := loadAgentJobTx(ctx, tx, id)
	if err != nil {
		return nil, d.agentJobStorageError(i18n.T("agentjob.record_run_failed"), err)
	}
	return toAgentJobModel(entJob), nil
}

// applyRunToSchedule moves the stored job on after run: its next run and status, and its series count
// for a repeat job (ADR 0x060).
func applyRunToSchedule(update *ent.AgentJobUpdateOne, run models.AgentJobRunRecord, stored models.AgentJob) {
	// A repeat schedule saved over a series under way continues it, so the run still counts; a
	// different count means a new series was started.
	inSeries := run.Job.ScheduleType == models.AgentJobScheduleTypeRepeat &&
		stored.ScheduleType == models.AgentJobScheduleTypeRepeat &&
		stored.RepeatRunCount == run.Job.RepeatRunCount
	if inSeries {
		update.AddRepeatRunCount(1)
	}

	next, status := stored.NextRunAt, (*models.AgentJobStatus)(nil)
	if run.Job.SameSchedule(stored) {
		next, status = run.NextRunAt, run.Status
	} else if inSeries && stored.RepeatRunsLeft() <= 1 {
		// The new number of runs is what this run brought the series to.
		complete := models.AgentJobStatusComplete
		next, status = nil, &complete
	}
	if next == nil {
		update.ClearNextRunAt()
	} else {
		update.SetNextRunAt(*next)
	}
	if status != nil {
		update.SetStatus(agentjob.Status(*status))
	}
}

// AddAgentJobRitual attaches a ritual to an agent job. The job must belong to userID; the ritual
// must exist and belong to the same user (the M2M edge alone does not enforce ritual ownership).
func (d *Datastore) AddAgentJobRitual(ctx context.Context, userID, jobID, ritualID uuid.UUID) error {
	return d.changeAgentJobRitual(ctx, userID, jobID, ritualID, func(update *ent.AgentJobUpdateOne) {
		update.AddRitualIDs(ritualID)
	})
}

// RemoveAgentJobRitual detaches a ritual from an agent job. The job must belong to userID; the
// ritual must exist and belong to the same user before the edge is removed.
func (d *Datastore) RemoveAgentJobRitual(ctx context.Context, userID, jobID, ritualID uuid.UUID) error {
	return d.changeAgentJobRitual(ctx, userID, jobID, ritualID, func(update *ent.AgentJobUpdateOne) {
		update.RemoveRitualIDs(ritualID)
	})
}

// changeAgentJobRitual applies change to the job once both it and the ritual are known to be the
// user's: ErrAgentJobNotFound or ErrRitualNotFound otherwise.
func (d *Datastore) changeAgentJobRitual(ctx context.Context, userID, jobID, ritualID uuid.UUID, change func(*ent.AgentJobUpdateOne)) error {
	err := d.inTx(ctx, func(tx *ent.Tx) error {
		jobOwned, err := tx.AgentJob.Query().Where(isOwnedAgentJob(userID, jobID)).Exist(ctx)
		if err != nil {
			return err
		}
		if !jobOwned {
			return ErrAgentJobNotFound
		}
		ritualOwned, err := tx.Ritual.Query().
			Where(entritual.ID(ritualID), entritual.HasOwnerWith(user.ID(userID))).
			Exist(ctx)
		if err != nil {
			return err
		}
		if !ritualOwned {
			return ErrRitualNotFound
		}
		update := tx.AgentJob.UpdateOneID(jobID)
		change(update)
		return update.Exec(ctx)
	})
	if errors.Is(err, ErrAgentJobNotFound) || errors.Is(err, ErrRitualNotFound) {
		return err
	}
	return normalizeAgentJobDatastoreUnexpectedError(err)
}
