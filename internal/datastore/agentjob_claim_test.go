package datastore

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// The run claim keeps one agent job from running on two instances at once (ADR 0x053).
func TestClaimAgentJobRun(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	job, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	now := time.Now().UTC()
	first, second := uuid.New(), uuid.New()

	ok, err := ds.ClaimAgentJobRun(ctx, userID, job.ID, first, now, now.Add(5*time.Minute))
	require.NoError(t, err)
	require.True(t, ok, "an unclaimed job can be claimed")

	ok, err = ds.ClaimAgentJobRun(ctx, userID, job.ID, second, now, now.Add(5*time.Minute))
	require.NoError(t, err)
	require.False(t, ok, "a claimed job cannot be claimed by another run")

	ok, err = ds.ClaimAgentJobRun(ctx, userID, job.ID, first, now.Add(time.Minute), now.Add(6*time.Minute))
	require.NoError(t, err)
	require.True(t, ok, "the holder renews its own claim")

	require.NoError(t, ds.ReleaseAgentJobRun(ctx, userID, job.ID, second))
	ok, err = ds.ClaimAgentJobRun(ctx, userID, job.ID, second, now.Add(time.Minute), now.Add(6*time.Minute))
	require.NoError(t, err)
	require.False(t, ok, "releasing someone else's claim leaves it in place")

	require.NoError(t, ds.ReleaseAgentJobRun(ctx, userID, job.ID, first))
	ok, err = ds.ClaimAgentJobRun(ctx, userID, job.ID, second, now.Add(time.Minute), now.Add(6*time.Minute))
	require.NoError(t, err)
	require.True(t, ok, "a released job can be claimed")

	later := now.Add(7 * time.Minute)
	ok, err = ds.ClaimAgentJobRun(ctx, userID, job.ID, first, later, later.Add(5*time.Minute))
	require.NoError(t, err)
	require.True(t, ok, "a lapsed claim (its instance died) can be taken over")

	_, err = ds.ClaimAgentJobRun(ctx, uuid.New(), job.ID, uuid.New(), now, now.Add(time.Minute))
	require.ErrorIs(t, err, ErrAgentJobNotFound, "another user's job is not found")
	_, err = ds.ClaimAgentJobRun(ctx, userID, uuid.New(), uuid.New(), now, now.Add(time.Minute))
	require.ErrorIs(t, err, ErrAgentJobNotFound)
	require.NoError(t, ds.ReleaseAgentJobRun(ctx, userID, uuid.New(), uuid.New()), "releasing a missing job is not an error")
}
