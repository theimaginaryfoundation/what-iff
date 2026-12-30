package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

const (
	moveFilesToolName = "move_files"
	moveFilesMaxIDs   = 100
)

// MoveFilesDescription is the agent-facing description.
const MoveFilesDescription = `File the user's files (images, documents, any upload) in a gallery folder, move them back to the top level of the gallery, or rename one.

Use it to tidy files that pile up, for example recurring charts or reports: after you have found them with list (kind="files"), move them to a folder such as "charts/oura". Rename files whose names say nothing (an id, "image.png") to something that says what they are. To file images as you create them, pass folder to generate_image instead.

Notes:
- ids are the ids list shows for the files. Only the user's own files move; other ids are skipped, and the result says how many moved.
- A file you made earlier in this turn (generate_image, a connector's image or file) has no id until your reply is saved: put its name in ids instead. It is renamed and filed as it is saved.
- folder is a path, e.g. "charts" or "charts/oura" ('/' nests, case-insensitive). Folders are created by moving something into them. Use "" to put files back at the top level. Leave folder out to rename without moving.
- name renames a single file: pass exactly one id. A name without an extension keeps the file's current one ("self-portrait" stays a .png). Names cannot contain '/'; use folder for that.
- Pass folder, name, or both. Only labels change. The files are not copied or deleted, and a personality's documents stay attached to it.`

// MoveFilesToolSpec is the shared function-tool shape for move_files.
var MoveFilesToolSpec = FunctionToolSpec{
	Name:        moveFilesToolName,
	Description: MoveFilesDescription,
	Properties: map[string]interface{}{
		"ids": map[string]interface{}{
			"type":        "array",
			"description": fmt.Sprintf("Ids of the files to move, from list (kind=\"files\"), or the name of a file you made earlier in this turn (it has no id yet). At most %d per call; exactly one when renaming.", moveFilesMaxIDs),
			"items":       map[string]interface{}{"type": "string"},
			"minItems":    1,
			"maxItems":    moveFilesMaxIDs,
		},
		"folder": map[string]interface{}{
			"type":        "string",
			"description": "Destination gallery folder, e.g. 'charts/oura'. Use an empty string for the top level; leave it out to keep the files where they are.",
		},
		"name": map[string]interface{}{
			"type":        "string",
			"description": fmt.Sprintf("New display name for the one file in ids, e.g. 'vix-self-portrait-2025-03.png'. At most %d characters.", models.MaxFileNameRunes),
		},
	},
	Required: []string{"ids"},
}

// moveFilesStore is the narrow datastore surface the move tool needs. *datastore.Datastore satisfies it.
type moveFilesStore interface {
	MoveFileAttachmentsToFolder(ctx context.Context, userID uuid.UUID, ids []uuid.UUID, folder string) (int, error)
	RenameGalleryFile(ctx context.Context, userID, id uuid.UUID, name string) (string, error)
}

// MoveFilesTool implements the move_files agent tool.
type MoveFilesTool struct {
	store  moveFilesStore
	logger *zap.Logger
}

// NewMoveFilesTool constructs a MoveFilesTool backed by the datastore.
func NewMoveFilesTool(ds *datastore.Datastore, logger *zap.Logger) *MoveFilesTool {
	return &MoveFilesTool{store: ds, logger: logger}
}

type moveFilesArgs struct {
	IDs    []string `json:"ids"`
	Folder *string  `json:"folder"` // nil: leave the files where they are
	Name   *string  `json:"name"`   // nil: keep the name
}

type moveFilesResult struct {
	Success   bool    `json:"success"`
	Folder    *string `json:"folder,omitempty"`
	Requested int     `json:"requested,omitempty"`
	Moved     int     `json:"moved,omitempty"`
	Name      string  `json:"name,omitempty"`
	Note      string  `json:"note,omitempty"`
	Error     string  `json:"error,omitempty"`
}

// Move executes a move_files call. A bad argument is reported to the model as an error result, not
// returned as a Go error, like the other tools.
func (t *MoveFilesTool) Move(ctx context.Context, chat *models.Chat, args []byte) (string, error) {
	fail := func(msg string) (string, error) {
		return marshalToolResult(moveFilesResult{Error: msg}, moveFilesToolName)
	}

	// The gallery is the owner's account-wide image library, outside a sandbox. The tool is not
	// offered there; this refuses a call the model makes anyway.
	if chat.IsSandboxed() {
		return fail(sandboxedNote("Sorting gallery images"))
	}

	var a moveFilesArgs
	if err := json.Unmarshal(args, &a); err != nil {
		return fail(fmt.Sprintf("invalid arguments: %v", err))
	}
	if len(a.IDs) == 0 {
		return fail("ids is required: pass the ids of the files to move")
	}
	if len(a.IDs) > moveFilesMaxIDs {
		return fail(fmt.Sprintf("too many ids: move at most %d files per call", moveFilesMaxIDs))
	}
	if a.Folder == nil && a.Name == nil {
		return fail("pass folder to move the files, name to rename one, or both")
	}
	if a.Name != nil && len(a.IDs) != 1 {
		return fail("name renames one file: pass exactly one id with it")
	}
	// A file made earlier in this turn is not stored until the reply is, so it has no id yet: the
	// model names it instead, and the edit lands on the attachment the reply will save.
	editPending := pendingTurnFileEditorFrom(ctx)
	ids := make([]uuid.UUID, 0, len(a.IDs))
	var pending []string
	for _, raw := range a.IDs {
		if id, err := uuid.Parse(strings.TrimSpace(raw)); err == nil {
			ids = append(ids, id)
			continue
		}
		if editPending != nil {
			if found, _ := editPending(raw, func(*models.FileAttachment) error { return nil }); found {
				pending = append(pending, strings.TrimSpace(raw))
				continue
			}
		}
		return fail(notAFileIDMessage(raw, pendingTurnFilesFrom(ctx)))
	}
	var folder string
	if a.Folder != nil {
		var err error
		if folder, err = models.NormalizeFolder(*a.Folder); err != nil {
			return fail(fmt.Sprintf("invalid folder: %v", err))
		}
		if models.IsReservedFolder(folder) {
			return fail(models.ErrReservedFolder.Error())
		}
	}
	// The rename goes first, so a name the store refuses (it alone knows the extension the name
	// inherits) stops the call before anything moves.
	res := moveFilesResult{Success: true}
	if a.Name != nil {
		var name string
		var err error
		if len(pending) == 1 {
			// The same rule the store applies (RenameGalleryFile): a name without an extension
			// keeps the file's current one.
			_, err = editPending(pending[0], func(f *models.FileAttachment) error {
				stored, nerr := models.NormalizeFileName(*a.Name, f.Name)
				if nerr != nil {
					return nerr
				}
				f.Name, name = stored, stored
				return nil
			})
		} else {
			name, err = t.store.RenameGalleryFile(ctx, chat.UserID, ids[0], *a.Name)
		}
		switch {
		case errors.Is(err, datastore.ErrFileAttachmentNotFound):
			return fail("that id is not one of your files; use the ids list shows")
		case errors.Is(err, models.ErrInvalidFileName):
			return fail(err.Error())
		case err != nil:
			t.logger.Error("move_files rename failed", zap.String("user_id", chat.UserID.String()), zap.Error(err))
			return fail("could not rename the file; try again")
		}
		res.Name = name
	}
	if a.Folder != nil {
		moved := 0
		for _, n := range pending {
			// A rename above already changed this file's name, so look it up by the new one.
			if len(pending) == 1 && res.Name != "" {
				n = res.Name
			}
			if found, _ := editPending(n, func(f *models.FileAttachment) error { f.Folder = folder; return nil }); found {
				moved++
			}
		}
		if len(ids) > 0 {
			stored, err := t.store.MoveFileAttachmentsToFolder(ctx, chat.UserID, ids, folder)
			if err != nil {
				t.logger.Error("move_files failed", zap.String("user_id", chat.UserID.String()), zap.Error(err))
				msg := "could not move the files; try again"
				if res.Name != "" {
					msg = fmt.Sprintf("renamed the file to %q, but could not move it; try the move again", res.Name)
				}
				return fail(msg)
			}
			moved += stored
		}
		requested := len(ids) + len(pending)
		res.Folder, res.Requested, res.Moved = &folder, requested, moved
		if moved < requested {
			res.Note = "Some ids were not your files, or named the same file twice, so they were skipped."
		}
	}
	if len(pending) > 0 {
		note := "Files made earlier in this turn are saved with your reply, with these changes; until then refer to them by name."
		if res.Note != "" {
			note = res.Note + " " + note
		}
		res.Note = note
	}
	return marshalToolResult(res, moveFilesToolName)
}

// notAFileIDMessage explains an id that is neither a file id nor the name of a file made earlier in
// the turn. It names the files the model can refer to by name, or says there are none: told only
// "or the name of a file you made", a model kept guessing names for an image it could see but had
// no id for, call after call (what-iff#763).
func notAFileIDMessage(raw string, pending []*models.FileAttachment) string {
	msg := fmt.Sprintf("%q is not a file id. Use the ids list (kind=\"files\") shows. ", raw)
	const maxNames = 20
	var names []string
	for _, f := range pending {
		if f != nil && strings.TrimSpace(f.Name) != "" {
			names = append(names, fmt.Sprintf("%q", f.Name))
		}
	}
	if len(names) > maxNames {
		names = append(names[:maxNames], "…")
	}
	if len(names) > 0 {
		return msg + "The files made earlier in this turn, which you can name instead, are: " + strings.Join(names, ", ") + "."
	}
	return msg + "No files were made earlier in this turn, so there is no name to use instead. " +
		"An image you can see but have no id for, such as an expression portrait, cannot be moved by name: " +
		"find its id with list first, or leave it. Do not retry with another name."
}
