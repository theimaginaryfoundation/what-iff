// Package planlimits is the boundary between the core and what an account's plan allows: which
// models it may use, the best image quality, how often its jobs may run. The core asks here and
// never learns about plans or prices.
//
// A build that links no implementation (the open-source distribution) has no plans, so it has no
// limits: For returns the zero Limits, which allow everything. A build that links one limits every
// account through it, with no edits to the call sites (ADR 0x062).
//
// It is separate from its two neighbours. metering answers "is there credit left for this", and a
// refusal there ends when credits return; a refusal here ends only with another plan. featuregate
// turns a whole feature on or off.
package planlimits

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// ErrModelNotInPlan is a model above what the account's plan includes.
var ErrModelNotInPlan = errors.New("this model isn't on your plan")

// ErrUnavailable is a plan that could not be looked up. It is temporary, and not a refusal: callers
// must not tell the user their plan lacks something.
var ErrUnavailable = errors.New("couldn't check your plan; please try again")

// Limits are what an account's plan allows. The zero value allows everything.
type Limits struct {
	// MaxModelTier is the highest model tier allowed (models.ModelSubscriptionTier*); "" is no limit.
	MaxModelTier string
	// MaxImageQuality is the highest quality an image is rendered at ("low", "medium", "high"); a
	// higher request is lowered to it. "" is no limit.
	MaxImageQuality string
	// MinJobInterval is the shortest time between two scheduled runs of one job; 0 leaves the
	// product's own minimum.
	MinJobInterval time.Duration
}

// Provider answers an account's limits. Implementations must be safe for concurrent use. An error
// means they could not be determined.
type Provider interface {
	Limits(ctx context.Context, userID uuid.UUID) (Limits, error)
}

// Active is the linked Provider, nil in builds without one. Server setup sets it from New.
var Active Provider

// New constructs the Provider. The implementation sets it in its init(); nil when none is linked.
var New func(ds *datastore.Datastore) Provider

// For returns the account's limits. Any error is an ErrUnavailable.
func For(ctx context.Context, userID uuid.UUID) (Limits, error) {
	if Active == nil {
		return Limits{}, nil
	}
	l, err := Active.Limits(ctx, userID)
	if err != nil {
		return Limits{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	// A cap nobody recognizes is a mistake in the provider, not a plan without limits.
	if l.MaxModelTier != "" && tierRank(l.MaxModelTier) == 0 {
		return Limits{}, fmt.Errorf("%w: unknown model tier %q", ErrUnavailable, l.MaxModelTier)
	}
	if l.MaxImageQuality != "" && imageRank(l.MaxImageQuality) == 0 {
		return Limits{}, fmt.Errorf("%w: unknown image quality %q", ErrUnavailable, l.MaxImageQuality)
	}
	return l, nil
}

// CheckModel refuses a model the account's plan does not include, with ErrModelNotInPlan. A nil
// model is one without a row, so its tier is unknown: only a plan that includes every tier may use it.
func CheckModel(ctx context.Context, userID uuid.UUID, m *models.Model) error {
	if Active == nil {
		return nil
	}
	l, err := For(ctx, userID)
	if err != nil {
		return err
	}
	if m == nil {
		if !l.AllowsTier("") {
			return ErrModelNotInPlan
		}
		return nil
	}
	if !l.AllowsModel(m) {
		return fmt.Errorf("%w: %s", ErrModelNotInPlan, m.DisplayNameOrName())
	}
	return nil
}

// AllowsModel reports whether the plan includes the model. A model on the account's own provider
// connection always is: it runs on their key.
func (l Limits) AllowsModel(m *models.Model) bool {
	if m.ConnectionID != nil {
		return true
	}
	return l.AllowsTier(m.SubscriptionTier)
}

// AllowsTier reports whether the plan includes a model tier. A tier that is missing or not recognized
// is included only by a plan that includes every tier.
func (l Limits) AllowsTier(tier string) bool {
	if l.MaxModelTier == "" || l.MaxModelTier == models.ModelSubscriptionTierUltra {
		return true
	}
	rank := tierRank(tier)
	return rank > 0 && rank <= tierRank(l.MaxModelTier)
}

func tierRank(tier string) int {
	switch tier {
	case models.ModelSubscriptionTierLow:
		return 1
	case models.ModelSubscriptionTierMedium:
		return 2
	case models.ModelSubscriptionTierHigh:
		return 3
	case models.ModelSubscriptionTierUltra:
		return 4
	}
	return 0
}

// CapImageQuality lowers quality to what the plan allows. lowered is true when it did.
func (l Limits) CapImageQuality(quality string) (allowed string, lowered bool) {
	limit := imageRank(l.MaxImageQuality)
	if limit == 0 || imageRank(quality) <= limit {
		return quality, false
	}
	return l.MaxImageQuality, true
}

func imageRank(quality string) int {
	switch quality {
	case "low":
		return 1
	case "medium":
		return 2
	case "high":
		return 3
	}
	return 0
}

// JobIntervalError is a schedule that runs more often than the plan allows.
type JobIntervalError struct{ Minimum time.Duration }

func (e *JobIntervalError) Error() string {
	return fmt.Sprintf("your plan runs each job at most once every %s; choose a slower schedule", IntervalText(e.Minimum))
}

// IntervalText words an interval for a message ("hour", "30 minutes").
func IntervalText(d time.Duration) string {
	if d == time.Hour {
		return "hour"
	}
	if d%time.Hour == 0 {
		return fmt.Sprintf("%d hours", int(d/time.Hour))
	}
	return fmt.Sprintf("%d minutes", int(d/time.Minute))
}

// CheckJobInterval refuses a gap between runs shorter than the plan allows.
func (l Limits) CheckJobInterval(gap time.Duration) error {
	if l.MinJobInterval > 0 && gap > 0 && gap < l.MinJobInterval {
		return &JobIntervalError{Minimum: l.MinJobInterval}
	}
	return nil
}
