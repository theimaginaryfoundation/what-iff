package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"

	"github.com/google/uuid"

	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

// CompactionLoadedMemory is one memory that was live in the compacted conversation segment
// (prefetched or pulled in via find_context). Captured so the audit shows exactly what context
// had accumulated at compaction time — the accumulation the merger is meant to compact.
type CompactionLoadedMemory struct {
	MemoryID   *uuid.UUID `json:"memory_id,omitempty"`
	Content    string     `json:"content"`
	Scope      string     `json:"scope"`
	Confidence float64    `json:"confidence,omitempty"`
}

// CompactionLoadedContext is one piece of non-memory context that was live in the compacted
// segment: an entity page, a conversation summary, an agent file or a chunk of one, or part of a
// conversation (type entity|summary|file|thread). Content is an excerpt, not the full text.
type CompactionLoadedContext struct {
	Type    string `json:"type"`
	Ref     string `json:"ref,omitempty"`
	Name    string `json:"name,omitempty"`
	Via     string `json:"via,omitempty"`
	Content string `json:"content,omitempty"`
}

// CompactionEvent is the append-only audit record for one conversation checkpoint ("compaction").
// It treats a compaction like a PR: it captures the before/after of both the conversation summary
// and the personality scratchpad (via FK-referenced CheckpointSnapshot rows), the full set of loaded
// memories, memories newly created during the compaction, and — through the merge_events edge —
// every merge/link that changed *existing* agent state. Purely additive: the live summary/scratchpad
// still live on Chat/Personality; nothing here changes the read path.
type CompactionEvent struct {
	ent.Schema
}

func (CompactionEvent) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("id", uuid.UUID{}).
			Default(uuid.New).
			Immutable(),
		field.UUID("user_id", uuid.UUID{}).
			Comment("Owner"),
		field.UUID("chat_id", uuid.UUID{}).
			Comment("Thread that was compacted"),
		field.UUID("personality_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("Active personality at compaction time (the scratchpad owner)"),
		field.UUID("assistant_message_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("Assistant message whose turn tripped the checkpoint"),
		field.String("provider").
			Optional().
			Comment("Archival provider family that ran the checkpoint: OpenAI or Claude"),
		field.String("reason").
			Optional().
			Comment("Checkpoint decision reason (token budget / message count / etc.)"),
		// FK columns to CheckpointSnapshot, surfaced through the edges below.
		field.UUID("old_summary_id", uuid.UUID{}).Optional().Nillable(),
		field.UUID("new_summary_id", uuid.UUID{}).Optional().Nillable(),
		field.UUID("old_scratchpad_id", uuid.UUID{}).Optional().Nillable(),
		field.UUID("new_scratchpad_id", uuid.UUID{}).Optional().Nillable(),
		field.JSON("loaded_memories", []CompactionLoadedMemory{}).
			Optional().
			Comment("Snapshot of every memory loaded into the compacted segment (prefetch + find_context)"),
		field.JSON("loaded_context", []CompactionLoadedContext{}).
			Optional().
			Comment("Non-memory context loaded into the compacted segment: entities, summaries, files and conversation chunks, by type"),
		field.JSON("created_memories", []CompactionLoadedMemory{}).
			Optional().
			Comment("Memories newly created during this compaction (singleton extractions or all-new collapses); not merge events"),
		// The extraction step's self-notes log (ADR 0x058). Kept here, on the audit record, so it is
		// never a memory and recall never returns it.
		field.JSON("extraction_log", &modeltypes.ExtractionLog{}).
			Optional().
			Comment("What memory extraction did this checkpoint: tool calls, memories touched, skips and why"),
	}
}

func (CompactionEvent) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("old_summary", CheckpointSnapshot.Type).
			Unique().
			Field("old_summary_id"),
		edge.To("new_summary", CheckpointSnapshot.Type).
			Unique().
			Field("new_summary_id"),
		edge.To("old_scratchpad", CheckpointSnapshot.Type).
			Unique().
			Field("old_scratchpad_id"),
		edge.To("new_scratchpad", CheckpointSnapshot.Type).
			Unique().
			Field("new_scratchpad_id"),
		// Merge/link events that changed existing memories. FK lives on MemoryMergeEvent
		// (compaction_event_id); SetNull so pruning a compaction event never destroys merge history.
		edge.To("merge_events", MemoryMergeEvent.Type).
			Annotations(entsql.OnDelete(entsql.SetNull)),
	}
}

func (CompactionEvent) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("user_id", "created_at"),
		index.Fields("chat_id"),
	}
}

func (CompactionEvent) Mixin() []ent.Mixin {
	return []ent.Mixin{
		TimeMixin{},
	}
}
