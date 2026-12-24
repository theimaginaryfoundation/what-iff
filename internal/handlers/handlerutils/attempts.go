package handlerutils

import (
	"math"
	"net/http"
	"strconv"
	"time"

	"go.uber.org/zap"
)

// RespondTooManyAttempts answers a request refused by an attempt limit with 429 and, in
// Retry-After, the seconds left to wait.
func RespondTooManyAttempts(w http.ResponseWriter, logger *zap.Logger, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
	RespondWithError(w, logger, http.StatusTooManyRequests, CodeNotSet,
		"Too many attempts. Please wait a few minutes and try again", nil)
}
