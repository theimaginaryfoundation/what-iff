package mood

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// fakeStore records the mood requests the handlers pass on; other methods are unused here.
type fakeStore struct {
	Store
	created *models.CreateMoodRequest
	updated *models.UpdateMoodRequest
	stored  *models.Mood
	getErr  error
}

func (f *fakeStore) CreateMood(_ context.Context, _ uuid.UUID, req models.CreateMoodRequest) (*models.Mood, error) {
	f.created = &req
	return &models.Mood{ID: uuid.New(), Name: req.Name, TurnSettingValues: req.TurnSettingValues}, nil
}

func (f *fakeStore) UpdateMood(_ context.Context, _ uuid.UUID, id uuid.UUID, req models.UpdateMoodRequest) (*models.Mood, error) {
	f.updated = &req
	return &models.Mood{ID: id, Name: req.Name, TurnSettingValues: req.TurnSettingValues}, nil
}

func (f *fakeStore) GetMood(context.Context, uuid.UUID, uuid.UUID) (*models.Mood, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.stored != nil {
		return f.stored, nil
	}
	return &models.Mood{}, nil
}

func moodRequest(t *testing.T, method, body string, handle func(*Handler) http.HandlerFunc, stored ...*models.Mood) (*fakeStore, *httptest.ResponseRecorder) {
	t.Helper()
	store := &fakeStore{}
	if len(stored) > 0 {
		store.stored = stored[0]
	}
	return store, serveMood(store, method, body, handle)
}

func serveMood(store *fakeStore, method, body string, handle func(*Handler) http.HandlerFunc) *httptest.ResponseRecorder {
	h := NewHandler(store, zap.NewNop(), nil)
	id := uuid.New()
	req := httptest.NewRequest(method, "/mood/"+id.String(), strings.NewReader(body))
	req = mux.SetURLVars(req, map[string]string{"id": id.String()})
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, uuid.New()))
	w := httptest.NewRecorder()
	handle(h)(w, req)
	return w
}

// A mode's reasoning effort and agent loop (ADR 0x026) are validated and passed on; "" is "not set".
func TestMoodHandlers_TurnSettings(t *testing.T) {
	create := func(h *Handler) http.HandlerFunc { return h.CreateMood }
	update := func(h *Handler) http.HandlerFunc { return h.UpdateMood }

	store, w := moodRequest(t, http.MethodPost, `{"name":"Research","reasoning_effort":"high","agent_loop":""}`, create)
	if w.Code >= 300 {
		t.Fatalf("create status %d: %s", w.Code, w.Body.String())
	}
	if store.created.ReasoningEffort == nil || *store.created.ReasoningEffort != models.ReasoningEffortHigh || store.created.AgentLoop != nil {
		t.Fatalf("create passed %+v", store.created.TurnSettingValues)
	}

	store, w = moodRequest(t, http.MethodPut, `{"name":"Research","agent_loop":"advanced"}`, update)
	if w.Code >= 300 {
		t.Fatalf("update status %d: %s", w.Code, w.Body.String())
	}
	if store.updated.AgentLoop == nil || *store.updated.AgentLoop != models.AgentLoopAdvanced || store.updated.ReasoningEffort != nil {
		t.Fatalf("update passed %+v", store.updated.TurnSettingValues)
	}

	for _, handle := range []func(*Handler) http.HandlerFunc{create, update} {
		store, w := moodRequest(t, http.MethodPost, `{"name":"x","reasoning_effort":"max"}`, handle)
		if w.Code != http.StatusBadRequest || store.created != nil || store.updated != nil {
			t.Fatalf("invalid effort: status %d", w.Code)
		}
	}
}

// The create form's model reaches the store, as the edit form's does.
func TestMoodHandlers_RecommendedModel(t *testing.T) {
	body := `{"name":"Research","recommended_model":"model-1"}`
	store, w := moodRequest(t, http.MethodPost, body, func(h *Handler) http.HandlerFunc { return h.CreateMood })
	if w.Code != http.StatusCreated || store.created.RecommendedModel != "model-1" {
		t.Fatalf("create: status %d, passed %+v", w.Code, store.created)
	}
	store, w = moodRequest(t, http.MethodPut, body, func(h *Handler) http.HandlerFunc { return h.UpdateMood })
	if w.Code != http.StatusOK || store.updated.RecommendedModel != "model-1" {
		t.Fatalf("update: status %d, passed %+v", w.Code, store.updated)
	}
}

// PUT keeps a setting the client did not send (an older client must not clear it by saving);
// "" sent explicitly still clears.
func TestUpdateMood_KeepsOmittedTurnSettings(t *testing.T) {
	update := func(h *Handler) http.HandlerFunc { return h.UpdateMood }
	high, adv := models.ReasoningEffortHigh, models.AgentLoopAdvanced
	stored := &models.Mood{TurnSettingValues: models.TurnSettingValues{ReasoningEffort: &high, AgentLoop: &adv}}

	store, w := moodRequest(t, http.MethodPut, `{"name":"Research"}`, update, stored)
	if w.Code >= 300 {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if store.updated.ReasoningEffort == nil || *store.updated.ReasoningEffort != high || store.updated.AgentLoop == nil || *store.updated.AgentLoop != adv {
		t.Fatalf("omitted settings were not kept: %+v", store.updated.TurnSettingValues)
	}

	store, _ = moodRequest(t, http.MethodPut, `{"name":"Research","reasoning_effort":""}`, update, stored)
	if store.updated.ReasoningEffort != nil || store.updated.AgentLoop == nil {
		t.Fatalf("an explicit clear must clear, and only that key: %+v", store.updated.TurnSettingValues)
	}

	// When the stored mode can't be read, saving would clear the omitted settings.
	for getErr, want := range map[error]int{
		errors.New("connection refused"): http.StatusInternalServerError,
		datastore.ErrMoodNotFound:        http.StatusNotFound,
	} {
		store := &fakeStore{getErr: getErr}
		w := serveMood(store, http.MethodPut, `{"name":"Research"}`, update)
		if w.Code != want || store.updated != nil {
			t.Fatalf("GetMood error %v: status %d, saved %+v", getErr, w.Code, store.updated)
		}
	}
}
