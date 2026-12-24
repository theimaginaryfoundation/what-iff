package provider

import (
	"context"
	"encoding/json"
	"testing"

	entsql "entgo.io/ent/dialect/sql"

	"entgo.io/ent/dialect"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/openai/openai-go/v3/responses"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
	"go.uber.org/zap"
)

// newFileAttachmentTestDatastore builds a Datastore backed by go-sqlmock, mirroring the
// agent package's own testsupport helper (internal/agent/testsupport_test.go), which this
// package does not otherwise have a copy of.
func newFileAttachmentTestDatastore(t *testing.T) (*datastore.Datastore, sqlmock.Sqlmock, func()) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	drv := entsql.OpenDB(dialect.SQLite, db)
	client := ent.NewClient(ent.Driver(drv))
	ds, err := datastore.NewDatastore(client, db, zap.NewNop(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)
	return ds, mock, func() {
		_ = client.Close()
	}
}

// --- SaveMessageAttachments ---

func TestSaveMessageAttachments_NoMatchingOutputTypeIsNoOp(t *testing.T) {
	t.Parallel()
	a := newTestOpenAIProvider("http://unused.invalid")
	resp := &responses.Response{Output: []responses.ResponseOutputItemUnion{{Type: "reasoning"}}}
	require.Zero(t, a.SaveMessageAttachments(context.Background(), uuid.New(), uuid.New(), resp))
}

func TestSaveMessageAttachments_ImageGenerationCallDispatchesToSaveImageAttachment(t *testing.T) {
	t.Parallel()
	ds, mock, cleanup := newFileAttachmentTestDatastore(t)
	defer cleanup()

	// CreateFileAttachment's user-exists check fails fast (not found), so nothing is stored.
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT .*").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectRollback()

	files := &imageStore{}
	a := NewOpenAIProvider(ds, nil, files, nil)
	var respObj responses.Response
	require.NoError(t, json.Unmarshal([]byte(`{"output":[{"type":"image_generation_call","id":"img_1","result":"aGVsbG8="}]}`), &respObj))

	require.Equal(t, 1, a.SaveMessageAttachments(context.Background(), uuid.New(), uuid.New(), &respObj))
	require.Empty(t, files.stored)
	require.NoError(t, mock.ExpectationsWereMet())
}

// --- saveImageAttachment ---

func TestSaveImageAttachment_CreateFileAttachmentErrorIsReturned(t *testing.T) {
	t.Parallel()
	ds, mock, cleanup := newFileAttachmentTestDatastore(t)
	defer cleanup()
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT .*").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectRollback()

	a := NewOpenAIProvider(ds, nil, &imageStore{}, nil)
	var image responses.ResponseOutputItemImageGenerationCall
	require.NoError(t, json.Unmarshal([]byte(`{"id":"img_1","type":"image_generation_call","result":"aGVsbG8=","status":"completed"}`), &image))

	require.ErrorContains(t, a.saveImageAttachment(context.Background(), uuid.New(), uuid.New(), image), "create file attachment")
	require.NoError(t, mock.ExpectationsWereMet())
}

// An image that cannot be stored is refused before its row is created: the datastore here fails
// the test on any query.
func TestSaveImageAttachment_NothingIsCreatedForAnImageThatCannotBeStored(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		result string
		files  storage.FileStore
		want   string
	}{
		"not base64":    {"not base64!", &imageStore{}, "decode image result"},
		"empty":         {"", &imageStore{}, "image result is empty"},
		"no file store": {"aGVsbG8=", nil, "no file store"},
	} {
		t.Run(name, func(t *testing.T) {
			ds, mock, cleanup := newFileAttachmentTestDatastore(t)
			defer cleanup()
			a := NewOpenAIProvider(ds, nil, tc.files, nil)
			image := responses.ResponseOutputItemImageGenerationCall{ID: "img_1", Result: tc.result}

			require.ErrorContains(t, a.saveImageAttachment(context.Background(), uuid.New(), uuid.New(), image), tc.want)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

// imageStore records the keys stored in it.
type imageStore struct{ stored []string }

func (s *imageStore) UploadFile(_ context.Context, key string, _ []byte, _ string) error {
	s.stored = append(s.stored, key)
	return nil
}
func (s *imageStore) DownloadFile(context.Context, string) ([]byte, error) { return nil, nil }
func (s *imageStore) DeleteFile(context.Context, string) error             { return nil }
