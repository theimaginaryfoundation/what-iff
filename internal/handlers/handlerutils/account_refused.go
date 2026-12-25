package handlerutils

import (
	"errors"
	"net/http"

	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
)

// RespondIfAccountRefused answers a request for an account the build does not allow
// (datastore.CheckAccountAccess), and reports whether it did: 403 with the refusal's code and
// message, or 503 when the account could not be checked.
func RespondIfAccountRefused(w http.ResponseWriter, logger *zap.Logger, err error) bool {
	var refused *datastore.AccountRefusedError
	switch {
	case errors.As(err, &refused):
		RespondWithError(w, logger, http.StatusForbidden, refused.Code, refused.Message, nil)
	case errors.Is(err, datastore.ErrAccountCheckFailed):
		RespondWithError(w, logger, http.StatusServiceUnavailable, CodeNotSet, "We couldn't check your account. Please try again.", err)
	default:
		return false
	}
	return true
}
