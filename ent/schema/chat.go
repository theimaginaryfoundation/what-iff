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

// Chat holds the schema definition for the Chat entity.
// It represents a named chat session that allows users to maintain specific contexts for particular tasks.
type Chat struct {
	ent.Schema
}

// Fields of the Chat.
func (Chat) Fields() []ent.Field {
	return append([]ent.Field{
		field.UUID("id", uuid.UUID{}).
			Default(uuid.New).
			Immutable(),
		field.String("name").
			NotEmpty().
			MaxRuneLen(200).
			Comment("Name of the chat session, auto-generated from first message but user can edit"),
		field.String("response_id").
			Optional().
			Comment("Most recent OpenAI response ID for assistant messages to support traceability"),
		field.Text("checkpoint_summary").
			Optional().
			Comment("Compact conversation summary used to seed a new Responses thread after checkpointing"),
		field.Time("checkpoint_started_at").
			Optional().
			Nillable().
			Comment("Set while a checkpoint (scratchpad, memory and summary pass) runs for this chat, so only one runs at a time; cleared when it ends and ignored once stale"),
		field.Int("checkpoint_user_message_count").
			Default(0).
			Comment("Total number of user messages processed at the last checkpoint; used to compute messages-since-checkpoint"),
		field.Time("last_message_time").
			Optional().
			Nillable().
			Comment("Timestamp of the most recent message in this chat, used for sorting chats by activity"),
		field.Time("last_checkpoint_at").
			Optional().
			Nillable().
			Comment("Timestamp of the most recent checkpoint rollover; used to scope history loads to the current checkpoint period"),
		field.Strings("disabled_tools").
			Optional().
			Comment("Tool names the user has explicitly disabled for this chat; nil/empty means all default tools are enabled"),
		field.Strings("tags").
			Optional().
			Validate(modeltypes.ValidateChatTags).
			Comment("User-defined labels for this chat thread; max 10 tags with max 10 characters per tag"),
		// Whether this chat's replies are read aloud as they arrive (ADR 0x052 §9): NULL follows
		// the personality's voice_autoplay.
		field.Bool("voice_autoplay").
			Optional().
			Nillable(),
		field.Bool("is_favorite").
			Default(false).
			Comment("Whether this thread is marked as a user favorite"),
		field.Bool("is_auto_mood").
			Default(true).
			Comment("Whether mood selection is automatic for this chat; true keeps mood tools enabled while active_mood stores the current effective mood"),
		field.Bool("archived").
			Default(false).
			Comment("When true, thread is hidden from default lists; list with archived=true to browse the archive"),
		field.String("source").
			Optional().
			Comment("Origin of chat, e.g. 'openai'/'anthropic' for imported conversation exports"),
		field.String("import_hash").
			Optional().
			Comment("Per-conversation dedup hash (sha256 of conversationID from the export); set on imported chats"),
		field.Enum("context_scope").
			Values("account", "sandbox").
			Default("account").
			Comment("How much of the account the chat may read (models.ContextScope). 'account' (the default) reads everything, as any chat. 'sandbox' reads nothing outside itself: only memories created in it, no other conversations, scratchpad or account-wide files, jobs, skills or personalities, and it writes only Chat-scoped memories. Set at creation; a chat can leave the sandbox but never enter one later."),
		field.String("rehydration_state").
			Optional().
			Comment("Lazy-summarization lifecycle for imported threads: ''/'pending'/'processing'/'ready'/'failed', or 'stale' when remote sync appended more past the summary than a reply reads (the next use catches it up). Empty means no rehydration needed (e.g. native threads)"),
		field.Enum("context_depth").
			Values("standard", "extended").
			Optional().
			Nillable().
			Comment("Context depth (ADR 0x056): how much a turn retrieves before it runs. NULL means not set (follow the personality)."),
		// Branch lineage (thread forks, ADR 0x063). Plain columns, not edges, so a branch outlives its
		// parent: deleting the original thread must not cascade into (or orphan-null) its branches.
		field.UUID("forked_from_chat_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("Thread this chat was branched from; nil for non-branch threads. The parent may since have been deleted"),
		field.UUID("forked_from_message_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("Message in the parent thread at which this branch diverged"),
		field.UUID("group_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("The folder or shared sandbox the chat is in (ChatGroup, ADR 0x069); NULL for none"),
	}, turnSettingFields("thread")...)
}

// Edges of the Chat.
func (Chat) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("owner", User.Type).
			Ref("chats").
			Unique().
			Required(),
		edge.To("messages", ChatMessage.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("memories", Memory.Type).
			Annotations(entsql.OnDelete(entsql.SetNull)),
		edge.To("agent_jobs", AgentJob.Type).
			Annotations(entsql.OnDelete(entsql.SetNull)),
		edge.To("safety_violation_events", SafetyViolationEvent.Type).
			Annotations(entsql.OnDelete(entsql.SetNull)),
		edge.To("mcp_servers", MCPServer.Type),
		// Files of the user's this chat's agent may change (ADR 0x046).
		edge.To("file_edit_grants", FileEditGrant.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("model", Model.Type).
			Unique(),
		edge.To("personality", Personality.Type).
			Unique(),
		// The folder or shared sandbox the chat is in; deleting it leaves the chat (ADR 0x069).
		edge.From("group", ChatGroup.Type).
			Ref("chats").
			Field("group_id").
			Unique(),
		// Optional: the mood currently active for this conversation.
		edge.To("active_mood", Mood.Type).
			Unique(),
	}
}

// Indexes of the Chat.
func (Chat) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("name"),
		// The owner FK alone: ent puts fields before edge columns, so the composites below
		// lead with last_message_time / import_hash and can't seek by owner.
		index.Edges("owner"),
		index.Edges("owner").Fields("last_message_time"),
		index.Edges("owner").Fields("import_hash").Unique(),
		index.Edges("owner").Fields("forked_from_chat_id"),
		index.Fields("group_id"),
	}
}

// Mixin of the Chat.
func (Chat) Mixin() []ent.Mixin {
	return []ent.Mixin{
		TimeMixin{},
	}
}
