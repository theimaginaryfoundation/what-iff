package datastore

import (
	"context"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// UserProvisionedHook runs once after a brand-new account is committed, outside the creation
// transaction. It owns its own errors and timeouts: account creation has already succeeded and
// must not fail because of it.
type UserProvisionedHook func(ctx context.Context, userID uuid.UUID)

// OnUserProvisioned registers a hook to run after each new account is committed, on every path
// that creates one (CreateUser, and any external-provider path a build links, which calls
// RunUserProvisionedHooks itself). Unlike userCreatedTxHook it runs after commit, so it may do
// slow or multi-transaction work (marking the account for onboarding, say) without putting the
// signup at risk. Hooks run in registration order, synchronously, so their effects are visible
// to the first request after signup.
func (d *Datastore) OnUserProvisioned(h UserProvisionedHook) {
	if d == nil || h == nil {
		return
	}
	d.provisionMu.Lock()
	defer d.provisionMu.Unlock()
	d.provisionHooks = append(d.provisionHooks, h)
}

// RunUserProvisionedHooks runs the registered post-provisioning hooks for a just-created account.
// Call it only on the path that created the account, after its transaction committed. A hook
// that panics is logged and skipped so a bug in one cannot take the signup request down.
func (d *Datastore) RunUserProvisionedHooks(ctx context.Context, userID uuid.UUID) {
	if d == nil {
		return
	}
	d.provisionMu.RLock()
	hooks := make([]UserProvisionedHook, len(d.provisionHooks))
	copy(hooks, d.provisionHooks)
	d.provisionMu.RUnlock()
	for _, h := range hooks {
		d.runUserProvisionedHook(ctx, h, userID)
	}
}

func (d *Datastore) runUserProvisionedHook(ctx context.Context, h UserProvisionedHook, userID uuid.UUID) {
	defer func() {
		if v := recover(); v != nil {
			d.logger.Error("user provisioned hook panicked",
				zap.String("user_id", userID.String()), zap.Any("panic", v))
		}
	}()
	h(ctx, userID)
}
