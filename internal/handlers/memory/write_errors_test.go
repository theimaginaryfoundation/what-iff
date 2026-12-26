package memory

import (
	"context"
	"errors"
	"fmt"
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

// failingStore answers every write with err.
type failingStore struct {
	*fakeMemoryStore
	err error
}

func (s failingStore) CreateMemoryFromInput(context.Context, uuid.UUID, models.CreateMemoryInput) (*models.Memory, error) {
	return nil, s.err
}

func (s failingStore) CreateMemoriesBatch(context.Context, uuid.UUID, models.BatchCreateMemoryInput) ([]*models.Memory, []datastore.BatchCreateFailure, error) {
	return nil, nil, s.err
}

func (s failingStore) UpdateMemory(context.Context, uuid.UUID, uuid.UUID, models.MemoryPatch) (*models.Memory, error) {
	return nil, s.err
}

func (s failingStore) PatchMemoriesBatch(context.Context, uuid.UUID, models.BatchPatchMemoryInput) (*models.BatchPatchMemoryResult, error) {
	return nil, s.err
}

func (s failingStore) UpdateMemoryPin(context.Context, uuid.UUID, uuid.UUID, *uuid.UUID) (*models.Memory, error) {
	return nil, s.err
}

func serveWrite(store memoryWriteStore, handle func(*Handler) http.HandlerFunc, body string) *httptest.ResponseRecorder {
	h := &Handler{store: store, logger: zap.NewNop()}
	req := httptest.NewRequest(http.MethodPost, "/memory", strings.NewReader(body))
	req = mux.SetURLVars(req, map[string]string{"id": uuid.NewString()})
	rr := httptest.NewRecorder()
	handle(h)(rr, req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, uuid.New())))
	return rr
}

// Every memory write tells the caller's mistakes from the server's the same way.
func TestMemoryWrites_ErrorStatuses(t *testing.T) {
	t.Parallel()

	routes := map[string]struct {
		handle func(*Handler) http.HandlerFunc
		body   string
	}{
		"create":       {func(h *Handler) http.HandlerFunc { return h.CreateMemory }, `{"content":"x","level":"thread"}`},
		"create batch": {func(h *Handler) http.HandlerFunc { return h.CreateMemoriesBatch }, `{"items":[{"content":"x","level":"thread"}]}`},
		"patch":        {func(h *Handler) http.HandlerFunc { return h.PatchMemory }, `{"level":"thread"}`},
		"patch batch":  {func(h *Handler) http.HandlerFunc { return h.PatchMemoriesBatch }, `{"ids":["` + uuid.NewString() + `"],"patch":{"level":"thread"}}`},
		"pin":          {func(h *Handler) http.HandlerFunc { return h.UpdateMemoryPin }, `{"pinned_personality_id":null}`},
	}
	for name, route := range routes {
		for _, tc := range []struct {
			err     error
			status  int
			message string
		}{
			{fmt.Errorf("%w: thread memory requires chat_id", datastore.ErrInvalidRequestBody), http.StatusBadRequest, `"thread memory requires chat_id"`},
			{datastore.ErrMemoryNotFound, http.StatusNotFound, "Memory not found"},
			{datastore.ErrPersonalityNotFound, http.StatusNotFound, datastore.ErrPersonalityNotFound.Error()},
			{errors.New("connection refused"), http.StatusInternalServerError, "Failed to"},
		} {
			rr := serveWrite(failingStore{newFakeMemoryStore(), tc.err}, route.handle, route.body)
			require.Equal(t, tc.status, rr.Code, "%s: %v", name, tc.err)
			require.Contains(t, rr.Body.String(), tc.message, name)
			require.NotContains(t, rr.Body.String(), "connection refused", name)
		}
	}
}

func TestCreateMemory_NamesTheBadField(t *testing.T) {
	t.Parallel()

	for field, item := range map[string]string{
		"invalid chat_id":               `{"content":"x","level":"thread","chat_id":"nope"}`,
		"invalid pinned_personality_id": `{"content":"x","level":"personality","pinned_personality_id":"nope"}`,
		"invalid confidence":            `{"content":"x","level":"global","confidence":"certain"}`,
	} {
		single := serveWrite(newFakeMemoryStore(), func(h *Handler) http.HandlerFunc { return h.CreateMemory }, item)
		batch := serveWrite(newFakeMemoryStore(), func(h *Handler) http.HandlerFunc { return h.CreateMemoriesBatch }, `{"items":[`+item+`]}`)
		for _, rr := range []*httptest.ResponseRecorder{single, batch} {
			require.Equal(t, http.StatusBadRequest, rr.Code, field)
			require.Contains(t, rr.Body.String(), field)
		}
	}
}
