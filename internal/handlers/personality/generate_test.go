package personality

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
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

type fakePersonalityAgent struct {
	enqueuePersonalityGenerationJobFn func(ctx context.Context, userID, flowID uuid.UUID) (*models.Job, error)
	enqueueExpressionCandidatesJobFn  func(ctx context.Context, userID, personalityID uuid.UUID, keys []string, referenceImageID *uuid.UUID) (*models.Job, error)
}

func (f *fakePersonalityAgent) EnqueueExpressionCandidatesJob(ctx context.Context, userID, personalityID uuid.UUID, keys []string, referenceImageID *uuid.UUID) (*models.Job, error) {
	if f.enqueueExpressionCandidatesJobFn != nil {
		return f.enqueueExpressionCandidatesJobFn(ctx, userID, personalityID, keys, referenceImageID)
	}
	return nil, errors.New("not implemented")
}

func (f *fakePersonalityAgent) EnqueueExpressionGridJob(ctx context.Context, userID, personalityID uuid.UUID) (*models.Job, error) {
	return nil, errors.New("not implemented")
}

func (f *fakePersonalityAgent) EnqueuePersonalityPortraitJob(ctx context.Context, userID, flowID uuid.UUID, systemPrompt, imageStyle string) (*models.Job, error) {
	return nil, errors.New("not implemented")
}

func (f *fakePersonalityAgent) EnqueuePersonalityGenerationJob(ctx context.Context, userID, flowID uuid.UUID) (*models.Job, error) {
	if f.enqueuePersonalityGenerationJobFn != nil {
		return f.enqueuePersonalityGenerationJobFn(ctx, userID, flowID)
	}
	return nil, errors.New("not implemented")
}

func TestGetOrCreateFlow_ReturnsExistingFlow(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	flowID := uuid.New()

	store := &fakeStore{
		getOrCreateActiveFlowFn: func(ctx context.Context, uid uuid.UUID) (*models.PersonalityGenFlow, error) {
			return &models.PersonalityGenFlow{
				ID:          flowID,
				Status:      "in_progress",
				CurrentStep: 2,
				Answers:     map[string]string{"name": "Sparky"},
			}, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil)
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodGet, "/personality/generate", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	var resp models.PersonalityGenFlow
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.ID != flowID {
		t.Fatalf("expected flow id %s, got %s", flowID, resp.ID)
	}
	if resp.CurrentStep != 2 {
		t.Fatalf("expected current_step 2, got %d", resp.CurrentStep)
	}
}

func TestGetFlow_ReturnsFlowByID(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	flowID := uuid.New()

	store := &fakeStore{
		getFlowFn: func(ctx context.Context, uid, fid uuid.UUID) (*models.PersonalityGenFlow, error) {
			if uid != userID || fid != flowID {
				t.Fatalf("unexpected ids user=%s flow=%s", uid, fid)
			}
			return &models.PersonalityGenFlow{
				ID:          fid,
				Status:      "in_progress",
				CurrentStep: 1,
				Answers:     map[string]string{"general_description": "curious"},
			}, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil)
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodGet, "/personality/generate/"+flowID.String(), nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	var resp models.PersonalityGenFlow
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.ID != flowID {
		t.Fatalf("expected flow id %s, got %s", flowID, resp.ID)
	}
}

func TestUpdateFlow_SavesProgress(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	flowID := uuid.New()

	var savedStep int
	var savedAnswers map[string]string

	store := &fakeStore{
		updateFlowFn: func(ctx context.Context, uid uuid.UUID, fid uuid.UUID, req models.UpdateFlowRequest) (*models.PersonalityGenFlow, error) {
			savedStep = req.CurrentStep
			savedAnswers = req.Answers
			return &models.PersonalityGenFlow{
				ID:          fid,
				Status:      "in_progress",
				CurrentStep: req.CurrentStep,
				Answers:     req.Answers,
			}, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil)
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	body := `{"current_step": 3, "answers": {"name": "Sparky", "vibe": "playful"}}`
	req := httptest.NewRequest(http.MethodPut, "/personality/generate/"+flowID.String(), strings.NewReader(body))
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if savedStep != 3 {
		t.Fatalf("expected saved step 3, got %d", savedStep)
	}
	if savedAnswers["name"] != "Sparky" {
		t.Fatalf("expected answer 'Sparky', got %q", savedAnswers["name"])
	}
}

func TestResetFlow_ReturnsFreshFlow(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	oldFlowID := uuid.New()
	newFlowID := uuid.New()

	store := &fakeStore{
		resetFlowFn: func(ctx context.Context, uid, fid uuid.UUID) (*models.PersonalityGenFlow, error) {
			if uid != userID || fid != oldFlowID {
				t.Fatalf("unexpected reset ids user=%s flow=%s", uid, fid)
			}
			return &models.PersonalityGenFlow{
				ID:          newFlowID,
				Status:      "in_progress",
				CurrentStep: 0,
				Answers:     map[string]string{},
				ImageStyle:  "auto",
			}, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil)
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodPost, "/personality/generate/"+oldFlowID.String()+"/reset", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	var resp models.PersonalityGenFlow
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.ID != newFlowID {
		t.Fatalf("expected new flow id %s, got %s", newFlowID, resp.ID)
	}
	if resp.CurrentStep != 0 {
		t.Fatalf("expected current_step 0, got %d", resp.CurrentStep)
	}
}

func TestResetFlow_ActiveGenerationJob_ReturnsConflict(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	flowID := uuid.New()
	jobID := uuid.New()

	store := &fakeStore{
		resetFlowFn: func(ctx context.Context, uid, fid uuid.UUID) (*models.PersonalityGenFlow, error) {
			return nil, datastore.ErrFlowGenerationJobAlreadyActive
		},
		findActivePersonalityGenerationJobFn: func(ctx context.Context, uid, fid uuid.UUID) (*models.Job, error) {
			return &models.Job{
				ID:        jobID,
				UserID:    uid,
				JobType:   "personality_generation",
				Reference: fid.String(),
				Status:    models.JobStatusProcessing,
			}, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil)
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodPost, "/personality/generate/"+flowID.String()+"/reset", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusConflict {
		t.Fatalf("expected %d, got %d: %s", http.StatusConflict, w.Code, w.Body.String())
	}

	var resp models.PersonalityMediaJobConflict
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Active.JobID != jobID.String() {
		t.Fatalf("expected active job id %s, got %s", jobID, resp.Active.JobID)
	}
}

func TestCompleteFlow_EnqueuesGenerationJob(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	flowID := uuid.New()
	jobID := uuid.New()

	store := &fakeStore{
		getFlowFn: func(ctx context.Context, uid, fid uuid.UUID) (*models.PersonalityGenFlow, error) {
			return &models.PersonalityGenFlow{
				ID:      fid,
				Status:  "in_progress",
				Answers: map[string]string{"general_description": "helpful fox"},
			}, nil
		},
	}
	agent := &fakePersonalityAgent{
		enqueuePersonalityGenerationJobFn: func(ctx context.Context, uid, fid uuid.UUID) (*models.Job, error) {
			if uid != userID || fid != flowID {
				t.Fatalf("unexpected enqueue ids user=%s flow=%s", uid, fid)
			}
			return &models.Job{ID: jobID, JobType: "personality_generation"}, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil)
	h.personalityAgent = agent
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodPost, "/personality/generate/"+flowID.String()+"/complete", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected %d, got %d: %s", http.StatusAccepted, w.Code, w.Body.String())
	}

	var resp models.PersonalityMediaJobResponse
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.JobID != jobID.String() {
		t.Fatalf("expected job id %s, got %s", jobID, resp.JobID)
	}
	if resp.JobType != "personality_generation" {
		t.Fatalf("expected job type personality_generation, got %s", resp.JobType)
	}
}

func TestCompleteFlow_ConflictReturnsActiveJob(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	flowID := uuid.New()
	activeJobID := uuid.New()
	store := &fakeStore{
		getFlowFn: func(ctx context.Context, uid, fid uuid.UUID) (*models.PersonalityGenFlow, error) {
			return &models.PersonalityGenFlow{
				ID:      fid,
				Status:  "in_progress",
				Answers: map[string]string{"general_description": "helpful fox"},
			}, nil
		},
	}
	agent := &fakePersonalityAgent{
		enqueuePersonalityGenerationJobFn: func(ctx context.Context, uid, fid uuid.UUID) (*models.Job, error) {
			return nil, &agent.ErrPersonalityMediaJobActive{
				Job: &models.Job{
					ID:        activeJobID,
					UserID:    uid,
					JobType:   "personality_generation",
					Reference: fid.String(),
					Status:    models.JobStatusProcessing,
				},
			}
		},
	}
	h := NewHandler(store, zap.NewNop(), nil)
	h.personalityAgent = agent
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodPost, "/personality/generate/"+flowID.String()+"/complete", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusConflict {
		t.Fatalf("expected %d, got %d: %s", http.StatusConflict, w.Code, w.Body.String())
	}

	var resp models.PersonalityMediaJobConflict
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Active.JobID != activeJobID.String() {
		t.Fatalf("expected active job id %s, got %s", activeJobID, resp.Active.JobID)
	}
}

// The draft stays as it is until the new one is saved, so it survives a run that can't start or
// fails. Clearing it up front, through UpdateFlow, would lose it.
func TestRegenerateFlow_KeepsTheDraftUntilTheRunSaves(t *testing.T) {
	t.Parallel()

	jobID := uuid.New()
	for name, tc := range map[string]struct {
		agent    PersonalityAgent
		wantCode int
	}{
		"enqueued": {
			agent: &fakePersonalityAgent{enqueuePersonalityGenerationJobFn: func(context.Context, uuid.UUID, uuid.UUID) (*models.Job, error) {
				return &models.Job{ID: jobID, JobType: "personality_generation"}, nil
			}},
			wantCode: http.StatusAccepted,
		},
		"another media job is running": {
			agent: &fakePersonalityAgent{enqueuePersonalityGenerationJobFn: func(context.Context, uuid.UUID, uuid.UUID) (*models.Job, error) {
				return nil, &agent.ErrPersonalityMediaJobActive{Job: &models.Job{ID: jobID, JobType: "personality_portrait", Reference: uuid.NewString()}}
			}},
			wantCode: http.StatusConflict,
		},
		"no agent": {wantCode: http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store := &fakeStore{
				getFlowFn: func(_ context.Context, _, fid uuid.UUID) (*models.PersonalityGenFlow, error) {
					return &models.PersonalityGenFlow{ID: fid, Status: "generated", CurrentStep: 3, Answers: map[string]string{"general_description": "helpful fox"}}, nil
				},
				updateFlowFn: func(context.Context, uuid.UUID, uuid.UUID, models.UpdateFlowRequest) (*models.PersonalityGenFlow, error) {
					t.Error("regenerate must not touch the draft")
					return nil, errors.New("unexpected update")
				},
			}
			h := NewHandler(store, zap.NewNop(), nil)
			h.personalityAgent = tc.agent
			router := mux.NewRouter()
			h.RegisterRoutes(router)

			req := httptest.NewRequest(http.MethodPost, "/personality/generate/"+uuid.NewString()+"/regenerate", nil)
			req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, uuid.New()))
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			if w.Code != tc.wantCode {
				t.Fatalf("expected %d, got %d: %s", tc.wantCode, w.Code, w.Body.String())
			}
		})
	}
}

func TestGetActiveGenerationJob_ReturnsJob(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	flowID := uuid.New()
	jobID := uuid.New()
	store := &fakeStore{
		findActivePersonalityGenerationJobFn: func(ctx context.Context, uid, fid uuid.UUID) (*models.Job, error) {
			return &models.Job{
				ID:        jobID,
				UserID:    uid,
				JobType:   "personality_generation",
				Reference: fid.String(),
				Status:    models.JobStatusProcessing,
			}, nil
		},
	}
	h := NewHandler(store, zap.NewNop(), nil)
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodGet, "/personality/generate/"+flowID.String()+"/active-job", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	var resp models.ActivePersonalityMediaJob
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.JobID != jobID.String() {
		t.Fatalf("expected job id %s, got %s", jobID, resp.JobID)
	}
	if resp.FlowID == nil || *resp.FlowID != flowID.String() {
		t.Fatalf("expected flow id %s in response", flowID)
	}
}

func TestAcceptFlow_CreatesPersonality(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	flowID := uuid.New()
	personalityID := uuid.New()

	var createdName string
	var createdPrompt string
	var acceptedFlowID uuid.UUID
	var defaultedTo uuid.UUID

	store := &fakeStore{
		getFlowFn: func(ctx context.Context, uid, fid uuid.UUID) (*models.PersonalityGenFlow, error) {
			return &models.PersonalityGenFlow{
				ID:              fid,
				Status:          "generated",
				CurrentStep:     4,
				Answers:         map[string]string{"name": "TestBot"},
				GeneratedPrompt: "You are TestBot, a helpful assistant.",
			}, nil
		},
		listPersonalitiesFn: func(ctx context.Context, uid uuid.UUID, pageNum, pageSize int, filters models.PersonalityFilters) (*models.PaginatedResponse, error) {
			return &models.PaginatedResponse{Results: []any{}, TotalCount: 0, Page: 1}, nil
		},
		createPersonalityFn: func(ctx context.Context, uid uuid.UUID, p models.Personality) (*models.Personality, error) {
			createdName = p.Name
			createdPrompt = p.SystemPrompt
			return &models.Personality{ID: personalityID, Name: p.Name, SystemPrompt: p.SystemPrompt}, nil
		},
		setDefaultPersonalityFn: func(ctx context.Context, uid, pid uuid.UUID) error {
			defaultedTo = pid
			return nil
		},
		acceptFlowFn: func(ctx context.Context, uid, fid, pid uuid.UUID) (*models.PersonalityGenFlow, error) {
			acceptedFlowID = fid
			return &models.PersonalityGenFlow{ID: fid, Status: "accepted"}, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil)
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodPost, "/personality/generate/"+flowID.String()+"/accept", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected %d, got %d: %s", http.StatusCreated, w.Code, w.Body.String())
	}
	if createdName != "TestBot" {
		t.Fatalf("expected personality name 'TestBot', got %q", createdName)
	}
	if createdPrompt != "You are TestBot, a helpful assistant." {
		t.Fatalf("expected generated prompt, got %q", createdPrompt)
	}
	if acceptedFlowID != flowID {
		t.Fatalf("expected accepted flow id %s, got %s", flowID, acceptedFlowID)
	}
	if defaultedTo != personalityID {
		t.Fatalf("expected the first personality %s to become the default, got %s", personalityID, defaultedTo)
	}
}

func TestAcceptFlow_NoGeneratedPrompt_Returns400(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	flowID := uuid.New()

	store := &fakeStore{
		getFlowFn: func(ctx context.Context, uid, fid uuid.UUID) (*models.PersonalityGenFlow, error) {
			return &models.PersonalityGenFlow{
				ID:          fid,
				Status:      "in_progress",
				CurrentStep: 2,
				Answers:     map[string]string{"name": "Sparky"},
			}, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil)
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodPost, "/personality/generate/"+flowID.String()+"/accept", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
}

func TestAcceptFlow_InvalidOptionalBody_Returns400(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	flowID := uuid.New()

	store := &fakeStore{
		getFlowFn: func(ctx context.Context, uid, fid uuid.UUID) (*models.PersonalityGenFlow, error) {
			return &models.PersonalityGenFlow{
				ID:              fid,
				Status:          "generated",
				CurrentStep:     4,
				Answers:         map[string]string{"name": "TestBot"},
				GeneratedPrompt: "You are TestBot, a helpful assistant.",
			}, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil)
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodPost, "/personality/generate/"+flowID.String()+"/accept", strings.NewReader("{not-json"))
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
}

func TestAcceptFlow_AcceptLinkFails_Returns500(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	flowID := uuid.New()
	personalityID := uuid.New()
	var deleted []uuid.UUID

	store := &fakeStore{
		getFlowFn: func(ctx context.Context, uid, fid uuid.UUID) (*models.PersonalityGenFlow, error) {
			return &models.PersonalityGenFlow{
				ID:              fid,
				Status:          "generated",
				CurrentStep:     4,
				Answers:         map[string]string{"name": "TestBot"},
				GeneratedPrompt: "You are TestBot, a helpful assistant.",
			}, nil
		},
		listPersonalitiesFn: func(ctx context.Context, uid uuid.UUID, pageNum, pageSize int, filters models.PersonalityFilters) (*models.PaginatedResponse, error) {
			return &models.PaginatedResponse{Results: []any{}, TotalCount: 0, Page: 1}, nil
		},
		createPersonalityFn: func(ctx context.Context, uid uuid.UUID, p models.Personality) (*models.Personality, error) {
			return &models.Personality{ID: personalityID, Name: p.Name, SystemPrompt: p.SystemPrompt}, nil
		},
		acceptFlowFn: func(ctx context.Context, uid, fid, pid uuid.UUID) (*models.PersonalityGenFlow, error) {
			return nil, errors.New("accept failed")
		},
		deletePersonalityFn: func(_ context.Context, _, id uuid.UUID) error {
			deleted = append(deleted, id)
			return nil
		},
		setDefaultPersonalityFn: func(context.Context, uuid.UUID, uuid.UUID) error {
			t.Error("a personality that is taken back must not become the default")
			return nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil)
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodPost, "/personality/generate/"+flowID.String()+"/accept", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected %d, got %d: %s", http.StatusInternalServerError, w.Code, w.Body.String())
	}
	// The page asks the person to try again, which would otherwise make a second copy.
	if len(deleted) != 1 || deleted[0] != personalityID {
		t.Fatalf("expected the unlinked personality %s to be deleted, got %v", personalityID, deleted)
	}
}

func postAcceptFlow(store *fakeStore) *httptest.ResponseRecorder {
	store.listPersonalitiesFn = func(context.Context, uuid.UUID, int, int, models.PersonalityFilters) (*models.PaginatedResponse, error) {
		return &models.PaginatedResponse{Results: []any{}, TotalCount: 1, Page: 1}, nil
	}
	h := NewHandler(store, zap.NewNop(), nil)
	router := mux.NewRouter()
	h.RegisterRoutes(router)
	req := httptest.NewRequest(http.MethodPost, "/personality/generate/"+uuid.NewString()+"/accept", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, uuid.New()))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

// A client that lost the first answer sends the request again.
func TestAcceptFlow_AlreadyAccepted(t *testing.T) {
	t.Parallel()

	personalityID := uuid.New()
	for name, tc := range map[string]struct {
		linked   *uuid.UUID
		getErr   error
		wantCode int
	}{
		"returns the personality it made":     {linked: &personalityID, wantCode: http.StatusOK},
		"that personality was deleted":        {wantCode: http.StatusConflict},
		"deleted between the two lookups":     {linked: &personalityID, getErr: datastore.ErrPersonalityNotFound, wantCode: http.StatusConflict},
		"the personality could not be loaded": {linked: &personalityID, getErr: errors.New("db down"), wantCode: http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := postAcceptFlow(&fakeStore{
				getFlowFn: func(_ context.Context, _, fid uuid.UUID) (*models.PersonalityGenFlow, error) {
					return &models.PersonalityGenFlow{ID: fid, Status: "accepted", GeneratedPrompt: "You are TestBot.", PersonalityID: tc.linked}, nil
				},
				getPersonalityFn: func(_ context.Context, _, id uuid.UUID) (*models.Personality, error) {
					if tc.getErr != nil {
						return nil, tc.getErr
					}
					return &models.Personality{ID: id, Name: "TestBot"}, nil
				},
				createPersonalityFn: func(context.Context, uuid.UUID, models.Personality) (*models.Personality, error) {
					t.Error("a second accept must not create another personality")
					return nil, errors.New("unexpected create")
				},
			})
			if w.Code != tc.wantCode {
				t.Fatalf("expected %d, got %d: %s", tc.wantCode, w.Code, w.Body.String())
			}
			if tc.wantCode == http.StatusOK && !strings.Contains(w.Body.String(), personalityID.String()) {
				t.Fatalf("expected personality %s, got %s", personalityID, w.Body.String())
			}
		})
	}
}

// The link step can report an error although it was saved, for instance when the database connection
// drops during the commit. The flow then says so, and deleting the personality would lose the draft.
func TestAcceptFlow_LinkErrorWithoutAKnownFailureKeepsThePersonality(t *testing.T) {
	t.Parallel()

	personalityID := uuid.New()
	for name, tc := range map[string]struct {
		reread    *models.PersonalityGenFlow
		rereadErr error
		wantCode  int
	}{
		"the link was saved":       {reread: &models.PersonalityGenFlow{Status: "accepted", PersonalityID: &personalityID}, wantCode: http.StatusCreated},
		"the flow can't be reread": {rereadErr: errors.New("db down"), wantCode: http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			linked := false
			w := postAcceptFlow(&fakeStore{
				getFlowFn: func(_ context.Context, _, fid uuid.UUID) (*models.PersonalityGenFlow, error) {
					if linked {
						return tc.reread, tc.rereadErr
					}
					return &models.PersonalityGenFlow{ID: fid, Status: "generated", GeneratedPrompt: "You are kind."}, nil
				},
				createPersonalityFn: func(_ context.Context, _ uuid.UUID, p models.Personality) (*models.Personality, error) {
					return &models.Personality{ID: personalityID, Name: p.Name}, nil
				},
				acceptFlowFn: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (*models.PersonalityGenFlow, error) {
					linked = true
					return nil, errors.New("connection lost")
				},
				deletePersonalityFn: func(context.Context, uuid.UUID, uuid.UUID) error {
					t.Error("the personality may be the flow's, so it must stay")
					return nil
				},
			})
			if w.Code != tc.wantCode {
				t.Fatalf("expected %d, got %d: %s", tc.wantCode, w.Code, w.Body.String())
			}
		})
	}
}

// Someone closing the page right after pressing accept still gets the personality, as the default
// when it is their first: a repeated accept doesn't run these steps again.
func TestAcceptFlow_FinishesWhenTheClientLeaves(t *testing.T) {
	t.Parallel()

	ctx, leave := context.WithCancel(context.WithValue(context.Background(), middleware.UserIDKey, uuid.New()))
	defer leave()
	madeDefault := false
	store := &fakeStore{
		getFlowFn: func(_ context.Context, _, fid uuid.UUID) (*models.PersonalityGenFlow, error) {
			return &models.PersonalityGenFlow{ID: fid, Status: "generated", GeneratedPrompt: "You are kind."}, nil
		},
		listPersonalitiesFn: func(context.Context, uuid.UUID, int, int, models.PersonalityFilters) (*models.PaginatedResponse, error) {
			return &models.PaginatedResponse{Results: []any{}, Page: 1}, nil
		},
		createPersonalityFn: func(_ context.Context, _ uuid.UUID, p models.Personality) (*models.Personality, error) {
			leave()
			return &models.Personality{ID: uuid.New(), Name: p.Name}, nil
		},
		acceptFlowFn: func(ctx context.Context, _, fid, _ uuid.UUID) (*models.PersonalityGenFlow, error) {
			return &models.PersonalityGenFlow{ID: fid, Status: "accepted"}, ctx.Err()
		},
		setDefaultPersonalityFn: func(ctx context.Context, _, _ uuid.UUID) error {
			madeDefault = ctx.Err() == nil
			return ctx.Err()
		},
		deletePersonalityFn: func(context.Context, uuid.UUID, uuid.UUID) error {
			t.Error("the personality was accepted, so it must stay")
			return nil
		},
	}
	router := mux.NewRouter()
	NewHandler(store, zap.NewNop(), nil).RegisterRoutes(router)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/personality/generate/"+uuid.NewString()+"/accept", nil).WithContext(ctx))

	if w.Code != http.StatusCreated || !madeDefault {
		t.Fatalf("got %d, made default %v: %s", w.Code, madeDefault, w.Body.String())
	}
}

func TestAcceptFlow_NoNameAnywhereUsesTheFallback(t *testing.T) {
	t.Parallel()

	var created string
	w := postAcceptFlow(&fakeStore{
		getFlowFn: func(_ context.Context, _, fid uuid.UUID) (*models.PersonalityGenFlow, error) {
			return &models.PersonalityGenFlow{ID: fid, Status: "generated", GeneratedPrompt: "You are kind."}, nil
		},
		createPersonalityFn: func(_ context.Context, _ uuid.UUID, p models.Personality) (*models.Personality, error) {
			created = p.Name
			return &models.Personality{ID: uuid.New(), Name: p.Name}, nil
		},
		acceptFlowFn: func(_ context.Context, _, fid, _ uuid.UUID) (*models.PersonalityGenFlow, error) {
			return &models.PersonalityGenFlow{ID: fid, Status: "accepted"}, nil
		},
	})
	if w.Code != http.StatusCreated || created != "Generated Personality" {
		t.Fatalf("got %d with name %q: %s", w.Code, created, w.Body.String())
	}
}

func TestAcceptFlow_CoverImageGone_Returns404(t *testing.T) {
	t.Parallel()

	w := postAcceptFlow(&fakeStore{
		getFlowFn: func(_ context.Context, _, fid uuid.UUID) (*models.PersonalityGenFlow, error) {
			return &models.PersonalityGenFlow{ID: fid, Status: "generated", GeneratedPrompt: "You are kind.", GeneratedNames: []string{"Kind"}}, nil
		},
		createPersonalityFn: func(context.Context, uuid.UUID, models.Personality) (*models.Personality, error) {
			return nil, datastore.ErrFileAttachmentNotFound
		},
	})
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "Cover image not found") {
		t.Fatalf("got %d: %s", w.Code, w.Body.String())
	}
}

// A second click while the first accept is still running: both answers name the same personality,
// and the one the second made is deleted.
func TestAcceptFlow_AcceptedMeanwhileReturnsTheFirstPersonality(t *testing.T) {
	t.Parallel()

	first, second := uuid.New(), uuid.New()
	raced := false
	var deleted []uuid.UUID
	w := postAcceptFlow(&fakeStore{
		getFlowFn: func(_ context.Context, _, fid uuid.UUID) (*models.PersonalityGenFlow, error) {
			if raced {
				return &models.PersonalityGenFlow{ID: fid, Status: "accepted", GeneratedPrompt: "You are kind.", PersonalityID: &first}, nil
			}
			return &models.PersonalityGenFlow{ID: fid, Status: "generated", GeneratedPrompt: "You are kind."}, nil
		},
		createPersonalityFn: func(_ context.Context, _ uuid.UUID, p models.Personality) (*models.Personality, error) {
			return &models.Personality{ID: second, Name: p.Name}, nil
		},
		acceptFlowFn: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (*models.PersonalityGenFlow, error) {
			raced = true
			return nil, datastore.ErrFlowAlreadyAccepted
		},
		getPersonalityFn: func(_ context.Context, _, id uuid.UUID) (*models.Personality, error) {
			return &models.Personality{ID: id, Name: "Kind"}, nil
		},
		deletePersonalityFn: func(_ context.Context, _, id uuid.UUID) error {
			deleted = append(deleted, id)
			return nil
		},
	})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), first.String()) {
		t.Fatalf("expected the first personality %s, got %d: %s", first, w.Code, w.Body.String())
	}
	if len(deleted) != 1 || deleted[0] != second {
		t.Fatalf("expected only the duplicate %s to be deleted, got %v", second, deleted)
	}
}
