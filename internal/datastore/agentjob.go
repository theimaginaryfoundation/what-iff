package datastore

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/agentjob"
	"github.com/theimaginaryfoundation/what-iff/ent/chat"
	entmodel "github.com/theimaginaryfoundation/what-iff/ent/model"
	"github.com/theimaginaryfoundation/what-iff/ent/personality"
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

// CreateAgentJob creates a new AgentJob for a user.
func (d *Datastore) CreateAgentJob(ctx context.Context, userID uuid.UUID, jobModel models.AgentJob) (*models.AgentJob, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	userExists, err := tx.User.Query().Where(user.ID(userID)).Exist(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "user"), zap.Error(err))
		tx.Rollback()
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	if !userExists {
		tx.Rollback()
		return nil, ErrUnauthorized
	}

	defs, values, err := params.Prepare(jobModel.Prompt, jobModel.Parameters, jobModel.ParameterValues)
	if err != nil {
		tx.Rollback()
		return nil, err
	}
	jobModel.Status = params.StatusAfterSave(jobModel.Status, len(params.Missing(defs, values)) > 0)

	create := tx.AgentJob.Create().
		SetOwnerID(userID).
		SetPrompt(jobModel.Prompt).
		SetParameters(defs).
		SetParameterValues(values).
		SetScheduleInput(jobModel.ScheduleInput).
		SetScheduleType(agentjob.ScheduleType(jobModel.ScheduleType)).
		SetTimezone(jobModel.Timezone).
		SetFollowUserTimezone(jobModel.FollowUserTimezone).
		SetStatus(agentjob.Status(jobModel.Status)).
		SetRunCount(jobModel.RunCount).
		SetNillableRepeatIntervalMinutes(jobModel.RepeatIntervalMinutes).
		SetNillableRepeatMaxRuns(jobModel.RepeatMaxRuns).
		SetNillableReasoningEffort(entEffort[agentjob.ReasoningEffort](jobModel.ReasoningEffort)).
		SetNillableAgentLoop(entLoop[agentjob.AgentLoop](jobModel.AgentLoop))

	if jobModel.Title != nil {
		create.SetNillableTitle(jobModel.Title)
	}
	if jobModel.Schedule != nil {
		create.SetNillableSchedule(jobModel.Schedule)
	}
	if jobModel.RunAt != nil {
		create.SetNillableRunAt(jobModel.RunAt)
	}
	if jobModel.NextRunAt != nil {
		create.SetNillableNextRunAt(jobModel.NextRunAt)
	}
	if jobModel.ChatID != nil {
		chatExists, err := tx.Chat.Query().
			Where(chat.ID(*jobModel.ChatID), chat.HasOwnerWith(user.ID(userID))).
			Exist(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("query.failed", "Entity", "chat"), zap.Error(err))
			tx.Rollback()
			return nil, normalizeAgentJobDatastoreUnexpectedError(err)
		}
		if !chatExists {
			tx.Rollback()
			return nil, ErrChatNotFound
		}
		create.SetChatID(*jobModel.ChatID)
	}
	overridePatch := models.SetAgentJobOverridesPatch{}
	if jobModel.PersonalityID != nil {
		overridePatch.UpdatePersonality = true
		overridePatch.PersonalityID = jobModel.PersonalityID
	}
	if jobModel.ModelID != nil {
		overridePatch.UpdateModel = true
		overridePatch.ModelID = jobModel.ModelID
	}
	if overridePatch.UpdatePersonality || overridePatch.UpdateModel {
		if err := validateAgentJobOverrideIDs(ctx, tx, userID, overridePatch); err != nil {
			if errors.Is(err, ErrInvalidRequestBody) || errors.Is(err, ErrExperimentalModelNotAllowed) {
				tx.Rollback()
				return nil, err
			}
			d.logger.Error("failed to validate agent job overrides", zap.Error(err))
			tx.Rollback()
			return nil, normalizeAgentJobDatastoreUnexpectedError(err)
		}
	}
	create.SetNillablePersonalityID(jobModel.PersonalityID)
	create.SetNillableModelID(jobModel.ModelID)
	if jobModel.LastRunAt != nil {
		create.SetNillableLastRunAt(jobModel.LastRunAt)
	}
	if strings.TrimSpace(jobModel.LastError) != "" {
		create.SetLastError(jobModel.LastError)
	}

	entJob, err := create.Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("create.failed", "Entity", "agent job"), zap.Error(err))
		tx.Rollback()
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}

	entJob, err = loadAgentJobTx(ctx, tx, entJob.ID)
	if err != nil {
		d.logger.Error(i18n.T("agentjob.relationships_load_failed"), zap.Error(err))
		tx.Rollback()
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}

	return toAgentJobModel(entJob), nil
}

// ListAgentJobs returns a paginated list of AgentJobs filtered by the provided criteria.
func (d *Datastore) ListAgentJobs(ctx context.Context, userID uuid.UUID, pageNum, pageSize int, filters models.AgentJobFilters) (*models.PaginatedResponse, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	query := tx.AgentJob.Query().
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
		d.logger.Error(i18n.T1("count.failed", "Entity", "agent jobs"), zap.Error(err))
		tx.Rollback()
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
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
		d.logger.Error(i18n.T1("query.failed", "Entity", "agent job"), zap.Error(err))
		tx.Rollback()
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}

	results := make([]any, len(entJobs))
	for i, e := range entJobs {
		results[i] = toAgentJobModel(e)
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}

	return &models.PaginatedResponse{
		Results:    results,
		TotalCount: totalCount,
		Page:       pageNum,
	}, nil
}

// GetAgentJob retrieves a single AgentJob by ID.
func (d *Datastore) GetAgentJob(ctx context.Context, userID, id uuid.UUID) (*models.AgentJob, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	entJob, err := tx.AgentJob.Query().
		Where(agentjob.ID(id), agentjob.HasOwnerWith(user.ID(userID))).
		WithOwner().
		WithChat().
		WithRituals().
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			tx.Rollback()
			return nil, ErrAgentJobNotFound
		}
		d.logger.Error(i18n.T1("query.failed", "Entity", "agent job"), zap.Error(err))
		tx.Rollback()
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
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
	scheduleInput, scheduleType, schedule, runAt, timezone, nextRunAt := sched.ScheduleInput, sched.ScheduleType, sched.Schedule, sched.RunAt, sched.Timezone, sched.NextRunAt
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	existing, err := tx.AgentJob.Query().
		Where(agentjob.ID(id), agentjob.HasOwnerWith(user.ID(userID))).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			tx.Rollback()
			return nil, ErrAgentJobNotFound
		}
		d.logger.Error(i18n.T1("query.failed", "Entity", "agent job"), zap.Error(err))
		tx.Rollback()
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}

	update := tx.AgentJob.Update().
		Where(agentjob.ID(id), agentjob.HasOwnerWith(user.ID(userID))).
		SetScheduleInput(scheduleInput).
		SetScheduleType(agentjob.ScheduleType(scheduleType)).
		SetTimezone(timezone)

	// Never "clear then set" the same column in one UPDATE (Postgres rejects multiple assignments).
	if schedule == nil || strings.TrimSpace(*schedule) == "" {
		update.ClearSchedule()
	} else {
		trimmed := strings.TrimSpace(*schedule)
		update.SetSchedule(trimmed)
	}

	if runAt == nil {
		update.ClearRunAt()
	} else {
		update.SetRunAt(*runAt)
	}

	if nextRunAt == nil {
		update.ClearNextRunAt()
	} else {
		update.SetNextRunAt(*nextRunAt)
	}

	if scheduleType == models.AgentJobScheduleTypeRepeat {
		if sched.RepeatIntervalMinutes == nil || sched.RepeatMaxRuns == nil {
			tx.Rollback()
			return nil, ErrInvalidAgentSchedule
		}
		done, err := repeatRunsKept(existing, sched)
		if err != nil {
			tx.Rollback()
			return nil, err
		}
		update.SetRepeatIntervalMinutes(*sched.RepeatIntervalMinutes).
			SetRepeatMaxRuns(*sched.RepeatMaxRuns).
			SetRepeatRunCount(done)
	} else {
		update.ClearRepeatIntervalMinutes().ClearRepeatMaxRuns().SetRepeatRunCount(0)
	}

	if shouldReactivateAgentJobAfterScheduleSave(existing.Status, nextRunAt) {
		// A job missing a parameter value waits for it instead (ADR 0x044).
		status := params.StatusAfterSave(models.AgentJobStatusActive, len(params.Missing(existing.Parameters, existing.ParameterValues)) > 0)
		update = update.SetStatus(agentjob.Status(status)).ClearLastError()
	}

	affected, err := update.Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", "agent job schedule"), zap.Error(err))
		tx.Rollback()
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	if affected == 0 {
		tx.Rollback()
		return nil, ErrAgentJobNotFound
	}

	entJob, err := loadAgentJobTx(ctx, tx, id)
	if err != nil {
		d.logger.Error(i18n.T("agentjob.relationships_load_failed"), zap.Error(err))
		tx.Rollback()
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}

	return toAgentJobModel(entJob), nil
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
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return normalizeAgentJobDatastoreUnexpectedError(err)
	}
	defer func() { _ = tx.Rollback() }()

	existing, err := tx.AgentJob.Query().
		Where(agentjob.ID(id), agentjob.HasOwnerWith(user.ID(userID))).
		Only(ctx)
	if ent.IsNotFound(err) {
		return ErrAgentJobNotFound
	}
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "agent job"), zap.Error(err))
		return normalizeAgentJobDatastoreUnexpectedError(err)
	}
	if check.ChatID != nil {
		if err := d.ensureOwnedChatExistsTx(ctx, tx, userID, *check.ChatID); errors.Is(err, ErrChatNotFound) {
			return err
		} else if err != nil {
			d.logger.Error(i18n.T1("query.failed", "Entity", "chat"), zap.Error(err))
			return normalizeAgentJobDatastoreUnexpectedError(err)
		}
	}
	if err := validateAgentJobOverrideIDs(ctx, tx, userID, check.Overrides); err != nil {
		if errors.Is(err, ErrInvalidRequestBody) || errors.Is(err, ErrExperimentalModelNotAllowed) {
			return err
		}
		d.logger.Error("failed to validate agent job overrides", zap.Error(err))
		return normalizeAgentJobDatastoreUnexpectedError(err)
	}
	if check.Schedule != nil && check.Schedule.ScheduleType == models.AgentJobScheduleTypeRepeat {
		if _, err := repeatRunsKept(existing, *check.Schedule); err != nil {
			return err
		}
	}
	return nil
}

// UpdateAgentJobStatus updates the status of an AgentJob.
func (d *Datastore) UpdateAgentJobStatus(ctx context.Context, userID, id uuid.UUID, status models.AgentJobStatus, lastError string) (*models.AgentJob, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	if status == models.AgentJobStatusActive {
		existing, err := tx.AgentJob.Query().
			Where(agentjob.ID(id), agentjob.HasOwnerWith(user.ID(userID))).
			Only(ctx)
		if err != nil {
			tx.Rollback()
			if ent.IsNotFound(err) {
				return nil, ErrAgentJobNotFound
			}
			d.logger.Error(i18n.T1("query.failed", "Entity", "agent job"), zap.Error(err))
			return nil, normalizeAgentJobDatastoreUnexpectedError(err)
		}
		if missing := params.Missing(existing.Parameters, existing.ParameterValues); len(missing) > 0 {
			tx.Rollback()
			return nil, fmt.Errorf("%w: %w", ErrAgentJobNeedsValues, &params.MissingError{Names: missing})
		}
	}

	update := tx.AgentJob.Update().
		Where(agentjob.ID(id), agentjob.HasOwnerWith(user.ID(userID))).
		SetStatus(agentjob.Status(status))

	if strings.TrimSpace(lastError) == "" {
		update.ClearLastError()
	} else {
		update.SetLastError(lastError)
	}

	affected, err := update.Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", "agent job status"), zap.Error(err))
		tx.Rollback()
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	if affected == 0 {
		tx.Rollback()
		return nil, ErrAgentJobNotFound
	}

	entJob, err := loadAgentJobTx(ctx, tx, id)
	if err != nil {
		d.logger.Error(i18n.T("agentjob.relationships_load_failed"), zap.Error(err))
		tx.Rollback()
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}

	return toAgentJobModel(entJob), nil
}

// UpdateAgentJobTitle updates the title of an AgentJob (or clears it when empty/nil).
func (d *Datastore) UpdateAgentJobTitle(ctx context.Context, userID, id uuid.UUID, title *string) (*models.AgentJob, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	update := tx.AgentJob.Update().
		Where(agentjob.ID(id), agentjob.HasOwnerWith(user.ID(userID)))
	if title == nil || strings.TrimSpace(*title) == "" {
		update.ClearTitle()
	} else {
		trimmed := strings.TrimSpace(*title)
		update.SetTitle(trimmed)
	}

	affected, err := update.Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", "agent job title"), zap.Error(err))
		tx.Rollback()
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	if affected == 0 {
		tx.Rollback()
		return nil, ErrAgentJobNotFound
	}

	entJob, err := loadAgentJobTx(ctx, tx, id)
	if err != nil {
		d.logger.Error(i18n.T("agentjob.relationships_load_failed"), zap.Error(err))
		tx.Rollback()
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}

	return toAgentJobModel(entJob), nil
}

// SetAgentJobFollowUserTimezone sets whether the job's recurring schedule follows the owner's
// current timezone.
func (d *Datastore) SetAgentJobFollowUserTimezone(ctx context.Context, userID, id uuid.UUID, follow bool) (*models.AgentJob, error) {
	return d.updateAgentJobField(ctx, userID, id, "agent job follow_user_timezone", func(u *ent.AgentJobUpdate) {
		u.SetFollowUserTimezone(follow)
	})
}

// SetAgentJobNextRunAt stores the scheduler's preview of the job's next run (nil clears it).
func (d *Datastore) SetAgentJobNextRunAt(ctx context.Context, userID, id uuid.UUID, nextRunAt *time.Time) (*models.AgentJob, error) {
	return d.updateAgentJobField(ctx, userID, id, "agent job next_run_at", func(u *ent.AgentJobUpdate) {
		if nextRunAt == nil {
			u.ClearNextRunAt()
		} else {
			u.SetNextRunAt(*nextRunAt)
		}
	})
}

// updateAgentJobField applies set to one owned AgentJob and returns the job as it now stands.
func (d *Datastore) updateAgentJobField(ctx context.Context, userID, id uuid.UUID, entity string, set func(*ent.AgentJobUpdate)) (*models.AgentJob, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	update := tx.AgentJob.Update().
		Where(agentjob.ID(id), agentjob.HasOwnerWith(user.ID(userID)))
	set(update)

	affected, err := update.Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", entity), zap.Error(err))
		tx.Rollback()
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	if affected == 0 {
		tx.Rollback()
		return nil, ErrAgentJobNotFound
	}

	entJob, err := loadAgentJobTx(ctx, tx, id)
	if err != nil {
		d.logger.Error(i18n.T("agentjob.relationships_load_failed"), zap.Error(err))
		tx.Rollback()
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}

	return toAgentJobModel(entJob), nil
}

// UpdateAgentJobParameters updates a job's prompt, parameter definitions and parameter values
// together (ADR 0x044), since each is only valid against the others. Nil fields keep their stored
// value. The result is checked with params.Prepare (a *params.ValidationError is returned as is)
// and the job's status follows params.StatusAfterSave.
func (d *Datastore) UpdateAgentJobParameters(ctx context.Context, userID, id uuid.UUID, patch models.AgentJobParametersPatch) (*models.AgentJob, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	existing, err := tx.AgentJob.Query().
		Where(agentjob.ID(id), agentjob.HasOwnerWith(user.ID(userID))).
		Only(ctx)
	if err != nil {
		tx.Rollback()
		if ent.IsNotFound(err) {
			return nil, ErrAgentJobNotFound
		}
		d.logger.Error(i18n.T1("query.failed", "Entity", "agent job"), zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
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
		tx.Rollback()
		return nil, err
	}
	status := params.StatusAfterSave(models.AgentJobStatus(existing.Status), len(params.Missing(defs, values)) > 0)

	update := tx.AgentJob.UpdateOneID(id).
		SetPrompt(prompt).
		SetParameters(defs).
		SetParameterValues(values).
		SetStatus(agentjob.Status(status))
	if _, err := update.Save(ctx); err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", "agent job parameters"), zap.Error(err))
		tx.Rollback()
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}

	entJob, err := loadAgentJobTx(ctx, tx, id)
	if err != nil {
		d.logger.Error(i18n.T("agentjob.relationships_load_failed"), zap.Error(err))
		tx.Rollback()
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}

	return toAgentJobModel(entJob), nil
}

// SetAgentJobChat sets (or clears) the associated chat for an AgentJob.
func (d *Datastore) SetAgentJobChat(ctx context.Context, userID, id uuid.UUID, chatID *uuid.UUID) (*models.AgentJob, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	update := tx.AgentJob.Update().
		Where(agentjob.ID(id), agentjob.HasOwnerWith(user.ID(userID)))
	if chatID == nil {
		update.ClearChat()
	} else {
		chatExists, err := tx.Chat.Query().
			Where(chat.ID(*chatID), chat.HasOwnerWith(user.ID(userID))).
			Exist(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("query.failed", "Entity", "chat"), zap.Error(err))
			tx.Rollback()
			return nil, normalizeAgentJobDatastoreUnexpectedError(err)
		}
		if !chatExists {
			tx.Rollback()
			return nil, ErrChatNotFound
		}
		update.SetChatID(*chatID)
	}

	affected, err := update.Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T("agentjob.set_chat_failed"), zap.Error(err))
		tx.Rollback()
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	if affected == 0 {
		tx.Rollback()
		return nil, ErrAgentJobNotFound
	}

	entJob, err := loadAgentJobTx(ctx, tx, id)
	if err != nil {
		d.logger.Error(i18n.T("agentjob.relationships_load_failed"), zap.Error(err))
		tx.Rollback()
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}

	return toAgentJobModel(entJob), nil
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

func (d *Datastore) SetAgentJobOverrides(ctx context.Context, userID, id uuid.UUID, patch models.SetAgentJobOverridesPatch) (*models.AgentJob, error) {
	if !patch.UpdatePersonality && !patch.UpdateModel && !patch.UpdateReasoningEffort && !patch.UpdateAgentLoop {
		return nil, ErrInvalidRequestBody
	}
	if err := patch.TurnSettings.Validate(); err != nil {
		return nil, ErrInvalidRequestBody
	}

	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error("failed to start transaction", zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	if err := validateAgentJobOverrideIDs(ctx, tx, userID, patch); err != nil {
		if errors.Is(err, ErrInvalidRequestBody) || errors.Is(err, ErrExperimentalModelNotAllowed) {
			tx.Rollback()
			return nil, err
		}
		d.logger.Error("failed to validate agent job overrides", zap.Error(err))
		tx.Rollback()
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}

	update := tx.AgentJob.Update().
		Where(agentjob.ID(id), agentjob.HasOwnerWith(user.ID(userID)))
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

	affected, err := update.Save(ctx)
	if err != nil {
		d.logger.Error("failed to set agent job overrides", zap.Error(err))
		tx.Rollback()
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	if affected == 0 {
		tx.Rollback()
		return nil, ErrAgentJobNotFound
	}

	entJob, err := loadAgentJobTx(ctx, tx, id)
	if err != nil {
		d.logger.Error("failed to load agent job relationships", zap.Error(err))
		tx.Rollback()
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	if err := tx.Commit(); err != nil {
		d.logger.Error("failed to commit transaction", zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	return toAgentJobModel(entJob), nil
}

// DeleteAgentJob deletes an AgentJob by ID.
func (d *Datastore) DeleteAgentJob(ctx context.Context, userID, id uuid.UUID) error {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return normalizeAgentJobDatastoreUnexpectedError(err)
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	affected, err := tx.AgentJob.Delete().
		Where(agentjob.ID(id), agentjob.HasOwnerWith(user.ID(userID))).
		Exec(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("delete.failed", "Entity", "agent job"), zap.Error(err))
		tx.Rollback()
		return normalizeAgentJobDatastoreUnexpectedError(err)
	}
	if affected == 0 {
		tx.Rollback()
		return ErrAgentJobNotFound
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return normalizeAgentJobDatastoreUnexpectedError(err)
	}
	return nil
}

// ListAgentJobsForScheduler returns every user's active jobs, the ones the scheduler keeps a trigger for.
// This is intended for internal scheduler reconciliation only (no user scoping).
func (d *Datastore) ListAgentJobsForScheduler(ctx context.Context) ([]*models.AgentJob, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	entJobs, err := tx.AgentJob.Query().
		Where(agentjob.StatusEQ(agentjob.StatusActive)).
		WithOwner().
		WithChat().
		All(ctx)
	if err != nil {
		d.logger.Error(i18n.T("agentjob.query_for_scheduler_failed"), zap.Error(err))
		tx.Rollback()
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}

	out := make([]*models.AgentJob, 0, len(entJobs))
	for _, e := range entJobs {
		out = append(out, toAgentJobModel(e))
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	return out, nil
}

// RecordAgentJobSkip stores why a scheduled run was skipped and when the job runs next, without
// counting a run: the job's run count, last run and repeat series stay as they were. reason is kept
// in last_error, which the jobs page shows; the next run that works clears it. job is the job as it
// was when the run started: nextRunAt was worked out from its schedule, so it is stored only while
// the job still has that schedule.
func (d *Datastore) RecordAgentJobSkip(ctx context.Context, userID uuid.UUID, job models.AgentJob, nextRunAt *time.Time, reason string) error {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return normalizeAgentJobDatastoreUnexpectedError(err)
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()
	fail := func(err error) error {
		d.logger.Error(i18n.T("agentjob.record_run_failed"), zap.Error(err))
		tx.Rollback()
		return normalizeAgentJobDatastoreUnexpectedError(err)
	}

	affected, err := tx.AgentJob.Update().
		Where(agentjob.ID(job.ID), agentjob.HasOwnerWith(user.ID(userID))).
		SetLastError(reason).
		Save(ctx)
	if err != nil {
		return fail(err)
	}
	if affected == 0 {
		tx.Rollback()
		return ErrAgentJobNotFound
	}
	if nextRunAt != nil {
		// Read only now: the update above holds the row, so the schedule cannot change before the commit.
		stored, err := loadAgentJobTx(ctx, tx, job.ID)
		if err != nil {
			return fail(err)
		}
		if job.SameSchedule(*toAgentJobModel(stored)) {
			if err := tx.AgentJob.UpdateOneID(job.ID).SetNextRunAt(*nextRunAt).Exec(ctx); err != nil {
				return fail(err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return normalizeAgentJobDatastoreUnexpectedError(err)
	}
	return nil
}

// RecordAgentJobRun stores how a run of a job ended. The run itself (when, how it went, the run
// count) is always stored. The next run and status it leads to are stored only when the job still has
// the schedule the run had: a schedule saved while the job was running has set its own.
func (d *Datastore) RecordAgentJobRun(ctx context.Context, userID uuid.UUID, run models.AgentJobRunRecord) (*models.AgentJob, error) {
	id := run.Job.ID
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()
	fail := func(err error) (*models.AgentJob, error) {
		d.logger.Error(i18n.T("agentjob.record_run_failed"), zap.Error(err))
		tx.Rollback()
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}

	update := tx.AgentJob.Update().
		Where(agentjob.ID(id), agentjob.HasOwnerWith(user.ID(userID))).
		SetLastRunAt(run.RunAt).
		AddRunCount(1)
	if tz := strings.TrimSpace(run.Timezone); tz != "" {
		update.SetLastRunTimezone(tz)
	}
	if strings.TrimSpace(run.Error) == "" {
		update.ClearLastError()
	} else {
		update.SetLastError(run.Error)
	}
	affected, err := update.Save(ctx)
	if err != nil {
		return fail(err)
	}
	if affected == 0 {
		tx.Rollback()
		return nil, ErrAgentJobNotFound
	}

	// Read only now: the update above holds the row, so the schedule cannot change before the commit.
	entJob, err := loadAgentJobTx(ctx, tx, id)
	if err != nil {
		return fail(err)
	}
	after := tx.AgentJob.UpdateOneID(id)
	applyRunToSchedule(after, run, *toAgentJobModel(entJob))
	if err := after.Exec(ctx); err != nil {
		return fail(err)
	}
	if entJob, err = loadAgentJobTx(ctx, tx, id); err != nil {
		return fail(err)
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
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
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return normalizeAgentJobDatastoreUnexpectedError(err)
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	exists, err := tx.AgentJob.Query().
		Where(agentjob.ID(jobID), agentjob.HasOwnerWith(user.ID(userID))).
		Exist(ctx)
	if err != nil {
		tx.Rollback()
		return normalizeAgentJobDatastoreUnexpectedError(err)
	}
	if !exists {
		tx.Rollback()
		return ErrAgentJobNotFound
	}

	ritualOwned, err := tx.Ritual.Query().
		Where(entritual.ID(ritualID), entritual.HasOwnerWith(user.ID(userID))).
		Exist(ctx)
	if err != nil {
		tx.Rollback()
		return normalizeAgentJobDatastoreUnexpectedError(err)
	}
	if !ritualOwned {
		tx.Rollback()
		return ErrRitualNotFound
	}

	if err := tx.AgentJob.UpdateOneID(jobID).AddRitualIDs(ritualID).Exec(ctx); err != nil {
		tx.Rollback()
		return normalizeAgentJobDatastoreUnexpectedError(err)
	}

	return tx.Commit()
}

// RemoveAgentJobRitual detaches a ritual from an agent job. The job must belong to userID; the
// ritual must exist and belong to the same user before the edge is removed.
func (d *Datastore) RemoveAgentJobRitual(ctx context.Context, userID, jobID, ritualID uuid.UUID) error {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return normalizeAgentJobDatastoreUnexpectedError(err)
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	exists, err := tx.AgentJob.Query().
		Where(agentjob.ID(jobID), agentjob.HasOwnerWith(user.ID(userID))).
		Exist(ctx)
	if err != nil {
		tx.Rollback()
		return normalizeAgentJobDatastoreUnexpectedError(err)
	}
	if !exists {
		tx.Rollback()
		return ErrAgentJobNotFound
	}

	ritualOwned, err := tx.Ritual.Query().
		Where(entritual.ID(ritualID), entritual.HasOwnerWith(user.ID(userID))).
		Exist(ctx)
	if err != nil {
		tx.Rollback()
		return normalizeAgentJobDatastoreUnexpectedError(err)
	}
	if !ritualOwned {
		tx.Rollback()
		return ErrRitualNotFound
	}

	if err := tx.AgentJob.UpdateOneID(jobID).RemoveRitualIDs(ritualID).Exec(ctx); err != nil {
		tx.Rollback()
		return normalizeAgentJobDatastoreUnexpectedError(err)
	}

	return tx.Commit()
}
