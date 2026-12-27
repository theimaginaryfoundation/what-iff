package schedule

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// cannedInterpreter answers every schedule request with the same JSON.
type cannedInterpreter struct {
	reply string
	req   provider.UtilityRequest
}

func (c *cannedInterpreter) CallUtility(_ context.Context, req provider.UtilityRequest) (string, error) {
	c.req = req
	return c.reply, nil
}

func TestParseRepeatSchedule(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	interp := &cannedInterpreter{reply: `{"schedule_type":"repeat","schedule":"","run_at":"","interval_minutes":30,"max_runs":5,"timezone":"Europe/London","human_summary":"Every 30 minutes, 5 times","error_message":""}`}

	preview, err := Parse(context.Background(), interp, uuid.New(), "every 30 minutes, 5 times", "Europe/London", now)
	require.NoError(t, err)

	assert.Equal(t, models.AgentJobScheduleTypeRepeat, preview.ScheduleType)
	require.NotNil(t, preview.RepeatIntervalMinutes)
	require.NotNil(t, preview.RepeatMaxRuns)
	assert.Equal(t, 30, *preview.RepeatIntervalMinutes)
	assert.Equal(t, 5, *preview.RepeatMaxRuns)
	assert.Nil(t, preview.Schedule)
	assert.Nil(t, preview.RunAt, "a repeat job's start is its next run, not run_at")
	require.Len(t, preview.NextRuns, 5)
	assert.Equal(t, now.Add(30*time.Minute), preview.NextRuns[0], "the first run is one interval away")
	assert.Equal(t, now.Add(150*time.Minute), preview.NextRuns[4])

	// The interpreter is offered the new type.
	props := interp.req.Schema.Schema["properties"].(map[string]interface{})
	assert.Contains(t, props["schedule_type"].(map[string]interface{})["enum"], "repeat")
	assert.Contains(t, interp.req.Instructions, "schedule_type=repeat")
}

// The job keeps the caller's timezone whatever zone the interpreter answers with.
func TestParseRepeatScheduleKeepsTheCallersTimezone(t *testing.T) {
	t.Parallel()
	interp := &cannedInterpreter{reply: `{"schedule_type":"repeat","schedule":"","run_at":"","interval_minutes":30,"max_runs":5,"timezone":"Mars/Olympus","human_summary":"","error_message":""}`}

	preview, err := Parse(context.Background(), interp, uuid.New(), "every 30 minutes, 5 times", "Europe/London", time.Now())
	require.NoError(t, err)
	assert.Equal(t, "Europe/London", preview.Timezone)
}

func TestParseRepeatScheduleStartingNow(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	interp := &cannedInterpreter{reply: `{"schedule_type":"repeat","schedule":"","run_at":"2026-03-01T09:59:58Z","interval_minutes":120,"max_runs":3,"timezone":"UTC","human_summary":"3 times, 2 hours apart, from now","error_message":""}`}

	preview, err := Parse(context.Background(), interp, uuid.New(), "3 times, 2 hours apart, starting now", "UTC", now)
	require.NoError(t, err)
	require.Len(t, preview.NextRuns, 3)
	assert.Equal(t, now, preview.NextRuns[0])
	assert.Equal(t, now.Add(4*time.Hour), preview.NextRuns[2])
}

// The bounds are enforced on the interpreter's answer, not trusted to its instructions.
func TestParseRepeatScheduleEnforcesTheBounds(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ reply, want string }{
		{`{"schedule_type":"repeat","schedule":"","run_at":"","interval_minutes":2,"max_runs":5,"timezone":"UTC","human_summary":"","error_message":""}`, "minimum interval"},
		{`{"schedule_type":"repeat","schedule":"","run_at":"","interval_minutes":30,"max_runs":0,"timezone":"UTC","human_summary":"","error_message":""}`, "at least 1 run"},
		{`{"schedule_type":"repeat","schedule":"","run_at":"","interval_minutes":30,"max_runs":5000,"timezone":"UTC","human_summary":"","error_message":""}`, "at most"},
		{`{"schedule_type":"repeat","schedule":"","run_at":"2026-02-01T00:00:00Z","interval_minutes":30,"max_runs":5,"timezone":"UTC","human_summary":"","error_message":""}`, "in the past"},
	} {
		_, err := Parse(context.Background(), &cannedInterpreter{reply: tc.reply}, uuid.New(), "x", "UTC", now)
		require.Error(t, err, tc.reply)
		assert.True(t, strings.Contains(err.Error(), tc.want), "%q should mention %q", err.Error(), tc.want)
	}
}

// An interpreter refusal is passed on as before, even if it also labelled the type.
func TestParseRepeatScheduleReportsTheInterpretersRefusal(t *testing.T) {
	t.Parallel()
	interp := &cannedInterpreter{reply: `{"schedule_type":"repeat","schedule":"","run_at":"","interval_minutes":1,"max_runs":5,"timezone":"UTC","human_summary":"","error_message":"Repeats must be at least 5 minutes apart."}`}
	_, err := Parse(context.Background(), interp, uuid.New(), "every minute, 5 times", "UTC", time.Now())
	require.EqualError(t, err, "Repeats must be at least 5 minutes apart.")
}

func TestScheduleUpdateCarriesTheRepeatFields(t *testing.T) {
	t.Parallel()
	first := time.Date(2026, 3, 1, 10, 30, 0, 0, time.UTC)
	preview := models.AgentJobSchedulePreview{
		ScheduleType:          models.AgentJobScheduleTypeRepeat,
		Timezone:              "UTC",
		NextRuns:              []time.Time{first, first.Add(time.Hour)},
		RepeatIntervalMinutes: intPtr(60),
		RepeatMaxRuns:         intPtr(2),
	}
	u := preview.ScheduleUpdate("hourly, twice")
	assert.Equal(t, "hourly, twice", u.ScheduleInput)
	assert.Equal(t, first, *u.NextRunAt)
	assert.Equal(t, 60, *u.RepeatIntervalMinutes)
	assert.Equal(t, 2, *u.RepeatMaxRuns)
}
