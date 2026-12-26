package server

import (
	"context"
	"time"

	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/chat"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

const (
	// interruptedJobsEvery is how often a running server looks for jobs whose worker died.
	interruptedJobsEvery = time.Minute
	interruptedJobError  = "Interrupted by a server restart"
)

// interruptedJobs is a group of job types whose workers run in the server process, detached from
// the request that started them. One left unfinished when its process stops can never finish, and
// a client following it would wait for good.
type interruptedJobs struct {
	name  string
	types []string
	// after is how long such a job may go without a write before its worker is taken for dead. More
	// than one server may be running, so it must be longer than a live job ever goes without one.
	after time.Duration
	// advanced: the jobs may hold an Advanced run's draft (ADR 0x026), which is saved as a partial
	// reply first.
	advanced bool
}

var interruptedJobGroups = []interruptedJobs{
	// Imports and exports stop after 30 minutes. A files export runs longer but refreshes its job at
	// least every 5 minutes, queued or building.
	{
		name:  "import/export",
		types: []string{models.JobTypeAccountImport, models.JobTypeAccountExport, models.JobTypeAccountFilesExport, chat.JobTypeChatImport},
		after: time.Hour,
	},
	// Turns refresh their job every 30 seconds. They are marked failed, not cancelled, so the thread
	// shows the turn's failure banner instead of silently dropping it.
	{
		name:     "chat",
		types:    []string{agent.JobTypeChatMessage, agent.JobTypeAgentJobRun},
		after:    30 * time.Minute,
		advanced: true,
	},
	// The same bound as the lookup that decides whether the user may start another.
	{
		name:  "personality media",
		types: agent.PersonalityMediaJobTypes,
		after: datastore.PersonalityMediaJobStaleAfter,
	},
}

type interruptedJobStore interface {
	FailInterruptedAdvancedJobs(ctx context.Context, jobTypes []string, olderThan time.Time, message string) (int, error)
	FailInterruptedJobs(ctx context.Context, jobTypes []string, olderThan time.Time, message string) (int, error)
}

// watchInterruptedJobs runs reconcileInterruptedJobs every interval until ctx ends. The writes only
// touch unfinished jobs, so several servers may do this at once.
func watchInterruptedJobs(ctx context.Context, store interruptedJobStore, logger *zap.Logger, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			reconcileInterruptedJobs(ctx, store, logger)
		}
	}
}

// reconcileInterruptedJobs marks the jobs whose worker died as failed.
func reconcileInterruptedJobs(ctx context.Context, store interruptedJobStore, logger *zap.Logger) {
	for _, g := range interruptedJobGroups {
		cutoff := time.Now().Add(-g.after)
		log := logger.With(zap.String("jobs", g.name))
		if g.advanced {
			if n, err := store.FailInterruptedAdvancedJobs(ctx, g.types, cutoff, interruptedJobError); err != nil {
				log.Warn("failed to finalize interrupted Advanced runs", zap.Error(err))
			} else if n > 0 {
				log.Info("saved interrupted Advanced runs as partial replies", zap.Int("count", n))
			}
		}
		if n, err := store.FailInterruptedJobs(ctx, g.types, cutoff, interruptedJobError); err != nil {
			log.Warn("failed to reconcile interrupted jobs", zap.Error(err))
		} else if n > 0 {
			log.Info("marked interrupted jobs failed", zap.Int("count", n))
		}
	}
}
