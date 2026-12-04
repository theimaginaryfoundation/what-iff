package datastore

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/ent/userpreference"
	"go.uber.org/zap"
)

const auditCategoryOnboarding = "onboarding"

// UserProvisionedHook runs once after a brand-new account is committed, outside the creation
// transaction. It owns its own errors and timeouts: account creation has already succeeded and
// must not fail because of it.
type UserProvisionedHook func(ctx context.Context, userID uuid.UUID)

// OnUserProvisioned registers a hook to run after each new account is committed, on every path
// that creates one (CreateUser, and any external-provider path a build links, which calls
// RunUserProvisionedHooks itself). Unlike userCreatedTxHook it runs after commit, so it may do
// slow or multi-transaction work (installing a starter personality, say) without putting the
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
	hooks := append([]UserProvisionedHook(nil), d.provisionHooks...)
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

// ClaimStarterProvisioning marks the account's one-time onboarding as started and reports
// whether this call claimed it. The mark is a conditional update (only while unset), so two
// concurrent callers cannot both install a starter, and once set it is never cleared: deleting
// the starter personality does not bring it back. False with a nil error means it already ran
// (or the account has no preferences row).
func (d *Datastore) ClaimStarterProvisioning(ctx context.Context, userID uuid.UUID) (bool, error) {
	n, err := d.dbClient.UserPreference.Update().
		Where(
			userpreference.HasUserWith(user.ID(userID)),
			userpreference.StarterProvisionedAtIsNil(),
		).
		SetStarterProvisionedAt(time.Now()).
		Save(ctx)
	if err != nil {
		return false, fmt.Errorf("claim starter provisioning: %w", err)
	}
	return n > 0, nil
}

// StarterProvisioningRecord is the outcome of one account's onboarding, for the audit trail.
type StarterProvisioningRecord struct {
	UserID uuid.UUID
	// PersonalityID is the installed starter, or uuid.Nil when none was installed.
	PersonalityID   uuid.UUID
	PersonalityName string
	// Source names where the starter came from (e.g. "builtin", or a build's own source).
	Source string
	// FallbackReason, when set, is why the build's preferred source was not used.
	FallbackReason string
	// Err, when set, is why no starter was installed at all.
	Err error
}

// RecordStarterPersonality stores the starter personality onboarding installed on the account's
// preferences (the app opens the first chat with it) and audits the outcome. Called once per
// account, after ClaimStarterProvisioning succeeded; a failed audit write is logged, not returned.
func (d *Datastore) RecordStarterPersonality(ctx context.Context, rec StarterProvisioningRecord) error {
	var saveErr error
	if rec.PersonalityID != uuid.Nil {
		_, saveErr = d.dbClient.UserPreference.Update().
			Where(userpreference.HasUserWith(user.ID(rec.UserID))).
			SetStarterPersonalityID(rec.PersonalityID).
			Save(ctx)
		if saveErr != nil {
			saveErr = fmt.Errorf("record starter personality: %w", saveErr)
		}
	}

	subject := rec.UserID
	meta := map[string]any{"source": rec.Source}
	action := "starter_installed"
	msg := fmt.Sprintf("onboarding installed starter personality %q", rec.PersonalityName)
	if rec.PersonalityID != uuid.Nil {
		meta["personality_id"] = rec.PersonalityID.String()
	}
	if rec.FallbackReason != "" {
		meta["fallback_reason"] = rec.FallbackReason
	}
	if rec.Err != nil || rec.PersonalityID == uuid.Nil {
		action = "starter_failed"
		msg = "onboarding installed no starter personality"
		if rec.Err != nil {
			meta["error"] = rec.Err.Error()
		}
	}
	d.writeAuditLog(ctx, auditEntry{
		Category:      auditCategoryOnboarding,
		Action:        action,
		Message:       msg,
		SubjectUserID: &subject,
		Metadata:      meta,
	})
	return saveErr
}
