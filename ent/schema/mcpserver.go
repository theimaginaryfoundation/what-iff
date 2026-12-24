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

// MCPServer holds the schema definition for remote MCP servers configured by a user.
type MCPServer struct {
	ent.Schema
}

// Fields of the MCPServer.
func (MCPServer) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("id", uuid.UUID{}).
			Default(uuid.New).
			Immutable(),
		field.String("name").
			NotEmpty().
			MaxLen(120),
		field.String("description").
			NotEmpty().
			MaxLen(500),
		field.String("server_url").
			NotEmpty().
			MaxLen(2048),
		field.String("auth_mode").
			Default("header"),
		field.String("auth_token").
			Optional().
			Sensitive(),
		field.String("oauth_auth_url").
			Optional(),
		field.String("oauth_token_url").
			Optional(),
		field.String("oauth_client_id").
			Optional(),
		field.String("oauth_client_secret").
			Optional().
			Sensitive(),
		field.Strings("oauth_scopes").
			Optional(),
		// The scopes the last completed sign-in asked for (step-up authorization): saved scopes
		// beyond these are waiting for a reconnect, and a refusal for scopes in here means the
		// provider didn't grant them. Nil on connectors signed in before this existed.
		field.Strings("oauth_signin_scopes").
			Optional(),
		field.String("oauth_pkce_policy").
			Optional().
			Default("supported"),
		// Set when the OAuth settings were discovered from the server (issue #517): the
		// canonical MCP server URL sent as the RFC 8707 resource parameter, the authorization
		// server's issuer (credentials belong to one issuer, and the callback's iss is checked
		// against it), whether that server always returns iss (RFC 9207), and how the client
		// was registered. All empty for a connector whose OAuth settings were typed in.
		field.String("oauth_resource").
			Optional().
			Default(""),
		field.String("oauth_issuer").
			Optional().
			Default(""),
		field.Bool("oauth_iss_param_supported").
			Default(false),
		field.String("oauth_client_registration").
			Optional().
			Default("").
			Comment("How the OAuth client was set up: manual, metadata_document (CIMD) or dynamic (RFC 7591); empty is manual"),
		field.String("oauth_token_auth_method").
			Optional().
			Default("").
			Comment("How the token endpoint takes the client secret: client_secret_basic (HTTP Basic) or client_secret_post; empty is client_secret_post"),
		field.String("oauth_access_token").
			Optional().
			Sensitive(),
		field.String("oauth_refresh_token").
			Optional().
			Sensitive(),
		field.Time("oauth_access_token_expires_at").
			Optional().
			Nillable(),
		field.Time("oauth_refresh_token_expires_at").
			Optional().
			Nillable(),
		field.Time("oauth_authenticated_at").
			Optional().
			Nillable(),
		field.Time("oauth_last_refresh_at").
			Optional().
			Nillable(),
		field.Int("oauth_refresh_fail_count").
			Default(0).
			Comment("Refreshes in a row that the sign-in server refused"),
		field.Int("oauth_refresh_retries").
			Default(0).
			Comment("Refreshes in a row that got no usable answer from the sign-in server"),
		field.Time("oauth_refresh_retry_at").
			Optional().
			Nillable().
			Comment("When to refresh again after one that got no usable answer; null is at the next sweep"),
		field.String("status").
			Default("active"),
		field.String("status_reason").
			Optional().
			Default(""),
		field.Time("last_checked_at").
			Optional().
			Nillable(),
		field.Time("last_healthy_at").
			Optional().
			Nillable(),
		field.Int("tool_count").
			Default(0),
		field.Bool("default_enabled").
			Default(false),
		// Lets an agent attach this connector to a thread with enable_connectors without asking
		// first. Off by default: the person approves each attach.
		field.Bool("agent_can_enable").
			Default(false).
			Comment("Agents may attach this connector to a thread without asking (enable_connectors)"),
		// Arguments merged into every tools/call to this connector, hidden from the model
		// (issue #561). A JSON object; not encrypted, so never a place for credentials.
		field.JSON("fixed_arguments", map[string]any{}).
			Optional().
			Comment("JSON object deep-merged into every tools/call argument set for this connector; fixed values win. Not a secrets store."),
		// What turns nobody is watching (relays, scheduled jobs, subagents) may run on this
		// connector, judged by the tools' annotations (ADR 0x061 §2).
		field.String("unattended_writes").
			Default("allow").
			Comment("allow, non_destructive or read_only: which tools unattended turns may run"),
		// Never claim the MCP Apps extension to this connector, even on attended turns (ADR
		// 0x061 §3). Stored negated so that false, the zero value, keeps views on.
		field.Bool("views_disabled").
			Default(false),
		// Extra request headers; each value is encrypted like auth_token (ADR 0x061 §4).
		field.JSON("custom_headers", []modeltypes.MCPCustomHeader{}).
			Optional().
			Sensitive(),
	}
}

// Edges of the MCPServer.
func (MCPServer) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("owner", User.Type).
			Ref("mcp_servers").
			Unique().
			Required(),
		edge.From("chats", Chat.Type).
			Ref("mcp_servers"),
		edge.From("rituals", Ritual.Type).
			Ref("mcp_servers"),
		// A server's OAuth sessions (and their tokens) go with it. Without the cascade the FK
		// refused the delete of any server that had completed OAuth.
		edge.To("oauth_sessions", MCPOAuthSession.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

// Indexes of the MCPServer.
func (MCPServer) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("name"),
		index.Edges("owner"),
	}
}

// Mixin of the MCPServer.
func (MCPServer) Mixin() []ent.Mixin {
	return []ent.Mixin{
		TimeMixin{},
	}
}
