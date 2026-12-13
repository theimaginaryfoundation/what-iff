package handlerutils

import "github.com/theimaginaryfoundation/what-iff/internal/models"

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
