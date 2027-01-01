// Package learning serves learning center progress (ADR 0x068): which lessons the account
// finished, what the others still pay, and finishing one.
package learning

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/learning"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
)

// Service is what the handler needs (learning.Service).
type Service interface {
	Progress(ctx context.Context, userID uuid.UUID) (learning.Progress, error)
	Complete(ctx context.Context, userID uuid.UUID, lessonID string) (learning.Completion, error)
}

// Handler serves the learning routes.
type Handler struct {
	svc    Service
	logger *zap.Logger
}

// NewHandler builds the handler.
func NewHandler(svc Service, logger *zap.Logger) *Handler {
	return &Handler{svc: svc, logger: logger}
}

// RegisterRoutes mounts the routes on an authenticated router.
func (h *Handler) RegisterRoutes(router *mux.Router) {
	router.HandleFunc("/learning", h.GetProgress).Methods(http.MethodGet)
	router.HandleFunc("/learning/complete", h.Complete).Methods(http.MethodPost)
}

// CompleteRequest names the lesson the account finished.
type CompleteRequest struct {
	LessonID string `json:"lesson_id"`
}

func (h *Handler) user(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
	}
	return id, ok
}

// GetProgress returns the account's finished lessons and what the others still pay.
func (h *Handler) GetProgress(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.user(w, r)
	if !ok {
		return
	}
	progress, err := h.svc.Progress(r.Context(), userID)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Could not load learning progress", err)
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, progress)
}

// Complete records a finished lesson and answers the progress with what it paid.
func (h *Handler) Complete(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.user(w, r)
	if !ok {
		return
	}
	var req CompleteRequest
	if err := handlerutils.DecodeJSON(w, r, &req); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "lesson_id is required", err)
		return
	}
	completion, err := h.svc.Complete(r.Context(), userID, req.LessonID)
	switch {
	case errors.Is(err, learning.ErrInvalidLessonID), errors.Is(err, learning.ErrTooManyLessons):
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, err.Error(), nil)
	case err != nil:
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Could not save the lesson", err)
	default:
		handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, completion)
	}
}
