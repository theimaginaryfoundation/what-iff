package datastore

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// setAccountAccess installs the hook for one test.
func setAccountAccess(t *testing.T, hook func(context.Context, *Datastore, uuid.UUID) error) {
	t.Helper()
	prev := checkAccountAccess
	checkAccountAccess = hook
	t.Cleanup(func() { checkAccountAccess = prev })
}

func TestCheckAccountAccess(t *testing.T) {
	ctx, id := context.Background(), uuid.New()
	// No database behind it: without a hook nothing is looked up.
	d := &Datastore{}
	setAccountAccess(t, nil)
	require.NoError(t, d.CheckAccountAccess(ctx, id))

	var result error
	setAccountAccess(t, func(_ context.Context, got *Datastore, userID uuid.UUID) error {
		require.Same(t, d, got)
		require.Equal(t, id, userID)
		return result
	})
	require.NoError(t, d.CheckAccountAccess(ctx, id))

	result = &AccountRefusedError{Code: "account_paused", Message: "This account is paused."}
	err := d.CheckAccountAccess(ctx, id)
	var refused *AccountRefusedError
	require.ErrorAs(t, err, &refused)
	require.Equal(t, "account_paused", refused.Code)
	require.Equal(t, "This account is paused.", err.Error())
	require.NotErrorIs(t, err, ErrAccountCheckFailed)

	result = errors.New("db down")
	err = d.CheckAccountAccess(ctx, id)
	require.ErrorIs(t, err, ErrAccountCheckFailed)
	require.ErrorIs(t, err, result)
	require.False(t, errors.As(err, &refused))
}

func TestAuthenticateWebhookToken_AccountAccess(t *testing.T) {
	ds, cleanup := newWebhookTokenTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createWebhookTokenTestUser(t, ds)
	_, raw, err := ds.CreateWebhookToken(ctx, userID, "bridge", nil)
	require.NoError(t, err)

	var result error
	setAccountAccess(t, func(_ context.Context, _ *Datastore, id uuid.UUID) error {
		require.Equal(t, userID, id)
		return result
	})

	result = &AccountRefusedError{Code: "account_paused", Message: "This account is paused."}
	_, err = ds.AuthenticateWebhookToken(ctx, raw)
	var refused *AccountRefusedError
	require.ErrorAs(t, err, &refused)

	result = errors.New("db down")
	_, err = ds.AuthenticateWebhookToken(ctx, raw)
	require.ErrorIs(t, err, ErrAccountCheckFailed)

	tokens, err := ds.ListWebhookTokens(ctx, userID)
	require.NoError(t, err)
	require.Nil(t, tokens[0].LastUsedAt, "a refused call does not count as a use")

	result = nil
	p, err := ds.AuthenticateWebhookToken(ctx, raw)
	require.NoError(t, err)
	require.Equal(t, userID, p.UserID)

	// An account both refused and scheduled for deletion gets the build's answer; allowed, the lock's.
	require.NoError(t, ds.dbClient.User.UpdateOneID(userID).SetDeletionScheduledFor(time.Now().Add(time.Hour)).Exec(ctx))
	_, err = ds.AuthenticateWebhookToken(ctx, raw)
	require.ErrorIs(t, err, ErrAccountPendingDeletion)
	result = &AccountRefusedError{Code: "account_paused", Message: "This account is paused."}
	_, err = ds.AuthenticateWebhookToken(ctx, raw)
	require.ErrorAs(t, err, &refused)
}
