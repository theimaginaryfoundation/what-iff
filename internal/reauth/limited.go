package reauth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/theimaginaryfoundation/what-iff/internal/attemptlimit"
)

// An account may have this many proofs refused in one window.
const (
	refusedProofs = 10
	refusedWindow = 15 * time.Minute
)

// TooManyAttemptsError is returned in place of checking a proof once an account has had too many
// refused.
type TooManyAttemptsError struct {
	// Wait is how long until proofs are checked again.
	Wait time.Duration
}

func (e *TooManyAttemptsError) Error() string {
	return fmt.Sprintf("too many refused confirmations: checked again in %s", e.Wait.Round(time.Second))
}

// Limited is a Confirmer that stops checking an account's proofs for a while after too many were
// refused. Without it, whoever holds a session could go on guessing the password that these checks
// ask for.
//
// It counts per account, whichever action asked, so the server builds one and shares it. Signing in
// is not counted here and never refused by it.
type Limited struct {
	confirmer Confirmer
	refused   *attemptlimit.Limiter
}

// NewLimited limits confirmer.
func NewLimited(confirmer Confirmer) *Limited {
	return &Limited{confirmer: confirmer, refused: attemptlimit.New(refusedProofs, refusedWindow)}
}

// Confirm asks the limited Confirmer, or returns a *TooManyAttemptsError. A missing proof guesses
// nothing and is not counted.
func (l *Limited) Confirm(ctx context.Context, userID uuid.UUID, proof string) error {
	confirm := func() error { return l.confirmer.Confirm(ctx, userID, proof) }
	if proof == "" {
		return confirm()
	}
	return l.Attempt(userID, ErrNotConfirmed, confirm)
}

// Attempt runs check, for an action that compares the proof itself, under the same limit: an error
// that is refused counts, and nothing else does. It returns check's error, or a
// *TooManyAttemptsError without running check.
func (l *Limited) Attempt(userID uuid.UUID, refused error, check func() error) error {
	key := userID.String()
	if wait, ok := l.refused.Take(key); !ok {
		return &TooManyAttemptsError{Wait: wait}
	}
	err := check()
	if !errors.Is(err, refused) {
		l.refused.GiveBack(key)
	}
	return err
}
