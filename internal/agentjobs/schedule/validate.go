package schedule

import (
	"errors"
	"fmt"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

// Validate checks a schedule that was already worked out somewhere else (an account export) against
// the bounds Parse holds a typed one to. The plan's own interval is not checked here: the
// scheduler holds every run to it.
func Validate(j models.AgentJob, now time.Time) error {
	if !modeltypes.ValidTimezoneName(j.Timezone) {
		return fmt.Errorf("invalid timezone %q", j.Timezone)
	}
	switch j.ScheduleType {
	case models.AgentJobScheduleTypeAt:
		if j.RunAt == nil {
			return errors.New("run_at is required for schedule_type=at")
		}
		return nil
	case models.AgentJobScheduleTypeCron:
		trigger, err := CronTrigger(j)
		if err != nil {
			return err
		}
		return validateCronMinimumInterval(trigger, now, minRecurringIntervalMinutes)
	case models.AgentJobScheduleTypeRepeat:
		if j.RepeatIntervalMinutes == nil || j.RepeatMaxRuns == nil {
			return errors.New("repeat_interval_minutes and repeat_max_runs are required for schedule_type=repeat")
		}
		return ValidateRepeat(*j.RepeatIntervalMinutes, *j.RepeatMaxRuns)
	default:
		return fmt.Errorf("unsupported schedule_type %q", j.ScheduleType)
	}
}
