// Package learning remembers which learning center lessons an account finished and lets a build
// pay a reward for them (ADR 0x068).
//
// The lesson catalogue lives in the web app. The server deliberately does not know it, so it
// checks only a lesson id's form and caps how many an account can record.
package learning

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

const (
	// MaxLessonIDLength is the longest lesson id accepted, in characters.
	MaxLessonIDLength = 64
	// MaxLessons is how many different lessons one account can finish. Any well-formed id is
	// accepted, so this bounds what made-up ids can store.
	MaxLessons = 100

	// rewarderTimeout bounds each call to the linked Rewarder; a request waits for it.
	rewarderTimeout = 3 * time.Second
)

var lessonIDPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Errors Complete reports to the caller.
var (
	ErrInvalidLessonID = fmt.Errorf("lesson_id must be lower-case words joined by hyphens, at most %d characters", MaxLessonIDLength)
	ErrTooManyLessons  = errors.New("this account has completed the maximum number of lessons")
)

// Rewarder pays accounts for finishing lessons. The open-source build links none.
type Rewarder interface {
	// Offers returns the credits each lesson not yet paid for would pay this account.
	Offers(ctx context.Context, userID uuid.UUID) (map[string]int64, error)
	// Grant pays for a finished lesson and returns what it paid. It is called on every
	// completion, so that a grant that failed is retried: it must pay a lesson once per account
	// and return 0 after that, and return 0 for a lesson that pays nothing.
	Grant(ctx context.Context, userID uuid.UUID, lessonID string) (int64, error)
}

var (
	seamMu   sync.RWMutex
	rewarder Rewarder
)

// SetRewarder links the build's rewarder (nil unlinks it).
func SetRewarder(r Rewarder) {
	seamMu.Lock()
	defer seamMu.Unlock()
	rewarder = r
}

func linkedRewarder() Rewarder {
	seamMu.RLock()
	defer seamMu.RUnlock()
	return rewarder
}

// Store is what learning needs from the datastore.
type Store interface {
	// ListLessonCompletions returns the account's finished lessons, oldest first.
	ListLessonCompletions(ctx context.Context, userID uuid.UUID) ([]string, error)
	// AddLessonCompletion records a finished lesson; one already recorded is left as it is.
	AddLessonCompletion(ctx context.Context, userID uuid.UUID, lessonID string) error
}

// Progress is an account's learning center progress as the app sees it.
type Progress struct {
	// Completed are the finished lessons' ids, oldest first; never null.
	Completed []string `json:"completed"`
	// Rewards are the credits each lesson still pays this account; never null.
	Rewards map[string]int64 `json:"rewards"`
}

// Completion is the progress after finishing a lesson, with what this call paid.
type Completion struct {
	Progress
	GrantedCredits int64 `json:"granted_credits"`
}

// Service keeps learning center progress.
type Service struct {
	store  Store
	logger *zap.Logger
}

// NewService returns the learning service.
func NewService(store Store, logger *zap.Logger) *Service {
	return &Service{store: store, logger: logger}
}

// Progress returns the account's finished lessons and what the others still pay.
func (s *Service) Progress(ctx context.Context, userID uuid.UUID) (Progress, error) {
	completed, err := s.store.ListLessonCompletions(ctx, userID)
	if err != nil {
		return Progress{}, err
	}
	return s.progress(ctx, userID, completed), nil
}

// Complete records that the account finished the lesson and pays its reward, if there is one.
// Repeating it changes nothing, except that a grant that failed before is tried again.
func (s *Service) Complete(ctx context.Context, userID uuid.UUID, lessonID string) (Completion, error) {
	if len(lessonID) > MaxLessonIDLength || !lessonIDPattern.MatchString(lessonID) {
		return Completion{}, ErrInvalidLessonID
	}
	completed, err := s.store.ListLessonCompletions(ctx, userID)
	if err != nil {
		return Completion{}, err
	}
	if !slices.Contains(completed, lessonID) {
		// Calls at the same moment can each pass this check and end slightly over the cap, which
		// is fine for a guard against made-up ids.
		if len(completed) >= MaxLessons {
			return Completion{}, ErrTooManyLessons
		}
		if err := s.store.AddLessonCompletion(ctx, userID, lessonID); err != nil {
			return Completion{}, err
		}
		if completed, err = s.store.ListLessonCompletions(ctx, userID); err != nil {
			return Completion{}, err
		}
	}
	// Grant before reading the offers, so they no longer list what this call paid.
	granted := s.grant(ctx, userID, lessonID)
	return Completion{Progress: s.progress(ctx, userID, completed), GrantedCredits: granted}, nil
}

func (s *Service) progress(ctx context.Context, userID uuid.UUID, completed []string) Progress {
	out := Progress{Completed: completed, Rewards: s.offers(ctx, userID)}
	if out.Completed == nil {
		out.Completed = []string{}
	}
	if out.Rewards == nil {
		out.Rewards = map[string]int64{}
	}
	return out
}

// offers and grant never fail the request: progress is worth showing, and a completion worth
// keeping, without the reward.

func (s *Service) offers(ctx context.Context, userID uuid.UUID) map[string]int64 {
	r := linkedRewarder()
	if r == nil {
		return nil
	}
	offers, err := callRewarder(ctx, func(ctx context.Context) (map[string]int64, error) {
		return r.Offers(ctx, userID)
	})
	if err != nil {
		s.logger.Warn("learning: could not read the lesson rewards", zap.String("user_id", userID.String()), zap.Error(err))
		return nil
	}
	return offers
}

func (s *Service) grant(ctx context.Context, userID uuid.UUID, lessonID string) int64 {
	r := linkedRewarder()
	if r == nil {
		return 0
	}
	// The completion is saved, so a client that hangs up now should still be paid.
	granted, err := callRewarder(context.WithoutCancel(ctx), func(ctx context.Context) (int64, error) {
		return r.Grant(ctx, userID, lessonID)
	})
	if err != nil {
		s.logger.Error("learning: could not grant the lesson's reward",
			zap.String("user_id", userID.String()), zap.String("lesson_id", lessonID), zap.Error(err))
		return 0
	}
	return granted
}

// callRewarder runs one Rewarder call with a time limit, turning a panic into an error.
func callRewarder[T any](ctx context.Context, call func(context.Context) (T, error)) (out T, err error) {
	ctx, cancel := context.WithTimeout(ctx, rewarderTimeout)
	defer cancel()
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("learning: rewarder panicked: %v", v)
		}
	}()
	return call(ctx)
}
