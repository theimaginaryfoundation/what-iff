package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"

	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

// BrowserSession is a thread's shared browser (ADR 0x066). The browser itself runs on a browser
// host; the row says where, so the turn's worker and the person's live view can each attach to it
// from any API instance. Closed rows are kept: who had a browser, and for how long.
type BrowserSession struct {
	ent.Schema
}

// Fields of the BrowserSession.
func (BrowserSession) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("id", uuid.UUID{}).
			Default(uuid.New).
			Immutable(),
		field.UUID("user_id", uuid.UUID{}).
			Immutable(),
		field.UUID("chat_id", uuid.UUID{}).
			Immutable(),
		field.String("host").
			Immutable().
			Comment("The browser host that opened it: chromium or cloudflare"),
		field.String("host_session_id").
			Optional().
			Immutable(),
		field.String("context_id").
			Optional().
			Immutable().
			Comment("The browser context, on a host that shares one browser"),
		field.String("target_id").
			Comment("The tab in front"),
		field.String("document_id").
			Optional().
			Comment("The document the agent last read; its element references belong to it"),
		field.Enum("status").
			Values("open", "closed").
			Default("open"),
		field.Enum("control").
			Values("agent", "user").
			Default("agent"),
		field.JSON("approved_sites", []string{}).
			Optional().
			Comment("Sites the person let agents act on, in this browser or one before it"),
		field.JSON("activity", &modeltypes.BrowserActivity{}).
			Optional(),
		field.String("ticket_hash").
			Optional().
			Nillable().
			Sensitive().
			Comment("SHA-256 of the live view's single-use ticket"),
		field.Time("ticket_expires_at").
			Optional().
			Nillable(),
		field.Time("last_used_at").
			Default(time.Now),
		field.Time("closed_at").
			Optional().
			Nillable(),
		field.String("close_reason").
			Optional(),
	}
}

// Indexes of the BrowserSession.
func (BrowserSession) Indexes() []ent.Index {
	return []ent.Index{
		// One open browser per thread, whichever instances race to open it.
		index.Fields("chat_id").
			Unique().
			Annotations(entsql.IndexWhere("status = 'open'")),
		index.Fields("user_id", "status"),
		index.Fields("status", "last_used_at"),
		index.Fields("ticket_hash"),
	}
}

// Edges of the BrowserSession.
func (BrowserSession) Edges() []ent.Edge {
	return nil
}

// Mixin of the BrowserSession.
func (BrowserSession) Mixin() []ent.Mixin {
	return []ent.Mixin{
		TimeMixin{},
	}
}
