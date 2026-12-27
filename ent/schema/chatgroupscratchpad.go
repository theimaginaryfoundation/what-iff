package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

// ChatGroupScratchpad is the scratchpad a personality keeps in a shared sandbox (a ChatGroup with
// context_scope sandbox): SandboxScratchpad's counterpart for chats that share one. Every chat of the
// sandbox that runs as this personality reads and writes this row instead of one of its own.
//
// It is a table of its own, rather than a second kind of SandboxScratchpad row, so both keep required
// foreign keys: a scratchpad belongs to exactly one chat or exactly one shared sandbox.
//
// As on SandboxScratchpad, the edges are one-way and cascade from the group, the personality and the
// account, and Unique() on them is ent's many-to-one.
type ChatGroupScratchpad struct {
	ent.Schema
}

func (ChatGroupScratchpad) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("id", uuid.UUID{}).Default(uuid.New).Immutable(),
		field.UUID("user_id", uuid.UUID{}).Immutable(),
		field.UUID("group_id", uuid.UUID{}).Immutable(),
		field.UUID("personality_id", uuid.UUID{}).Immutable(),
		field.Text("content").Default(""),
	}
}

func (ChatGroupScratchpad) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("owner", User.Type).
			Field("user_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("group", ChatGroup.Type).
			Field("group_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("personality", Personality.Type).
			Field("personality_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

func (ChatGroupScratchpad) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("group_id", "personality_id").Unique(),
	}
}

func (ChatGroupScratchpad) Mixin() []ent.Mixin {
	return []ent.Mixin{
		TimeMixin{},
	}
}

func (ChatGroupScratchpad) Annotations() []schema.Annotation {
	return []schema.Annotation{
		schema.Comment("A personality's scratchpad in a shared sandbox, read and written by every chat in it (ADR 0x069)."),
		entsql.WithComments(true),
	}
}
