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

	release, err := leader.acquireAgentJobRunClaim(context.Background(), userID, jobID)
	require.NoError(t, err)

	_, err = follower.acquireAgentJobRunClaim(context.Background(), userID, jobID)
	require.ErrorIs(t, err, ErrJobAlreadyRunning, "a second instance must not run a job that is already running")

	otherJobRelease, err := follower.acquireAgentJobRunClaim(context.Background(), userID, uuid.New())
	require.NoError(t, err, "the claim is per job")
	otherJobRelease()

	release()
	release, err = follower.acquireAgentJobRunClaim(context.Background(), userID, jobID)
	require.NoError(t, err, "the job is free once the first run releases it")
	release()
}

// A claim whose run's instance died lapses after the lease, and the job can run again.
func TestClaimAgentJobRun_LapsedClaimCanBeTaken(t *testing.T) {
	store := &fakeDatastoreProvider{}
	jobID := uuid.New()
	store.claims = map[uuid.UUID]fakeRunClaim{jobID: {id: uuid.New(), until: time.Now().Add(-time.Second)}}

	release, err := runningManager(store).acquireAgentJobRunClaim(context.Background(), uuid.New(), jobID)
	require.NoError(t, err)
	release()
}

// A long run keeps renewing its claim, so it is still held after the lease would have lapsed.
func TestClaimAgentJobRun_RenewsWhileRunning(t *testing.T) {
	store := &fakeDatastoreProvider{}
	holder := runningManager(store)
	holder.runClaimLease = 60 * time.Millisecond
	holder.runClaimRenewInterval = 10 * time.Millisecond
	userID, jobID := uuid.New(), uuid.New()

	release, err := holder.acquireAgentJobRunClaim(context.Background(), userID, jobID)
	require.NoError(t, err)
	time.Sleep(200 * time.Millisecond)

	_, err = runningManager(store).acquireAgentJobRunClaim(context.Background(), userID, jobID)
	require.ErrorIs(t, err, ErrJobAlreadyRunning, "a renewed claim must not lapse while its run is executing")

	release()
	store.mu.Lock()
	_, held := store.claims[jobID]
	store.mu.Unlock()
	require.False(t, held, "release drops the claim")
}

// A run that cannot claim its job (held elsewhere, or the claim cannot be read) is skipped, so it
// never makes a thread, runs the prompt or records a run.
func TestExecuteAgentJob_SkippedWithoutTheClaim(t *testing.T) {
	userID, jobID := uuid.New(), uuid.New()

	held := &countingJobStore{}
	held.claims = map[uuid.UUID]fakeRunClaim{jobID: {id: uuid.New(), until: time.Now().Add(time.Minute)}}
	runningManager(held).executeAgentJob(context.Background(), userID, jobID)
	require.Zero(t, held.releaseRuns, "a job running on another instance must not run here")
	require.EqualValues(t, 1, held.gets.Load(), "it is only looked up to see whether it is a one-off job")

	failing := &countingJobStore{}
	failing.claimErr = errors.New("db down")
	runningManager(failing).executeAgentJob(context.Background(), userID, jobID)
	require.Zero(t, failing.gets.Load(), "an unreadable claim skips the run rather than risk running twice")

	free := &countingJobStore{}
	runningManager(free).executeAgentJob(context.Background(), userID, jobID)
	require.EqualValues(t, 1, free.gets.Load())
	require.Equal(t, 1, free.releaseRuns, "the run releases its claim when it ends")
}

// Run now on a job that is already running, on another instance or this one, is refused up front
// with ErrJobAlreadyRunning, so the user is told instead of the run being skipped silently. A free
// job is accepted, and the run releases the claim Run now took for it.
func TestRunAgentJobNow_RefusedWhileTheJobIsRunning(t *testing.T) {
	userID, jobID := uuid.New(), uuid.New()

	elsewhere := &countingJobStore{}
	elsewhere.claims = map[uuid.UUID]fakeRunClaim{jobID: {id: uuid.New(), until: time.Now().Add(time.Minute)}}
	err := runningManager(elsewhere).RunAgentJobNow(context.Background(), userID, jobID)
	require.ErrorIs(t, err, ErrJobAlreadyRunning)
	require.Zero(t, elsewhere.gets.Load(), "a refused run never starts")

	here := &countingJobStore{}
	m := runningManager(here)
	m.mu.Lock()
	m.inFlight[jobID] = true
	m.mu.Unlock()
	require.ErrorIs(t, m.RunAgentJobNow(context.Background(), userID, jobID), ErrJobAlreadyRunning)
	here.mu.Lock()
	_, claimed := here.claims[jobID]
	here.mu.Unlock()
	require.False(t, claimed, "a run already going here is caught before any claim is taken")

	free := &countingJobStore{}
	require.NoError(t, runningManager(free).RunAgentJobNow(context.Background(), userID, jobID))
	require.Eventually(t, func() bool {
		free.mu.Lock()
		defer free.mu.Unlock()
		_, held := free.claims[jobID]
		return free.gets.Load() == 1 && !held
	}, 5*time.Second, 10*time.Millisecond, "the accepted run uses Run now's claim and releases it")
}
