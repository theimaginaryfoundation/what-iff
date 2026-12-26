package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/openai/openai-go/v3/responses"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry/telemetrytest"
	"go.uber.org/zap"
)

// refusingFiles is a file store that refuses to store the keys refuse picks.
type refusingFiles struct {
	*memFiles
	refuse func(key string) bool
}

func (f refusingFiles) UploadFile(ctx context.Context, key string, content []byte, contentType string) error {
	if f.refuse(key) {
		return errors.New("storage is down")
	}
	return f.memFiles.UploadFile(ctx, key, content, contentType)
}

func generatedFile(name, fileType, content string) *models.FileAttachment {
	return &models.FileAttachment{Name: name, FileType: fileType, FileContent: base64.StdEncoding.EncodeToString([]byte(content)), Thumbnail: []byte("thumb")}
}

// A file the reply made whose bytes cannot be stored leaves no attachment behind, and the reply
// says so rather than failing: its text is already written and paid for.
func TestSaveAgentResponse_AGeneratedFileThatCannotBeStoredIsReportedNotShown(t *testing.T) {
	bad := generatedFile("bad.png", "image/png", "")
	bad.FileContent = "not base64!"
	for name, tc := range map[string]struct {
		files storage.FileStore
		made  []*models.FileAttachment
		kept  []string
		note  string
	}{
		"image upload fails": {
			files: refusingFiles{&memFiles{files: map[string][]byte{}}, func(string) bool { return true }},
			made:  []*models.FileAttachment{generatedFile("cat.png", "image/png", "cat")},
			note:  unsavedFilesNote(1),
		},
		"other file upload fails": {
			files: refusingFiles{&memFiles{files: map[string][]byte{}}, func(string) bool { return true }},
			made:  []*models.FileAttachment{generatedFile("notes.txt", "text/plain", "notes")},
			note:  unsavedFilesNote(1),
		},
		"content cannot be decoded": {
			files: &memFiles{files: map[string][]byte{}},
			made:  []*models.FileAttachment{bad},
			note:  unsavedFilesNote(1),
		},
		"no file store": {
			made: []*models.FileAttachment{generatedFile("cat.png", "image/png", "cat"), generatedFile("notes.txt", "text/plain", "notes")},
			note: unsavedFilesNote(2),
		},
		"one of two is stored": {
			files: refusingFiles{&memFiles{files: map[string][]byte{}}, func(key string) bool { return strings.HasSuffix(key, "dog.png") }},
			made:  []*models.FileAttachment{generatedFile("cat.png", "image/png", "cat"), generatedFile("dog.png", "image/png", "dog")},
			kept:  []string{"cat.png"},
			note:  unsavedFilesNote(1),
		},
		"thumbnail upload fails": {
			files: refusingFiles{&memFiles{files: map[string][]byte{}}, func(key string) bool { return strings.Contains(key, "/thumbs/") }},
			made:  []*models.FileAttachment{generatedFile("cat.png", "image/png", "cat")},
			kept:  []string{"cat.png"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			a, _, client, userID, chat := newSkillsAgentFixture(t)
			a.fileStore = tc.files

			reply, err := a.saveAgentResponse(context.Background(), userID, chat.ID, &provider.GenerateResponse{ID: "resp_1", Text: "Here you go."}, nil, tc.made, "gpt-5.1", "", nil, nil, false)

			require.NoError(t, err)
			if tc.note == "" {
				require.Equal(t, "Here you go.", reply.Message)
			} else {
				require.Equal(t, "Here you go.\n\n"+tc.note, reply.Message)
			}
			rows, err := client.FileAttachment.Query().All(context.Background())
			require.NoError(t, err)
			var kept []string
			for _, row := range rows {
				kept = append(kept, row.Name)
				require.NotEmpty(t, row.S3Key)
			}
			require.Equal(t, tc.kept, kept)
			require.Len(t, reply.Attachments, len(tc.kept))
		})
	}
}

// The note goes on a reply that is only a picture too.
func TestNoteUnsavedFiles_OnAReplyWithNoText(t *testing.T) {
	a, ds, _, userID, chat := newSkillsAgentFixture(t)
	tm := telemetrytest.New(t)
	a.telemetry = &telemetry.Telemetry{Logger: zap.NewNop(), Metrics: tm.Metrics}
	reply, err := ds.CreateChatMessage(context.Background(), userID, models.ChatMessage{ChatID: chat.ID, Origin: models.MessageOriginAssistant})
	require.NoError(t, err)

	a.noteUnsavedFiles(context.Background(), userID, reply.ID, 0)
	require.Zero(t, tm.CounterValue(t, telemetry.GeneratedFilesUnsaved.Name))
	a.noteUnsavedFiles(context.Background(), uuid.New(), reply.ID, 1) // someone else's reply is left alone
	same, err := ds.GetChatMessage(context.Background(), userID, reply.ID)
	require.NoError(t, err)
	require.Empty(t, same.Message)

	a.noteUnsavedFiles(context.Background(), userID, reply.ID, 1)
	require.Equal(t, int64(2), tm.CounterValue(t, telemetry.GeneratedFilesUnsaved.Name), "counted even when the note cannot be written")
	noted, err := ds.GetChatMessage(context.Background(), userID, reply.ID)
	require.NoError(t, err)
	require.Equal(t, unsavedFilesNote(1), noted.Message)
}

// OpenAI's own image tool hands its images over after the reply is saved.
func TestSaveMessageAttachments_AnImageThatCannotBeUploadedLeavesNoRow(t *testing.T) {
	_, ds, client, userID, chat := newSkillsAgentFixture(t)
	reply, err := ds.CreateChatMessage(context.Background(), userID, models.ChatMessage{ChatID: chat.ID, Message: "Here.", Origin: models.MessageOriginAssistant})
	require.NoError(t, err)
	var resp responses.Response
	require.NoError(t, json.Unmarshal([]byte(`{"output":[{"type":"image_generation_call","id":"img_1","result":"aGVsbG8="}]}`), &resp))
	rows := func() int {
		n, err := client.FileAttachment.Query().Count(context.Background())
		require.NoError(t, err)
		return n
	}
	files := &memFiles{files: map[string][]byte{}}

	down := provider.NewOpenAIProvider(ds, nil, refusingFiles{files, func(string) bool { return true }}, nil)
	require.Equal(t, 1, down.SaveMessageAttachments(context.Background(), userID, reply.ID, &resp))
	require.Zero(t, rows())

	up := provider.NewOpenAIProvider(ds, nil, files, nil)
	require.Zero(t, up.SaveMessageAttachments(context.Background(), userID, reply.ID, &resp))
	require.Equal(t, 1, rows())
	require.Equal(t, 1, files.count(), "the image; these bytes make no thumbnail")
}
