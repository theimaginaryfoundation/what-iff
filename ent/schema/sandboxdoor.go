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

// SandboxDoor is the door in a sandboxed chat's wall (ADR 0x067): the owner's rule, in their own
// words, for which of the account's memories may come in. No row, or a closed one, is a solid wall.
//
// The wall is one chat today. Should several chats share a sandbox, the chat_id key is what changes,
// here and in SandboxDoorItem.
//
// The edges are one-way with the cascades on this table, as in SandboxScratchpad, so the row goes
// with its chat and its account.
type SandboxDoor struct {
	ent.Schema
}

func (SandboxDoor) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("id", uuid.UUID{}).Default(uuid.New).Immutable(),
		field.UUID("user_id", uuid.UUID{}).Immutable(),
		field.UUID("chat_id", uuid.UUID{}).Immutable(),
		field.Text("rule").Default("").
			Comment("What may come in, as the owner wrote it."),
		field.Text("audience").Default("").
			Comment("Who else reads this chat, as the owner put it."),
		field.Bool("open").Default(false).
			Comment("Off keeps the rule but lets nothing in."),
	}
}

func (SandboxDoor) Edges() []ent.Edge {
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
	}
}

func (SandboxDoor) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("chat_id").Unique(),
	}
}

func (SandboxDoor) Mixin() []ent.Mixin {
	return []ent.Mixin{TimeMixin{}}
}

func (SandboxDoor) Annotations() []schema.Annotation {
	return []schema.Annotation{
		schema.Comment("The owner's rule for which account memories may come into a sandboxed chat."),
		entsql.WithComments(true),
	}
}
