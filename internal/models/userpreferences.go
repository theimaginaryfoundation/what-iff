package models

import "github.com/google/uuid"

type UserPreferences struct {
	ID                   uuid.UUID `json:"id"`
	UserID               uuid.UUID `json:"user_id"`
	DefaultModelID       uuid.UUID `json:"default_model_id"`
	DefaultPersonalityID uuid.UUID `json:"default_personality_id"`
	Theme                string    `json:"theme"`
	// FavoriteModelIDs is the user's starred models in the model picker. A nil
	// slice on update means "leave unchanged"; an empty (non-nil) slice clears
	// the list. Deliberately no omitempty: the field is documented as always
	// present in responses, so an empty list must serialize as [] rather than
	// disappearing.
	FavoriteModelIDs []string `json:"favorite_model_ids"`
	// ImageGenerationProvider is the vendor the generate_image tool and image
	// ritual call (a ModelProvider with an image generator). Responses always
	// carry it, "openai" when the user never chose; on update "" leaves it alone.
	ImageGenerationProvider string `json:"image_generation_provider"`
	// ImageGenerationProviders is read-only: the vendors this deployment can
	// generate images with, which is what the setting may be set to. Ignored on update.
	ImageGenerationProviders []string `json:"image_generation_providers,omitempty"`
	// StarterPersonalityID is read-only: the starter personality the account chose in new-account
	// onboarding (internal/onboarding, ADR 0x057), which the app opens the account's first chat
	// with. Null until one was chosen and installed; the personality may since have been deleted.
	// Ignored on update.
	StarterPersonalityID *uuid.UUID `json:"starter_personality_id"`
	// OnboardingStatus is read-only: "pending" while the account may still choose a starter,
	// "chosen", "skipped", or empty when it was never offered onboarding. Ignored on update.
	OnboardingStatus string `json:"onboarding_status,omitempty"`
	// TurnSettingValues are the account-default reasoning effort and agent loop (ADR 0x026),
	// which seed a new thread whose personality sets none. On update a nil field is left alone
	// and "" clears it.
	TurnSettingValues
	// ExperimentalMemoryExtractionLoop opts the account into the agentic memory extraction
	// loop at checkpoints (ADR 0x058). Responses always carry it; on update nil leaves it
	// alone, since every client writes the whole record back and an older one would
	// otherwise switch it off.
	ExperimentalMemoryExtractionLoop *bool `json:"experimental_memory_extraction_loop,omitempty"`
}

// DefaultImageGenerationProvider is the image vendor for a user who never chose one.
const DefaultImageGenerationProvider = ModelProviderOpenAI
