package agentjob

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/apicontext"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

type failingScheduleParser struct{ err error }

func (p failingScheduleParser) ParseAgentJobSchedule(context.Context, uuid.UUID, string, string, time.Time) (*models.AgentJobSchedulePreview, error) {
	return nil, p.err
}

// Parsing that can't run because the simple role has no model is the account's to fix, so it is
// answered with its code and the role rather than as input that couldn't be read, wherever a
// schedule is read.
func TestParseSchedule_UtilityRoleUnavailableIsAConflict(t *testing.T) {
	t.Parallel()
	err := &models.UtilityRoleUnavailableError{Role: models.UtilityRoleSimple, Err: models.ErrUtilityRoleNotSet}
	userID, jobID := uuid.New(), uuid.New()
	provider := &fakeAgentJobProvider{job: &models.AgentJob{ID: jobID, UserID: userID, Prompt: "p", Timezone: "UTC"}}
	h := NewHandler(provider, failingScheduleParser{err: err}, nil, zap.NewNop())
	for name, handle := range map[string]http.HandlerFunc{"parse": h.ParseSchedule, "create": h.CreateAgentJob, "update": h.UpdateAgentJob} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/agent-job", strings.NewReader(`{"prompt":"p","schedule_input":"every day at 9"}`))
			req = mux.SetURLVars(req, map[string]string{"id": jobID.String()})
			req = req.WithContext(apicontext.WithUserID(req.Context(), userID))
			rec := httptest.NewRecorder()

			handle(rec, req)
			require.Equal(t, http.StatusConflict, rec.Code)
			require.Contains(t, rec.Body.String(), models.ErrCodeUtilityModelNotSet)
			require.Contains(t, rec.Body.String(), `"role":"simple"`)
		})
	}
}

// An update that is refused saves nothing, whichever field is wrong.
func TestUpdateAgentJob_RefusedUpdateSavesNothing(t *testing.T) {
	t.Parallel()
	for name, bad := range map[string]string{
		"schedule":    `"schedule_input":"whenever"`,
		"timezone":    `"schedule_input":"every day at 9","timezone":"Mars/Olympus"`,
		"personality": `"personality_id":"nope"`,
		"model":       `"model_id":"nope"`,
		"chat":        `"chat_id":"nope"`,
		"effort":      `"reasoning_effort":"huge"`,
		"loop":        `"agent_loop":"sideways"`,
	} {
		t.Run(name, func(t *testing.T) {
			userID, jobID := uuid.New(), uuid.New()
			provider := &fakeAgentJobProvider{job: &models.AgentJob{ID: jobID, UserID: userID, Prompt: "p", Timezone: "UTC"}}
			h := NewHandler(provider, failingScheduleParser{err: errors.New("could not read that")}, nil, zap.NewNop())
			w := httptest.NewRecorder()
			h.UpdateAgentJob(w, repeatUpdateRequest(t, userID, jobID, `{"title":"New","prompt":"new","follow_user_timezone":true,`+bad+`}`))

			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			require.Zero(t, provider.writes)
		})
	}
}
