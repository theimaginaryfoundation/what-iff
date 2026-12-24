package reauth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestRefusedProofsAreLimitedPerAccount(t *testing.T) {
	p := &passwords{want: "right"}
	l := NewLimited(New(p))
	now := time.Now()
	l.refused.Now = func() time.Time { return now }
	ctx, user := context.Background(), uuid.New()
	errWrong := errors.New("wrong")

	// Both ways of checking count together.
	for range refusedProofs / 2 {
		require.ErrorIs(t, l.Confirm(ctx, user, "wrong"), ErrNotConfirmed)
		require.ErrorIs(t, l.Attempt(user, errWrong, func() error { return errWrong }), errWrong)
	}

	p.called = false
	var tooMany *TooManyAttemptsError
	require.ErrorAs(t, l.Confirm(ctx, user, "right"), &tooMany)
	require.Equal(t, refusedWindow, tooMany.Wait)
	require.False(t, p.called, "the proof is not checked")
	require.ErrorAs(t, l.Attempt(user, errWrong, func() error { t.Error("checked"); return nil }), &tooMany)
	require.NoError(t, l.Confirm(ctx, uuid.New(), "right"), "other accounts are not affected")

	now = now.Add(refusedWindow)
	require.NoError(t, l.Confirm(ctx, user, "right"))
}

// Only refused proofs count: not one that was right or missing, nor a check that failed.
func TestOtherConfirmationsAreNotLimited(t *testing.T) {
	ctx, user := context.Background(), uuid.New()
	broken := errors.New("db down")
	p := &passwords{want: "right"}
	l := NewLimited(New(p))
	for range refusedProofs + 1 {
		p.err = nil
		require.NoError(t, l.Confirm(ctx, user, "right"))
		require.ErrorIs(t, l.Confirm(ctx, user, ""), ErrNotConfirmed)
		p.err = broken
		require.ErrorIs(t, l.Confirm(ctx, user, "right"), broken)
	}
}
