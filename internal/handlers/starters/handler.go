// Package starters serves new-account onboarding (ADR 0x057): the account's onboarding state
// with the starter catalogue, choosing a starter, skipping it, and starting over.
package starters

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/onboarding"
)

// Service is what the handler needs (onboarding.Service).
type Service interface {
	State(ctx context.Context, userID uuid.UUID) (onboarding.State, error)
	Choose(ctx context.Context, userID uuid.UUID, optionID string) (onboarding.Choice, error)
	Skip(ctx context.Context, userID uuid.UUID) error
	Restart(ctx context.Context, userID uuid.UUID) error
}

// Handler serves the onboarding routes.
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
	router.HandleFunc("/onboarding", h.GetState).Methods(http.MethodGet)
	router.HandleFunc("/onboarding/choose", h.Choose).Methods(http.MethodPost)
	router.HandleFunc("/onboarding/skip", h.Skip).Methods(http.MethodPost)
	router.HandleFunc("/onboarding/restart", h.Restart).Methods(http.MethodPost)
}

// ChooseRequest picks a starter from the catalogue.
type ChooseRequest struct {
	OptionID string `json:"option_id"`
}

func (h *Handler) user(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
	}
	return id, ok
}

// GetState returns the account's onboarding status, with the catalogue while it is pending.
func (h *Handler) GetState(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.user(w, r)
	if !ok {
		return
	}
	st, err := h.svc.State(r.Context(), userID)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Could not load onboarding", err)
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, st)
}

// Choose installs the chosen starter and makes it the default personality.
func (h *Handler) Choose(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.user(w, r)
	if !ok {
		return
	}
	var req ChooseRequest
	if err := json.NewDecoder(handlerutils.JSONBody(w, r)).Decode(&req); err != nil || strings.TrimSpace(req.OptionID) == "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "option_id is required", err)
		return
	}
	handlerutils.RefreshResponseWriteDeadline(w, h.logger, onboarding.DefaultTimeout+10*time.Second)
	choice, err := h.svc.Choose(r.Context(), userID, strings.TrimSpace(req.OptionID))
	if err != nil {
		h.respondErr(w, err)
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, choice)
}

// Skip records that the account sets things up itself.
func (h *Handler) Skip(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.user(w, r)
	if !ok {
		return
	}
	if err := h.svc.Skip(r.Context(), userID); err != nil {
		h.respondErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Restart reopens the starter chooser for an account that finished onboarding.
func (h *Handler) Restart(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.user(w, r)
	if !ok {
		return
	}
	if err := h.svc.Restart(r.Context(), userID); err != nil {
		h.respondErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) respondErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, onboarding.ErrUnknownOption):
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, onboarding.ErrUnknownOption.Error(), nil)
	case errors.Is(err, onboarding.ErrNotPending):
		handlerutils.RespondWithError(w, h.logger, http.StatusConflict, handlerutils.CodeNotSet, onboarding.ErrNotPending.Error(), nil)
	case errors.Is(err, onboarding.ErrNotRestartable):
		handlerutils.RespondWithError(w, h.logger, http.StatusConflict, handlerutils.CodeNotSet, onboarding.ErrNotRestartable.Error(), nil)
	case errors.Is(err, onboarding.ErrUnavailable):
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, onboarding.ErrUnavailable.Error(), nil)
	case errors.Is(err, onboarding.ErrInstallFailed):
		handlerutils.RespondWithError(w, h.logger, http.StatusBadGateway, handlerutils.CodeNotSet, "That starter couldn't be set up just now. Try again, or pick another.", err)
	default:
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Could not complete onboarding", err)
	}
}
