package agentjob

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	agentjobscheduler "github.com/theimaginaryfoundation/what-iff/internal/agentjobs/scheduler"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"go.uber.org/zap"
)

type runAgentJobNowResponse struct {
	Status string `json:"status"`
}

// jobRunLimitDetails is the details of a job_run_limit_reached error.
type jobRunLimitDetails struct {
	Limit         int        `json:"limit"`
	WindowSeconds int        `json:"window_seconds"`
	RetryAt       *time.Time `json:"retry_at,omitempty"`
}

func (h *Handler) RunAgentJobNow(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	vars := mux.Vars(r)
	idStr, ok := vars["id"]
	if !ok || idStr == "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "AgentJob ID is required", nil)
		return
	}

	id, err := uuid.Parse(idStr)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid AgentJob ID", err)
		return
	}

	job, err := h.provider.GetAgentJob(r.Context(), userID, id)
	if err == datastore.ErrAgentJobNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "AgentJob not found", nil)
		return
	}
	if err != nil {
		h.logger.Error("failed to get agent job for manual run",
			zap.String("user_id", userID.String()),
			zap.String("agent_job_id", id.String()),
			zap.Error(err),
		)
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to load agent job", err)
		return
	}

	if job.Status != models.AgentJobStatusActive && job.Status != models.AgentJobStatusPaused {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "AgentJob can only be run when status is 'active' or 'paused'", nil)
		return
	}

	if len(job.MissingParameters) > 0 {
		respondNeedsValues(w, h, job.MissingParameters)
		return
	}

	if h.runner == nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusServiceUnavailable, handlerutils.CodeNotSet, "AgentJob scheduler is not enabled", nil)
		return
	}

	if err := h.runner.RunAgentJobNow(r.Context(), userID, id); err != nil {
		var limitErr *agentjobscheduler.RunLimitError
		if errors.As(err, &limitErr) {
			h.respondRunLimitReached(w, limitErr)
			return
		}
		if errors.Is(err, agentjobscheduler.ErrJobAlreadyRunning) {
			handlerutils.RespondWithError(w, h.logger, http.StatusConflict, models.ErrCodeJobAlreadyRunning,
				"This job is already running. Try again when it finishes.", nil)
			return
		}
		if errors.Is(err, agentjobscheduler.ErrSchedulerNotActive) {
			handlerutils.RespondWithError(w, h.logger, http.StatusServiceUnavailable, handlerutils.CodeNotSet, "AgentJob scheduler is not active", nil)
			return
		}
		h.logger.Error("failed to trigger agent job run now",
			zap.String("user_id", userID.String()),
			zap.String("agent_job_id", id.String()),
			zap.Error(err),
		)
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to trigger agent job", err)
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusAccepted, runAgentJobNowResponse{Status: "triggered"})
}

// respondRunLimitReached answers a manual run refused by the per-user execution window with 429
// job_run_limit_reached (issue #427). The message names the reset time in UTC; the web app shows
// details.retry_at in the viewer's own time instead.
func (h *Handler) respondRunLimitReached(w http.ResponseWriter, limitErr *agentjobscheduler.RunLimitError) {
	details := jobRunLimitDetails{
		Limit:         limitErr.Limit,
		WindowSeconds: int(limitErr.Window / time.Second),
	}
	message := fmt.Sprintf("Job run limit reached (%d runs per %d minutes).", limitErr.Limit, int(limitErr.Window/time.Minute))
	if limitErr.RetryAt == nil {
		message += " Try again later."
	} else {
		retryAt := limitErr.RetryAt.UTC()
		details.RetryAt = &retryAt
		message += " Try again at " + retryAtText(retryAt, time.Now().UTC()) + "."
		if wait := time.Until(retryAt); wait > 0 {
			// Whole seconds, rounded up, so a client that waits exactly Retry-After is past the reset.
			w.Header().Set("Retry-After", strconv.Itoa(int((wait+time.Second-1)/time.Second)))
		}
	}
	handlerutils.RespondWithErrorDetails(w, h.logger, http.StatusTooManyRequests, models.ErrCodeJobRunLimitReached, message, details, nil)
}

// retryAtText formats the reset time for the message. It rounds up to the next whole minute, so a
// retry at the time shown is never still inside the window, and names the date when the reset is
// not on today's (UTC) date.
func retryAtText(retryAt, now time.Time) string {
	shown := retryAt.Truncate(time.Minute)
	if shown.Before(retryAt) {
		shown = shown.Add(time.Minute)
	}
	if y, m, d := shown.Date(); y != now.Year() || m != now.Month() || d != now.Day() {
		return shown.Format("Jan 2, 15:04") + " UTC"
	}
	return shown.Format("15:04") + " UTC"
}
