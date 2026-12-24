package server

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/chat"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

type reapCall struct {
	advanced bool
	types    []string
	idle     time.Duration
}

type fakeInterruptedJobStore struct {
	calls chan reapCall
}

func (f *fakeInterruptedJobStore) FailInterruptedAdvancedJobs(_ context.Context, types []string, olderThan time.Time, _ string) (int, error) {
	f.calls <- reapCall{advanced: true, types: types, idle: time.Since(olderThan)}
	return 0, nil
}

func (f *fakeInterruptedJobStore) FailInterruptedJobs(_ context.Context, types []string, olderThan time.Time, _ string) (int, error) {
	f.calls <- reapCall{types: types, idle: time.Since(olderThan)}
	return 0, errors.New("one group failing must not stop the others")
}

func TestReconcileInterruptedJobs_CoversEveryDetachedJobType(t *testing.T) {
	store := &fakeInterruptedJobStore{calls: make(chan reapCall, 16)}
	reconcileInterruptedJobs(context.Background(), store, zap.NewNop())
	close(store.calls)

	idle := map[string]time.Duration{}
	var order []bool
	for c := range store.calls {
		for _, typ := range c.types {
			if !c.advanced {
				idle[typ] = c.idle.Round(time.Minute)
			}
		}
		if slices.Contains(c.types, agent.JobTypeChatMessage) {
			order = append(order, c.advanced)
		}
	}
	require.Equal(t, map[string]time.Duration{
		models.JobTypeAccountImport:        time.Hour,
		models.JobTypeAccountExport:        time.Hour,
		models.JobTypeAccountFilesExport:   time.Hour,
		chat.JobTypeChatImport:             time.Hour,
		agent.JobTypeChatMessage:           30 * time.Minute,
		agent.JobTypeAgentJobRun:           30 * time.Minute,
		agent.JobTypeExpressionGrid:        2 * time.Minute,
		agent.JobTypePersonalityPortrait:   2 * time.Minute,
		agent.JobTypePersonalityGeneration: 2 * time.Minute,
	}, idle)
	require.Equal(t, []bool{true, false}, order, "an Advanced run's draft is saved before its job is failed")
}

// A job cut off by a restart is too recent for the pass at startup, so later passes must follow.
func TestWatchInterruptedJobs_RepeatsUntilTheServerStops(t *testing.T) {
	store := &fakeInterruptedJobStore{calls: make(chan reapCall)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchInterruptedJobs(ctx, store, zap.NewNop(), time.Millisecond)
	}()
	for range 2 * (len(interruptedJobGroups) + 1) {
		<-store.calls
	}
	cancel()
	for {
		select {
		case <-store.calls:
		case <-done:
			return
		}
	}
}
