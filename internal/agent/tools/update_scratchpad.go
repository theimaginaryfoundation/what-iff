package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// update_scratchpad appends a note; it never replaces the scratchpad. The checkpoint rewrite
// (agent.updateScratchpad) folds appended notes in and condenses the result back under
// provider.ScratchpadMaxContentLength tokens, so between checkpoints the scratchpad may run over
// that budget. These two bounds (in characters, at roughly four characters per token) stop a
// runaway loop from growing it, and every turn's prompt with it, without limit in the meantime.
const (
	// ScratchpadNoteMaxChars bounds a single appended note: about half the token budget.
	ScratchpadNoteMaxChars = provider.ScratchpadMaxContentLength * 2
	// ScratchpadMaxChars is the hard ceiling on the whole scratchpad: about three times the
	// token budget. An append that would cross it is refused until the next checkpoint.
	ScratchpadMaxChars = provider.ScratchpadMaxContentLength * 4 * 3
)

// updateScratchpadToolArgs represents the arguments for the update_scratchpad function
type updateScratchpadToolArgs struct {
	// Content is the note to append (the field keeps its historical name).
	Content string `json:"content"`
}

// updateScratchpadToolResult represents the result of updating the scratchpad
type updateScratchpadToolResult struct {
	PersonalityID string `json:"personality_id"`
	Success       bool   `json:"success"`
	// ContentLength is the whole scratchpad's length in characters after the append.
	ContentLength int    `json:"content_length"`
	MaxLength     int    `json:"max_length,omitempty"`
	Error         string `json:"error,omitempty"`
}

// UpdateScratchpadTool implements update_scratchpad: it appends a note to the personality's
// scratchpad.
func (t *ScratchpadTool) UpdateScratchpadTool(ctx context.Context, chat *models.Chat, args []byte) (string, error) {
	var updateArgs updateScratchpadToolArgs
	if err := json.Unmarshal(args, &updateArgs); err != nil {
		result := updateScratchpadToolResult{
			PersonalityID: "unknown",
			Success:       false,
			Error:         fmt.Sprintf("invalid arguments: %v", err),
		}
		return marshalToolResult(result, "update_scratchpad")
	}

	// Validate the note is not empty (including whitespace-only)
	note, valid := validateNonEmptyString(updateArgs.Content)
	if !valid {
		result := updateScratchpadToolResult{
			PersonalityID: chat.PersonalityID.String(),
			Success:       false,
			ContentLength: 0,
			Error:         "scratchpad note cannot be empty",
		}
		return marshalToolResult(result, "update_scratchpad")
	}
	if n := utf8.RuneCountInString(note); n > ScratchpadNoteMaxChars {
		result := updateScratchpadToolResult{
			PersonalityID: chat.PersonalityID.String(),
			Success:       false,
			MaxLength:     ScratchpadNoteMaxChars,
			Error: fmt.Sprintf("note is too long (%d characters; a single note may be at most %d). "+
				"Append a shorter note: the scratchpad is for brief notes, and longer facts belong in create_memory.", n, ScratchpadNoteMaxChars),
		}
		return marshalToolResult(result, "update_scratchpad")
	}

	// Check if personality ID is nil/zero UUID
	if chat.PersonalityID == uuid.Nil {
		result := updateScratchpadToolResult{
			PersonalityID: "none",
			Success:       false,
			Error:         "scratchpad is not available for this personality",
		}
		return marshalToolResult(result, "update_scratchpad")
	}

	// The personality's scratchpad is shared by every conversation of the personality, so a
	// sandboxed chat appends to its sandbox's scratchpad for the personality instead (its own, or the
	// one its shared sandbox keeps), within the same bounds.
	var scratchpad string
	var err error
	if chat.IsSandboxed() {
		scratchpad, err = t.datastore.AppendSandboxScratchpad(ctx, chat.UserID, chat.ID, chat.PersonalityID, note, ScratchpadMaxChars)
	} else {
		var updatedPersonality *models.Personality
		updatedPersonality, err = t.datastore.AppendPersonalityScratchpad(ctx, chat.UserID, chat.PersonalityID, note, ScratchpadMaxChars)
		if err == nil {
			scratchpad = updatedPersonality.Scratchpad
		}
	}
	if errors.Is(err, datastore.ErrScratchpadFull) {
		result := updateScratchpadToolResult{
			PersonalityID: chat.PersonalityID.String(),
			Success:       false,
			MaxLength:     ScratchpadMaxChars,
			Error: fmt.Sprintf("the scratchpad is full (it may hold at most %d characters) until it is condensed "+
				"automatically at the next checkpoint. The note was not saved; record it with create_memory instead, "+
				"or try again later.", ScratchpadMaxChars),
		}
		return marshalToolResult(result, "update_scratchpad")
	}
	if err != nil {
		t.logger.Error("failed to append to scratchpad",
			zap.String("personality_id", chat.PersonalityID.String()),
			zap.Bool("sandboxed", chat.IsSandboxed()),
			zap.String("content_preview", truncateForLog(note, 64)),
			zap.Int("content_length", len(note)),
			zap.Error(err))
		result := updateScratchpadToolResult{
			PersonalityID: chat.PersonalityID.String(),
			Success:       false,
			Error:         fmt.Sprintf("failed to update scratchpad: %v", err),
		}
		return marshalToolResult(result, "update_scratchpad")
	}

	result := updateScratchpadToolResult{
		PersonalityID: chat.PersonalityID.String(),
		Success:       true,
		ContentLength: utf8.RuneCountInString(scratchpad),
		MaxLength:     ScratchpadMaxChars,
	}

	return marshalToolResult(result, "update_scratchpad")
}
