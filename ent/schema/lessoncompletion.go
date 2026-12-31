package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

// LessonCompletion records that an account finished a learning center lesson (ADR 0x068).
//
// The edge to User is one-way. The foreign key and its cascade live on this
// table, so deleting an account deletes its completions, and the User schema
// does not change.
type LessonCompletion struct {
	ent.Schema
}

func (LessonCompletion) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("id", uuid.UUID{}).Default(uuid.New).Immutable(),
		field.UUID("user_id", uuid.UUID{}).Immutable(),
		// The lesson's slug in the web app's catalogue, which the server does not
		// know; internal/learning checks its form.
		field.String("lesson_id").NotEmpty().Immutable(),
	}
}

func (LessonCompletion) Edges() []ent.Edge {
	return []ent.Edge{
		// Unique: a completion has one owner. An owner can have many completions.
		edge.To("owner", User.Type).
			Field("user_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

func (LessonCompletion) Indexes() []ent.Index {
	return []ent.Index{
		// A lesson is finished once, however many times it is reported.
		index.Fields("user_id", "lesson_id").Unique(),
	}
}

func (LessonCompletion) Mixin() []ent.Mixin { return []ent.Mixin{TimeMixin{}} }
