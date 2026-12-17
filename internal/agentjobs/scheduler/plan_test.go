package scheduler

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/planlimits"
	"go.uber.org/zap"
)

type hourlyPlan struct{ err error }

func (p hourlyPlan) Limits(context.Context, uuid.UUID) (planlimits.Limits, error) {
	return planlimits.Limits{MinJobInterval: time.Hour}, p.err
}

func linkPlan(t *testing.T, p planlimits.Provider) {
	t.Helper()
	old := planlimits.Active
	planlimits.Active = p
	t.Cleanup(func() { planlimits.Active = old })
}

func cronJob(expr string) *models.AgentJob {
	return &models.AgentJob{ID: uuid.New(), ScheduleType: models.AgentJobScheduleTypeCron, Schedule: &expr, Timezone: "UTC"}
}

func TestSkipForPlan_TellsTheOwnerOncePerPause(t *testing.T) {
	ds := &congestionStoreStub{}
	m := &Manager{ds: ds, logger: zap.NewNop()}
	ctx, u, chat, now := context.Background(), uuid.New(), uuid.New(), time.Now().UTC()
	job := cronJob("0 0 * * * ?")
	run := func(resets time.Time) {
		require.True(t, m.skipForPlan(ctx, u, chat, job, now, fmt.Errorf("run: %w", &agent.QuotaExceededError{UserID: u, ResetsAt: resets})))
		job.LastError = ds.skips[len(ds.skips)-1] // as the store keeps it
	}

	january := time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC)
	run(january)
	run(january)
	require.Len(t, ds.skips, 2)
	require.Len(t, ds.messages, 1, "one notice per pause")
	require.Contains(t, ds.messages[0].Message, "January 15, 2027")

	// Out again after the reset: a new pause, told again, even if no run worked in between.
	run(january.AddDate(0, 1, 0))
	require.Len(t, ds.messages, 2)
}

func TestSkipForPlan_WhatCounts(t *testing.T) {
	once := &models.AgentJob{ID: uuid.New(), ScheduleType: models.AgentJobScheduleTypeAt}
	tests := []struct {
		name string
		job  *models.AgentJob
		err  error
		want bool
	}{
		{"ran", cronJob("0 0 * * * ?"), nil, false},
		{"failed", cronJob("0 0 * * * ?"), errors.New("provider down"), false},
		{"model not on the plan", cronJob("0 0 * * * ?"), fmt.Errorf("x: %w", planlimits.ErrModelNotInPlan), true},
		{"out of credits, no reset known", cronJob("0 0 * * * ?"), agent.ErrQuotaExceeded, true},
		{"a one-off job has no later run", once, agent.ErrQuotaExceeded, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &Manager{ds: &congestionStoreStub{}, logger: zap.NewNop()}
			require.Equal(t, tt.want, m.skipForPlan(context.Background(), uuid.New(), uuid.New(), tt.job, time.Now(), tt.err))
		})
	}
}

func TestSkipForPlanInterval(t *testing.T) {
	now := time.Now().UTC()
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	tests := []struct {
		name string
		plan planlimits.Provider
		last *time.Time
		want bool
	}{
		{"no plans", nil, ago(5 * time.Minute), false},
		{"first run", hourlyPlan{}, nil, false},
		{"too soon", hourlyPlan{}, ago(30 * time.Minute), true},
		{"an hour later, give or take", hourlyPlan{}, ago(59 * time.Minute), false},
		{"plan unknown", hourlyPlan{err: errors.New("db down")}, ago(5 * time.Minute), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			linkPlan(t, tt.plan)
			ds := &congestionStoreStub{}
			m := &Manager{ds: ds, logger: zap.NewNop()}
			job := cronJob("0 0/30 * * * ?")
			job.LastRunAt = tt.last
			require.Equal(t, tt.want, m.skipForPlanInterval(context.Background(), uuid.New(), uuid.New(), job, now))
			require.Equal(t, tt.want, len(ds.messages) == 1)
		})
	}
}

// A run made by hand also moves last_run_at. It must not cost a job whose schedule the plan allows
// its next scheduled run.
func TestSkipForPlanInterval_AfterARunMadeByHand(t *testing.T) {
	linkPlan(t, hourlyPlan{})
	nine := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	byHand := nine.Add(-30 * time.Minute)
	daily, hourly, half := cronJob("0 0 9 * * ?"), cronJob("0 0 * * * ?"), cronJob("0 0/30 * * * ?")
	for job, want := range map[*models.AgentJob]bool{daily: false, hourly: false, half: true} {
		job.LastRunAt = &byHand
		ds := &congestionStoreStub{}
		m := &Manager{ds: ds, logger: zap.NewNop()}
		require.Equal(t, want, m.skipForPlanInterval(context.Background(), uuid.New(), uuid.New(), job, nine), *job.Schedule)
		require.Equal(t, want, len(ds.messages) == 1, *job.Schedule)
	}
}

func TestPlanIntervalNote(t *testing.T) {
	linkPlan(t, hourlyPlan{})
	m := &Manager{ds: &congestionStoreStub{}, logger: zap.NewNop()}
	note := func(j *models.AgentJob) string {
		return m.planIntervalNote(context.Background(), uuid.New(), j, time.Now())
	}
	require.Contains(t, note(cronJob("0 0/30 * * * ?")), "once every hour")
	require.Contains(t, slowedReason(2*time.Hour), "once every 2 hours")
	require.Empty(t, note(cronJob("0 0 * * * ?")))
	require.Empty(t, note(&models.AgentJob{ScheduleType: models.AgentJobScheduleTypeAt}))
}
