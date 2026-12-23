package schedule

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestValidateHoldsAFinishedScheduleToTheSameBounds(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	str := func(s string) *string { return &s }
	num := func(n int) *int { return &n }
	cases := []struct {
		name string
		job  models.AgentJob
		ok   bool
	}{
		{"daily cron", models.AgentJob{ScheduleType: "cron", Timezone: "Europe/Paris", Schedule: str("0 0 8 * * ?")}, true},
		{"cron every second", models.AgentJob{ScheduleType: "cron", Timezone: "UTC", Schedule: str("* * * * * ?")}, false},
		{"cron without an expression", models.AgentJob{ScheduleType: "cron", Timezone: "UTC"}, false},
		{"unreadable cron", models.AgentJob{ScheduleType: "cron", Timezone: "UTC", Schedule: str("whenever")}, false},
		{"unknown timezone", models.AgentJob{ScheduleType: "cron", Timezone: "Mars/Base", Schedule: str("0 0 8 * * ?")}, false},
		{"one-off", models.AgentJob{ScheduleType: "at", Timezone: "UTC", RunAt: &now}, true},
		{"one-off without a time", models.AgentJob{ScheduleType: "at", Timezone: "UTC"}, false},
		{"repeat", models.AgentJob{ScheduleType: "repeat", Timezone: "UTC", RepeatIntervalMinutes: num(30), RepeatMaxRuns: num(3)}, true},
		{"repeat every minute", models.AgentJob{ScheduleType: "repeat", Timezone: "UTC", RepeatIntervalMinutes: num(1), RepeatMaxRuns: num(3)}, false},
		{"repeat without a count", models.AgentJob{ScheduleType: "repeat", Timezone: "UTC", RepeatIntervalMinutes: num(30)}, false},
		{"unknown type", models.AgentJob{ScheduleType: "often", Timezone: "UTC"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			require.Equal(t, c.ok, Validate(c.job, now) == nil)
		})
	}
}
