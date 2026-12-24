package datastore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/personality"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/ent/userpreference"
)

const auditCategoryOnboarding = "onboarding"

// Onboarding statuses (user_preferences.onboarding_status, ADR 0x057). An empty status means the
// account was never offered onboarding.
const (
	OnboardingPending = "pending"
	OnboardingChosen  = "chosen"
	OnboardingSkipped = "skipped"
)

// OnboardingState is an account's new-account onboarding progress.
type OnboardingState struct {
	// Status is OnboardingPending, OnboardingChosen, OnboardingSkipped, or "" (never offered).
	Status string
	// OptionID is the catalogue option chosen (or being installed).
	OptionID string
	// PersonalityID is the starter that was installed; nil until the install finished.
	PersonalityID *uuid.UUID
	// Abandoned is true for a choice that has waited for its starter longer than any install runs,
	// because its server stopped or could not record the outcome. RestartOnboarding accepts it.
	Abandoned bool
}

// onboardingClaimTimeout is how long a choice may wait for its starter before it counts as
// abandoned. Keep it well above onboarding.DefaultTimeout, so a running install is never one.
const onboardingClaimTimeout = 2 * time.Minute

// MarkOnboardingPending offers onboarding to a just-created account: it sets the status to
// pending if the account has none yet, and reports whether it did. Accounts that already have a
// status (or no preferences row) are left alone.
func (d *Datastore) MarkOnboardingPending(ctx context.Context, userID uuid.UUID) (bool, error) {
	n, err := d.dbClient.UserPreference.Update().
		Where(userpreference.HasUserWith(user.ID(userID)), userpreference.OnboardingStatusIsNil()).
		SetOnboardingStatus(userpreference.OnboardingStatusPending).
		SetOnboardingUpdatedAt(time.Now()).
		Save(ctx)
	if err != nil {
		return false, fmt.Errorf("mark onboarding pending: %w", err)
	}
	return n > 0, nil
}

// GetOnboardingState returns the account's onboarding progress; a zero state when it has no
// preferences row.
func (d *Datastore) GetOnboardingState(ctx context.Context, userID uuid.UUID) (OnboardingState, error) {
	row, err := d.dbClient.UserPreference.Query().
		Where(userpreference.HasUserWith(user.ID(userID))).
		Select(userpreference.FieldOnboardingStatus, userpreference.FieldStarterOptionID, userpreference.FieldStarterPersonalityID, userpreference.FieldOnboardingUpdatedAt).
		Only(ctx)
	if ent.IsNotFound(err) {
		return OnboardingState{}, nil
	}
	if err != nil {
		return OnboardingState{}, fmt.Errorf("get onboarding state: %w", err)
	}
	var st OnboardingState
	if row.OnboardingStatus != nil {
		st.Status = row.OnboardingStatus.String()
	}
	if row.StarterOptionID != nil {
		st.OptionID = *row.StarterOptionID
	}
	st.PersonalityID = row.StarterPersonalityID
	st.Abandoned = st.Status == OnboardingChosen && st.PersonalityID == nil &&
		row.OnboardingUpdatedAt != nil && time.Since(*row.OnboardingUpdatedAt) > onboardingClaimTimeout
	return st, nil
}

// ClaimOnboardingChoice moves a pending account to chosen with the option, and reports whether
// this call did. It is a conditional update, so a double click or a second tab cannot install
// twice. The starter personality is recorded afterwards (RecordOnboardingChoice); if the install
// fails, ReleaseOnboardingChoice puts the account back to pending.
func (d *Datastore) ClaimOnboardingChoice(ctx context.Context, userID uuid.UUID, optionID string) (bool, error) {
	n, err := d.dbClient.UserPreference.Update().
		Where(
			userpreference.HasUserWith(user.ID(userID)),
			userpreference.OnboardingStatusEQ(userpreference.OnboardingStatusPending),
		).
		SetOnboardingStatus(userpreference.OnboardingStatusChosen).
		SetStarterOptionID(optionID).
		ClearStarterPersonalityID().
		SetOnboardingUpdatedAt(time.Now()).
		Save(ctx)
	if err != nil {
		return false, fmt.Errorf("claim onboarding choice: %w", err)
	}
	return n > 0, nil
}

// ReleaseOnboardingChoice undoes a claim whose install failed, so the person can choose again.
// It only touches a claim for this option that has no starter recorded.
func (d *Datastore) ReleaseOnboardingChoice(ctx context.Context, userID uuid.UUID, optionID string) error {
	_, err := d.dbClient.UserPreference.Update().
		Where(
			userpreference.HasUserWith(user.ID(userID)),
			userpreference.OnboardingStatusEQ(userpreference.OnboardingStatusChosen),
			userpreference.StarterOptionIDEQ(optionID),
			userpreference.StarterPersonalityIDIsNil(),
		).
		SetOnboardingStatus(userpreference.OnboardingStatusPending).
		ClearStarterOptionID().
		SetOnboardingUpdatedAt(time.Now()).
		Save(ctx)
	if err != nil {
		return fmt.Errorf("release onboarding choice: %w", err)
	}
	return nil
}

// OnboardingChoiceRecord is the outcome of one account's onboarding choice, for the audit trail.
type OnboardingChoiceRecord struct {
	UserID   uuid.UUID
	OptionID string
	// PersonalityID is the installed starter, or uuid.Nil when the install failed.
	PersonalityID   uuid.UUID
	PersonalityName string
	// Source names where the starter came from ("inline", or an installer kind such as "nexus").
	Source string
	// FallbackReason, when set, is why the option's source was not used.
	FallbackReason string
	// Err, when set, is why nothing was installed.
	Err error
}

// RecordOnboardingChoice stores the installed starter on the account's preferences (the app
// opens the first chat with it) and audits the outcome, success or failure. A failed audit write
// is logged, not returned.
func (d *Datastore) RecordOnboardingChoice(ctx context.Context, rec OnboardingChoiceRecord) error {
	var saveErr error
	if rec.PersonalityID != uuid.Nil {
		_, saveErr = d.dbClient.UserPreference.Update().
			Where(userpreference.HasUserWith(user.ID(rec.UserID))).
			SetStarterPersonalityID(rec.PersonalityID).
			SetOnboardingUpdatedAt(time.Now()).
			Save(ctx)
		if saveErr != nil {
			saveErr = fmt.Errorf("record onboarding choice: %w", saveErr)
		}
	}

	subject := rec.UserID
	meta := map[string]any{"option_id": rec.OptionID, "source": rec.Source}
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
		msg = "onboarding could not install the chosen starter personality"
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

// ErrOnboardingNotPending is returned when skipping an account that is not pending.
var ErrOnboardingNotPending = errors.New("onboarding is not pending for this account")

// SkipOnboarding records that a pending account chose to set things up itself.
func (d *Datastore) SkipOnboarding(ctx context.Context, userID uuid.UUID) error {
	n, err := d.dbClient.UserPreference.Update().
		Where(
			userpreference.HasUserWith(user.ID(userID)),
			userpreference.OnboardingStatusEQ(userpreference.OnboardingStatusPending),
		).
		SetOnboardingStatus(userpreference.OnboardingStatusSkipped).
		SetOnboardingUpdatedAt(time.Now()).
		Save(ctx)
	if err != nil {
		return fmt.Errorf("skip onboarding: %w", err)
	}
	if n == 0 {
		return ErrOnboardingNotPending
	}
	subject := userID
	d.writeAuditLog(ctx, auditEntry{
		Category:      auditCategoryOnboarding,
		Action:        "skipped",
		Message:       "onboarding skipped: the account sets things up itself",
		SubjectUserID: &subject,
	})
	return nil
}

// ErrOnboardingNotRestartable is returned when restarting an account whose onboarding is not
// over yet (pending, or a choice still installing).
var ErrOnboardingNotRestartable = errors.New("onboarding cannot be restarted for this account")

// HasPersonality reports whether the account owns any personality.
func (d *Datastore) HasPersonality(ctx context.Context, userID uuid.UUID) (bool, error) {
	has, err := d.dbClient.Personality.Query().Where(personality.HasUserWith(user.ID(userID))).Exist(ctx)
	if err != nil {
		return false, fmt.Errorf("check personalities: %w", err)
	}
	return has, nil
}

// RestartOnboarding puts the account's onboarding to pending, so it can pick a starter: after
// deleting every personality, or from the personalities page's "add" card. That covers a finished
// onboarding (chosen with its starter recorded, or skipped) and one never offered (an account made
// before the deployment had onboarding, which has never seen the starters). It refuses while
// onboarding is pending or a choice is still installing (chosen, no starter recorded yet): that
// install owns the row until it records or releases it, or is old enough to be abandoned.
func (d *Datastore) RestartOnboarding(ctx context.Context, userID uuid.UUID) error {
	n, err := d.dbClient.UserPreference.Update().
		Where(
			userpreference.HasUserWith(user.ID(userID)),
			userpreference.Or(
				userpreference.OnboardingStatusIsNil(),
				userpreference.OnboardingStatusEQ(userpreference.OnboardingStatusSkipped),
				userpreference.And(
					userpreference.OnboardingStatusEQ(userpreference.OnboardingStatusChosen),
					userpreference.Or(
						userpreference.StarterPersonalityIDNotNil(),
						userpreference.OnboardingUpdatedAtLT(time.Now().Add(-onboardingClaimTimeout)),
					),
				),
			),
		).
		SetOnboardingStatus(userpreference.OnboardingStatusPending).
		ClearStarterOptionID().
		ClearStarterPersonalityID().
		SetOnboardingUpdatedAt(time.Now()).
		Save(ctx)
	if err != nil {
		return fmt.Errorf("restart onboarding: %w", err)
	}
	if n == 0 {
		return ErrOnboardingNotRestartable
	}
	subject := userID
	d.writeAuditLog(ctx, auditEntry{
		Category:      auditCategoryOnboarding,
		Action:        "restarted",
		Message:       "onboarding restarted: the account is choosing a starter again",
		SubjectUserID: &subject,
	})
	return nil
}
