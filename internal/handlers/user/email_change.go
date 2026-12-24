package user

import (
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/reauth"
)

// allowEmailChange checks a profile update that would change the account's email, and answers the
// request when it is not allowed. It reports whether the update may go on.
//
// Account exports and account-deletion codes are sent to this address, so that a session alone is
// not enough to use them. Changing the address therefore needs more than a session too: the
// account's current password. An account whose sign-in an identity provider manages has none to
// give, and its address stays the one it signed up with.
//
// Settings forms send the address on every save, so an unchanged one needs nothing.
func (h *Handler) allowEmailChange(w http.ResponseWriter, r *http.Request, userID uuid.UUID, req *models.UpdateUserRequest) bool {
	req.Email = strings.TrimSpace(req.Email)
	if req.Email == "" {
		return true
	}
	current, err := h.store.GetUserByID(r.Context(), userID)
	if err != nil {
		if errors.Is(err, datastore.ErrUserNotFound) {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "User not found", nil)
		} else {
			handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Error updating user profile", err)
		}
		return false
	}
	if req.Email == current.Email {
		// Not passed on: the store would compare it with every other account's, ignoring case, and
		// refuse the whole update when an older account's address differs from it only by case.
		req.Email = ""
		return true
	}
	if !current.HasPassword {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet,
			"Your email address belongs to the account you sign in with and can't be changed here", nil)
		return false
	}
	if !validEmail(req.Email) {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Enter a valid email address", nil)
		return false
	}

	err = reauth.ErrNotConfirmed
	if h.reauth != nil {
		err = h.reauth.Confirm(r.Context(), userID, req.CurrentPassword)
	}
	switch {
	case err == nil:
		return true
	case errors.Is(err, reauth.ErrNotConfirmed):
		// 403 and not 401: the session is valid, and clients answer a 401 by refreshing it.
		handlerutils.RespondWithError(w, h.logger, http.StatusForbidden, models.ErrCodeReauthenticationRequired,
			"Enter your current password to change your email address", nil)
	case handlerutils.RespondIfTooManyAttempts(w, h.logger, err):
	default:
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Error updating user profile", err)
	}
	return false
}
