package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

// AgentJobRun is one agent-job run that started (ADR 0x064): what the per-user limit on runs in a
// rolling window counts. It is a log of starts, not of outcomes, and holds no content. Rows older
// than a day are deleted as later runs are logged (datastore.agentJobRunRetention).
//
// user_id and agent_job_id are plain columns, with no foreign key: deleting a job must not give its
// owner's runs back, and the account purge has its own step for the table.
type AgentJobRun struct {
	ent.Schema
}

// Fields of the AgentJobRun.
func (AgentJobRun) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("id", uuid.UUID{}).
			Default(uuid.New).
			Immutable(),
		field.UUID("user_id", uuid.UUID{}).
			Immutable().
			Comment("Whose run it was; the limit is per user"),
		field.UUID("agent_job_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable().
			Comment("The agent job that ran; NULL for a webhook's background run, which has none"),
		field.Enum("source").
			Values("scheduled", "manual", "webhook").
			Immutable().
			Comment("What started the run: its schedule (deferred retries and catch-up runs too), Run now, or a webhook background message"),
		field.Time("started_at").
			Default(time.Now).
			Immutable().
			Comment("When the run started; it leaves the window one window length later"),
	}
}

// Indexes of the AgentJobRun: the limit reads a user's recent runs, the clean-up deletes by age.
func (AgentJobRun) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("user_id", "started_at"),
		index.Fields("started_at"),
	}
}
