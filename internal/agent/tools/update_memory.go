package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

const updateMemoryToolName = "update_memory"

// maxUpdatedMemoryRunes caps a corrected memory's length: a correction restates one memory, it does
// not grow it into a page.
const maxUpdatedMemoryRunes = 2000

// UpdateMemoryDescription is the description the extraction loop (ADR 0x058) offers update_memory
// with. It is not in the chat toolset.
const UpdateMemoryDescription = `Correct the wording of one existing memory in place, when it is still about the right thing but a detail is wrong or out of date ("Works at Acme as a junior dev" -> "Works at Acme as a senior dev").

Use archive_memory instead when the memory is simply wrong or no longer true, and create_memory when the new fact is a different memory. Keep the memory's meaning: do not merge two memories into one here.

Notes:
- memory_id must be the full id (memory:<uuid> or the bare uuid) from find_context or the loaded memories.
- content replaces the memory's text entirely: write the whole corrected memory, not a diff.
- The same memories archive_memory may touch can be updated; starred memories and conversation summaries cannot.
- confidence can change with the wording; leave it out to keep the memory's own.
- reason (short) says what changed and why; it is kept in the extraction log the user can read.`

// UpdateMemoryToolSpec is the function-tool shape for update_memory.
var UpdateMemoryToolSpec = FunctionToolSpec{
	Name:        updateMemoryToolName,
	Description: UpdateMemoryDescription,
	Properties: map[string]interface{}{
		"memory_id": map[string]interface{}{
			"type":        "string",
			"description": "The full id of the memory to correct: memory:<uuid> or the bare uuid.",
		},
		"content": map[string]interface{}{
			"type":        "string",
			"description": "The whole corrected memory text, which replaces the old text.",
		},
		"confidence": MemoryConfidenceProperty,
		"reason": map[string]interface{}{
			"type":        "string",
			"description": "What changed and why, in a few words (e.g. 'promoted to senior in October').",
		},
	},
	Required: []string{"memory_id", "content", "reason"},
}

// updateMemoryStore is the narrow datastore surface update_memory needs. *datastore.Datastore
// satisfies it.
type updateMemoryStore interface {
	GetMemory(ctx context.Context, userID, id uuid.UUID) (*models.Memory, error)
	UpdateMemory(ctx context.Context, userID, memoryID uuid.UUID, patch models.MemoryPatch) (*models.Memory, error)
	SetMemoryEmbedding(ctx context.Context, memoryID uuid.UUID, content string, vec []float32) (bool, error)
}

// UpdateMemoryTool implements update_memory, the extraction loop's in-place correction.
type UpdateMemoryTool struct {
	store  updateMemoryStore
	embed  func(ctx context.Context, text string) ([]float32, error)
	logger *zap.Logger
}

// NewUpdateMemoryTool constructs an UpdateMemoryTool. embed makes the corrected text's embedding;
// when it fails the memory keeps no embedding until BackfillMemoryEmbeddings gives it one, as a
// content edit in Memories does.
func NewUpdateMemoryTool(store updateMemoryStore, embed func(ctx context.Context, text string) ([]float32, error), logger *zap.Logger) *UpdateMemoryTool {
	return &UpdateMemoryTool{store: store, embed: embed, logger: logger}
}

type updateMemoryArgs struct {
	MemoryID string `json:"memory_id"`
	Content  string `json:"content"`
	Reason   string `json:"reason"`
	// Confidence is optional and read with memoryConfidenceArg.
	Confidence any `json:"confidence,omitempty"`
}

type updateMemoryResult struct {
	Success  bool   `json:"success"`
	MemoryID string `json:"memory_id,omitempty"`
	Before   string `json:"before,omitempty"`
	Content  string `json:"content,omitempty"`
	Error    string `json:"error,omitempty"`
}

// MemoryUpdate is what a successful update_memory changed, for the caller's audit log.
type MemoryUpdate struct {
	MemoryID uuid.UUID
	Before   string
	After    string
	Reason   string
}

// Update executes an update_memory call. It may touch exactly the memories archive_memory may
// (memoryNotArchivableHere) and refuses a starred, inactive or summary memory. A refusal is an error
// result for the model, not a Go error; update is nil unless the memory changed.
func (t *UpdateMemoryTool) Update(ctx context.Context, chat *models.Chat, external bool, args []byte) (out string, update *MemoryUpdate, err error) {
	fail := func(msg string) (string, *MemoryUpdate, error) {
		out, err := marshalToolResult(updateMemoryResult{Error: msg}, updateMemoryToolName)
		return out, nil, err
	}
	if chat == nil {
		// Which memories a call may touch depends on the chat; with none, refuse rather than guess.
		return fail("no chat to update memories from")
	}
	if chat.IsSandboxed() {
		return fail(sandboxedNote("Updating memories"))
	}

	var a updateMemoryArgs
	if err := json.Unmarshal(args, &a); err != nil {
		return fail(fmt.Sprintf("invalid arguments: %v", err))
	}
	content, ok := validateNonEmptyString(a.Content)
	if !ok {
		return fail("content is required: the whole corrected memory text")
	}
	if utf8.RuneCountInString(content) > maxUpdatedMemoryRunes {
		return fail(fmt.Sprintf("content is longer than %d characters; a memory is one fact, not a page", maxUpdatedMemoryRunes))
	}
	id, err := uuid.Parse(normalizeMemoryTarget(a.MemoryID))
	if err != nil {
		return fail(fmt.Sprintf("%q is not a full memory id; pass the whole memory:<uuid>", a.MemoryID))
	}

	mem, err := t.store.GetMemory(ctx, chat.UserID, id)
	switch {
	case errors.Is(err, datastore.ErrMemoryNotFound):
		return fail(fmt.Sprintf("memory %s not found", id))
	case err != nil:
		t.logger.Error("update_memory lookup failed", zap.String("user_id", chat.UserID.String()), zap.Error(err))
		return fail("could not look up the memory; try again")
	}
	if why := memoryNotUpdatable(mem); why != "" {
		return fail(fmt.Sprintf("memory %s cannot be updated: %s", id, why))
	}
	if why := memoryNotArchivableHere(chat, external, mem); why != "" {
		return fail(fmt.Sprintf("memory %s cannot be updated here: %s", id, why))
	}
	if strings.TrimSpace(mem.Content) == content {
		return fail("the new content is the same as the memory's; nothing to update")
	}

	patch := models.MemoryPatch{Content: &content, UnlessStarred: true}
	if confidence := memoryConfidenceArg(a.Confidence); confidence != "" {
		patch.Confidence = &confidence
	}
	updated, err := t.store.UpdateMemory(ctx, chat.UserID, id, patch)
	if errors.Is(err, datastore.ErrMemoryStarred) {
		// Starred between the check above and the write.
		return fail(fmt.Sprintf("memory %s cannot be updated: %s", id, memoryStarredReason))
	}
	if err != nil {
		t.logger.Error("update_memory failed", zap.String("user_id", chat.UserID.String()), zap.String("memory_id", id.String()), zap.Error(err))
		return fail("could not update the memory; try again")
	}
	if t.embed != nil {
		if vec, err := t.embed(ctx, updated.Content); err != nil {
			t.logger.Warn("update_memory: embedding the corrected text failed; the backfill will retry", zap.String("memory_id", id.String()), zap.Error(err))
		} else if _, err := t.store.SetMemoryEmbedding(ctx, id, updated.Content, vec); err != nil {
			t.logger.Warn("update_memory: storing the corrected text's embedding failed; the backfill will retry", zap.String("memory_id", id.String()), zap.Error(err))
		}
	}

	out, err = marshalToolResult(updateMemoryResult{
		Success:  true,
		MemoryID: memorySourceLabel(id),
		Before:   mem.Content,
		Content:  updated.Content,
	}, updateMemoryToolName)
	return out, &MemoryUpdate{MemoryID: id, Before: mem.Content, After: updated.Content, Reason: strings.TrimSpace(a.Reason)}, err
}

const memoryStarredReason = "the user starred it; only they change it, in Memories"

// memoryNotUpdatable is why a memory's own state forbids an agent correction, or "": the same
// states datastore.ArchiveMemory refuses.
func memoryNotUpdatable(mem *models.Memory) string {
	switch {
	case mem.Status != models.MemoryStatusActive:
		return "it is out of active memory"
	case memoryScopeOf(mem) == memoryScopeSummary:
		return "it is a conversation's checkpoint summary, which checkpoints rewrite"
	case mem.Starred:
		return memoryStarredReason
	}
	return ""
}
