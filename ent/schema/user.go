package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

// User holds the schema definition for the User entity.
type User struct {
	ent.Schema
}

// Fields of the User.
func (User) Fields() []ent.Field {
	return append([]ent.Field{
		field.UUID("id", uuid.UUID{}).
			Default(uuid.New).
			Immutable(),
		field.String("username").
			Unique().
			MinLen(3).
			MaxLen(50),
		field.String("email").
			Unique().
			MaxLen(255),
		field.String("password_hash").
			Sensitive().
			NotEmpty(),
		field.String("first_name").
			Optional().
			MaxLen(50),
		field.String("last_name").
			Optional().
			MaxLen(50),
		field.String("timezone").
			Default("America/New_York").
			MaxLen(64).
			Comment("IANA timezone for scheduling (e.g. America/New_York)"),
		field.String("current_timezone").
			Optional().
			MaxLen(64).
			Comment("IANA timezone the user's browser last reported (best effort). Jobs with follow_user_timezone run in it instead of their own timezone."),
		field.JSON("current_timezone_changes", []modeltypes.TimezoneChange{}).
			Optional().
			Comment("Recent changes of current_timezone (last 24h), used to notice devices that keep disagreeing"),
		field.Time("current_timezone_reported_at").
			Optional().
			Nillable().
			Comment("When the browser made the report current_timezone came from; an older report is ignored so a slow request cannot undo a newer one"),
		field.Time("timezone_following_paused_at").
			Optional().
			Nillable().
			Comment("Set when current_timezone flapped between devices: reports are ignored and following jobs use their own timezone until the user resumes"),
		field.Enum("status").
			Values("active", "inactive").
			Default("active").
			Comment("User account status (active, inactive)"),
		field.Bool("enable_experimental_models").
			Default(false).
			Comment("When true, user can see and use google/zai (Gemini/GLM) models"),
		field.Time("last_login").
			Optional().
			Nillable(),
		field.Time("last_seen").
			Optional().
			Nillable(),
		field.Time("terms_accepted_at").
			Optional().
			Nillable().
			Comment("Timestamp when user accepted Terms of Service"),
		field.String("refresh_token_id").
			Optional().
			Sensitive(),
		// Set while the account is scheduled for deletion (internal/accountdeletion): the account
		// is locked until then, and the purge runs after it. Restoring clears it. Kept on the user
		// row, which every authenticated request already loads, so the lock costs no extra query.
		field.Time("deletion_scheduled_for").
			Optional().
			Nillable().
			Comment("When the account's scheduled deletion runs; null when none is scheduled"),
	}, userPrivateFields()...)
}

// Edges of the User.
func (User) Edges() []ent.Edge {
	return append([]ent.Edge{
		edge.To("roles", Role.Type).
			Comment("User roles for authorization (many-to-many)"),
		edge.To("jobs", Job.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("agent_jobs", AgentJob.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("chats", Chat.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("memories", Memory.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("preferences", UserPreference.Type).
			Unique().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("personalities", Personality.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("file_attachments", FileAttachment.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("rituals", Ritual.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("moods", Mood.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("mcp_servers", MCPServer.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("mcp_oauth_sessions", MCPOAuthSession.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("webhook_tokens", WebhookToken.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("personality_gen_flows", PersonalityGenFlow.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("safety_violation_events", SafetyViolationEvent.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		// Discord relay bots. Cascade so deleting a user removes their bots, and through
		// them their bindings and message links. See ent/schema/discord.go.
		edge.To("discord_bots", DiscordBot.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		// Buzz relay identities. Cascade so deleting a user removes their personas' Buzz keys,
		// and through them communities, bindings and message links. See ent/schema/buzz.go.
		edge.To("buzz_agents", BuzzAgent.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		// Slack relay apps. Cascade so deleting a user removes their personas' Slack apps, and
		// through them bindings and message links. See ent/schema/slack.go.
		edge.To("slack_apps", SlackApp.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		// Remote sync settings. Cascade so deleting a user removes the stored token and,
		// through it, the thread and message links. See ent/schema/remotesync.go.
		edge.To("remote_syncs", RemoteSync.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		// Entity wiki pages written by agents (ADR 0x034). Cascade with the account.
		edge.To("agent_entities", AgentEntity.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}, userPrivateEdges()...)
}

// Mixin of the User.
func (User) Mixin() []ent.Mixin {
	return []ent.Mixin{
		TimeMixin{},
	}
}
