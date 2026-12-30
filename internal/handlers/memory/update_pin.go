package memory

import (
	"encoding/json"
	"net/http"

	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"go.uber.org/zap"
)

// UpdateMemoryPinRequest represents the request body for updating a memory's pinned personality
type UpdateMemoryPinRequest struct {
	PinnedPersonalityID *string `json:"pinned_personality_id"`
}

// UpdateMemoryPin updates the pinned personality for a User-scoped memory
func (h *Handler) UpdateMemoryPin(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	// Get memory ID from URL
	vars := mux.Vars(r)
	memoryIDStr, ok := vars["id"]
	if !ok || memoryIDStr == "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Memory ID is required", nil)
		return
	}

	memoryID, err := uuid.Parse(memoryIDStr)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid memory ID", err)
		return
	}

	// Parse request body
	var req UpdateMemoryPinRequest
	if err := json.NewDecoder(handlerutils.JSONBody(w, r)).Decode(&req); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request body", err)
		return
	}

	// Parse the pinned personality ID if provided
	var pinnedPersonalityID *uuid.UUID
	if req.PinnedPersonalityID != nil && *req.PinnedPersonalityID != "" {
		parsedID, err := uuid.Parse(*req.PinnedPersonalityID)
		if err != nil {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid personality ID", err)
			return
		}
		pinnedPersonalityID = &parsedID
	}

	// Update the memory pin
	updatedMemory, err := h.store.UpdateMemoryPin(r.Context(), userID, memoryID, pinnedPersonalityID)
	if err != nil {
		status, message := classifyMemoryWriteError(err)
		if status >= http.StatusInternalServerError {
			h.logger.Error("failed to update memory pin",
				zap.String("user_id", userID.String()),
				zap.String("memory_id", memoryID.String()),
				zap.Error(err))
			message = "Failed to update memory pin"
		}
		handlerutils.RespondWithError(w, h.logger, status, handlerutils.CodeNotSet, message, err)
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, updatedMemory)
}
