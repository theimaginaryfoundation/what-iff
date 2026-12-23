package models

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode/utf16"

	"github.com/google/uuid"
)

// Long-text limits, in UTF-16 code units: the length the web client counts (`.length`). The API
// refuses a system prompt over TextLimitHardMax; the client warns from TextLimitWarningThreshold.
const (
	TextLimitWarningThreshold = 20_000
	TextLimitHardMax          = 25_000
)

// UTF16CodeUnitCount returns the JavaScript-style string length (number of UTF-16 code units),
// matching frontend `.length` behaviour.
func UTF16CodeUnitCount(s string) int {
	return len(utf16.Encode([]rune(s)))
}

// MaxPersonalityExpressionLabelLength bounds an expression slot's label (bytes, as the API has
// always counted it).
const MaxPersonalityExpressionLabelLength = 80

var personalityAccentColorPattern = regexp.MustCompile(`^#(?:[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)

// PersonalityValidationError is a personality that can't be saved as sent. Code is the API error
// code the handlers respond with ("" for none).
type PersonalityValidationError struct {
	Code    string
	Message string
}

func (e *PersonalityValidationError) Error() string { return e.Message }

// NormalizeAndValidatePersonality checks a personality about to be created or saved (a full
// replace) the way every writer must: a name and a system prompt within TextLimitHardMax, a valid
// accent colour and thumbnail framing, and valid turn settings. An update that keeps the stored
// prompt (KeepSystemPrompt) needs none. It normalizes in place (a blank
// accent colour clears it, turn settings are normalized). The REST handlers and the agent's
// personality tools both call it, so the two paths cannot drift. A failure is a
// *PersonalityValidationError.
func NormalizeAndValidatePersonality(p *Personality) error {
	if p == nil {
		return &PersonalityValidationError{Message: "Personality is required"}
	}
	if p.Name == "" {
		return &PersonalityValidationError{Message: "Personality name is required"}
	}
	if p.SystemPrompt == "" && !p.KeepSystemPrompt {
		return &PersonalityValidationError{Message: "System prompt is required"}
	}
	if UTF16CodeUnitCount(p.SystemPrompt) > TextLimitHardMax {
		return &PersonalityValidationError{
			Code:    ErrCodeSystemPromptTooLong,
			Message: fmt.Sprintf("System prompt exceeds maximum length of %d characters", TextLimitHardMax),
		}
	}
	if err := normalizeAndValidatePersonalityStyling(p); err != nil {
		return &PersonalityValidationError{Message: err.Error()}
	}
	if err := p.TurnSettingValues.Validate(); err != nil {
		return &PersonalityValidationError{Message: err.Error()}
	}
	p.TurnSettingValues = p.TurnSettingValues.Normalized()
	if err := ValidateContextDepth(p.ContextDepth); err != nil {
		return &PersonalityValidationError{Message: err.Error()}
	}
	p.ContextDepth = NormalizedContextDepth(p.ContextDepth)
	return nil
}

// ValidatePersonalityExpressionLabel checks an expression slot's label.
func ValidatePersonalityExpressionLabel(label string) error {
	if len(label) > MaxPersonalityExpressionLabelLength {
		return fmt.Errorf("label must be at most %d characters", MaxPersonalityExpressionLabelLength)
	}
	return nil
}

func normalizeAndValidatePersonalityStyling(req *Personality) error {
	if req.AccentColor != nil {
		trimmed := strings.TrimSpace(*req.AccentColor)
		if trimmed == "" {
			req.AccentColor = nil
		} else {
			if !personalityAccentColorPattern.MatchString(trimmed) {
				return errors.New("accent_color must be a hex color like #A1B2C3 or #A1B2C3FF")
			}
			req.AccentColor = &trimmed
		}
	}

	if req.ThumbnailCircle != nil {
		circle := req.ThumbnailCircle
		values := []float64{circle.CX, circle.CY, circle.R}
		for _, value := range values {
			if math.IsNaN(value) || math.IsInf(value, 0) {
				return errors.New("thumbnail_circle must contain finite numeric values")
			}
		}
		if circle.CX < 0 || circle.CX > 1 || circle.CY < 0 || circle.CY > 1 {
			return errors.New("thumbnail_circle center values must be between 0 and 1")
		}
		if circle.R <= 0 || circle.R > 1 {
			return errors.New("thumbnail_circle radius must be greater than 0 and at most 1")
		}
	}

	return nil
}

// AgentPersonalityChange is the audit record of a personality change an agent tool made once the
// person approved it.
type AgentPersonalityChange struct {
	UserID          uuid.UUID
	PersonalityID   uuid.UUID
	PersonalityName string
	// Action is "agent_create" or "agent_update".
	Action string
	// Fields are the API names of the fields set.
	Fields []string
	ChatID uuid.UUID
	// PromptID is the approval the person gave.
	PromptID uuid.UUID
	Tool     string
}

// Audit actions of AgentPersonalityChange.
const (
	AgentPersonalityActionCreate = "agent_create"
	AgentPersonalityActionUpdate = "agent_update"
)

// Verb is the action in words, for the audit message.
func (c AgentPersonalityChange) Verb() string {
	if c.Action == AgentPersonalityActionCreate {
		return "created"
	}
	return "updated"
}
