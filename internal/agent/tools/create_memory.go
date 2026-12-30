package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/theimaginaryfoundation/what-iff/internal/memorysave"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// createMemoryToolArgs represents the arguments for the create_memory function
type createMemoryToolArgs struct {
	Content string `json:"content"`
	Scope   string `json:"scope"`
	// Speaker is optional and used only in a relay thread (Discord, Buzz or Slack), where every
	// memory is external: the display name the memory came from. It defaults to the author of the
	// message being answered.
	Speaker string `json:"speaker,omitempty"`
	// About names the people, places, projects or things the memory is about; each gets the fact
	// on its entity page (ADR 0x059).
	About []string `json:"about,omitempty"`
	// Confidence is optional and read with memoryConfidenceArg: a wrong value never costs the save.
	Confidence any `json:"confidence,omitempty"`
}

// memoryConfidenceArg reads an optional confidence argument, or empty (the default) when it is
// missing or not one of the three buckets.
func memoryConfidenceArg(v any) models.MemoryConfidence {
	s, _ := v.(string)
	return models.ParseMemoryConfidence(s)
}

// createMemoryToolResult represents the result of creating a memory
type createMemoryToolResult struct {
	Success  bool   `json:"success"`
	MemoryID string `json:"memory_id,omitempty"`
	Content  string `json:"content"`
	Scope    string `json:"scope"`
	Error    string `json:"error,omitempty"`
	// Provenance and Speaker are reported only for an external memory (a relay thread),
	// so the model sees whom it was attributed to.
	Provenance string `json:"provenance,omitempty"`
	Speaker    string `json:"speaker,omitempty"`
	// Entities says what happened to the entity page of each subject (ADR 0x059).
	Entities []createMemoryEntityOutcome `json:"entities,omitempty"`
	// Note says why no entity page was touched, when the memory named subjects.
	Note string `json:"note,omitempty"`
}

// createMemoryEntityOutcome is one subject's entity-page outcome as the model reads it. It mirrors
// memorysave.Outcome field for field but is the tool's own type, so memorysave can change its
// internal shape without changing the tool's JSON.
type createMemoryEntityOutcome struct {
	Name   string `json:"name"`
	Action string `json:"action"`
	Reason string `json:"reason,omitempty"`
	// Written is the line put on the page, with its [[links]].
	Written string `json:"written,omitempty"`
}

func toolEntityOutcomes(in []memorysave.Outcome) []createMemoryEntityOutcome {
	if len(in) == 0 {
		return nil
	}
	out := make([]createMemoryEntityOutcome, len(in))
	for i, o := range in {
		out[i] = createMemoryEntityOutcome{Name: o.Name, Action: string(o.Action), Reason: o.Reason, Written: o.Written}
	}
	return out
}

// CreateMemoryTool is the create_memory function for a memory of the owner's own (user
// provenance).
func (t *VectorStoreMemoryTool) CreateMemoryTool(ctx context.Context, chat *models.Chat, args []byte) (string, error) {
	return t.CreateMemoryToolWithOrigin(ctx, chat, models.MemoryOrigin{Provenance: models.MemoryProvenanceUser}, args)
}

// CreateMemoryToolWithOrigin is the create_memory function writing with origin: the chat's
// provenance and, for an external memory, the relay platform and the default speaker (the author
// of the message being answered), which the tool's speaker argument overrides. Outside an external chat the
// speaker argument is ignored.
//
// The save goes through memorysave (ADR 0x059): the memory is stored, then filed under the entity
// pages of the subjects named in about or linked as [[Name]] in the content.
func (t *VectorStoreMemoryTool) CreateMemoryToolWithOrigin(ctx context.Context, chat *models.Chat, origin models.MemoryOrigin, args []byte) (string, error) {
	return t.CreateMemoryToolAs(ctx, chat, origin, SaveNames{}, args)
}

// SaveNames are who is talking in the chat a memory is saved from: the user's name as the model
// knows it and the personality's name. A subject in about (or a [[link]]) naming either gets no
// entity page; the fact is kept as a memory (ADR 0x059).
type SaveNames struct {
	User      string
	Assistant string
}

// CreateMemoryToolAs is CreateMemoryToolWithOrigin knowing who the user and the assistant are, so
// it can keep them out of entity pages.
func (t *VectorStoreMemoryTool) CreateMemoryToolAs(ctx context.Context, chat *models.Chat, origin models.MemoryOrigin, names SaveNames, args []byte) (string, error) {
	var memoryArgs createMemoryToolArgs
	if err := json.Unmarshal(args, &memoryArgs); err != nil {
		result := createMemoryToolResult{
			Success: false,
			Error:   fmt.Sprintf("invalid arguments: %v", err),
		}
		return marshalToolResult(result, "create_memory")
	}

	// Validate content is not empty (including whitespace-only)
	trimmedContent, valid := validateNonEmptyString(memoryArgs.Content)
	if !valid {
		result := createMemoryToolResult{
			Success: false,
			Content: "",
			Scope:   memoryArgs.Scope,
			Error:   "memory content cannot be empty",
		}
		return marshalToolResult(result, "create_memory")
	}

	// Validate scope is either "User" or "Chat"
	if memoryArgs.Scope != MemoryScopeUser && memoryArgs.Scope != MemoryScopeChat {
		t.logger.Warn("invalid scope, defaulting to chat scope", zap.String("user_id", chat.UserID.String()), zap.String("chat_id", chat.ID.String()), zap.String("scope", memoryArgs.Scope))
		memoryArgs.Scope = MemoryScopeChat
	}

	if origin.External() && models.CleanSpeakerName(memoryArgs.Speaker) != "" {
		origin.Speaker = memoryArgs.Speaker
	}
	// A sandboxed chat's memories stay inside it: memorysave saves them with Chat scope whatever
	// was asked, and files nothing under entity pages, so nothing a sandbox learns (or is told)
	// reaches the owner's account.
	saved, err := t.saver().Save(ctx, memorysave.Request{
		UserID:        chat.UserID,
		ChatID:        chat.ID,
		PersonalityID: chat.PersonalityID,
		Sandboxed:     chat.IsSandboxed(),
		Content:       trimmedContent,
		Scope:         memoryArgs.Scope,
		Confidence:    memoryConfidenceArg(memoryArgs.Confidence),
		About:         memoryArgs.About,
		Origin:        origin,
		Source:        memorysave.SourceAgentTool,
		UserName:      names.User,
		AssistantName: names.Assistant,
	})
	if err != nil {
		t.logger.Error("failed to create memory",
			zap.String("content_preview", truncateForLog(trimmedContent, 64)),
			zap.Int("content_length", len(trimmedContent)),
			zap.String("scope", memoryArgs.Scope),
			zap.Error(err))
		result := createMemoryToolResult{
			Success: false,
			Content: trimmedContent,
			Scope:   memoryArgs.Scope,
			Error:   err.Error(),
		}
		return marshalToolResult(result, "create_memory")
	}

	result := createMemoryToolResult{
		Success:  true,
		MemoryID: saved.MemoryID.String(),
		Content:  saved.Content,
		Scope:    saved.Scope,
		Entities: toolEntityOutcomes(saved.Entities),
		Note:     saved.Note,
	}
	if origin.External() {
		result.Provenance = string(models.MemoryProvenanceExternal)
		if speaker := origin.SpeakerPtr(); speaker != nil {
			result.Speaker = *speaker
		}
	}

	return marshalToolResult(result, "create_memory")
}

// saver is the memorysave service over this tool's datastore and embeddings.
func (t *VectorStoreMemoryTool) saver() *memorysave.Service {
	return memorysave.New(t.ds, t.CreateEmbedding, t.logger)
}
