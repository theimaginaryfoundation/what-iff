package handlerutils

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/reauth"
)

// RespondTooManyAttempts answers a request refused by an attempt limit with 429 and, in
// Retry-After, the seconds left to wait.
func RespondTooManyAttempts(w http.ResponseWriter, logger *zap.Logger, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
	RespondWithError(w, logger, http.StatusTooManyRequests, CodeNotSet,
		"Too many attempts. Please wait a few minutes and try again", nil)
}

// RespondIfTooManyAttempts answers a request whose owner check was refused by its limit
// (reauth.Limited), and reports whether it did.
func RespondIfTooManyAttempts(w http.ResponseWriter, logger *zap.Logger, err error) bool {
	var tooMany *reauth.TooManyAttemptsError
	if !errors.As(err, &tooMany) {
		return false
	}
	RespondTooManyAttempts(w, logger, tooMany.Wait)
	return true
}
