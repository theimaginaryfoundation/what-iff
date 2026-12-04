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
		field.JSON("favorite_model_ids", []string{}).
			Default([]string{}).
			Comment("Model IDs the user has starred in the model picker, user-global (not per-personality).").
			Annotations(entsql.Default("[]")),
		field.Enum("image_generation_provider").
			Values("openai", "google", "zai", "qwen").
			Optional().
			Nillable().
			Comment("Vendor the generate_image tool and image ritual call; unset means OpenAI. Values match models.ModelProvider."),
		field.Time("starter_provisioned_at").
			Optional().
			Nillable().
			Comment("When new-account onboarding ran for this account (internal/onboarding). Set once, before the starter personality is installed, so it never runs twice: deleting the starter does not bring it back. Null for accounts created before onboarding existed."),
		field.UUID("starter_personality_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("The personality onboarding installed as the account's starting guide; the app opens the first chat with it. A plain id, not an edge: the user may delete the personality, and a dangling id simply matches nothing."),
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
