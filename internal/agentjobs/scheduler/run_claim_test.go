package scheduler

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// countingJobStore counts GetAgentJob calls, which a run makes only once it holds the claim.
type countingJobStore struct {
	fakeDatastoreProvider
	gets atomic.Int32
}

func (s *countingJobStore) GetAgentJob(ctx context.Context, userID, id uuid.UUID) (*models.AgentJob, error) {
	s.gets.Add(1)
	return s.fakeDatastoreProvider.GetAgentJob(ctx, userID, id)
}

// Two instances (two managers over one datastore) cannot run the same job at once: the second is
// refused while the first holds the claim, and gets it once the first releases it (ADR 0x053).
func TestClaimAgentJobRun_SharedAcrossInstances(t *testing.T) {
	store := &fakeDatastoreProvider{}
	leader, follower := runningManager(store), runningManager(store)
	userID, jobID := uuid.New(), uuid.New()

	release, ok := leader.claimAgentJobRun(context.Background(), userID, jobID)
	require.True(t, ok)

	_, ok = follower.claimAgentJobRun(context.Background(), userID, jobID)
	require.False(t, ok, "a second instance must not run a job that is already running")

	otherJobRelease, ok := follower.claimAgentJobRun(context.Background(), userID, uuid.New())
	require.True(t, ok, "the claim is per job")
	otherJobRelease()

	release()
	release, ok = follower.claimAgentJobRun(context.Background(), userID, jobID)
	require.True(t, ok, "the job is free once the first run releases it")
	release()
}

// A claim whose run's instance died lapses after the lease, and the job can run again.
func TestClaimAgentJobRun_LapsedClaimCanBeTaken(t *testing.T) {
	store := &fakeDatastoreProvider{}
	jobID := uuid.New()
	store.claims = map[uuid.UUID]fakeRunClaim{jobID: {id: uuid.New(), until: time.Now().Add(-time.Second)}}

	release, ok := runningManager(store).claimAgentJobRun(context.Background(), uuid.New(), jobID)
	require.True(t, ok)
	release()
}

// A long run keeps renewing its claim, so it is still held after the lease would have lapsed.
func TestClaimAgentJobRun_RenewsWhileRunning(t *testing.T) {
	store := &fakeDatastoreProvider{}
	holder := runningManager(store)
	holder.runClaimLease = 60 * time.Millisecond
	holder.runClaimRenewInterval = 10 * time.Millisecond
	userID, jobID := uuid.New(), uuid.New()

	release, ok := holder.claimAgentJobRun(context.Background(), userID, jobID)
	require.True(t, ok)
	time.Sleep(200 * time.Millisecond)

	_, ok = runningManager(store).claimAgentJobRun(context.Background(), userID, jobID)
	require.False(t, ok, "a renewed claim must not lapse while its run is executing")

	release()
	store.mu.Lock()
	_, held := store.claims[jobID]
	store.mu.Unlock()
	require.False(t, held, "release drops the claim")
}

// A run that cannot claim its job (held elsewhere, or the claim cannot be read) is skipped before
// it loads the job, so it never makes a thread, runs the prompt or records a run.
func TestExecuteAgentJob_SkippedWithoutTheClaim(t *testing.T) {
	userID, jobID := uuid.New(), uuid.New()

	held := &countingJobStore{}
	held.claims = map[uuid.UUID]fakeRunClaim{jobID: {id: uuid.New(), until: time.Now().Add(time.Minute)}}
	runningManager(held).executeAgentJob(context.Background(), userID, jobID)
	require.Zero(t, held.gets.Load(), "a job running on another instance must not run here")

	failing := &countingJobStore{}
	failing.claimErr = errors.New("db down")
	runningManager(failing).executeAgentJob(context.Background(), userID, jobID)
	require.Zero(t, failing.gets.Load(), "an unreadable claim skips the run rather than risk running twice")

	free := &countingJobStore{}
	runningManager(free).executeAgentJob(context.Background(), userID, jobID)
	require.EqualValues(t, 1, free.gets.Load())
	require.Equal(t, 1, free.releaseRuns, "the run releases its claim when it ends")
}
