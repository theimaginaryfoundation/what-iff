package schedule

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/planlimits"
)

type hourly struct{ err error }

func (h hourly) Limits(context.Context, uuid.UUID) (planlimits.Limits, error) {
	return planlimits.Limits{MinJobInterval: time.Hour}, h.err
}

// Not parallel: the provider is process-wide.
func TestParse_PlanInterval(t *testing.T) {
	const (
		halfHourly  = `{"schedule_type":"cron","schedule":"0 0/30 * * * ?","run_at":"","interval_minutes":0,"max_runs":0,"timezone":"UTC","human_summary":"x","error_message":""}`
		hourlyCron  = `{"schedule_type":"cron","schedule":"0 0 * * * ?","run_at":"","interval_minutes":0,"max_runs":0,"timezone":"UTC","human_summary":"x","error_message":""}`
		twiceUneven = `{"schedule_type":"cron","schedule":"0 0,50 9 * * ?","run_at":"","interval_minutes":0,"max_runs":0,"timezone":"UTC","human_summary":"x","error_message":""}`
		repeat30    = `{"schedule_type":"repeat","schedule":"","run_at":"","interval_minutes":30,"max_runs":5,"timezone":"UTC","human_summary":"x","error_message":""}`
		repeatOnce  = `{"schedule_type":"repeat","schedule":"","run_at":"","interval_minutes":30,"max_runs":1,"timezone":"UTC","human_summary":"x","error_message":""}`
	)
	old := planlimits.Active
	t.Cleanup(func() { planlimits.Active = old })
	parse := func(reply string) error {
		_, err := Parse(context.Background(), &cannedInterpreter{reply: reply}, uuid.New(), "x", "UTC", time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC))
		return err
	}

	planlimits.Active = hourly{}
	var tooOften *planlimits.JobIntervalError
	for name, reply := range map[string]string{"half-hourly": halfHourly, "two runs 50 minutes apart": twiceUneven, "repeat": repeat30} {
		require.ErrorAs(t, parse(reply), &tooOften, name)
	}
	require.NoError(t, parse(hourlyCron))
	require.NoError(t, parse(repeatOnce))

	planlimits.Active = hourly{err: errors.New("db down")}
	require.ErrorIs(t, parse(hourlyCron), planlimits.ErrUnavailable)

	planlimits.Active = nil
	require.NoError(t, parse(halfHourly))
}
