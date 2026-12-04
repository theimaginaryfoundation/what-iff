package tools

import (
	"context"
	"encoding/base64"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// withPending puts files made earlier in the turn on the context, as the agent loop does.
func withPending(files ...*models.FileAttachment) context.Context {
	return WithPendingTurnFiles(context.Background(), func() []*models.FileAttachment { return files })
}

func pendingImage(name string) *models.FileAttachment {
	return &models.FileAttachment{Name: name, FileType: "image/png", FileContent: base64.StdEncoding.EncodeToString([]byte("png-bytes"))}
}

// what-iff#547: an image generate_image made earlier in the turn has no stored row yet. Fetching it
// by name attaches it for the model to look at, without the store ever being asked.
func TestRecallFetch_FindsAnImageMadeEarlierInTheTurn(t *testing.T) {
	img := pendingImage("sunset_0b5c.png")
	rt := newTestRecallTool(&fakeRecallStore{}) // stores nothing: the file is not saved yet

	out, mems, atts, err := rt.Recall(withPending(img), recallTestChat(), []byte(`{"mode":"fetch","target":"SUNSET_0b5c.png"}`))
	require.NoError(t, err)
	require.Empty(t, mems)
	require.Len(t, atts, 1)
	require.Equal(t, "sunset_0b5c.png", atts[0].Name)
	require.Equal(t, img.FileContent, atts[0].FileContent)
	require.True(t, atts[0].ContextOnly, "for the model to look at: the original already rides the reply")
	require.Equal(t, uuid.Nil, atts[0].ID, "not stored yet, so no ID; saveAgentResponse never links it twice")
	require.False(t, img.ContextOnly, "the turn's own attachment is not changed")

	res := decodeRecall(t, out)
	require.Empty(t, res.Error)
	require.Contains(t, res.Note, "Made earlier in this turn")
}

func TestRecallFetch_ReadsATextFileMadeEarlierInTheTurn(t *testing.T) {
	txt := &models.FileAttachment{Name: "report.md", FileType: "text/markdown", FileContent: base64.StdEncoding.EncodeToString([]byte("# Findings\nall good"))}
	rt := newTestRecallTool(&fakeRecallStore{})

	out, _, atts, err := rt.Recall(withPending(txt), recallTestChat(), []byte(`{"mode":"fetch","target":"report.md"}`))
	require.NoError(t, err)
	require.Empty(t, atts)
	res := decodeRecall(t, out)
	require.Len(t, res.Chunks, 1)
	require.Equal(t, "# Findings\nall good", res.Chunks[0].Text)
	require.Equal(t, "report.md", res.Chunks[0].Name)
	require.Empty(t, res.Chunks[0].AttachmentID)
}

func TestRecallFetch_NamesAPendingFileItCannotReadYet(t *testing.T) {
	pdf := &models.FileAttachment{Name: "scan.pdf", FileType: "application/pdf", FileContent: base64.StdEncoding.EncodeToString([]byte("%PDF-1.7"))}
	rt := newTestRecallTool(&fakeRecallStore{})

	out, _, atts, err := rt.Recall(withPending(pdf), recallTestChat(), []byte(`{"mode":"fetch","target":"scan.pdf"}`))
	require.NoError(t, err)
	require.Empty(t, atts)
	res := decodeRecall(t, out)
	require.Empty(t, res.Error)
	require.Contains(t, res.Note, "next turn")
}

// The file the model just made wins over an older stored file of the same name.
func TestRecallFetch_PrefersTheFileMadeThisTurn(t *testing.T) {
	stored := &models.FileAttachment{ID: uuid.New(), Name: "logo.png", FileType: "image/png"}
	img := pendingImage("logo.png")
	rt := newTestRecallTool(&fakeRecallStore{fileList: []*models.FileAttachment{stored}})

	_, _, atts, err := rt.Recall(withPending(img), recallTestChat(), []byte(`{"mode":"fetch","target":"logo.png"}`))
	require.NoError(t, err)
	require.Len(t, atts, 1)
	require.Equal(t, img.FileContent, atts[0].FileContent)
}

// A near miss lists this turn's files among the names to retry with.
func TestRecallFetch_SuggestsFilesMadeThisTurn(t *testing.T) {
	rt := newTestRecallTool(&fakeRecallStore{})

	out, _, atts, err := rt.Recall(withPending(pendingImage("cat_portrait_9f1e.png")), recallTestChat(), []byte(`{"mode":"fetch","target":"cat_portrait"}`))
	require.NoError(t, err)
	require.Empty(t, atts)
	res := decodeRecall(t, out)
	require.Contains(t, res.Note, "cat_portrait_9f1e.png")
}

// Outside a turn (no pending files on the context) fetch goes to the store as before.
func TestRecallFetch_WithoutPendingFilesUsesTheStore(t *testing.T) {
	rt := newTestRecallTool(&fakeRecallStore{})

	out, _, atts, err := rt.Recall(context.Background(), recallTestChat(), []byte(`{"mode":"fetch","target":"sunset.png"}`))
	require.NoError(t, err)
	require.Empty(t, atts)
	require.Contains(t, decodeRecall(t, out).Note, `No file exactly named "sunset.png"`)
}
