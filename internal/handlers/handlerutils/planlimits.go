package handlerutils

import (
	"errors"
	"net/http"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/planlimits"
	"go.uber.org/zap"
)

// RespondIfPlanLimited answers a request the account's plan does not allow (ADR 0x062): 403 with
// model_not_in_plan or job_interval_not_in_plan, and 503 when the plan could not be looked up. It
// reports whether it answered.
func RespondIfPlanLimited(w http.ResponseWriter, logger *zap.Logger, err error) bool {
	var interval *planlimits.JobIntervalError
	switch {
	case errors.Is(err, planlimits.ErrModelNotInPlan):
		RespondWithError(w, logger, http.StatusForbidden, models.ErrCodeModelNotInPlan,
			"This model isn't on your plan. Choose another model, or upgrade to use it.", nil)
	case errors.As(err, &interval):
		RespondWithError(w, logger, http.StatusForbidden, models.ErrCodeJobIntervalNotInPlan, sentence(interval.Error()), nil)
	case errors.Is(err, planlimits.ErrUnavailable):
		RespondWithError(w, logger, http.StatusServiceUnavailable, CodeNotSet, "We couldn't check your plan. Please try again.", err)
	default:
		return false
	}
	return true
}

// sentence turns an error's text into one for people.
func sentence(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:] + "."
}
