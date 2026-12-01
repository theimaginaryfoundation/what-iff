// Package accountdeletion serves the owner's side of self-service account deletion
// (internal/accountdeletion): read the status, get a code by email, confirm with it, and restore
// during the grace period. These are the only authenticated routes a locked account may call
// besides its profile (internal/middleware.AccountLockExempt).
package accountdeletion

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/gorilla/mux"
	core "github.com/theimaginaryfoundation/what-iff/internal/accountdeletion"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// Handler serves /account/deletion.
type Handler struct {
	svc    *core.Service
	logger *zap.Logger
}

// NewHandler builds the handler.
func NewHandler(svc *core.Service, logger *zap.Logger) *Handler {
	return &Handler{svc: svc, logger: logger}
}

// RegisterRoutes mounts the routes on the authenticated router. Their path prefix is the one the
// account lock lets through (middleware.AccountDeletionRoutePrefix).
func (h *Handler) RegisterRoutes(router *mux.Router) {
	router.HandleFunc(middleware.AccountDeletionRoutePrefix, h.Status).Methods(http.MethodGet)
	router.HandleFunc(middleware.AccountDeletionRoutePrefix, h.Confirm).Methods(http.MethodPost)
	router.HandleFunc(middleware.AccountDeletionRoutePrefix+"/code", h.SendCode).Methods(http.MethodPost)
	router.HandleFunc(middleware.AccountDeletionRoutePrefix+"/restore", h.Restore).Methods(http.MethodPost)
}

// Status is GET /account/deletion.
func (h *Handler) Status(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}
	st, err := h.svc.Status(r.Context(), userID)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Could not read the account's deletion status", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, st)
}

// SendCode is POST /account/deletion/code: email a verification code.
func (h *Handler) SendCode(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}
	st, err := h.svc.SendCode(r.Context(), userID)
	if err != nil {
		h.respondFlowError(w, err, "Could not send the code. Please try again")
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, st)
}

// Confirm is POST /account/deletion {"code"}: schedule the deletion and lock the account.
func (h *Handler) Confirm(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}
	var req models.ConfirmAccountDeletionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request body", nil)
		return
	}
	st, err := h.svc.Confirm(r.Context(), userID, req.Code)
	if err != nil {
		h.respondFlowError(w, err, "Could not schedule the deletion. Please try again")
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, st)
}

// Restore is POST /account/deletion/restore: cancel the scheduled deletion.
func (h *Handler) Restore(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}
	if err := h.svc.Restore(r.Context(), userID); err != nil {
		h.respondFlowError(w, err, "Could not restore the account. Please try again")
		return
	}
	st, err := h.svc.Status(r.Context(), userID)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "The account was restored, but its status could not be read", err)
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, st)
}

func (h *Handler) respondFlowError(w http.ResponseWriter, err error, fallback string) {
	var notSelf *core.NotSelfServiceError
	var tooSoon *core.ResendTooSoonError
	switch {
	case errors.As(err, &notSelf):
		handlerutils.RespondWithError(w, h.logger, http.StatusForbidden, models.ErrCodeAccountDeletionNotSelfService, notSelf.Reason, nil)
	case errors.As(err, &tooSoon):
		w.Header().Set("Retry-After", strconv.Itoa(int(tooSoon.RetryAfter.Seconds())+1))
		handlerutils.RespondWithError(w, h.logger, http.StatusTooManyRequests, handlerutils.CodeNotSet,
			fmt.Sprintf("A code was just sent. You can ask for another in %d seconds", int(tooSoon.RetryAfter.Seconds())+1), nil)
	case errors.Is(err, core.ErrCodeInvalid):
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, models.ErrCodeAccountDeletionCodeInvalid,
			"That code is wrong or has expired. Ask for a new one", nil)
	case errors.Is(err, core.ErrAlreadyScheduled):
		handlerutils.RespondWithError(w, h.logger, http.StatusConflict, handlerutils.CodeNotSet, "This account is already scheduled for deletion", nil)
	case errors.Is(err, core.ErrNothingToRestore):
		handlerutils.RespondWithError(w, h.logger, http.StatusConflict, handlerutils.CodeNotSet, "This account is not scheduled for deletion", nil)
	case errors.Is(err, core.ErrTooLateToRestore):
		handlerutils.RespondWithError(w, h.logger, http.StatusGone, handlerutils.CodeNotSet,
			"This account's deletion has already started and can no longer be undone", nil)
	default:
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, fallback, err)
	}
}
