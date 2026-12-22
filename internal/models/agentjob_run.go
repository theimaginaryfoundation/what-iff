package models

import (
	"time"

	"github.com/google/uuid"
)

// AgentJobRunSource is what started an agent-job run.
type AgentJobRunSource string

const (
	// AgentJobRunScheduled is a run its job's schedule started, a deferred retry or a catch-up run
	// after a timezone change included.
	AgentJobRunScheduled AgentJobRunSource = "scheduled"
	// AgentJobRunManual is a Run now.
	AgentJobRunManual AgentJobRunSource = "manual"
	// AgentJobRunWebhook is a webhook's background message. It has no agent job.
	AgentJobRunWebhook AgentJobRunSource = "webhook"
)

// AgentJobRunStart is a run to log in the run log (ADR 0x064).
type AgentJobRunStart struct {
	UserID uuid.UUID
	// AgentJobID is nil for a run without an agent job (AgentJobRunWebhook).
	AgentJobID *uuid.UUID
	Source     AgentJobRunSource
	StartedAt  time.Time
}

// AgentJobRunWindow is the runs a user started after Since: what the per-user run limit counts.
type AgentJobRunWindow struct {
	Since time.Time
	// StartedAt has one entry per run, oldest first.
	StartedAt []time.Time
	BySource  map[AgentJobRunSource]int
}

// Count is how many runs started in the window.
func (w AgentJobRunWindow) Count() int { return len(w.StartedAt) }
