package handlerutils

import (
	"fmt"
	"net/http"

	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// The long-text limits live in models, so non-HTTP writers (the agent's personality tools) check
// the same numbers; these names stay for the handlers that use them.
const (
	TextLimitWarningThreshold = models.TextLimitWarningThreshold
	TextLimitHardMax          = models.TextLimitHardMax
)

// UTF16CodeUnitCount returns the JavaScript-style string length
// (number of UTF-16 code units), matching frontend `.length` behavior.
func UTF16CodeUnitCount(s string) int {
	return models.UTF16CodeUnitCount(s)
}

// RespondIfMessageTooLong answers 400 message_too_long when a message for the assistant is over
// TextLimitHardMax, and reports whether it did.
func RespondIfMessageTooLong(w http.ResponseWriter, logger *zap.Logger, message string) bool {
	if UTF16CodeUnitCount(message) <= TextLimitHardMax {
		return false
	}
	RespondWithError(w, logger, http.StatusBadRequest, models.ErrCodeMessageTooLong,
		fmt.Sprintf("Message exceeds maximum length of %d characters", TextLimitHardMax), nil)
	return true
}
