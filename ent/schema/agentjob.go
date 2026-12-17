package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"

	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

// AgentJob holds the schema definition for the AgentJob entity.
// It represents a scheduled, semi-autonomous agent task that will execute in the future.
type AgentJob struct {
	ent.Schema
}

// Fields of the AgentJob.
func (AgentJob) Fields() []ent.Field {
	return append([]ent.Field{
		field.UUID("id", uuid.UUID{}).
			Default(uuid.New).
			Immutable(),
		field.String("title").
			Optional().
			Nillable().
			Comment("Optional user-facing title for the job"),
		field.Text("prompt").
			NotEmpty().
			Comment("Prompt used to initiate the job run"),
		field.Text("schedule_input").
			NotEmpty().
			Comment("User-provided natural language schedule input"),
		field.Enum("schedule_type").
			Values("cron", "at", "repeat").
			Comment("Whether this job is scheduled by a cron expression, a one-off run_at time, or a fixed number of runs at a fixed interval (repeat)"),
		field.String("schedule").
			Optional().
			Nillable().
			Comment("Quartz cron expression when schedule_type=cron"),
		field.Time("run_at").
			Optional().
			Nillable().
			Comment("Absolute time to run once when schedule_type=at"),
		field.String("timezone").
			Default("UTC").
			NotEmpty().
			Comment("IANA timezone used to interpret recurring schedules (cron). Absolute timestamps (run_at/next_run_at/last_run_at) are stored as UTC instants."),
		field.Bool("follow_user_timezone").
			Default(false).
			Comment("When true, recurring schedules run in the owner's current_timezone (when known) instead of timezone, so a job follows the user while they travel"),
		field.Enum("status").
			Values("active", "paused", "complete", "failed", "needs_values").
			Default("active").
			Comment("Current job status"),
		field.Time("next_run_at").
			Optional().
			Nillable().
			Comment("Next scheduled run time (best-effort preview)"),
		field.Time("last_run_at").
			Optional().
			Nillable().
			Comment("Most recent run time"),
		field.String("last_run_timezone").
			Optional().
			Nillable().
			Comment("IANA timezone the schedule was in when the job last ran; used to avoid re-running a slot after the timezone changes"),
		field.String("last_error").
			Optional().
			Nillable().
			Comment("Last error encountered during execution"),
		field.Int("run_count").
			Default(0).
			NonNegative().
			Comment("Total number of times this job has executed"),
		field.Int("repeat_interval_minutes").
			Optional().
			Nillable().
			Positive().
			Comment("Minutes between runs when schedule_type=repeat"),
		field.Int("repeat_max_runs").
			Optional().
			Nillable().
			Positive().
			Comment("How many runs a repeat series has when schedule_type=repeat; the job completes after the last one"),
		field.Int("repeat_run_count").
			Default(0).
			NonNegative().
			Comment("Runs done in the current repeat series (run_count counts every run the job ever made)"),
		field.UUID("personality_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("Optional personality override applied for this job run"),
		field.UUID("model_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("Optional model override applied for this job run"),
		field.JSON("parameters", []modeltypes.JobParameter{}).
			Optional().
			Comment("Definitions of the prompt's {{name}} placeholders (ADR 0x044); shared with the job"),
		field.JSON("parameter_values", modeltypes.JobParameterValues{}).
			Optional().
			Comment("The owner's parameter values by name (ADR 0x044); never published"),
		field.UUID("run_claim_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("Claim held by the run executing now, on whichever instance (ADR 0x053); nil when none"),
		field.Time("run_claimed_until").
			Optional().
			Nillable().
			Comment("When run_claim_id lapses unless renewed; a claim past it is free to take (a crashed run)"),
	}, turnSettingFields("agent job")...)
}

// Edges of the AgentJob.
func (AgentJob) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("owner", User.Type).
			Ref("agent_jobs").
			Unique().
			Required(),
		edge.From("chat", Chat.Type).
			Ref("agent_jobs").
			Unique(),
		edge.To("rituals", Ritual.Type),
	}
}

// Indexes of the AgentJob.
func (AgentJob) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("status"),
		index.Fields("next_run_at"),
		index.Edges("owner").Fields("status"),
	}
}

// Mixin of the AgentJob.
func (AgentJob) Mixin() []ent.Mixin {
	return []ent.Mixin{
		TimeMixin{},
	}
}
