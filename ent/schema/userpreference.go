package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"github.com/google/uuid"
)

// UserPreference holds the schema definition for the UserPreference entity.
type UserPreference struct {
	ent.Schema
}

// Fields of the UserPreference.
func (UserPreference) Fields() []ent.Field {
	return append([]ent.Field{
		field.UUID("id", uuid.UUID{}).
			Default(uuid.New).
			Immutable(),
		field.UUID("default_model", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("The default model to use for the user's new chats; unset until the account has a model it can use (ADR 0x027)"),
		field.UUID("default_personality", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("The default personality to use for the user's new chats"),
		field.Enum("theme").
			Values("light", "dark", "system").
			Default("dark").
			Comment("The theme to use for the user's interface"),
		field.String("last_seen_announcement").
			Optional().
			Default("").
			Comment("Deprecated unused column; the announcement modal it tracked was removed. Kept until a follow-up migration drops it."),
		field.Bool("experimental_memory_dedupe_chain").
			Default(false).
			Comment("Deprecated unused column; memory merge/dedupe is always on. Kept until a follow-up migration drops it."),
		field.Bool("experimental_memory_extraction_loop").
			Default(false).
			Comment("Opt-in to the agentic memory extraction loop at checkpoints (ADR 0x058); MEMORY_EXTRACTION_LOOP can force it on or off for everyone."),
		field.JSON("favorite_model_ids", []string{}).
			Default([]string{}).
			Comment("Model IDs the user has starred in the model picker, user-global (not per-personality).").
			Annotations(entsql.Default("[]")),
		field.Enum("image_generation_provider").
			Values("openai", "google", "zai", "qwen", "meta").
			Optional().
			Nillable().
			Comment("Vendor the generate_image tool and image ritual call; unset means OpenAI. Values match models.ModelProvider."),
		field.Enum("onboarding_status").
			Values("pending", "chosen", "skipped").
			Optional().
			Nillable().
			Comment("New-account onboarding (internal/onboarding, ADR 0x057): pending while the account may still pick a starter from the catalogue, chosen once it has, skipped when the person set things up themselves. Null for accounts that were never offered it (created before onboarding existed, or on a deployment without a catalogue); nothing is backfilled."),
		field.Time("onboarding_updated_at").
			Optional().
			Nillable().
			Comment("When onboarding_status last changed."),
		field.String("starter_option_id").
			Optional().
			Nillable().
			Comment("The onboarding catalogue option the account chose; its starter chips are looked up by it."),
		field.UUID("starter_personality_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("The personality onboarding installed as the account's starter; the app opens the first chat with it. A plain id, not an edge: the user may delete the personality, and a dangling id simply matches nothing."),
	}, turnSettingFields("account default")...)
}

// Edges of the UserPreference.
func (UserPreference) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("user", User.Type).
			Ref("preferences").
			Unique().
			Required(),
		edge.To("model", Model.Type).
			Field("default_model").
			Unique(),
		edge.To("personality", Personality.Type).
			Field("default_personality").
			Unique(),
	}
}
