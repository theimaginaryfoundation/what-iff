package imagegallery

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
	"go.uber.org/zap"
)

// importStore holds the one attachment an import creates. Like the database, it does nothing on a
// cancelled context.
type importStore struct {
	fakeGalleryStore
	row *models.FileAttachment
}

func (s *importStore) CreateFileAttachment(_ context.Context, _ uuid.UUID, att models.FileAttachment) (*models.FileAttachment, error) {
	att.ID = uuid.New()
	s.row = &att
	created := att
	return &created, nil
}

func (s *importStore) SetFileAttachmentS3Key(ctx context.Context, _, _ uuid.UUID, key string) error {
	if ctx.Err() == nil {
		s.row.S3Key = key
	}
	return ctx.Err()
}

func (s *importStore) DeleteFileAttachment(ctx context.Context, _, _ uuid.UUID) error {
	if ctx.Err() == nil {
		s.row = nil
	}
	return ctx.Err()
}

// importFiles runs onUpload as an upload starts and answers with the request's state after it.
type importFiles struct {
	failingFileStore
	onUpload func()
	stored   []string
}

func (s *importFiles) UploadFile(ctx context.Context, key string, _ []byte, _ string) error {
	if s.onUpload != nil {
		s.onUpload()
	}
	if ctx.Err() == nil {
		s.stored = append(s.stored, key)
	}
	return ctx.Err()
}

func importCSV(t *testing.T, ctx context.Context, userID uuid.UUID, store Store, files storage.FileStore) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("attachment", "table.csv") // stored but not chunked
	require.NoError(t, err)
	_, err = part.Write([]byte("a,b\n1,2\n"))
	require.NoError(t, err)
	require.NoError(t, form.Close())
	req := httptest.NewRequest(http.MethodPost, "/", &body).WithContext(context.WithValue(ctx, middleware.UserIDKey, userID))
	req.Header.Set("Content-Type", form.FormDataContentType())
	w := httptest.NewRecorder()
	NewHandler(store, zap.NewNop(), files, &agent.Agent{}).ImportImage(w, req)
	return w
}

func TestImportStoresAFileThatIsNotAnImageUnderFiles(t *testing.T) {
	userID, store, files := uuid.New(), &importStore{}, &importFiles{}

	w := importCSV(t, context.Background(), userID, store, files)

	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	require.Len(t, files.stored, 1)
	require.True(t, strings.HasPrefix(files.stored[0], "users/"+userID.String()+"/files/"), files.stored[0])
	require.Equal(t, files.stored[0], store.row.S3Key)
}

// Closing the tab as the file is being stored must not leave a gallery entry that cannot open.
func TestImportLeavesNothingWhenTheClientGoesAway(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store := &importStore{}

	w := importCSV(t, ctx, uuid.New(), store, &importFiles{onUpload: cancel})

	require.Equal(t, http.StatusInternalServerError, w.Code)
	require.Nil(t, store.row)
}
