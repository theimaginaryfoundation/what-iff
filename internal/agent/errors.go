package agent

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/planlimits"
	"github.com/theimaginaryfoundation/what-iff/internal/providerkeys"
)

// ErrQuotaExceeded indicates that the turn was rejected because a usage limit was reached.
var ErrQuotaExceeded = errors.New("quota exceeded")

// QuotaExceededError is an ErrQuotaExceeded that says when credits return.
type QuotaExceededError struct {
	UserID uuid.UUID
	// ResetsAt is zero when the meter cannot say.
	ResetsAt time.Time
}

func (e *QuotaExceededError) Error() string {
	return fmt.Sprintf("%v for user %s", ErrQuotaExceeded, e.UserID)
}

// Is makes the error match ErrQuotaExceeded.
func (e *QuotaExceededError) Is(target error) bool { return target == ErrQuotaExceeded }

// quotaExceeded is the error of a turn the meter refused.
func (a *Agent) quotaExceeded(ctx context.Context, userID uuid.UUID) error {
	e := &QuotaExceededError{UserID: userID}
	if r, ok := a.meter.(metering.ResetReporter); ok {
		e.ResetsAt, _ = r.CreditsResetAt(ctx, userID)
	}
	return e
}

// RefusedByPlan reports whether a turn failed because the account's plan or credits do not allow it.
// Such a turn was refused before it called a model.
func RefusedByPlan(err error) bool {
	return errors.Is(err, ErrQuotaExceeded) || errors.Is(err, planlimits.ErrModelNotInPlan)
}

// failureCode is the stable code recorded with a failed job or chat turn, so
// clients can branch on it rather than on the text, or "" when the failure has
// none.
func failureCode(err error) string {
	var notConfigured *providerkeys.NotConfiguredError
	var refused *datastore.AccountRefusedError
	switch {
	case errors.As(err, &refused):
		return refused.Code
	case errors.As(err, &notConfigured):
		return models.ErrCodeProviderNotConfigured
	case errors.Is(err, ErrUtilityRoleNotSet):
		return models.ErrCodeUtilityModelNotSet
	case errors.Is(err, ErrUtilityRoleOff):
		return models.ErrCodeUtilityRoleOff
	case errors.Is(err, models.ErrUtilityModelUnavailable):
		return models.ErrCodeUtilityModelUnavailable
	case errors.Is(err, ErrQuotaExceeded):
		return models.ErrCodeQuotaExceeded
	case errors.Is(err, planlimits.ErrModelNotInPlan):
		return models.ErrCodeModelNotInPlan
	case errors.Is(err, ErrNoModelSelected):
		return models.ErrCodeNoModelSelected
	case errors.Is(err, ErrContentBlocked):
		return models.ErrCodeContentBlocked
	case errors.Is(err, ErrModerationUnavailable):
		return models.ErrCodeModerationUnavailable
	}
	return ""
}

// recordJobFailureCode records failureCode(err) on a job already marked failed
// through UpdateJobStatus. A failure without a code writes nothing. It is best
// effort: the job is failed either way, and the text is already recorded.
func (a *Agent) recordJobFailureCode(ctx context.Context, userID, jobID uuid.UUID, err error) {
	code := failureCode(err)
	if code == "" {
		return
	}
	if serr := a.ds.SetJobErrorCode(ctx, userID, jobID, code); serr != nil {
		a.logger.Warn("failed to record job failure code",
			zap.String("job_id", jobID.String()),
			zap.String("code", code),
			zap.Error(serr))
	}
}
