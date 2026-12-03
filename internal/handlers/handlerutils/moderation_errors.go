package handlerutils

import (
	"errors"
	"net/http"

	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// RespondIfModerationRefused answers a request whose turn the deployment's content moderation
// refused, and reports whether it did: 451 content_blocked with models.ContentBlockedDetails, or
// 503 moderation_unavailable when the check could not run and the deployment refuses turns it
// cannot check.
func RespondIfModerationRefused(w http.ResponseWriter, logger *zap.Logger, err error) bool {
	var blocked *models.ContentBlockedError
	switch {
	case errors.As(err, &blocked):
		RespondWithErrorDetails(w, logger, http.StatusUnavailableForLegalReasons, models.ErrCodeContentBlocked,
			"This message can't be sent: it was blocked by content moderation.", blocked.Details(), nil)
		return true
	case errors.Is(err, models.ErrModerationUnavailable):
		RespondWithError(w, logger, http.StatusServiceUnavailable, models.ErrCodeModerationUnavailable,
			"Content moderation is unavailable right now. Please try again shortly.", err)
		return true
	}
	return false
}
