package models

import (
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/stcard"
)

type Personality struct {
	ID                uuid.UUID `json:"id"`
	Name              string    `json:"name"`
	SystemPrompt      string    `json:"system_prompt"`
	Scratchpad        string    `json:"scratchpad"`
	ScratchpadHistory []string  `json:"scratchpad_history"`
	// Deprecated: persisted for compatibility; ignored by archival/memory paths.
	ArchivalModel string `json:"archival_model"`
	// Optional override for checkpoint scratchpad update; empty uses the agent default prompt.
	ScratchpadUpdatePrompt string `json:"scratchpad_update_prompt"`
	// Deprecated: persisted for compatibility; ignored by archival/memory paths.
	MemorySearchPrompt string `json:"memory_search_prompt"`
	// Deprecated: persisted for compatibility; ignored by archival/memory paths.
	MemoryWritePrompt string           `json:"memory_write_prompt"`
	AutoPinMemories   bool             `json:"auto_pin_memories"`
	FileAttachments   []FileAttachment `json:"file_attachments"`
	// MoodIDs lists all moods attached to this personality as available moods.
	MoodIDs []uuid.UUID `json:"mood_ids,omitempty"`
	// CoverImageID, when present, references a user-owned image used as this personality's portrait.
	// On create/update, set this to a gallery image ID owned by the user. Send null to clear.
	CoverImageID *uuid.UUID `json:"cover_image_id"`
	// CoverImageURL is a server-derived URL for the cover image (read-only).
	CoverImageURL *string `json:"cover_image_url"`
	// AccentColor is an optional user-selected hex color used for persona UI accenting.
	AccentColor *string `json:"accent_color,omitempty"`
	// ThumbnailCircle stores normalized portrait framing for circular thumbnails.
	ThumbnailCircle *PersonalityThumbnailCircle `json:"thumbnail_circle,omitempty"`
	// ExpressionsEnabled controls whether expression picking runs in chat and
	// expression frames are rendered in the UI. Defaults to true, but a plain bool can't say
	// "not set": a caller creating a personality must set it (the create handler starts from true).
	ExpressionsEnabled bool `json:"expressions_enabled"`
	// ImageStyle is the preferred image generation style (e.g. "auto", "anime", "none").
	// Persisted from the generation wizard and used for future expression grid generations.
	ImageStyle string `json:"image_style"`
	// Voice is the personality's voice (ADR 0x052 §5), or nil for none. It is set on
	// its own route, never by a personality PUT, so an editor that doesn't know about
	// voices can't clear one.
	Voice *PersonalityVoice `json:"voice,omitempty"`
	// BackgroundModelID is the model this personality's background work runs on (ADR 0x027
	// section 6), or nil to follow the account's and the deployment's choices. Like Voice, it is
	// set on its own route, never by a personality PUT.
	BackgroundModelID *uuid.UUID `json:"background_model_id,omitempty"`
	// TurnSettingValues are this personality's reasoning effort and agent loop (ADR 0x026). They
	// seed a new thread with this personality, over the account default. Full replace on update.
	TurnSettingValues
	// ContextDepth is how much a turn with this personality retrieves (ADR 0x056); nil is standard.
	// A thread can override it (Chat.ContextDepth). On a PUT, an omitted context_depth is kept.
	ContextDepth *ContextDepth         `json:"context_depth"`
	CreatedAt    time.Time             `json:"created_at"`
	UpdatedAt    time.Time             `json:"updated_at"`
	Stats        PersonalityUsageStats `json:"stats"`
	// CharacterCard is the verbatim `data` object of the character card (SillyTavern) this
	// personality was imported from. It is a create-time input only: it never appears in API
	// responses and is never filled when reading a personality (it can be large and the hot paths
	// that load personalities never need it). Read it with Store.GetPersonalityCard.
	CharacterCard *PersonalityCard `json:"-"`
	// KeepSystemPrompt and KeepScratchpad make an update leave the stored text as it is instead of
	// replacing it. The PUT handlers set them when the body has no such key, so a save that only
	// flips a setting can't undo notes an agent wrote in the meantime. A create ignores them.
	KeepSystemPrompt bool `json:"-"`
	KeepScratchpad   bool `json:"-"`
}

// PersonalityCard is the stored passthrough of a SillyTavern character card.
type PersonalityCard struct {
	// Data is the card's verbatim `data` object.
	Data map[string]any
	// OmittedFields names card fields (scenario, personality) import left out of the system
	// prompt to fit the length limit; export restores them from Data.
	OmittedFields []string
}

// PersonalityCardImportResult is the response of a character-card import.
type PersonalityCardImportResult struct {
	Personality Personality `json:"personality"`
	// LoreFiles are character-book entries the client should upload as file attachments to the
	// new personality (entries are only returned this way when the book was too big to flatten
	// into the prompt).
	LoreFiles []stcard.LoreEntry `json:"lore_files"`
	Warnings  []string           `json:"warnings"`
}

type PersonalityThumbnailCircle struct {
	CX float64 `json:"cx"`
	CY float64 `json:"cy"`
	R  float64 `json:"r"`
}

type PersonalityUsageStats struct {
	ChatCount  int        `json:"chat_count"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

type PersonalityExpression struct {
	ID            uuid.UUID  `json:"id"`
	ExpressionKey string     `json:"expression_key"`
	Label         *string    `json:"label"`
	ImageID       *uuid.UUID `json:"image_id"`
	ImageURL      *string    `json:"image_url"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

type UpdatePersonalityExpressionRequest struct {
	ImageID  *uuid.UUID `json:"image_id,omitempty"`
	ImageSet bool       `json:"-"`
	Label    *string    `json:"label,omitempty"`
	LabelSet bool       `json:"-"`
}

type PersonalityFilters struct {
	Name    *string     `json:"name,omitempty"`
	Query   *string     `json:"query,omitempty"`
	MinDate *time.Time  `json:"min_date,omitempty"`
	MaxDate *time.Time  `json:"max_date,omitempty"`
	IDs     []uuid.UUID `json:"personality_ids,omitempty"`
}
