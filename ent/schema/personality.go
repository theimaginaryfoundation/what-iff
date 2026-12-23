package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"github.com/google/uuid"
)

// Personality holds the schema definition for the Personality entity.
type Personality struct {
	ent.Schema
}

// PersonalityThumbnailCircle stores normalized portrait framing metadata used
// for circular thumbnail rendering in clients.
type PersonalityThumbnailCircle struct {
	CX float64 `json:"cx"`
	CY float64 `json:"cy"`
	R  float64 `json:"r"`
}

// Fields of the Personality.
func (Personality) Fields() []ent.Field {
	return append([]ent.Field{
		field.UUID("id", uuid.UUID{}).
			Default(uuid.New).
			Immutable(),
		field.String("name").
			NotEmpty().
			Comment("The name of the personality"),
		field.Text("system_prompt").
			NotEmpty().
			Comment("The system prompt for the personality"),
		field.Text("scratchpad").
			Default("").
			Comment("A free-form scratchpad for the personality to use for storing information and customizing it's own prompt and behavior."),
		field.JSON("scratchpad_history", []string{}).
			Default([]string{}).
			Comment("History of previous scratchpad states with the most recent entry first.").
			Annotations(entsql.Default("[]")),
		field.String("archival_model").
			Default("").
			Comment("Deprecated: retained for schema compatibility; ignored by the server."),
		field.Text("scratchpad_update_prompt").
			Default("").
			Comment("Optional custom prompt for scratchpad update during checkpoints; empty uses the app default."),
		field.Text("memory_search_prompt").
			Default("").
			Comment("Deprecated: retained for schema compatibility; ignored by the server."),
		field.Text("memory_write_prompt").
			Default("").
			Comment("Deprecated: retained for schema compatibility; ignored by the server."),
		field.Bool("auto_pin_memories").
			Default(false).
			Comment("When enabled, new User-scoped memories created while this personality is active will be automatically pinned to this personality."),
		field.String("accent_color").
			Optional().
			Nillable().
			Comment("Optional hex color chosen by the user for persona accent styling."),
		field.JSON("thumbnail_circle", &PersonalityThumbnailCircle{}).
			Optional().
			Comment("Optional normalized circle bounds (cx, cy, r) used to focus circular personality thumbnails."),
		field.Bool("expressions_enabled").
			Default(true).
			Comment("When false, expression picking is skipped in chat and expression frames are hidden in the UI."),
		field.String("image_style").
			Default("auto").
			Comment("Preferred image generation style (e.g. 'auto', 'anime', 'none'). Used for portrait and expression grid generation."),
		// The personality's voice (ADR 0x052 §5): a speech model, one of the voices it
		// offers, and how the personality sounds. No model means no voice. Plain ids:
		// a voice whose model went away is unusable, and the page says so.
		field.UUID("voice_model_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.String("voice").
			Optional().
			Default(""),
		field.Text("voice_style").
			Optional().
			Default(""),
		// Whether the personality's replies are read aloud as they arrive, by default; a
		// chat can override it (ADR 0x052 §9).
		field.Bool("voice_autoplay").
			Default(false),
		// The model this personality's background work runs on (ADR 0x027 section 6), over the
		// account's and the deployment's choices. A plain id, like the voice's: a model that went
		// away is passed over for the next choice.
		field.UUID("background_model_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.Enum("context_depth").
			Values("standard", "extended").
			Optional().
			Nillable().
			Comment("Context depth (ADR 0x056): how much a turn retrieves before it runs. NULL means not set (standard)."),
	}, turnSettingFields("personality")...)
}

// Edges of the Personality.
func (Personality) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("user", User.Type).
			Ref("personalities").
			Unique().
			Required(),
		edge.To("file_attachments", FileAttachment.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("expressions", PersonalityExpression.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		// Optional portrait image used as the personality cover in cards and detail headers.
		// Cleared automatically when the underlying gallery image is deleted.
		edge.To("cover_image", FileAttachment.Type).
			Unique().
			Annotations(entsql.OnDelete(entsql.SetNull)),
		// M2M: a personality can have multiple moods as available "moods".
		edge.To("moods", Mood.Type),
		// Optional 1:1 passthrough of the character card (SillyTavern) this personality was imported
		// from. Separate table so hot-path personality reads never load it.
		edge.To("card", PersonalityCard.Type).
			Unique().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		// Entities pinned to this personality (ADR 0x034) go with it; global ones stay.
		edge.To("agent_entities", AgentEntity.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

// Mixin of the Personality.
func (Personality) Mixin() []ent.Mixin {
	return []ent.Mixin{
		TimeMixin{},
	}
}
