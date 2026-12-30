package chatgroup

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// store answers every call with group and err, and records what it was asked.
type store struct {
	group *models.ChatGroup
	err   error
	asked models.ChatGroup
	from  uuid.UUID
	patch models.ChatGroupPatch
}

func (s *store) ListChatGroups(context.Context, uuid.UUID) ([]*models.ChatGroup, error) {
	return []*models.ChatGroup{s.group}, s.err
}

func (s *store) CreateChatGroup(_ context.Context, _ uuid.UUID, group models.ChatGroup) (*models.ChatGroup, error) {
	s.asked = group
	return s.group, s.err
}

func (s *store) CreateSharedSandboxFromChat(_ context.Context, _ uuid.UUID, name string, chatID uuid.UUID) (*models.ChatGroup, error) {
	s.asked, s.from = models.ChatGroup{Name: name}, chatID
	return s.group, s.err
}

func (s *store) UpdateChatGroup(_ context.Context, _, id uuid.UUID, patch models.ChatGroupPatch) (*models.ChatGroup, error) {
	s.asked, s.patch = models.ChatGroup{ID: id}, patch
	return s.group, s.err
}

func (s *store) DeleteChatGroup(_ context.Context, _, id uuid.UUID) error {
	s.asked = models.ChatGroup{ID: id}
	return s.err
}

func serve(s *store, method, path, body string) *httptest.ResponseRecorder {
	router := mux.NewRouter()
	NewHandler(s, zap.NewNop()).RegisterRoutes(router)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, uuid.New()))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestRequestsReachTheStore(t *testing.T) {
	s := &store{group: &models.ChatGroup{ID: uuid.New(), Name: "Garden", ContextScope: models.ContextScopeSandbox,
		ChatGroupCounts: models.ChatGroupCounts{ThreadCount: 3, ArchivedCount: 1}}}
	path := "/chat-groups/" + s.group.ID.String()

	w := serve(s, http.MethodGet, "/chat-groups", "")
	require.Equal(t, http.StatusOK, w.Code)
	var list struct{ Results []map[string]any }
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &list))
	require.Len(t, list.Results, 1)
	require.Equal(t, "Garden", list.Results[0]["name"])
	require.Equal(t, "sandbox", list.Results[0]["context_scope"])
	require.EqualValues(t, 3, list.Results[0]["thread_count"])
	require.EqualValues(t, 1, list.Results[0]["archived_count"])

	w = serve(s, http.MethodPost, "/chat-groups", `{"name":"Garden","context_scope":"sandbox"}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body)
	require.Equal(t, models.ChatGroup{Name: "Garden", ContextScope: models.ContextScopeSandbox}, s.asked)

	w = serve(s, http.MethodPatch, path, `{"name":"Allotment"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body)
	require.Equal(t, models.ChatGroup{ID: s.group.ID}, s.asked)
	require.Equal(t, "Allotment", *s.patch.Name)
	require.Nil(t, s.patch.Hidden, "a rename leaves the rest alone")

	w = serve(s, http.MethodPatch, path, `{"hidden":false}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body)
	require.Nil(t, s.patch.Name)
	require.False(t, *s.patch.Hidden)

	chat := uuid.New()
	w = serve(s, http.MethodPost, "/chat-groups", `{"name":"Garden","context_scope":"sandbox","from_chat_id":"`+chat.String()+`"}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body)
	require.Equal(t, chat, s.from)

	w = serve(s, http.MethodDelete, path, "")
	require.Equal(t, http.StatusNoContent, w.Code, w.Body)
	require.Equal(t, models.ChatGroup{ID: s.group.ID}, s.asked)
}

func TestErrorsSayWhatToDo(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
		says   string
	}{
		{datastore.ErrChatGroupNotFound, http.StatusNotFound, "Folder not found"},
		{datastore.ErrChatGroupLimitExceeded, http.StatusConflict, "limit of 200"},
		{datastore.ErrInvalidRequestBody, http.StatusBadRequest, "1 to 80 characters"},
		{datastore.ErrChatNotFound, http.StatusNotFound, "Thread not found"},
		{datastore.ErrChatNotSandboxed, http.StatusBadRequest, "Only a sandboxed thread"},
		{datastore.ErrChatInSharedSandbox, http.StatusBadRequest, "already in a shared sandbox"},
		{errors.New("no connection"), http.StatusInternalServerError, "Failed to create"},
	} {
		w := serve(&store{err: tc.err}, http.MethodPost, "/chat-groups", `{"name":"Garden"}`)
		require.Equal(t, tc.status, w.Code, tc.err)
		require.Contains(t, w.Body.String(), tc.says)
		require.NotContains(t, w.Body.String(), "no connection")
	}
	for path, body := range map[string]string{"/chat-groups": `{"name":`, "/chat-groups?": `{"name":"n","context_scope":"vault"}`} {
		require.Equal(t, http.StatusBadRequest, serve(&store{}, http.MethodPost, path, body).Code, body)
	}
	folderFromChat := `{"name":"n","from_chat_id":"` + uuid.NewString() + `"}`
	require.Equal(t, http.StatusBadRequest, serve(&store{}, http.MethodPost, "/chat-groups", folderFromChat).Code)
	require.Equal(t, http.StatusBadRequest, serve(&store{}, http.MethodPatch, "/chat-groups/"+uuid.NewString(), `{}`).Code)
	require.Equal(t, http.StatusBadRequest, serve(&store{}, http.MethodDelete, "/chat-groups/garden", "").Code)
}
