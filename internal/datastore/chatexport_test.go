package datastore

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Messages that share a time keep one order across the export's pages, so none repeats or goes
// missing at a page edge.
func TestExportChat_MessagesWithEqualTimesAreAllExportedOnce(t *testing.T) {
	ds, cleanup := newTestDatastore(t, createGeneratedTestSchema)
	defer cleanup()
	ctx := context.Background()
	userID, chatID := uuid.New(), uuid.New()
	createTestUser(t, ds, userID)
	createTestChat(t, ds, chatID, userID)

	const count = 250
	sentAt := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	want := make([]string, count)
	// Inserted in descending id order, so an export ordered by time alone would not return id order.
	for i := count - 1; i >= 0; i-- {
		want[i] = fmt.Sprintf("message %d", i)
		var id uuid.UUID
		id[14], id[15] = byte(i>>8), byte(i)
		require.NoError(t, ds.dbClient.ChatMessage.Create().
			SetID(id).SetMessage(want[i]).SetOrigin(chatmessage.OriginUser).
			SetReadStatus(chatmessage.ReadStatusRead).SetSentAt(sentAt).SetChatID(chatID).
			Exec(ctx))
	}

	require.Equal(t, want, exportedMessages(t, ds, userID, chatID))
}

// A question and its answer can share a time in threads imported before imports kept times apart. The
// question comes first in every export, also when the two fall on either side of a page edge.
func TestExports_AQuestionComesBeforeAnAnswerSentAtTheSameTime(t *testing.T) {
	ds, cleanup := newTestDatastore(t, createGeneratedTestSchema)
	defer cleanup()
	ctx := context.Background()
	userID, chatID := uuid.New(), uuid.New()
	createTestUser(t, ds, userID)
	createTestChat(t, ds, chatID, userID)

	start := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	var want []string
	n := byte(0)
	add := func(origin chatmessage.Origin, at time.Time) {
		// The answer has the lower id.
		id := uuid.UUID{0: 1, 15: n}
		if origin == chatmessage.OriginAssistant {
			id[0] = 0
		}
		text := fmt.Sprintf("%s %d", origin, n)
		want = append(want, text)
		require.NoError(t, ds.dbClient.ChatMessage.Create().
			SetID(id).SetMessage(text).SetOrigin(origin).
			SetReadStatus(chatmessage.ReadStatusRead).SetSentAt(at).SetChatID(chatID).
			Exec(ctx))
	}
	// One message before the pairs puts each export's page edge inside a pair.
	add(chatmessage.OriginUser, start)
	for n = 1; n <= accountExportBatchSize/2+10; n++ {
		at := start.Add(time.Duration(n) * time.Second)
		add(chatmessage.OriginUser, at)
		add(chatmessage.OriginAssistant, at)
	}

	require.Equal(t, want, exportedMessages(t, ds, userID, chatID))

	conversations, err := ds.ExportConversationInputs(ctx, userID)
	require.NoError(t, err)
	require.Len(t, conversations, 1)
	var got []string
	for _, m := range conversations[0].Messages {
		got = append(got, m.Text)
	}
	require.Equal(t, want, got)
}

// exportedMessages are the texts in a chat's export, in order.
func exportedMessages(t *testing.T, ds *Datastore, userID, chatID uuid.UUID) []string {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, ds.ExportChat(context.Background(), userID, chatID, &buf))
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	require.NoError(t, err)
	f, err := zr.Open("messages.jsonl")
	require.NoError(t, err)
	defer f.Close()
	var got []string
	for dec := json.NewDecoder(f); dec.More(); {
		var m models.ChatMessageExport
		require.NoError(t, dec.Decode(&m))
		got = append(got, m.Message)
	}
	return got
}

// failingWriter refuses every write. A small archive stays in the ZIP writer's buffer until it is
// closed, so only the close sees the error.
type failingWriter struct{}

var errWriterClosed = errors.New("writer closed")

func (failingWriter) Write([]byte) (int, error) { return 0, errWriterClosed }

func TestExportChat_ReportsAnArchiveThatCouldNotBeFinished(t *testing.T) {
	ds, cleanup := newTestDatastore(t, createGeneratedTestSchema)
	defer cleanup()
	userID, chatID := uuid.New(), uuid.New()
	createTestUser(t, ds, userID)
	createTestChat(t, ds, chatID, userID)

	require.ErrorIs(t, ds.ExportChat(context.Background(), userID, chatID, failingWriter{}), errWriterClosed)
}

func TestExportMemories_ReportsAnArchiveThatCouldNotBeFinished(t *testing.T) {
	ds, cleanup := newTestDatastore(t, createGeneratedTestSchema)
	defer cleanup()
	userID := uuid.New()
	createTestUser(t, ds, userID)

	require.ErrorIs(t, ds.ExportMemories(context.Background(), userID, failingWriter{}), errWriterClosed)
}
