package models

import (
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

// AgentJobScheduleType represents how an AgentJob is scheduled.
type AgentJobScheduleType string

const (
	AgentJobScheduleTypeCron AgentJobScheduleType = "cron"
	AgentJobScheduleTypeAt   AgentJobScheduleType = "at"
	// AgentJobScheduleTypeRepeat runs a job RepeatMaxRuns times, RepeatIntervalMinutes apart, then
	// completes it (ADR 0x060).
	AgentJobScheduleTypeRepeat AgentJobScheduleType = "repeat"
)

// Repeat schedule bounds (ADR 0x060). The minimum interval matches the recurring minimum.
const (
	MinRepeatIntervalMinutes = 5
	MaxRepeatIntervalMinutes = 30 * 24 * 60
	MaxRepeatRuns            = 1000
)

// AgentJobStatus represents the lifecycle state of an AgentJob.
type AgentJobStatus string

const (
	AgentJobStatusActive   AgentJobStatus = "active"
	AgentJobStatusPaused   AgentJobStatus = "paused"
	AgentJobStatusComplete AgentJobStatus = "complete"
	AgentJobStatusFailed   AgentJobStatus = "failed"
	// AgentJobStatusNeedsValues is a job that can't run until every parameter has a value (ADR 0x044).
	AgentJobStatusNeedsValues AgentJobStatus = "needs_values"
)

// Valid reports whether s is one of the known job states.
func (s AgentJobStatus) Valid() bool {
	switch s {
	case AgentJobStatusActive, AgentJobStatusPaused, AgentJobStatusComplete, AgentJobStatusFailed, AgentJobStatusNeedsValues:
		return true
	}
	return false
}

// AgentJob represents a scheduled, semi-autonomous task owned by a user.
type AgentJob struct {
	ID            uuid.UUID            `json:"id"`
	UserID        uuid.UUID            `json:"user_id"`
	ChatID        *uuid.UUID           `json:"chat_id,omitempty"`
	PersonalityID *uuid.UUID           `json:"personality_id,omitempty"`
	ModelID       *uuid.UUID           `json:"model_id,omitempty"`
	Title         *string              `json:"title,omitempty"`
	Prompt        string               `json:"prompt"`
	ScheduleInput string               `json:"schedule_input"`
	ScheduleType  AgentJobScheduleType `json:"schedule_type"`
	Schedule      *string              `json:"schedule,omitempty"`
	RunAt         *time.Time           `json:"run_at,omitempty"`
	Timezone      string               `json:"timezone"`
	// FollowUserTimezone makes a recurring schedule run in the owner's current timezone rather than Timezone.
	FollowUserTimezone bool `json:"follow_user_timezone"`
	// EffectiveTimezone is the timezone the schedule runs in right now: the owner's current
	// timezone for a job that follows it, else Timezone. Derived when the job is loaded.
	EffectiveTimezone string `json:"effective_timezone,omitempty"`
	// LastRunTimezone is the timezone the schedule was in when the job last ran (nil before the
	// first run recorded with it).
	LastRunTimezone *string        `json:"-"`
	Status          AgentJobStatus `json:"status"`
	NextRunAt       *time.Time     `json:"next_run_at,omitempty"`
	LastRunAt       *time.Time     `json:"last_run_at,omitempty"`
	LastError       string         `json:"last_error,omitempty"`
	RunCount        int            `json:"run_count"`
	// RepeatIntervalMinutes and RepeatMaxRuns describe a repeat schedule (nil otherwise);
	// RepeatRunCount is how many runs of the current series are done (ADR 0x060).
	RepeatIntervalMinutes *int `json:"repeat_interval_minutes,omitempty"`
	RepeatMaxRuns         *int `json:"repeat_max_runs,omitempty"`
	RepeatRunCount        int  `json:"repeat_run_count"`
	// Parameters define the prompt's `{{name}}` placeholders (ADR 0x044); they travel with a shared job.
	Parameters []modeltypes.JobParameter `json:"parameters"`
	// ParameterValues are the owner's values; never published.
	ParameterValues modeltypes.JobParameterValues `json:"parameter_values"`
	// MissingParameters names the parameters without a usable value, in definition order. Derived.
	MissingParameters []string `json:"missing_parameters"`
	// Rituals is populated when the job is loaded with ritual edges. May be nil if edges not loaded.
	Rituals []*Ritual `json:"rituals,omitempty"`
	// TurnSettingValues override everything else for this job's runs (ADR 0x026); they are never
	// written to the thread.
	TurnSettingValues
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ScheduleTimezone is the IANA timezone the job's schedule runs in: EffectiveTimezone when it
// was derived, else Timezone.
func (j AgentJob) ScheduleTimezone() string {
	if tz := strings.TrimSpace(j.EffectiveTimezone); tz != "" {
		return tz
	}
	return strings.TrimSpace(j.Timezone)
}

// RepeatInterval is the time between a repeat job's runs (0 when it isn't a repeat job).
func (j AgentJob) RepeatInterval() time.Duration {
	if j.ScheduleType != AgentJobScheduleTypeRepeat || j.RepeatIntervalMinutes == nil {
		return 0
	}
	return time.Duration(*j.RepeatIntervalMinutes) * time.Minute
}

// RepeatRunsLeft is how many runs a repeat series has left (0 when it isn't a repeat job).
func (j AgentJob) RepeatRunsLeft() int {
	if j.ScheduleType != AgentJobScheduleTypeRepeat || j.RepeatMaxRuns == nil {
		return 0
	}
	return max(*j.RepeatMaxRuns-j.RepeatRunCount, 0)
}

// SameSchedule reports whether j and other run at the same times, so what a run worked out from one
// (the next run, whether the job is done) still holds for the other. ScheduleInput is not compared:
// it only words the schedule. A repeat job is also told apart by its next run, which is all that
// says when its series starts.
func (j AgentJob) SameSchedule(other AgentJob) bool {
	if j.ScheduleType != other.ScheduleType {
		return false
	}
	switch j.ScheduleType {
	case AgentJobScheduleTypeAt:
		return equalTimes(j.RunAt, other.RunAt)
	case AgentJobScheduleTypeRepeat:
		return equalPtr(j.RepeatIntervalMinutes, other.RepeatIntervalMinutes) &&
			equalPtr(j.RepeatMaxRuns, other.RepeatMaxRuns) &&
			equalTimes(j.NextRunAt, other.NextRunAt)
	default:
		return equalPtr(j.Schedule, other.Schedule) && j.ScheduleTimezone() == other.ScheduleTimezone()
	}
}

func equalPtr[T comparable](a, b *T) bool {
	return a == b || (a != nil && b != nil && *a == *b)
}

func equalTimes(a, b *time.Time) bool {
	return a == b || (a != nil && b != nil && a.Equal(*b))
}

// AgentJobRunRecord is what a run stores on its job when it ends (datastore.RecordAgentJobRun).
type AgentJobRunRecord struct {
	// Job is the job as it was when the run started. NextRunAt and Status were worked out from its
	// schedule, so they are stored only while the job still has that schedule.
	Job   AgentJob
	RunAt time.Time
	// Timezone is the timezone the schedule ran in ("" leaves the stored one alone).
	Timezone string
	// NextRunAt is the job's next run (nil when it has none).
	NextRunAt *time.Time
	// Error is why the run failed, or another reason to show on the job ("" clears it).
	Error string
	// Status is the job's new status (nil leaves it alone).
	Status *AgentJobStatus
}

// AgentJobUpdateCheck is the part of a job update that only the datastore can judge
// (datastore.CheckAgentJobUpdate). Zero fields are not checked.
type AgentJobUpdateCheck struct {
	ChatID    *uuid.UUID
	Overrides SetAgentJobOverridesPatch
	Schedule  *AgentJobScheduleUpdate
}

// AgentJobFilters defines filters for listing AgentJobs.
type AgentJobFilters struct {
	// Statuses keeps the jobs in any of these states; empty keeps every job.
	Statuses     []AgentJobStatus      `json:"status,omitempty"`
	ScheduleType *AgentJobScheduleType `json:"schedule_type,omitempty"`
	Query        *string               `json:"query,omitempty"`
}

// SetAgentJobOverridesPatch selects which override fields to change.
// UpdatePersonality with PersonalityID nil clears the personality association.
// UpdateModel with ModelID nil clears the model override.
// Omitted fields (UpdatePersonality / UpdateModel false) are left unchanged.
type SetAgentJobOverridesPatch struct {
	UpdatePersonality bool
	PersonalityID     *uuid.UUID
	UpdateModel       bool
	ModelID           *uuid.UUID
	// UpdateReasoningEffort / UpdateAgentLoop write the matching TurnSettings field (nil clears).
	UpdateReasoningEffort bool
	UpdateAgentLoop       bool
	TurnSettings          TurnSettingValues
}

// AgentJobParametersPatch changes a job's prompt, parameter definitions and values together
// (ADR 0x044). A nil field keeps the stored value; ParameterValues replaces the whole map.
type AgentJobParametersPatch struct {
	Prompt          *string
	Parameters      *[]modeltypes.JobParameter
	ParameterValues *modeltypes.JobParameterValues
}

// IsZero reports whether the patch changes nothing.
func (p AgentJobParametersPatch) IsZero() bool {
	return p.Prompt == nil && p.Parameters == nil && p.ParameterValues == nil
}
