package agentjob

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"go.uber.org/zap"
)

type fakeAgentJobProvider struct {
	job                     *models.AgentJob
	updatePromptCalled      bool
	lastOverridesPatch      models.SetAgentJobOverridesPatch
	setAgentJobOverridesErr error
	lastFollow              *bool
	nextRunWrites           []*time.Time
	lastSchedule            *models.AgentJobScheduleUpdate
	scheduleErr             error
	checkErr                error
	lastCheck               models.AgentJobUpdateCheck
	writes                  int // calls that change the job, whether or not they work
}

func (f *fakeAgentJobProvider) CreateAgentJob(ctx context.Context, userID uuid.UUID, jobModel models.AgentJob) (*models.AgentJob, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeAgentJobProvider) ListAgentJobs(ctx context.Context, userID uuid.UUID, pageNum, pageSize int, filters models.AgentJobFilters) (*models.PaginatedResponse, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeAgentJobProvider) GetAgentJob(ctx context.Context, userID, id uuid.UUID) (*models.AgentJob, error) {
	if f.job == nil {
		return nil, errors.New("job not set")
	}
	return f.job, nil
}
func (f *fakeAgentJobProvider) CheckAgentJobUpdate(_ context.Context, _, _ uuid.UUID, check models.AgentJobUpdateCheck) error {
	f.lastCheck = check
	return f.checkErr
}
func (f *fakeAgentJobProvider) UpdateAgentJobTitle(ctx context.Context, userID, id uuid.UUID, title *string) (*models.AgentJob, error) {
	f.writes++
	return nil, errors.New("not implemented")
}
func (f *fakeAgentJobProvider) UpdateAgentJobParameters(ctx context.Context, userID, id uuid.UUID, patch models.AgentJobParametersPatch) (*models.AgentJob, error) {
	f.writes++
	f.updatePromptCalled = true
	return nil, errors.New("unexpected call")
}
func (f *fakeAgentJobProvider) UpdateAgentJobSchedule(ctx context.Context, userID, id uuid.UUID, sched models.AgentJobScheduleUpdate) (*models.AgentJob, error) {
	f.writes++
	f.lastSchedule = &sched
	if f.scheduleErr != nil {
		return nil, f.scheduleErr
	}
	if f.job == nil {
		return nil, errors.New("job not set")
	}
	updated := *f.job
	updated.ScheduleInput, updated.ScheduleType, updated.NextRunAt = sched.ScheduleInput, sched.ScheduleType, sched.NextRunAt
	updated.RepeatIntervalMinutes, updated.RepeatMaxRuns = sched.RepeatIntervalMinutes, sched.RepeatMaxRuns
	return &updated, nil
}
func (f *fakeAgentJobProvider) UpdateAgentJobStatus(ctx context.Context, userID, id uuid.UUID, status models.AgentJobStatus, lastError string) (*models.AgentJob, error) {
	f.writes++
	if f.job == nil {
		return nil, errors.New("not implemented")
	}
	f.job.Status = status
	updated := *f.job
	return &updated, nil
}
func (f *fakeAgentJobProvider) SetAgentJobChat(ctx context.Context, userID, id uuid.UUID, chatID *uuid.UUID) (*models.AgentJob, error) {
	f.writes++
	return nil, errors.New("not implemented")
}
func (f *fakeAgentJobProvider) SetAgentJobFollowUserTimezone(ctx context.Context, userID, id uuid.UUID, follow bool) (*models.AgentJob, error) {
	f.writes++
	f.lastFollow = &follow
	if f.job == nil {
		return nil, errors.New("job not set")
	}
	f.job.FollowUserTimezone = follow
	updated := *f.job
	return &updated, nil
}
func (f *fakeAgentJobProvider) SetAgentJobNextRunAt(ctx context.Context, userID, id uuid.UUID, nextRunAt *time.Time) (*models.AgentJob, error) {
	f.writes++
	f.nextRunWrites = append(f.nextRunWrites, nextRunAt)
	updated := *f.job
	updated.NextRunAt = nextRunAt
	return &updated, nil
}
func (f *fakeAgentJobProvider) SetAgentJobOverrides(ctx context.Context, userID, id uuid.UUID, patch models.SetAgentJobOverridesPatch) (*models.AgentJob, error) {
	f.writes++
	f.lastOverridesPatch = patch
	if f.setAgentJobOverridesErr != nil {
		return nil, f.setAgentJobOverridesErr
	}
	if f.job == nil {
		return nil, errors.New("job not set")
	}
	return f.job, nil
}
func (f *fakeAgentJobProvider) DeleteAgentJob(ctx context.Context, userID, id uuid.UUID) error {
	return errors.New("not implemented")
}
func (f *fakeAgentJobProvider) AddAgentJobRitual(ctx context.Context, userID, jobID, ritualID uuid.UUID) error {
	return errors.New("not implemented")
}
func (f *fakeAgentJobProvider) RemoveAgentJobRitual(ctx context.Context, userID, jobID, ritualID uuid.UUID) error {
	return errors.New("not implemented")
}

func TestUpdateAgentJob_PromptCannotBeEmpty(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	jobID := uuid.New()
	provider := &fakeAgentJobProvider{
		job: &models.AgentJob{
			ID:       jobID,
			UserID:   userID,
			Prompt:   "existing prompt",
			Timezone: "UTC",
		},
	}

	h := NewHandler(provider, nil, nil, zap.NewNop())

	req := httptest.NewRequest(http.MethodPut, "/agent-job/"+jobID.String(), strings.NewReader(`{"prompt":"   "}`))
	req = mux.SetURLVars(req, map[string]string{"id": jobID.String()})
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))

	w := httptest.NewRecorder()
	h.UpdateAgentJob(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
	if provider.updatePromptCalled {
		t.Fatalf("expected prompt update not to be called")
	}

	var resp models.ErrorResponse
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp.Message != "prompt cannot be empty" {
		t.Fatalf("expected message %q, got %q", "prompt cannot be empty", resp.Message)
	}
}

func TestUpdateAgentJob_OverridesOnlyPersonalityDoesNotTouchModel(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	jobID := uuid.New()
	personalityID := uuid.New()
	modelID := uuid.New()
	provider := &fakeAgentJobProvider{
		job: &models.AgentJob{
			ID:            jobID,
			UserID:        userID,
			Prompt:        "existing prompt",
			Timezone:      "UTC",
			PersonalityID: &personalityID,
			ModelID:       &modelID,
		},
	}

	h := NewHandler(provider, nil, nil, zap.NewNop())

	req := httptest.NewRequest(http.MethodPut, "/agent-job/"+jobID.String(), strings.NewReader(`{"personality_id":""}`))
	req = mux.SetURLVars(req, map[string]string{"id": jobID.String()})
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))

	w := httptest.NewRecorder()
	h.UpdateAgentJob(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if !provider.lastOverridesPatch.UpdatePersonality {
		t.Fatalf("expected personality override to be updated")
	}
	if provider.lastOverridesPatch.UpdateModel {
		t.Fatalf("expected model override not to be updated when model_id omitted")
	}
	if provider.lastOverridesPatch.PersonalityID != nil {
		t.Fatalf("expected cleared personality_id")
	}
}

func TestUpdateAgentJob_InvalidOverridesReturns400(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	jobID := uuid.New()
	provider := &fakeAgentJobProvider{
		job: &models.AgentJob{
			ID:       jobID,
			UserID:   userID,
			Prompt:   "existing prompt",
			Timezone: "UTC",
		},
		setAgentJobOverridesErr: datastore.ErrInvalidRequestBody,
	}

	h := NewHandler(provider, nil, nil, zap.NewNop())

	pid := uuid.New()
	req := httptest.NewRequest(http.MethodPut, "/agent-job/"+jobID.String(), strings.NewReader(`{"personality_id":"`+pid.String()+`"}`))
	req = mux.SetURLVars(req, map[string]string{"id": jobID.String()})
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))

	w := httptest.NewRecorder()
	h.UpdateAgentJob(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
}

func TestUpdateAgentJob_SetsFollowUserTimezone(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	jobID := uuid.New()
	cron := "0 0 8 ? * *"
	provider := &fakeAgentJobProvider{job: &models.AgentJob{
		ID: jobID, UserID: userID, Prompt: "p", Timezone: "America/New_York",
		ScheduleType: models.AgentJobScheduleTypeCron, Schedule: &cron, Status: models.AgentJobStatusActive,
		// As the store derives it once the job follows a user who is in Los Angeles.
		EffectiveTimezone: "America/Los_Angeles",
	}}
	h := NewHandler(provider, nil, nil, zap.NewNop())

	req := httptest.NewRequest(http.MethodPut, "/agent-job/"+jobID.String(), strings.NewReader(`{"follow_user_timezone":true}`))
	req = mux.SetURLVars(req, map[string]string{"id": jobID.String()})
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
	w := httptest.NewRecorder()
	h.UpdateAgentJob(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if provider.lastFollow == nil || !*provider.lastFollow {
		t.Fatalf("expected follow_user_timezone=true to be stored, got %v", provider.lastFollow)
	}
	var got models.AgentJob
	if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !got.FollowUserTimezone {
		t.Fatal("expected the response to show the job following the user's timezone")
	}
	la, _ := time.LoadLocation("America/Los_Angeles")
	if len(provider.nextRunWrites) != 1 || got.NextRunAt == nil || got.NextRunAt.In(la).Hour() != 8 {
		t.Fatalf("expected the next run stored and returned at 8:00 Los Angeles, got %v (writes %d)", got.NextRunAt, len(provider.nextRunWrites))
	}

	// Leaving the field out does not touch it.
	provider.lastFollow = nil
	req = httptest.NewRequest(http.MethodPut, "/agent-job/"+jobID.String(), strings.NewReader(`{}`))
	req = mux.SetURLVars(req, map[string]string{"id": jobID.String()})
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
	w = httptest.NewRecorder()
	h.UpdateAgentJob(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if provider.lastFollow != nil {
		t.Fatal("expected follow_user_timezone to be left alone when omitted")
	}
}

// A model the account has not enabled is a 403 with its reason, as on a chat.
func TestAgentJobExperimentalModelIsForbidden(t *testing.T) {
	t.Parallel()
	userID, jobID := uuid.New(), uuid.New()
	provider := &fakeAgentJobProvider{job: &models.AgentJob{ID: jobID, UserID: userID, Prompt: "p", Timezone: "UTC"}, setAgentJobOverridesErr: datastore.ErrExperimentalModelNotAllowed}
	h := NewHandler(provider, nil, nil, zap.NewNop())

	w := httptest.NewRecorder()
	h.UpdateAgentJob(w, repeatUpdateRequest(t, userID, jobID, `{"model_id":"`+uuid.NewString()+`"}`))
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d: %s", http.StatusForbidden, w.Code, w.Body.String())
	}
}

// What only the datastore can judge is checked before the first write too, so an update refused for
// its thread, model, personality or schedule saves none of the fields sent with it.
func TestUpdateAgentJob_UpdateTheDatastoreRefusesSavesNothing(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	for name, tc := range map[string]struct {
		field string
		err   error
		code  int
		sent  func(models.AgentJobUpdateCheck) bool
	}{
		"model not enabled": {`"model_id":"` + id.String() + `"`, datastore.ErrExperimentalModelNotAllowed, http.StatusForbidden,
			func(c models.AgentJobUpdateCheck) bool { return c.Overrides.UpdateModel && *c.Overrides.ModelID == id }},
		"personality gone": {`"personality_id":"` + id.String() + `"`, datastore.ErrInvalidRequestBody, http.StatusBadRequest,
			func(c models.AgentJobUpdateCheck) bool {
				return c.Overrides.UpdatePersonality && *c.Overrides.PersonalityID == id
			}},
		"thread gone": {`"chat_id":"` + id.String() + `"`, datastore.ErrChatNotFound, http.StatusNotFound,
			func(c models.AgentJobUpdateCheck) bool { return *c.ChatID == id }},
		"series done": {`"schedule_input":"every 30 minutes, 5 times"`, &datastore.RepeatRunsDoneError{Done: 5}, http.StatusBadRequest,
			func(c models.AgentJobUpdateCheck) bool { return *c.Schedule.RepeatMaxRuns == 5 }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			userID, jobID := uuid.New(), uuid.New()
			provider := &fakeAgentJobProvider{job: &models.AgentJob{ID: jobID, UserID: userID, Prompt: "p", Timezone: "UTC"}, checkErr: tc.err}
			h := NewHandler(provider, repeatScheduleParser{}, nil, zap.NewNop())
			w := httptest.NewRecorder()
			h.UpdateAgentJob(w, repeatUpdateRequest(t, userID, jobID, `{"title":"New","prompt":"new",`+tc.field+`}`))

			if w.Code != tc.code {
				t.Fatalf("expected status %d, got %d: %s", tc.code, w.Code, w.Body.String())
			}
			if provider.writes != 0 {
				t.Fatalf("expected nothing written, got %d writes", provider.writes)
			}
			if !tc.sent(provider.lastCheck) {
				t.Fatalf("the refused field was not checked: %+v", provider.lastCheck)
			}
		})
	}
}
