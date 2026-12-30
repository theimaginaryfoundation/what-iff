package chat

import (
	"context"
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

// Only a request that names group_id moves the thread: any other save leaves it where it is.
func TestUpdateAndPatchChat_Group(t *testing.T) {
	t.Parallel()
	folder := uuid.New()
	for name, tc := range map[string]struct {
		body    string
		status  int
		set     bool
		groupID *uuid.UUID
	}{
		"into a folder":       {body: `{"name":"n","group_id":"` + folder.String() + `"}`, status: http.StatusOK, set: true, groupID: &folder},
		"out of its folder":   {body: `{"name":"n","group_id":""}`, status: http.StatusOK, set: true},
		"not mentioned":       {body: `{"name":"n"}`, status: http.StatusOK},
		"null says nothing":   {body: `{"name":"n","group_id":null}`, status: http.StatusOK},
		"not a folder's name": {body: `{"name":"n","group_id":"Garden"}`, status: http.StatusBadRequest},
	} {
		for _, method := range []string{http.MethodPatch, http.MethodPut} {
			t.Run(method+" "+name, func(t *testing.T) {
				t.Parallel()
				code, saved, body := sandboxRequest(t, method, "/chat/{id}", tc.body, models.ContextScopeAccount)
				require.Equal(t, tc.status, code, body)
				require.Equal(t, tc.set, saved.SetGroup)
				require.Equal(t, tc.groupID, saved.GroupID)
			})
		}
	}
	code, saved, body := sandboxRequest(t, http.MethodPatch, "/chat/{id}", `{"group_id":""}`, models.ContextScopeAccount)
	require.Equal(t, http.StatusOK, code, "it is a change on its own: %s", body)
	require.True(t, saved.SetGroup)
}

// What the datastore refuses reaches the caller as something they can act on.
func TestChat_GroupErrors(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		err    error
		status int
		says   string
	}{
		"unknown folder": {datastore.ErrChatGroupNotFound, http.StatusNotFound, "Folder not found"},
		"wrong scope":    {datastore.ErrChatGroupScope, http.StatusBadRequest, "always sandboxed"},
		"joining":        {datastore.ErrChatGroupSandboxJoin, http.StatusBadRequest, "when it is created"},
		"leaving":        {datastore.ErrChatGroupSandboxLeave, http.StatusBadRequest, "until it is removed from the sandbox"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			chatID := uuid.New()
			store := &createChatStore{
				fakeStore: fakeStore{
					getChatFn: func(context.Context, uuid.UUID, uuid.UUID) (*models.Chat, error) {
						return &models.Chat{ID: chatID, Name: "n"}, nil
					},
					updateChatFn: func(context.Context, uuid.UUID, models.Chat) (*models.Chat, error) { return nil, tc.err },
				},
				createChatFn: func(context.Context, uuid.UUID, models.Chat) (*models.Chat, error) { return nil, tc.err },
			}
			h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
			router := mux.NewRouter()
			h.RegisterRoutes(router)
			body := `{"name":"n","group_id":"` + uuid.NewString() + `"}`
			for _, r := range [][2]string{{http.MethodPost, "/chat"}, {http.MethodPut, "/chat/" + chatID.String()}, {http.MethodPatch, "/chat/" + chatID.String()}} {
				w := serveJSON(router, r[0], r[1], body)
				require.Equal(t, tc.status, w.Code, "%s: %s", r[0], w.Body)
				require.Contains(t, w.Body.String(), tc.says)
			}
		})
	}
}

func TestListChats_GroupFilter(t *testing.T) {
	t.Parallel()
	folder := uuid.New()
	for query, want := range map[string]models.ChatFilters{
		"":                                 {},
		"?group_id=":                       {},
		"?group_id=none":                   {Ungrouped: true},
		"?group_id=" + folder.String():     {GroupID: &folder},
		"?group_id=" + folder.String()[1:]: {},
	} {
		called := false
		var got models.ChatFilters
		store := &fakeStore{listChatsFn: func(_ context.Context, _ uuid.UUID, _, _ int, f models.ChatFilters) (*models.PaginatedResponse, error) {
			called, got = true, f
			return &models.PaginatedResponse{}, nil
		}}
		h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
		router := mux.NewRouter()
		h.RegisterRoutes(router)
		w := serveJSON(router, http.MethodGet, "/chat"+query, "")
		if len(query) == len("?group_id=")+35 {
			require.Equal(t, http.StatusBadRequest, w.Code, "a bad id must not list every thread as the folder's")
			require.False(t, called)
			continue
		}
		require.Equal(t, http.StatusOK, w.Code, "%s: %s", query, w.Body)
		require.Equal(t, want.GroupID, got.GroupID, query)
		require.Equal(t, want.Ungrouped, got.Ungrouped, query)
	}
}

func serveJSON(router http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, uuid.New())))
	return w
}

// A save that says what it was edited from is checked against what the notes say now.
func TestPatchChatContext_SandboxSaveSaysWhatItWasEditedFrom(t *testing.T) {
	t.Parallel()
	chatID, personalityID := uuid.New(), uuid.New()
	for storeErr, status := range map[error]int{nil: http.StatusOK, datastore.ErrScratchpadChanged: http.StatusConflict, datastore.ErrChatNotSandboxed: http.StatusConflict} {
		var base, edited string
		store := &fakeStore{
			getChatFn: func(context.Context, uuid.UUID, uuid.UUID) (*models.Chat, error) {
				return &models.Chat{ID: chatID, PersonalityID: personalityID, ContextScope: models.ContextScopeSandbox}, nil
			},
			editSandboxScratchpadFn: func(_ context.Context, _, chat, personality uuid.UUID, b, e string) error {
				require.Equal(t, []uuid.UUID{chatID, personalityID}, []uuid.UUID{chat, personality})
				base, edited = b, e
				return storeErr
			},
			getChatContextFn: func(context.Context, uuid.UUID, uuid.UUID) (*models.ChatContext, error) {
				return &models.ChatContext{ChatID: chatID}, nil
			},
		}
		router := mux.NewRouter()
		NewHandler(store, zap.NewNop(), nil, HandlerConfig{}).RegisterRoutes(router)
		w := serveJSON(router, http.MethodPatch, "/chat/"+chatID.String()+"/context", `{"active_scratchpad":"new","edited_from":""}`)
		require.Equal(t, status, w.Code, w.Body)
		require.Equal(t, "", base)
		require.Equal(t, "new", edited)
	}
}
