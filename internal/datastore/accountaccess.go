package datastore

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

// checkAccountAccess, when non-nil, lets a build refuse an existing account. It returns nil to
// allow the account, an *AccountRefusedError to refuse it, and any other error when it could not
// find out. It is nil in the open-source build, which refuses no account. A linked extension sets
// it in an init(). It runs on every authenticated request, so it has to be cheap.
var checkAccountAccess func(ctx context.Context, d *Datastore, userID uuid.UUID) error

// ErrAccountCheckFailed: the build could not find out whether it allows the account. Callers do
// nothing for the account, and may try again later.
var ErrAccountCheckFailed = errors.New("the account could not be checked")

// AccountRefusedError is an account the build does not allow. Handlers answer 403 with its code
// and message; Message is written for the account's owner.
type AccountRefusedError struct {
	Code    string
	Message string
}

// Error is the message, as a refused job records it for its owner.
func (e *AccountRefusedError) Error() string { return e.Message }

// CheckAccountAccess returns an *AccountRefusedError when the build refuses the account, and an
// ErrAccountCheckFailed when it could not find out. Everything that acts for an account calls it
// where it checks the deletion lock (RefuseIfAccountPendingDeletion).
func (d *Datastore) CheckAccountAccess(ctx context.Context, userID uuid.UUID) error {
	if checkAccountAccess == nil {
		return nil
	}
	err := checkAccountAccess(ctx, d, userID)
	var refused *AccountRefusedError
	if err == nil || errors.As(err, &refused) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrAccountCheckFailed, err)
}
