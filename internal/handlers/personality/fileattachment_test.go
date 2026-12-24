package personality

import (
	"bytes"
	"context"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// attachmentStore records what an upload did to its attachment row.
type attachmentStore struct {
	*fakeStore
	createErr, keyErr error
	created, deleted  int
	key               string
}

func (s *attachmentStore) CreateFileAttachment(_ context.Context, _ uuid.UUID, att models.FileAttachment) (*models.FileAttachment, error) {
	if s.createErr != nil {
		return nil, s.createErr
	}
	s.created++
	att.ID = uuid.New()
	return &att, nil
}

func (s *attachmentStore) SetFileAttachmentS3Key(_ context.Context, _, _ uuid.UUID, key string) error {
	s.key = key
	return s.keyErr
}

func (s *attachmentStore) DeleteFileAttachment(context.Context, uuid.UUID, uuid.UUID) error {
	s.deleted++
	return nil
}

func TestCreateFileAttachment(t *testing.T) {
	for name, tc := range map[string]struct {
		store   attachmentStore
		status  int
		deleted int
	}{
		"stored":                 {status: http.StatusCreated},
		"no such personality":    {store: attachmentStore{createErr: datastore.ErrPersonalityNotFound}, status: http.StatusNotFound},
		"record cannot be saved": {store: attachmentStore{createErr: errors.New("db down")}, status: http.StatusInternalServerError},
		// An image is looked for under the gallery's key, so without the recorded one it is lost.
		"key cannot be recorded": {store: attachmentStore{keyErr: errors.New("db down")}, status: http.StatusInternalServerError, deleted: 1},
	} {
		t.Run(name, func(t *testing.T) {
			userID, personalityID, store := uuid.New(), uuid.New(), tc.store
			store.fakeStore = &fakeStore{}
			var body bytes.Buffer
			form := multipart.NewWriter(&body)
			part, err := form.CreateFormFile("attachment", "table.csv") // stored but not chunked
			require.NoError(t, err)
			_, err = part.Write([]byte("a,b\n1,2\n"))
			require.NoError(t, err)
			require.NoError(t, form.Close())
			req := httptest.NewRequest(http.MethodPost, "/", &body)
			req.Header.Set("Content-Type", form.FormDataContentType())
			req = mux.SetURLVars(req, map[string]string{"id": personalityID.String()})
			req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))

			w := httptest.NewRecorder()
			NewHandler(&store, zap.NewNop(), &agent.Agent{}).CreateFileAttachment(w, req)

			require.Equal(t, tc.status, w.Code, w.Body.String())
			require.Equal(t, tc.deleted, store.deleted)
			if store.created > 0 {
				require.Contains(t, store.key, "users/"+userID.String()+"/personalities/"+personalityID.String()+"/")
			}
		})
	}
}
