package personality

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"go.uber.org/zap"
)

// GetOrCreateFlow returns the user's active (in_progress or generated) personality gen flow, creating one if none exists.
func (h *Handler) GetOrCreateFlow(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	flow, err := h.ds.GetOrCreateActiveFlow(r.Context(), userID)
	if err != nil {
		h.logger.Error("failed to get or create gen flow", zap.String("user_id", userID.String()), zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to load personality generation flow", err)
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, flow)
}

// GetFlow returns a specific personality generation flow by ID.
func (h *Handler) GetFlow(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	flowID, err := parseFlowID(r)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid flow ID", err)
		return
	}

	flow, err := h.ds.GetFlow(r.Context(), userID, flowID)
	if err != nil {
		if err == datastore.ErrFlowNotFound {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Flow not found", err)
			return
		}
		h.logger.Error("failed to get gen flow", zap.String("user_id", userID.String()), zap.String("flow_id", flowID.String()), zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to load personality generation flow", err)
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, flow)
}

// UpdateFlow saves the user's partial wizard progress.
func (h *Handler) UpdateFlow(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	flowID, err := parseFlowID(r)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid flow ID", err)
		return
	}

	var req models.UpdateFlowRequest
	if err := json.NewDecoder(handlerutils.JSONBody(w, r)).Decode(&req); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request body", err)
		return
	}

	flow, err := h.ds.UpdateFlow(r.Context(), userID, flowID, req)
	if err != nil {
		if err == datastore.ErrFlowNotFound {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Flow not found", err)
			return
		}
		if err == datastore.ErrFileAttachmentNotFound {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "That reference image is not available", err)
			return
		}
		h.logger.Error("failed to update gen flow", zap.String("user_id", userID.String()), zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to save progress", err)
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, flow)
}

// ResetFlow abandons the current draft flow and returns a fresh empty flow.
func (h *Handler) ResetFlow(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	flowID, err := parseFlowID(r)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid flow ID", err)
		return
	}

	flow, err := h.ds.ResetFlow(r.Context(), userID, flowID)
	if err != nil {
		if err == datastore.ErrFlowNotFound {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Flow not found", err)
			return
		}
		if err == datastore.ErrFlowGenerationJobAlreadyActive {
			active, activeErr := h.ds.FindActivePersonalityGenerationJob(r.Context(), userID, flowID)
			if activeErr == nil && active != nil {
				h.respondPersonalityJobConflict(w, r, active, "A personality generation job is already in progress")
				return
			}
			handlerutils.RespondWithError(w, h.logger, http.StatusConflict, handlerutils.CodeNotSet, "A personality generation job is already in progress", err)
			return
		}
		h.logger.Error("failed to reset gen flow",
			zap.String("user_id", userID.String()),
			zap.String("flow_id", flowID.String()),
			zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to reset flow", err)
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, flow)
}

// CompleteFlow enqueues async personality generation from collected answers.
func (h *Handler) CompleteFlow(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	flowID, err := parseFlowID(r)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid flow ID", err)
		return
	}

	// Fetch the flow to get answers.
	flow, err := h.ds.GetFlow(r.Context(), userID, flowID)
	if err != nil {
		if err == datastore.ErrFlowNotFound {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Flow not found", err)
			return
		}
		h.logger.Error("failed to get gen flow", zap.String("user_id", userID.String()), zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to load flow", err)
		return
	}

	if len(flow.Answers) == 0 {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "No answers provided yet", nil)
		return
	}

	if h.personalityAgent == nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Agent not configured", nil)
		return
	}

	job, err := h.personalityAgent.EnqueuePersonalityGenerationJob(r.Context(), userID, flowID)
	if err != nil {
		h.respondEnqueueError(w, r, err, "A personality generation job is already in progress")
		return
	}
	h.logger.Info("personality generation request enqueued",
		zap.String("job_id", job.ID.String()),
		zap.String("user_id", userID.String()),
		zap.String("flow_id", flowID.String()),
		zap.String("job_type", job.JobType))

	handlerutils.RespondWithJSON(w, h.logger, http.StatusAccepted, models.PersonalityMediaJobResponse{
		JobID:   job.ID.String(),
		JobType: job.JobType,
	})
}

// RegenerateFlow re-runs generation asynchronously for an existing flow. The current draft stays
// until the run saves a new one, so it survives a run that can't start or fails.
func (h *Handler) RegenerateFlow(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	flowID, err := parseFlowID(r)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid flow ID", err)
		return
	}

	flow, err := h.ds.GetFlow(r.Context(), userID, flowID)
	if err != nil {
		if err == datastore.ErrFlowNotFound {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Flow not found", err)
			return
		}
		h.logger.Error("failed to get gen flow for regenerate", zap.String("user_id", userID.String()), zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to load flow", err)
		return
	}
	if len(flow.Answers) == 0 {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "No answers provided yet", nil)
		return
	}
	if flow.Status != "generated" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Flow is not in generated state", nil)
		return
	}

	if h.personalityAgent == nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Agent not configured", nil)
		return
	}
	job, err := h.personalityAgent.EnqueuePersonalityGenerationJob(r.Context(), userID, flowID)
	if err != nil {
		h.respondEnqueueError(w, r, err, "A personality generation job is already in progress")
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusAccepted, models.PersonalityMediaJobResponse{
		JobID:   job.ID.String(),
		JobType: job.JobType,
	})
}

// GetActiveGenerationJob returns the user's active personality_generation job for the given flow.
func (h *Handler) GetActiveGenerationJob(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	flowID, err := parseFlowID(r)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid flow ID", err)
		return
	}

	active, err := h.ds.FindActivePersonalityGenerationJob(r.Context(), userID, flowID)
	if err != nil {
		h.logger.Error("active personality generation job lookup failed", zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to load active job", err)
		return
	}
	if active == nil {
		handlerutils.RespondWithNoContent(w)
		return
	}

	payload, err := h.buildActivePersonalityMediaJob(r.Context(), userID, active)
	if err != nil {
		h.logger.Error("active personality generation job enrichment failed", zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to load active job", err)
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, payload)
}

// fallbackPersonalityName is what an accepted personality is called when nobody named it: not the
// request, the answers or the model. The page shows the same name.
const fallbackPersonalityName = "Generated Personality"

// respondAcceptedFlow answers a repeated accept with the personality the first one made, or with a
// conflict when it has been deleted since.
func (h *Handler) respondAcceptedFlow(w http.ResponseWriter, r *http.Request, userID uuid.UUID, flow *models.PersonalityGenFlow) {
	if flow.PersonalityID != nil {
		personality, err := h.ds.GetPersonality(r.Context(), userID, *flow.PersonalityID)
		if err == nil {
			handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, personality)
			return
		}
		if !errors.Is(err, datastore.ErrPersonalityNotFound) {
			h.logger.Error("failed to load the personality of an accepted flow", zap.String("flow_id", flow.ID.String()), zap.Error(err))
			handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to load personality", err)
			return
		}
	}
	handlerutils.RespondWithError(w, h.logger, http.StatusConflict, handlerutils.CodeNotSet, "This draft was already accepted, and its personality has been deleted", nil)
}

// linkAcceptedFlow marks the flow as accepted with the personality just made from it. When that
// fails it deletes the personality: the flow can be accepted again, which would end in two of them.
func (h *Handler) linkAcceptedFlow(ctx context.Context, userID, flowID, personalityID uuid.UUID) error {
	_, linkErr := h.ds.AcceptFlow(ctx, userID, flowID, personalityID)
	if linkErr == nil {
		return nil
	}
	log := h.logger.With(
		zap.String("user_id", userID.String()),
		zap.String("flow_id", flowID.String()),
		zap.String("personality_id", personalityID.String()))
	if errors.Is(linkErr, datastore.ErrFlowAlreadyAccepted) {
		log.Info("flow was accepted by another request meanwhile", zap.Error(linkErr))
	} else {
		log.Error("failed to mark flow as accepted after creating personality", zap.Error(linkErr))
	}

	// ctx may have run out during the link step.
	checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	// A commit can be saved and still report an error, when the connection drops before the answer.
	flow, err := h.ds.GetFlow(checkCtx, userID, flowID)
	if err != nil {
		log.Warn("kept the personality of a failed accept: couldn't check whether the flow has it", zap.Error(err))
		return linkErr
	}
	if flow.PersonalityID != nil && *flow.PersonalityID == personalityID {
		return nil
	}
	if err := h.ds.DeletePersonality(checkCtx, userID, personalityID); err != nil {
		log.Warn("couldn't delete the personality of a failed accept", zap.Error(err))
	}
	return linkErr
}

// AcceptFlow creates a real Personality from the generated flow and links them. A client that got no
// answer can send it again: an accepted flow returns its personality instead of making another.
func (h *Handler) AcceptFlow(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	flowID, err := parseFlowID(r)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid flow ID", err)
		return
	}

	flow, err := h.ds.GetFlow(r.Context(), userID, flowID)
	if err != nil {
		if err == datastore.ErrFlowNotFound {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Flow not found", err)
			return
		}
		h.logger.Error("failed to get gen flow for accept", zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to load flow", err)
		return
	}

	if flow.GeneratedPrompt == "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Flow has not been generated yet", nil)
		return
	}

	if flow.Status == "accepted" {
		h.respondAcceptedFlow(w, r, userID, flow)
		return
	}

	// Accept an optional name override from the request body.
	var acceptReq models.AcceptFlowRequest
	decoder := json.NewDecoder(handlerutils.JSONBody(w, r))
	if err := decoder.Decode(&acceptReq); err != nil && !errors.Is(err, io.EOF) {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request body", err)
		return
	}

	// Name priority: request body > user-provided answer > first generated name > fallback.
	name := acceptReq.Name
	if name == "" {
		name = flow.Answers["name"]
	}
	if name == "" && len(flow.GeneratedNames) > 0 {
		name = flow.GeneratedNames[0]
	}
	if name == "" {
		name = fallbackPersonalityName
	}

	// Check if this is the user's first custom personality (for auto-default behavior).
	isFirstPersonality := false
	if page, err := h.ds.ListPersonalities(r.Context(), userID, 1, 1, models.PersonalityFilters{}); err == nil {
		isFirstPersonality = page.TotalCount == 0
	}

	// Create the personality.
	personalityReq := models.Personality{
		Name:               name,
		SystemPrompt:       flow.GeneratedPrompt,
		ImageStyle:         flow.ImageStyle,
		ExpressionsEnabled: true,
	}
	// Cover image priority: explicit accept override > reference image from wizard > nothing.
	if acceptReq.CoverImageID != nil {
		personalityReq.CoverImageID = acceptReq.CoverImageID
	} else if flow.ReferenceImageID != nil {
		personalityReq.CoverImageID = flow.ReferenceImageID
	}

	if !h.validatePersonalityRequest(w, &personalityReq) {
		return
	}

	personality, err := h.ds.CreatePersonality(r.Context(), userID, personalityReq)
	if errors.Is(err, datastore.ErrFileAttachmentNotFound) {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Cover image not found", nil)
		return
	}
	if err != nil {
		h.logger.Error("failed to create personality from flow",
			zap.String("user_id", userID.String()),
			zap.String("flow_id", flowID.String()),
			zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to create personality", err)
		return
	}

	// The rest finishes even if the client leaves: a repeated accept only returns the personality.
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
	defer cancel()
	err = h.linkAcceptedFlow(finishCtx, userID, flowID, personality.ID)
	if errors.Is(err, datastore.ErrFlowAlreadyAccepted) {
		// A second click, or a retry sent while the first request was still running: both get the
		// personality that request made.
		if flow, err = h.ds.GetFlow(finishCtx, userID, flowID); err == nil {
			h.respondAcceptedFlow(w, r, userID, flow)
			return
		}
	}
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to finalize personality creation", err)
		return
	}

	// Auto-set as default if first personality.
	if isFirstPersonality {
		h.makeDefault(finishCtx, userID, personality)
	}

	if h.personalityAgent != nil && flow.ImageStyle != models.ImageStyleNone {
		if _, err := h.personalityAgent.EnqueueExpressionGridJob(finishCtx, userID, personality.ID); err != nil {
			var busy *agent.ErrPersonalityMediaJobActive
			if !errors.As(err, &busy) {
				h.logger.Warn("accept flow: failed to enqueue default expression grid",
					zap.String("personality_id", personality.ID.String()),
					zap.Error(err))
			}
		}
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusCreated, personality)
}

func parseFlowID(r *http.Request) (uuid.UUID, error) {
	vars := mux.Vars(r)
	return uuid.Parse(vars["id"])
}
