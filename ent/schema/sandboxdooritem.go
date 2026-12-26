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

// SandboxDoorItem is one memory at a sandboxed chat's door that did not simply come in. It waits for
// the owner, or it has their answer, which is also an example that steers later decisions, or the rule
// held it. That is remembered too, so asking again is not another chance to get it past the model.
//
// content is the memory as it was when it was judged. Once the memory is edited, it is judged again.
// Deleting the memory deletes the row, so nothing forgotten lives on as an example.
type SandboxDoorItem struct {
	ent.Schema
}

func (SandboxDoorItem) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("id", uuid.UUID{}).Default(uuid.New).Immutable(),
		field.UUID("user_id", uuid.UUID{}).Immutable(),
		field.UUID("chat_id", uuid.UUID{}).Immutable(),
		field.UUID("memory_id", uuid.UUID{}).Immutable(),
		field.Text("content"),
		field.Text("reason").Default("").
			Comment("Why the rule did not settle it; for the owner only."),
		field.Bool("private").Default(false).
			Comment("It looks like something told in confidence."),
		field.Enum("status").Values("waiting", "let_in", "kept_out", "held").Default("waiting"),
		field.Time("decided_at").Optional().Nillable(),
	}
}

func (SandboxDoorItem) Edges() []ent.Edge {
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
		edge.To("memory", Memory.Type).
			Field("memory_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

func (SandboxDoorItem) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("chat_id", "memory_id").Unique(),
		// A deleted memory looks its rows up by memory alone.
		index.Fields("memory_id"),
	}
}

func (SandboxDoorItem) Mixin() []ent.Mixin {
	return []ent.Mixin{TimeMixin{}}
}

func (SandboxDoorItem) Annotations() []schema.Annotation {
	return []schema.Annotation{
		schema.Comment("Memories a sandboxed chat's door rule did not settle, and the owner's rulings on them."),
		entsql.WithComments(true),
	}
}
