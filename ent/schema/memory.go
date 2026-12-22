package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

// Memory holds the schema definition for the Memory entity.
type Memory struct {
	ent.Schema
}

type MemoryChainMetadata struct {
	DuplicateCount          int         `json:"duplicate_count"`
	VerifiedTimestampsFirst []time.Time `json:"verified_timestamps_first,omitempty"`
	VerifiedTimestampsLast  []time.Time `json:"verified_timestamps_last,omitempty"`
	MergedFromMemoryIDs     []uuid.UUID `json:"merged_from_memory_ids,omitempty"`
}

// Fields of the Memory.
func (Memory) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("id", uuid.UUID{}).
			Default(uuid.New).
			Immutable(),
		// Backs the owner edge so indexes can lead with it (ent puts plain fields before edge
		// columns). StorageKey keeps the column ent created for the edge.
		field.UUID("owner_id", uuid.UUID{}).
			StorageKey("user_memories"),
		field.Text("content").
			NotEmpty().
			Comment("The actual memory content"),
		field.Enum("scope").
			Values("User", "Chat", "Summary").
			Comment("Whether the memory is user-global, chat-specific, or the singleton summary for a chat"),
		field.Enum("type").
			Values("Context").
			Default("Context").
			Comment("Memory type classification for API-level grouping"),
		field.Enum("status").
			Values("active", "inactive").
			Default("active").
			Comment("Lifecycle status for soft-unlisting merged/obsolete memories"),
		field.Float("confidence").
			Default(0.6).
			Min(0).
			Max(1).
			Comment("Stored confidence in [0,1]. The extraction/merge LLM emits coarse buckets mapped to anchors (low=0.3, medium=0.6, high=0.9); other signals (e.g. the reconfirmation tally) can refine it to finer values."),
		field.Enum("provenance").
			Values("user", "external").
			Default("user").
			Comment("Where the memory came from. 'user' (the default) is the account owner's own conversation or the memory manager; 'external' was learned from people outside the account, in a relay thread (Discord, Buzz or Slack), and is unverified."),
		field.String("source_speaker").
			Optional().
			Nillable().
			Comment("For an external memory, the display name of the person it came from, as labelled in the relay thread; null when unknown or when merged members disagreed."),
		field.String("source_platform").
			Optional().
			Nillable().
			Comment("For an external memory, the relay service it came from: Discord, Buzz or Slack; null when unknown (memories from before it was recorded) or when merged members disagreed."),
		field.JSON("chain_metadata", &MemoryChainMetadata{}).
			Optional().
			Comment("Chain-of-trust metadata for merged memory lineages"),
		field.UUID("link_group_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("Groups related-but-distinct memories that share a topic/event across different functional registers (technical/emotional/narrative/etc). Unlike a merge, linked members keep ALL their surfaces and stay active + searchable; this only cross-references them. V1: a memory belongs to at most one link group."),
		field.Bool("starred").
			Default(false).
			Comment("Whether the memory is starred by the user"),
		field.UUID("pinned_personality_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("Optional personality ID to pin this User-scoped memory to. When set, only this personality can access the memory. When null, all personalities can access it."),
		field.Time("archived_at").
			Optional().
			Nillable().
			Comment("When an agent archived this memory with archive_memory (ADR 0x036). The memory is then inactive, like one the user archived or a merge retired, so it is out of recall and the default listing; this says an agent did it. Cleared when the memory is restored."),
		field.UUID("archived_by_personality_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("The personality of the conversation that archived the memory, if it had one. A plain id (no edge), so the record survives the personality's deletion."),
		field.UUID("archived_by_chat_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("The conversation that archived the memory. A plain id (no edge), so the record survives the conversation's deletion."),
		field.Time("created_at").
			Immutable().
			Default(time.Now),
		field.Time("updated_at").
			Default(time.Now).
			UpdateDefault(time.Now).
			Annotations(entsql.Default("CURRENT_TIMESTAMP")),
	}
}

// Edges of the Memory.
func (Memory) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("owner", User.Type).
			Ref("memories").
			Field("owner_id").
			Unique().
			Required(),
		edge.From("chat", Chat.Type).
			Ref("memories").
			Unique(),
		edge.To("pinned_personality", Personality.Type).
			Unique().
			Field("pinned_personality_id"),
	}
}

// Indexes of the Memory.
func (Memory) Indexes() []ent.Index {
	return []ent.Index{
		// The owner FK alone: ent puts fields before edge columns, so (scope, owner) below
		// can't seek by owner.
		index.Edges("owner"),
		index.Edges("owner").Fields("scope"),
		// Memory list pages: one owner's rows by status, newest first (or recently updated).
		// The count and the other filters ride on the same range.
		index.Fields("owner_id", "status", "created_at"),
		index.Fields("owner_id", "status", "updated_at"),
		// The chat FK: per-chat listings and chat deletes would otherwise scan the table.
		index.Edges("chat"),
		index.Fields("pinned_personality_id"),
		index.Fields("link_group_id"),
	}
}
