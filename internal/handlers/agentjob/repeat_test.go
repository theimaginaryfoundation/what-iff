package agentjob

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// repeatScheduleParser reads every input as "every 30 minutes, 5 times".
type repeatScheduleParser struct{}

func (repeatScheduleParser) ParseAgentJobSchedule(_ context.Context, _ uuid.UUID, _ string, timezone string, now time.Time) (*models.AgentJobSchedulePreview, error) {
	interval, runs := 30, 5
	first := now.Add(30 * time.Minute).UTC()
	return &models.AgentJobSchedulePreview{
		ScheduleType:          models.AgentJobScheduleTypeRepeat,
		Timezone:              timezone,
		HumanSummary:          "Every 30 minutes, 5 times",
		NextRuns:              []time.Time{first, first.Add(30 * time.Minute)},
		RepeatIntervalMinutes: &interval,
		RepeatMaxRuns:         &runs,
	}, nil
}

func TestCreateAgentJob_StoresARepeatSchedule(t *testing.T) {
	t.Parallel()
	provider := &fakeCreateAgentJobProvider{}
	h := NewHandler(provider, repeatScheduleParser{}, nil, zap.NewNop())

	body, err := json.Marshal(createAgentJobRequest{Prompt: "Check the deploy", ScheduleInput: "every 30 minutes, 5 times"})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/agent-job", bytes.NewReader(body))
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, uuid.New()))
	rec := httptest.NewRecorder()
	h.CreateAgentJob(rec, req)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	job := provider.lastJob
	assert.Equal(t, models.AgentJobScheduleTypeRepeat, job.ScheduleType)
	require.NotNil(t, job.RepeatIntervalMinutes)
	require.NotNil(t, job.RepeatMaxRuns)
	assert.Equal(t, 30, *job.RepeatIntervalMinutes)
	assert.Equal(t, 5, *job.RepeatMaxRuns)
	assert.Equal(t, 0, job.RepeatRunCount)
	require.NotNil(t, job.NextRunAt, "the first run is the job's next run")
	assert.Nil(t, job.RunAt)
}

func repeatUpdateRequest(t *testing.T, userID, jobID uuid.UUID, body string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, "/agent-job/"+jobID.String(), strings.NewReader(body))
	req = mux.SetURLVars(req, map[string]string{"id": jobID.String()})
	return req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
}

func TestUpdateAgentJob_RepeatScheduleIsSavedWithItsFields(t *testing.T) {
	t.Parallel()
	userID, jobID := uuid.New(), uuid.New()
	provider := &fakeAgentJobProvider{job: &models.AgentJob{ID: jobID, UserID: userID, Prompt: "p", Timezone: "UTC"}}
	h := NewHandler(provider, repeatScheduleParser{}, nil, zap.NewNop())

	w := httptest.NewRecorder()
	h.UpdateAgentJob(w, repeatUpdateRequest(t, userID, jobID, `{"schedule_input":"every 30 minutes, 5 times"}`))

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NotNil(t, provider.lastSchedule)
	assert.Equal(t, models.AgentJobScheduleTypeRepeat, provider.lastSchedule.ScheduleType)
	assert.Equal(t, 30, *provider.lastSchedule.RepeatIntervalMinutes)
	assert.Equal(t, 5, *provider.lastSchedule.RepeatMaxRuns)
	require.NotNil(t, provider.lastSchedule.NextRunAt)
}

// Asking a series under way for no more runs than it has made is refused with the reason.
func TestUpdateAgentJob_RepeatCountBelowRunsDoneIs400(t *testing.T) {
	t.Parallel()
	userID, jobID := uuid.New(), uuid.New()
	provider := &fakeAgentJobProvider{
		job:         &models.AgentJob{ID: jobID, UserID: userID, Prompt: "p", Timezone: "UTC"},
		scheduleErr: &datastore.RepeatRunsDoneError{Done: 5},
	}
	h := NewHandler(provider, repeatScheduleParser{}, nil, zap.NewNop())

	w := httptest.NewRecorder()
	h.UpdateAgentJob(w, repeatUpdateRequest(t, userID, jobID, `{"schedule_input":"every 30 minutes, 5 times"}`))

	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	var resp models.ErrorResponse
	require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
	assert.Contains(t, resp.Message, "already run 5 times")
}

// Resuming a repeat job whose next run passed while it was paused shows the run it will make.
func TestUpdateAgentJobStatus_ResumeMovesAPassedRepeatRunOn(t *testing.T) {
	t.Parallel()
	userID, jobID := uuid.New(), uuid.New()
	interval, runs := 30, 5
	passed := time.Now().UTC().Add(-45 * time.Minute)
	provider := &fakeAgentJobProvider{job: &models.AgentJob{
		ID: jobID, UserID: userID, Prompt: "p", Timezone: "UTC", Status: models.AgentJobStatusPaused,
		ScheduleType: models.AgentJobScheduleTypeRepeat, RepeatIntervalMinutes: &interval, RepeatMaxRuns: &runs,
		RepeatRunCount: 2, NextRunAt: &passed,
	}}
	h := NewHandler(provider, nil, nil, zap.NewNop())

	req := httptest.NewRequest(http.MethodPut, "/agent-job/"+jobID.String()+"/status", strings.NewReader(`{"status":"active"}`))
	req = mux.SetURLVars(req, map[string]string{"id": jobID.String()})
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
	w := httptest.NewRecorder()
	h.UpdateAgentJobStatus(w, req)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Len(t, provider.nextRunWrites, 1)
	assert.Equal(t, passed.Add(60*time.Minute), *provider.nextRunWrites[0], "the next time on its rhythm")
	var got models.AgentJob
	require.NoError(t, json.NewDecoder(w.Body).Decode(&got))
	assert.Equal(t, 2, got.RepeatRunCount, "pausing and resuming keeps the count")
	assert.True(t, got.NextRunAt.After(time.Now()))
}
