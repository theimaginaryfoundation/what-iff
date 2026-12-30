package datastore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/agentjob"
	"github.com/theimaginaryfoundation/what-iff/ent/predicate"
	entrole "github.com/theimaginaryfoundation/what-iff/ent/role"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/ent/userpreference"
	"github.com/theimaginaryfoundation/what-iff/internal/auth"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// Common user-related errors
var (
	ErrUserNotFound                = errors.New("user not found")
	ErrInvalidCredentials          = errors.New("invalid credentials")
	ErrUsernameExists              = errors.New("username already taken")
	ErrEmailExists                 = errors.New("email already registered")
	ErrExternalEmailMissing        = errors.New("external account missing email attribute")
	ErrExternalUsernameInvalid     = errors.New("external account missing valid username")
	ErrCurrentPassword             = errors.New("current password is incorrect")
	ErrExternalPasswordUnsupported = errors.New("password is managed by your identity provider")
	ErrInvalidTimezone             = errors.New("invalid IANA timezone identifier")
)

// validateIANATimezone checks that the given string is a valid IANA timezone name
// (e.g. "America/New_York"). It uses the Go standard library's time.LoadLocation,
// which relies on the IANA timezone database, and rejects "Local" (modeltypes.ValidTimezoneName).
func validateIANATimezone(tz string) error {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		return nil
	}
	if !modeltypes.ValidTimezoneName(tz) {
		return ErrInvalidTimezone
	}
	return nil
}

// getDefaultRoleID gets the default "user" role ID
func (d *Datastore) getDefaultRoleID(ctx context.Context, tx *ent.Tx) (uuid.UUID, error) {
	defaultRole, err := tx.Role.Query().
		Where(entrole.Name("user")).
		Only(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	return defaultRole.ID, nil
}

// Convert from Ent entity to model
func toUserModel(u *ent.User) *models.UserResponse {
	e := models.UserResponse{
		ID:                        u.ID,
		Username:                  u.Username,
		Email:                     u.Email,
		FirstName:                 u.FirstName,
		LastName:                  u.LastName,
		Timezone:                  u.Timezone,
		CurrentTimezone:           u.CurrentTimezone,
		TimezoneFollowingPausedAt: u.TimezoneFollowingPausedAt,
		Status:                    string(u.Status),
		EnableExperimentalModels:  u.EnableExperimentalModels,
		CreatedAt:                 u.CreatedAt,
		UpdatedAt:                 u.UpdatedAt,
		DeletionScheduledFor:      u.DeletionScheduledFor,
	}

	// Get primary role from many-to-many relationship
	// Prioritize "admin" role over "user" role if user has multiple roles
	if len(u.Edges.Roles) > 0 {
		// Check for admin role first (highest priority)
		foundAdmin := false
		for _, role := range u.Edges.Roles {
			if role.Name == "admin" || role.Name == "super_admin" {
				e.Role = role.Name
				foundAdmin = true
				break
			}
		}
		// If no admin role found, use the first role
		if !foundAdmin {
			e.Role = u.Edges.Roles[0].Name
		}
	} else {
		// Fallback to "user" if no roles are loaded
		e.Role = "user"
	}

	if u.Edges.Preferences != nil && u.Edges.Preferences.Theme.String() != "" {
		e.Theme = u.Edges.Preferences.Theme.String()
	} else {
		e.Theme = defaultTheme.String()
	}

	return &e
}

// CreateUser creates a new user in the database
func (d *Datastore) CreateUser(ctx context.Context, userReq models.UserRegisterRequest) (*models.UserResponse, *models.TokenPair, error) {
	// Start transaction
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, nil, err
	}

	// Rollback handling
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	// Check if username already exists
	exists, err := tx.User.Query().Where(signsInAs(userReq.Username)).Exist(ctx)
	if err != nil {
		d.logger.Error(i18n.T("user.username_check_failed"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, nil, err
	}

	if exists {
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, nil, ErrUsernameExists
	}

	// Check if email already exists
	exists, err = tx.User.Query().Where(signsInAs(userReq.Email)).Exist(ctx)
	if err != nil {
		d.logger.Error(i18n.T("user.email_check_failed"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, nil, err
	}

	if exists {
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, nil, ErrEmailExists
	}

	// Hash the password
	passwordHash, err := auth.HashPassword(userReq.Password)
	if err != nil {
		d.logger.Error(i18n.T("user.password_hash_failed"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, nil, err
	}

	// Get default role ID
	defaultRoleID, err := d.getDefaultRoleID(ctx, tx)
	if err != nil {
		d.logger.Error(i18n.T("user.default_role_failed"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, nil, err
	}

	// Create the user
	userBuilder := tx.User.Create().
		SetUsername(userReq.Username).
		SetEmail(userReq.Email).
		SetPasswordHash(passwordHash).
		SetFirstName(userReq.FirstName).
		SetLastName(userReq.LastName).
		AddRoleIDs(defaultRoleID)

	// Set terms acceptance timestamp if terms were accepted
	if userReq.TermsAccepted {
		userBuilder = userBuilder.SetTermsAcceptedAt(time.Now())
	}

	u, err := userBuilder.Save(ctx)

	if err != nil {
		d.logger.Error(i18n.T1("create.failed", "Entity", "user"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, nil, err
	}

	// Load user with role for response
	u, err = tx.User.Query().
		Where(user.ID(u.ID)).
		WithRoles().
		Only(ctx)
	if err != nil {
		d.logger.Error(i18n.T("user.load_with_role_failed"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, nil, err
	}

	// No catalog means no default yet: the account gets one when it enables a model.
	defaultModel, err := resolveDefaultModelTx(ctx, tx)
	if ent.IsNotFound(err) {
		defaultModel, err = nil, nil
	}
	if err != nil {
		d.logger.Error(i18n.T1("user.default_model_failed", "Model", getDefaultModelName()), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, nil, err
	}

	// Create user preferences
	prefsCreate := tx.UserPreference.Create().
		SetUserID(u.ID).
		SetTheme(defaultTheme)
	if defaultModel != nil {
		prefsCreate.SetModelID(defaultModel.ID)
	}
	_, err = prefsCreate.Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("create.failed", "Entity", "user preferences"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, nil, err
	}

	// Run any linked per-user creation hook inside the transaction (nil in the
	// open-source build, so account creation has no extra side effects).
	if userCreatedTxHook != nil {
		if err := userCreatedTxHook(ctx, tx, u.ID); err != nil {
			d.logger.Error(i18n.T1("create.failed", "Entity", "user setup"), zap.Error(err))
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, nil, err
		}
	}

	// Generate tokens
	tokenPair, refreshTokenID, err := auth.GenerateTokenPair(u.ID)
	if err != nil {
		d.logger.Error(i18n.T("user.token_generate_failed"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, nil, err
	}

	// Update last login time and refresh token ID
	_, err = tx.User.UpdateOneID(u.ID).
		SetLastLogin(time.Now()).
		SetRefreshTokenID(refreshTokenID).
		SetUpdatedAt(time.Now()).
		Save(ctx)

	if err != nil {
		d.logger.Error(i18n.T("user.last_login_update_failed"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, nil, err
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, nil, err
	}

	// Post-commit provisioning (e.g. the onboarding starter personality); best-effort, never
	// fails the signup.
	d.RunUserProvisionedHooks(ctx, u.ID)

	return toUserModel(u), &models.TokenPair{
		AccessToken:  tokenPair.AccessToken,
		RefreshToken: tokenPair.RefreshToken,
	}, nil
}

func getDefaultModelName() string {
	if value := os.Getenv("DEFAULT_MODEL_NAME"); value != "" {
		return value
	}
	return models.DefaultModelName
}

// signsInAs matches the accounts that name signs in to: those with that username or that email,
// ignoring case. A new username or email must match no other account, in either field.
func signsInAs(name string) predicate.User {
	return user.Or(user.UsernameEqualFold(name), user.EmailEqualFold(name))
}

// userByPassword returns the account that identifier (a username or an email, ignoring case) and
// password belong to, or ErrInvalidCredentials.
//
// signsInAs keeps new accounts apart, but the database does not: accounts from before that check, or
// two registrations at the same moment, may still share a name. The password decides between them, so
// no account's name can keep another from signing in. Exact spellings are tried first, for accounts
// that share a password.
func (d *Datastore) userByPassword(ctx context.Context, identifier, password string) (*ent.User, error) {
	email := strings.TrimSpace(identifier)
	matches, err := d.dbClient.User.Query().
		Where(user.Or(user.UsernameEqualFold(identifier), user.EmailEqualFold(email))).
		Order(ent.Asc(user.FieldCreatedAt)).
		WithPreferences().
		WithRoles().
		All(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "user"), zap.Error(err))
		return nil, err
	}

	exact := func(u *ent.User) bool { return u.Username == identifier || u.Email == email }
	sort.SliceStable(matches, func(i, j int) bool { return exact(matches[i]) && !exact(matches[j]) })
	checked := false
	for _, u := range matches {
		if u.PasswordHash == auth.ExternalAuthPasswordPlaceholder {
			continue
		}
		checked = true
		if auth.CheckPassword(password, u.PasswordHash) {
			return u, nil
		}
	}
	if !checked {
		auth.SpendPasswordCheck(password)
	}
	return nil, ErrInvalidCredentials
}

// GetUserByCredentials gets a user by username/email and password
func (d *Datastore) GetUserByCredentials(ctx context.Context, credentials models.UserLoginRequest) (*models.UserResponse, *models.TokenPair, error) {
	u, err := d.userByPassword(ctx, credentials.Username, credentials.Password)
	if err != nil {
		return nil, nil, err
	}

	now := time.Now()
	tokens, err := d.newSession(ctx, u, func(update *ent.UserUpdate) { update.SetLastLogin(now).SetUpdatedAt(now) })
	if err != nil {
		return nil, nil, err
	}
	return toUserModel(u), tokens, nil
}

// newSession issues a token pair for u and stores its refresh token id, which replaces the
// account's earlier one. touch sets what else the update records.
//
// The pair is returned only when it was stored, and it is stored only while u still has the
// password it was read with, so a request that overlaps a password change cannot start a session
// the change should have ended. still is what else has to hold for the account by then.
func (d *Datastore) newSession(ctx context.Context, u *ent.User, touch func(*ent.UserUpdate), still ...predicate.User) (*models.TokenPair, error) {
	pair, refreshTokenID, err := auth.GenerateTokenPair(u.ID)
	if err != nil {
		d.logger.Error(i18n.T("user.token_generate_failed"), zap.Error(err))
		return nil, err
	}
	update := d.dbClient.User.Update().
		Where(user.ID(u.ID), user.PasswordHash(u.PasswordHash)).
		Where(still...).
		SetRefreshTokenID(refreshTokenID)
	touch(update)
	stored, err := update.Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T("user.refresh_token_update_failed"), zap.Error(err))
		return nil, err
	}
	if stored == 0 {
		return nil, ErrInvalidCredentials
	}
	return &models.TokenPair{AccessToken: pair.AccessToken, RefreshToken: pair.RefreshToken}, nil
}

// GetUserByID gets a user by ID
func (d *Datastore) GetUserByID(ctx context.Context, userID uuid.UUID) (*models.UserResponse, error) {
	u, err := d.dbClient.User.Query().
		Where(user.ID(userID)).
		WithPreferences().
		WithRoles().
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrUserNotFound
		}
		d.logger.Error(i18n.T("user.get_failed"), zap.Error(err))
		return nil, err
	}

	return toUserModel(u), nil
}

// SetUserCurrentTimezone records the IANA timezone the user's browser reports (ADR 0x054). It
// writes only when the zone changes. Each change is kept for a day; when the day's changes look
// like devices disagreeing rather than travel (modeltypes.TimezoneFlapping) and the user has a job
// that follows their timezone, following is paused instead: current_timezone is cleared, so those
// jobs go back to their own timezone, and reports are ignored until ResumeTimezoneFollowing.
//
// The read, the following-job check and the write run in one transaction, and the write is also
// conditional on the zone and pause state read, so two devices reporting at once cannot both
// apply: the one that loses is dropped, and its device reports again on its next visibility change.
func (d *Datastore) SetUserCurrentTimezone(ctx context.Context, userID uuid.UUID, tz string) (models.CurrentTimezoneReport, error) {
	return d.SetUserCurrentTimezoneAt(ctx, userID, tz, time.Time{})
}

// SetUserCurrentTimezoneAt is SetUserCurrentTimezone for a report the browser made at reportedAt
// (zero means now; a time in the future is taken as now). Reports are applied in the order they
// were made, not the order they arrive: one made before the last report applied is ignored, so a
// slow request cannot undo a newer report from another device or from the same tab. The answer then
// carries the zone the API has, which tells the browser to report again on its next visibility
// change. Devices' clocks can disagree, so across devices this is "newest by its own clock wins".
func (d *Datastore) SetUserCurrentTimezoneAt(ctx context.Context, userID uuid.UUID, tz string, reportedAt time.Time) (models.CurrentTimezoneReport, error) {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		return models.CurrentTimezoneReport{}, ErrInvalidTimezone
	}
	if err := validateIANATimezone(tz); err != nil {
		return models.CurrentTimezoneReport{}, err
	}

	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return models.CurrentTimezoneReport{}, err
	}
	report, err := setUserCurrentTimezoneTx(ctx, tx, userID, tz, reportedAt, time.Now().UTC())
	if err != nil {
		_ = tx.Rollback()
		if !errors.Is(err, ErrUserNotFound) {
			d.logger.Error(i18n.T1("update.failed", "Entity", "user current timezone"), zap.Error(err))
		}
		return models.CurrentTimezoneReport{}, err
	}
	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return models.CurrentTimezoneReport{}, err
	}
	return report, nil
}

func setUserCurrentTimezoneTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, tz string, reportedAt, now time.Time) (models.CurrentTimezoneReport, error) {
	at := reportedAt.UTC()
	if at.IsZero() || at.After(now) {
		at = now
	}
	u, err := tx.User.Get(ctx, userID)
	if ent.IsNotFound(err) {
		return models.CurrentTimezoneReport{}, ErrUserNotFound
	}
	if err != nil {
		return models.CurrentTimezoneReport{}, err
	}
	report := models.CurrentTimezoneReport{CurrentTimezone: u.CurrentTimezone, FollowingPausedAt: u.TimezoneFollowingPausedAt}
	if u.TimezoneFollowingPausedAt != nil {
		return report, nil
	}
	// A report made before the one applied last arrived late (a slow request, or another device
	// reported since): it must not undo the newer one.
	if u.CurrentTimezoneReportedAt != nil && at.Before(*u.CurrentTimezoneReportedAt) {
		return report, nil
	}
	newer := user.Or(user.CurrentTimezoneReportedAtIsNil(), user.CurrentTimezoneReportedAtLTE(at))
	if u.CurrentTimezone == tz {
		// Same zone: only note that this is now the newest report, so an older one still in flight
		// can't replace it.
		if _, err := tx.User.Update().
			Where(user.ID(userID), user.TimezoneFollowingPausedAtIsNil(), user.CurrentTimezoneEQ(tz), newer).
			SetCurrentTimezoneReportedAt(at).
			Save(ctx); err != nil {
			return report, err
		}
		return report, nil
	}

	changes := modeltypes.RecentTimezoneChanges(u.CurrentTimezoneChanges, now)
	if u.CurrentTimezone != "" {
		// A first report is not a change of zone.
		changes = append(changes, models.TimezoneChange{Timezone: tz, At: now})
	}
	pause := false
	if modeltypes.TimezoneFlapping(changes, now) {
		if pause, err = tx.AgentJob.Query().
			Where(agentjob.HasOwnerWith(user.ID(userID)), agentjob.FollowUserTimezone(true)).
			Exist(ctx); err != nil {
			return report, err
		}
	}

	update := tx.User.Update().
		Where(user.ID(userID), user.TimezoneFollowingPausedAtIsNil(), newer).
		SetCurrentTimezoneChanges(changes).
		SetCurrentTimezoneReportedAt(at)
	if u.CurrentTimezone == "" {
		update.Where(user.Or(user.CurrentTimezoneIsNil(), user.CurrentTimezoneEQ("")))
	} else {
		update.Where(user.CurrentTimezoneEQ(u.CurrentTimezone))
	}
	if pause {
		update.ClearCurrentTimezone().SetTimezoneFollowingPausedAt(now)
	} else {
		update.SetCurrentTimezone(tz)
	}
	affected, err := update.Save(ctx)
	if err != nil || affected == 0 {
		return report, err
	}
	if pause {
		return models.CurrentTimezoneReport{FollowingPausedAt: &now, PausedNow: true}, nil
	}
	return models.CurrentTimezoneReport{CurrentTimezone: tz}, nil
}

// ResumeTimezoneFollowing ends a pause of following the user's timezone and forgets the recent
// changes; the browser's next report sets the timezone again. It does nothing when following is
// not paused, so a resume cannot wipe the history of changes that are still being counted.
func (d *Datastore) ResumeTimezoneFollowing(ctx context.Context, userID uuid.UUID) error {
	affected, err := d.dbClient.User.Update().
		Where(user.ID(userID), user.TimezoneFollowingPausedAtNotNil()).
		ClearTimezoneFollowingPausedAt().
		ClearCurrentTimezoneChanges().
		Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", "user timezone following"), zap.Error(err))
		return err
	}
	if affected == 0 {
		exists, err := d.dbClient.User.Query().Where(user.ID(userID)).Exist(ctx)
		if err != nil {
			return err
		}
		if !exists {
			return ErrUserNotFound
		}
	}
	return nil
}

// UpdateUserProfile updates a user's profile
func (d *Datastore) UpdateUserProfile(ctx context.Context, userID uuid.UUID, profile models.UpdateUserRequest) (*models.UserResponse, error) {
	// Build update query
	update := d.dbClient.User.UpdateOneID(userID)
	update.SetUpdatedAt(time.Now())

	// Add fields to update if they're provided
	if profile.Email != "" {
		// An address that stays as it is is not checked: settings send it with every save, and an older
		// account may have it in another case.
		unchanged, err := d.dbClient.User.Query().Where(user.ID(userID), user.Email(profile.Email)).Exist(ctx)
		if err != nil {
			d.logger.Error(i18n.T("user.email_check_failed"), zap.Error(err))
			return nil, err
		}
		if unchanged {
			profile.Email = ""
		}
	}
	if profile.Email != "" {
		// Check if email already exists for another user
		exists, err := d.dbClient.User.Query().
			Where(
				signsInAs(profile.Email),
				user.IDNEQ(userID),
			).
			Exist(ctx)

		if err != nil {
			d.logger.Error(i18n.T("user.email_check_failed"), zap.Error(err))
			return nil, err
		}

		if exists {
			return nil, ErrEmailExists
		}

		update.SetEmail(profile.Email)
	}

	if profile.FirstName != nil {
		update.SetFirstName(*profile.FirstName)
	}

	if profile.LastName != nil {
		update.SetLastName(*profile.LastName)
	}

	if profile.Timezone != "" {
		tz := strings.TrimSpace(profile.Timezone)
		if tz == "" {
			// Treat whitespace-only as a no-op.
		} else if err := validateIANATimezone(tz); err != nil {
			return nil, err
		} else {
			update.SetTimezone(tz)
		}
	}

	// Save the updates
	u, err := update.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrUserNotFound
		}
		d.logger.Error(i18n.T1("update.failed", "Entity", "user"), zap.Error(err))
		return nil, err
	}

	prefs, err := d.dbClient.UserPreference.Query().
		Where(userpreference.HasUserWith(user.ID(userID))).
		Only(ctx)
	if err != nil {
		d.logger.Error(i18n.T("user.prefs_get_failed"), zap.Error(err))
		return nil, err
	}

	u.Edges.Preferences = prefs

	return toUserModel(u), nil
}

// UpdateUserPassword updates a user's password and ends the account's session: the stored refresh
// token id is cleared in the same update, so no earlier refresh token works afterwards. Access
// tokens already issued stay valid until they expire (auth.AccessTokenExpiration). The caller
// starts a new session for whoever changed the password (StartUserSession).
func (d *Datastore) UpdateUserPassword(ctx context.Context, userID uuid.UUID, passwordReq models.UpdatePasswordRequest) error {
	// Get user from database
	u, err := d.dbClient.User.Get(ctx, userID)
	if err != nil {
		if ent.IsNotFound(err) {
			return ErrUserNotFound
		}
		d.logger.Error(i18n.T("user.get_failed"), zap.Error(err))
		return err
	}

	// Provider-managed accounts do not have local passwords; surface a clear error.
	if u.PasswordHash == auth.ExternalAuthPasswordPlaceholder {
		return ErrExternalPasswordUnsupported
	}

	// Verify current password
	if !auth.CheckPassword(passwordReq.CurrentPassword, u.PasswordHash) {
		return ErrCurrentPassword
	}

	// Hash the new password
	passwordHash, err := auth.HashPassword(passwordReq.NewPassword)
	if err != nil {
		d.logger.Error(i18n.T("user.password_hash_failed"), zap.Error(err))
		return err
	}

	// Update the password
	_, err = d.dbClient.User.UpdateOne(u).
		SetPasswordHash(passwordHash).
		ClearRefreshTokenID().
		SetUpdatedAt(time.Now()).
		Save(ctx)

	if err != nil {
		d.logger.Error(i18n.T("user.password_update_failed"), zap.Error(err))
		return err
	}

	return nil
}

// StartUserSession issues a token pair for a user the caller has already authenticated.
func (d *Datastore) StartUserSession(ctx context.Context, userID uuid.UUID) (*models.TokenPair, error) {
	u, err := d.dbClient.User.Get(ctx, userID)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrUserNotFound
		}
		d.logger.Error(i18n.T("user.get_failed"), zap.Error(err))
		return nil, err
	}
	return d.newSession(ctx, u, func(*ent.UserUpdate) {})
}

// DeleteUser deletes a user by ID
func (d *Datastore) DeleteUser(ctx context.Context, userID uuid.UUID) error {
	err := d.dbClient.User.DeleteOneID(userID).Exec(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return ErrUserNotFound
		}
		d.logger.Error(i18n.T1("delete.failed", "Entity", "user"), zap.Error(err))
		return err
	}

	return nil
}

// CheckUserPassword reports whether password is the account's current password.
// An account whose password is managed by an identity provider has no local
// password, so nothing matches it.
func (d *Datastore) CheckUserPassword(ctx context.Context, userID uuid.UUID, password string) (bool, error) {
	u, err := d.dbClient.User.Get(ctx, userID)
	if err != nil {
		if ent.IsNotFound(err) {
			return false, ErrUserNotFound
		}
		return false, err
	}
	if u.PasswordHash == auth.ExternalAuthPasswordPlaceholder {
		return false, nil
	}
	return auth.CheckPassword(password, u.PasswordHash), nil
}

// RefreshUserToken trades a refresh token for a new pair. A token that cannot be used (malformed,
// expired, already used, replaced by a later sign-in, or for an account an identity provider
// manages) is ErrInvalidCredentials; its account being gone is ErrUserNotFound. A client signs out
// on those two and on nothing else.
func (d *Datastore) RefreshUserToken(ctx context.Context, refreshToken string) (*models.TokenPair, error) {
	// Validate refresh token
	claims, err := auth.ValidateRefreshToken(refreshToken)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidCredentials, err)
	}

	// Get user and verify refresh token ID
	u, err := d.dbClient.User.Get(ctx, claims.UserID)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrUserNotFound
		}
		d.logger.Error(i18n.T("user.get_failed"), zap.Error(err))
		return nil, err
	}

	// Verify the refresh token ID matches
	if u.RefreshTokenID == "" || u.RefreshTokenID != claims.TokenID {
		return nil, ErrInvalidCredentials
	}
	// These tokens belong to local sign-in. An account that has since moved to an identity provider
	// signs in there, so a session from before the move ends here.
	if u.PasswordHash == auth.ExternalAuthPasswordPlaceholder {
		return nil, ErrInvalidCredentials
	}

	// A refresh token works once: of two requests that send the same one, the second finds it replaced.
	return d.newSession(ctx, u, func(update *ent.UserUpdate) { update.SetLastSeen(time.Now()) }, user.RefreshTokenID(claims.TokenID))
}

// getOrCreateExternalUser, when non-nil, provisions or links a user from an
// upstream identity provider's claims (Just-In-Time provisioning). It is nil in
// the open-source build — which has no external-identity integration and no
// cognito_sub field — so GetOrCreateExternalUser reports that external auth is
// not configured. A linked implementation sets it in an init() (see the overlay).
var getOrCreateExternalUser func(ctx context.Context, d *Datastore, cognitoSub, cognitoUsername, cognitoEmail, cognitoFirstName, cognitoLastName string) (*ent.User, error)

// ErrExternalAuthNotConfigured is returned when external-identity provisioning is
// requested in a build without an external-auth implementation linked.
var ErrExternalAuthNotConfigured = errors.New("external authentication is not configured")

// GetOrCreateExternalUser retrieves or creates a user by an upstream provider's
// subject claim, delegating to the linked external-auth implementation. The
// open-source build has none, so it returns ErrExternalAuthNotConfigured; the
// caller (AuthMiddleware) only reaches this path when an external authenticator
// is installed, which the same build does not provide.
//
// A new account is checked against the sign-up policy as the implementation saves it, so the
// implementation has nothing to call; it only passes the error on (signup_policy.go).
func (d *Datastore) GetOrCreateExternalUser(ctx context.Context, cognitoSub string, cognitoUsername string, cognitoEmail string, cognitoFirstName string, cognitoLastName string) (*ent.User, error) {
	if getOrCreateExternalUser == nil {
		return nil, ErrExternalAuthNotConfigured
	}
	return getOrCreateExternalUser(withSignupPolicyCheck(ctx), d, cognitoSub, cognitoUsername, cognitoEmail, cognitoFirstName, cognitoLastName)
}
