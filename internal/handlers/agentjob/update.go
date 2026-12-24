package agentjob

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/agentjobs/schedule"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"go.uber.org/zap"
)

type updateAgentJobRequest struct {
	Title         *string `json:"title,omitempty"`
	Prompt        *string `json:"prompt,omitempty"`
	ChatID        *string `json:"chat_id,omitempty"`
	PersonalityID *string `json:"personality_id,omitempty"`
	ModelID       *string `json:"model_id,omitempty"`
	ScheduleInput *string `json:"schedule_input,omitempty"`
	Timezone      *string `json:"timezone,omitempty"`
	// FollowUserTimezone, when present, sets whether a recurring schedule runs in the user's
	// current timezone.
	FollowUserTimezone *bool `json:"follow_user_timezone,omitempty"`
	// ReasoningEffort / AgentLoop override everything else for this job's runs (ADR 0x026).
	// Omit to keep; "" clears.
	ReasoningEffort *string `json:"reasoning_effort,omitempty"`
	AgentLoop       *string `json:"agent_loop,omitempty"`
	// Parameters / ParameterValues replace the job's parameters (ADR 0x044); omit to keep.
	// They are saved together with the prompt and checked against it.
	Parameters      *[]modeltypes.JobParameter     `json:"parameters,omitempty"`
	ParameterValues *modeltypes.JobParameterValues `json:"parameter_values,omitempty"`
}

func (h *Handler) UpdateAgentJob(w http.ResponseWriter, r *http.Request) {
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

	var req updateAgentJobRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request body", err)
		return
	}

	// Load current job (for default timezone).
	current, err := h.provider.GetAgentJob(r.Context(), userID, id)
	if err == datastore.ErrAgentJobNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "AgentJob not found", nil)
		return
	}
	if err != nil {
		h.logger.Error("failed to load agent job for update", zap.String("user_id", userID.String()), zap.String("agent_job_id", id.String()), zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to load agent job", err)
		return
	}

	// Everything the request can get wrong is checked before the first write, so a schedule that
	// can't be read doesn't leave the other fields saved.
	var titlePtr *string
	if req.Title != nil {
		title := strings.TrimSpace(*req.Title)
		if title != "" {
			titlePtr = &title
		}
	}

	patch := models.AgentJobParametersPatch{Parameters: req.Parameters, ParameterValues: req.ParameterValues}
	if req.Prompt != nil {
		prompt := strings.TrimSpace(*req.Prompt)
		if prompt == "" {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "prompt cannot be empty", nil)
			return
		}
		patch.Prompt = &prompt
	}

	// An empty chat_id clears the chat association.
	var chatID *uuid.UUID
	if req.ChatID != nil {
		chatIDStr := strings.TrimSpace(*req.ChatID)
		if chatIDStr != "" {
			parsedChatID, parseErr := uuid.Parse(chatIDStr)
			if parseErr != nil {
				handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid chat_id", parseErr)
				return
			}
			chatID = &parsedChatID
		}
	}

	var overrides models.SetAgentJobOverridesPatch
	if req.PersonalityID != nil {
		overrides.UpdatePersonality = true
		trimmed := strings.TrimSpace(*req.PersonalityID)
		if trimmed != "" {
			parsedID, parseErr := uuid.Parse(trimmed)
			if parseErr != nil {
				handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid personality_id", parseErr)
				return
			}
			overrides.PersonalityID = &parsedID
		}
	}
	if req.ModelID != nil {
		overrides.UpdateModel = true
		trimmed := strings.TrimSpace(*req.ModelID)
		if trimmed != "" {
			parsedID, parseErr := uuid.Parse(trimmed)
			if parseErr != nil {
				handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid model_id", parseErr)
				return
			}
			overrides.ModelID = &parsedID
		}
	}
	if req.ReasoningEffort != nil {
		value, _, ok := models.ParseReasoningEffortUpdate(req.ReasoningEffort)
		if !ok {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "reasoning_effort must be one of off, low, medium, high (or empty to clear)", nil)
			return
		}
		overrides.UpdateReasoningEffort = true
		overrides.TurnSettings.ReasoningEffort = value
	}
	if req.AgentLoop != nil {
		value, _, ok := models.ParseAgentLoopUpdate(req.AgentLoop)
		if !ok {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "agent_loop must be standard or advanced (or empty to clear)", nil)
			return
		}
		overrides.UpdateAgentLoop = true
		overrides.TurnSettings.AgentLoop = value
	}

	var scheduleInput string
	var preview *models.AgentJobSchedulePreview
	if req.ScheduleInput != nil {
		if h.scheduleParser == nil {
			handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Schedule parser not configured", nil)
			return
		}

		scheduleInput = strings.TrimSpace(*req.ScheduleInput)
		if scheduleInput == "" {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "schedule_input cannot be empty", nil)
			return
		}

		// Default to the authenticated user's timezone (persisted on the User).
		// Fall back to the job's stored timezone for backwards compatibility.
		tz := ""
		if ctxTZ, ok := middleware.GetClientTimezoneFromContext(r.Context()); ok {
			tz = strings.TrimSpace(ctxTZ)
		}
		if tz == "" {
			tz = current.Timezone
		}
		if req.Timezone != nil && strings.TrimSpace(*req.Timezone) != "" {
			tz = strings.TrimSpace(*req.Timezone)
		}
		if tz != "" {
			if !modeltypes.ValidTimezoneName(tz) {
				handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid timezone (expected IANA name like America/New_York)", nil)
				return
			}
		}

		preview, ok = h.parseSchedule(w, r, userID, scheduleInput, tz, time.Now())
		if !ok {
			return
		}
	}

	updated := current

	// The prompt and parameters are saved together: each is only valid against the others. They come
	// first, and the schedule last, because the values decide whether a new schedule makes the job
	// active, and the store can still refuse them.
	if !patch.IsZero() {
		updated, err = h.provider.UpdateAgentJobParameters(r.Context(), userID, id, patch)
		if err == datastore.ErrAgentJobNotFound {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "AgentJob not found", nil)
			return
		}
		if h.respondIfParamsError(w, err) {
			return
		}
		if err != nil {
			h.logger.Error("failed to update agent job prompt", zap.String("user_id", userID.String()), zap.String("agent_job_id", id.String()), zap.Error(err))
			handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to update agent job prompt", err)
			return
		}
	}

	if req.ChatID != nil {
		updated, err = h.provider.SetAgentJobChat(r.Context(), userID, id, chatID)
		if err == datastore.ErrAgentJobNotFound {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "AgentJob not found", nil)
			return
		}
		if err == datastore.ErrChatNotFound {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Chat not found", nil)
			return
		}
		if err != nil {
			h.logger.Error("failed to update agent job chat", zap.String("user_id", userID.String()), zap.String("agent_job_id", id.String()), zap.Error(err))
			handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to update agent job chat", err)
			return
		}
	}

	if overrides.UpdatePersonality || overrides.UpdateModel || overrides.UpdateReasoningEffort || overrides.UpdateAgentLoop {
		updated, err = h.provider.SetAgentJobOverrides(r.Context(), userID, id, overrides)
		if err == datastore.ErrAgentJobNotFound {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "AgentJob not found", nil)
			return
		}
		if err == datastore.ErrInvalidRequestBody {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid personality_id or model_id", nil)
			return
		}
		if errors.Is(err, datastore.ErrExperimentalModelNotAllowed) {
			handlerutils.RespondWithError(w, h.logger, http.StatusForbidden, handlerutils.CodeNotSet, "Experimental models are not enabled for this account", nil)
			return
		}
		if err != nil {
			h.logger.Error("failed to update agent job overrides", zap.String("user_id", userID.String()), zap.String("agent_job_id", id.String()), zap.Error(err))
			handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to update agent job overrides", err)
			return
		}
	}

	if req.Title != nil {
		updated, err = h.provider.UpdateAgentJobTitle(r.Context(), userID, id, titlePtr)
		if err == datastore.ErrAgentJobNotFound {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "AgentJob not found", nil)
			return
		}
		if err != nil {
			h.logger.Error("failed to update agent job title", zap.String("user_id", userID.String()), zap.String("agent_job_id", id.String()), zap.Error(err))
			handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to update agent job title", err)
			return
		}
	}

	// Update whether the schedule follows the user's current timezone (optional).
	if req.FollowUserTimezone != nil {
		updated, err = h.provider.SetAgentJobFollowUserTimezone(r.Context(), userID, id, *req.FollowUserTimezone)
		if err == nil {
			// The job may now run in another timezone; show its next run there straight away.
			updated, err = schedule.StoreNextRun(r.Context(), h.provider, updated, time.Now())
		}
		if err == datastore.ErrAgentJobNotFound {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "AgentJob not found", nil)
			return
		}
		if err != nil {
			h.logger.Error("failed to update agent job follow_user_timezone", zap.String("user_id", userID.String()), zap.String("agent_job_id", id.String()), zap.Error(err))
			handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to update agent job timezone setting", err)
			return
		}
	}

	if preview != nil {
		updated, err = h.provider.UpdateAgentJobSchedule(r.Context(), userID, id, preview.ScheduleUpdate(scheduleInput))
		if errors.Is(err, datastore.ErrAgentJobRepeatRunsDone) {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, err.Error(), nil)
			return
		}
		if err == datastore.ErrAgentJobNotFound {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "AgentJob not found", nil)
			return
		}
		if err != nil {
			h.logger.Error("failed to update agent job schedule", zap.String("user_id", userID.String()), zap.String("agent_job_id", id.String()), zap.Error(err))
			handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to update agent job schedule", err)
			return
		}
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, updated)
}
