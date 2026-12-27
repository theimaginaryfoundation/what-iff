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

// SandboxScratchpad is the scratchpad a personality keeps inside one sandboxed chat. A sandboxed
// chat must neither read nor write the personality's own scratchpad (Personality.scratchpad, shared
// by every chat of the personality), so it gets one of these instead: the same working notes, kept
// apart, for this chat and this personality only. Switching the chat to another personality starts
// (or returns to) that personality's own row; leaving the sandbox deletes the chat's rows, since the
// chat then reads the personality's scratchpad and can never be sandboxed again.
//
// A chat in a shared sandbox (ChatGroup) has no rows here while it is in one: it uses the shared
// sandbox's scratchpad (ChatGroupScratchpad).
//
// The edges are one-way, with the foreign keys and cascades on this table, so deleting the chat,
// the personality or the account removes the row. Unique() on an edge bound to a field is ent's
// many-to-one: each row has one owner, one chat and one personality, while a user, chat or
// personality can have many rows (ent requires it for an edge with Field). The only uniqueness
// constraint is the (chat_id, personality_id) index: one row per personality per sandboxed chat.
type SandboxScratchpad struct {
	ent.Schema
}

func (SandboxScratchpad) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("id", uuid.UUID{}).Default(uuid.New).Immutable(),
		field.UUID("user_id", uuid.UUID{}).Immutable(),
		field.UUID("chat_id", uuid.UUID{}).Immutable(),
		field.UUID("personality_id", uuid.UUID{}).Immutable(),
		field.Text("content").Default(""),
	}
}

func (SandboxScratchpad) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("owner", User.Type).
			Field("user_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("chat", Chat.Type).
			Field("chat_id").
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

func (SandboxScratchpad) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("chat_id", "personality_id").Unique(),
	}
}

func (SandboxScratchpad) Mixin() []ent.Mixin {
	return []ent.Mixin{
		TimeMixin{},
	}
}

func (SandboxScratchpad) Annotations() []schema.Annotation {
	return []schema.Annotation{
		schema.Comment("A personality's scratchpad inside one sandboxed chat, kept apart from Personality.scratchpad."),
		entsql.WithComments(true),
	}
}
