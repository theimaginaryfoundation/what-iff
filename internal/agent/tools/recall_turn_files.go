package tools

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Files made earlier in the same turn (what-iff#547). A tool that produces a file (generate_image,
// an MCP tool returning an image or a blob) hands it back with its result; it is only stored, and
// given a file ID, when the turn's reply is saved (saveAgentResponse). Until then the datastore
// has no row for it, so fetch mode would miss a file the model just made. The agent loop passes the
// turn's not-yet-saved files on the context, and fetch checks them before the store.

// PendingTurnFiles lists the files tools made earlier in this turn that are not saved yet. The
// attachments carry their content in FileContent (base64) and have no ID.
type PendingTurnFiles func() []*models.FileAttachment

type pendingTurnFilesKey struct{}

// WithPendingTurnFiles makes the turn's not-yet-saved files visible to find_context's fetch mode.
func WithPendingTurnFiles(ctx context.Context, files PendingTurnFiles) context.Context {
	if files == nil {
		return ctx
	}
	return context.WithValue(ctx, pendingTurnFilesKey{}, files)
}

func pendingTurnFilesFrom(ctx context.Context) []*models.FileAttachment {
	files, _ := ctx.Value(pendingTurnFilesKey{}).(PendingTurnFiles)
	if files == nil {
		return nil
	}
	return files()
}

// EditPendingTurnFile applies edit to the file made earlier in this turn named name (ignoring case;
// the latest when a name was made twice), under the turn's lock, and reports whether there was one.
// The reply saves that same attachment, so a rename or folder set here is what gets stored.
type EditPendingTurnFile func(name string, edit func(*models.FileAttachment) error) (bool, error)

type editPendingTurnFileKey struct{}

// WithPendingTurnFileEditor lets move_files rename and file this turn's not-yet-saved files.
func WithPendingTurnFileEditor(ctx context.Context, edit EditPendingTurnFile) context.Context {
	if edit == nil {
		return ctx
	}
	return context.WithValue(ctx, editPendingTurnFileKey{}, edit)
}

func pendingTurnFileEditorFrom(ctx context.Context) EditPendingTurnFile {
	edit, _ := ctx.Value(editPendingTurnFileKey{}).(EditPendingTurnFile)
	return edit
}

// pendingTurnFile is the file made earlier in this turn named name (ignoring case), or nil. When
// a name was made twice the latest wins: it is the one the model most recently saw.
func pendingTurnFile(ctx context.Context, name string) *models.FileAttachment {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	files := pendingTurnFilesFrom(ctx)
	for i := len(files) - 1; i >= 0; i-- {
		if f := files[i]; f != nil && strings.EqualFold(f.Name, name) {
			return f
		}
	}
	return nil
}

// pendingTurnFileSuggestions are the names of this turn's files that contain name, for a fetch
// that matched nothing exactly.
func pendingTurnFileSuggestions(ctx context.Context, name string) []string {
	needle := strings.ToLower(strings.TrimSpace(name))
	if needle == "" {
		return nil
	}
	var out []string
	for _, f := range pendingTurnFilesFrom(ctx) {
		if f != nil && f.Name != "" && strings.Contains(strings.ToLower(f.Name), needle) {
			out = append(out, f.Name)
		}
	}
	return out
}

// pendingTurnFileNote tells the model why the file has no ID yet.
const pendingTurnFileNote = "Made earlier in this turn; it is saved to the user's files with your reply and gets a file ID then. Until then refer to it by this name."

// fetchPendingTurnFile serves fetch mode for a file made earlier in this turn, from the bytes the
// tool returned. An image is attached to the model's context like any fetched image (fetchImage);
// text, a document's included, is returned inline like an unchunked file; anything else can only be
// named until it is saved and indexed.
func (t *RecallTool) fetchPendingTurnFile(ctx context.Context, fa *models.FileAttachment) (string, []*models.Memory, []*models.FileAttachment, error) {
	content := strings.TrimSpace(fa.FileContent)
	if strings.HasPrefix(fa.FileType, models.ImageMIMEPrefix) && content != "" {
		// A copy, marked ContextOnly: it is for the model to look at. The original already rides
		// the reply, and a ContextOnly row without an ID is never stored twice (saveAgentResponse
		// links ContextOnly files by ID only).
		att := *fa
		att.ContextOnly = true
		return t.ok(recallResult{
			Mode: recallModeFetch,
			Note: "Image attached to your context for viewing. " + pendingTurnFileNote,
		}, nil, []*models.FileAttachment{&att})
	}
	_, document := documentKind(fa)
	if (document || ReadableAsText(fa)) && content != "" {
		raw, err := base64.StdEncoding.DecodeString(content)
		text, note := string(raw), pendingTurnFileNote
		if err == nil && document {
			var extracted string
			if text, extracted, err = extractDocument(ctx, fa, raw); extracted != "" {
				note = extracted + " " + note
			}
		}
		if err == nil && utf8.ValidString(text) && len(text) > 0 {
			if len(text) > recallUnchunkedMaxChars {
				cut := recallUnchunkedMaxChars
				for cut > 0 && !utf8.RuneStart(text[cut]) {
					cut--
				}
				text = text[:cut]
				note = fmt.Sprintf("Showing the start of %q. %s", fa.Name, note)
			}
			return t.ok(recallResult{
				Mode:   recallModeFetch,
				Chunks: []recallChunk{{SourceType: "file", Name: fa.Name, Text: text}},
				Note:   note,
			}, nil, nil)
		}
	}
	return t.ok(recallResult{
		Mode: recallModeFetch,
		Note: fmt.Sprintf("%q (%s) was made earlier in this turn and is saved with your reply; its contents can be fetched from the next turn, once it is stored and indexed.", fa.Name, fa.FileType),
	}, nil, nil)
}
