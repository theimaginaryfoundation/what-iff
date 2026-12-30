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

// ChatGroup is a named set of a user's chats (ADR 0x069). What it means depends on context_scope,
// which is fixed when the group is made:
//
//   - account: a folder. It only sorts the thread list. Chats move in and out freely, and nothing a
//     chat may read changes.
//   - sandbox: a shared sandbox. Every chat in it is sandboxed and keeps its own memories, files and
//     conversation, but they share one scratchpad per personality (ChatGroupScratchpad). A chat gets
//     in only by being created in it, or by being the sandboxed chat it was made from, and out only by
//     leaving the sandbox.
//
// A chat is in at most one group (Chat.group_id). Deleting a group keeps its chats.
type ChatGroup struct {
	ent.Schema
}

func (ChatGroup) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("id", uuid.UUID{}).Default(uuid.New).Immutable(),
		field.UUID("user_id", uuid.UUID{}).Immutable(),
		field.String("name").NotEmpty().MaxRuneLen(80),
		field.Enum("context_scope").
			Values("account", "sandbox").
			Default("account").
			Immutable().
			Comment("'account': a folder, which only sorts threads. 'sandbox': a shared sandbox, whose threads are all sandboxed and share a scratchpad. Fixed at creation."),
		field.Bool("hidden").
			Default(false).
			Comment("Whether the owner has taken the group out of the sidebar. It only tidies the list: the group and its threads stay everywhere else."),
		field.String("import_hash").
			Optional().
			Comment("Dedup hash of the exported group this one was restored from, so importing the same export again finds it"),
	}
}

func (ChatGroup) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("owner", User.Type).
			Field("user_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("chats", Chat.Type).
			Annotations(entsql.OnDelete(entsql.SetNull)),
	}
}

func (ChatGroup) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("user_id", "import_hash").Unique(),
	}
}

func (ChatGroup) Mixin() []ent.Mixin {
	return []ent.Mixin{
		TimeMixin{},
	}
}

func (ChatGroup) Annotations() []schema.Annotation {
	return []schema.Annotation{
		schema.Comment("A named set of a user's chats: a folder, or a shared sandbox (ADR 0x069)."),
		entsql.WithComments(true),
	}
}
