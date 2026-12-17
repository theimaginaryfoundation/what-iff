package models

import "time"

// AgentJobSchedulePreview is a validated schedule parse result with run previews.
type AgentJobSchedulePreview struct {
	ScheduleType AgentJobScheduleType `json:"schedule_type"`
	Schedule     *string              `json:"schedule"`
	RunAt        *time.Time           `json:"run_at"`
	Timezone     string               `json:"timezone"`
	HumanSummary string               `json:"human_summary"`
	NextRuns     []time.Time          `json:"next_runs"`
	// RepeatIntervalMinutes and RepeatMaxRuns are set for schedule_type=repeat (ADR 0x060);
	// NextRuns then starts at the first run and lists at most a few of the series.
	RepeatIntervalMinutes *int `json:"repeat_interval_minutes,omitempty"`
	RepeatMaxRuns         *int `json:"repeat_max_runs,omitempty"`
}

// AgentJobScheduleUpdate is a parsed schedule to store on a job: the schedule fields of a preview
// plus the input it was read from and the next run to show.
type AgentJobScheduleUpdate struct {
	ScheduleInput         string
	ScheduleType          AgentJobScheduleType
	Schedule              *string
	RunAt                 *time.Time
	Timezone              string
	NextRunAt             *time.Time
	RepeatIntervalMinutes *int
	RepeatMaxRuns         *int
}

// ScheduleUpdate is the update that stores this preview, read from input.
func (p AgentJobSchedulePreview) ScheduleUpdate(input string) AgentJobScheduleUpdate {
	var next *time.Time
	if len(p.NextRuns) > 0 {
		n := p.NextRuns[0]
		next = &n
	}
	return AgentJobScheduleUpdate{
		ScheduleInput:         input,
		ScheduleType:          p.ScheduleType,
		Schedule:              p.Schedule,
		RunAt:                 p.RunAt,
		Timezone:              p.Timezone,
		NextRunAt:             next,
		RepeatIntervalMinutes: p.RepeatIntervalMinutes,
		RepeatMaxRuns:         p.RepeatMaxRuns,
	}
}
