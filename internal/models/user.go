package models

import (
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

// UserRegisterRequest represents the data needed to register a new user
type UserRegisterRequest struct {
	Username      string `json:"username"`
	Email         string `json:"email"`
	Password      string `json:"password"`
	FirstName     string `json:"first_name,omitempty"`
	LastName      string `json:"last_name,omitempty"`
	TermsAccepted bool   `json:"terms_accepted"`
}

// UserLoginRequest represents the data needed to log in
type UserLoginRequest struct {
	Username string `json:"username"` // Could be username or email
	Password string `json:"password"`
}

// UserResponse represents the user data sent back to the client
type UserResponse struct {
	ID              uuid.UUID `json:"id"`
	Username        string    `json:"username"`
	Email           string    `json:"email"`
	FirstName       string    `json:"first_name,omitempty"`
	LastName        string    `json:"last_name,omitempty"`
	Timezone        string    `json:"timezone,omitempty"`
	CurrentTimezone string    `json:"current_timezone,omitempty"`
	// TimezoneFollowingPausedAt is set while following the user's timezone is paused because their
	// devices kept reporting different zones (ADR 0x054).
	TimezoneFollowingPausedAt *time.Time `json:"timezone_following_paused_at,omitempty"`
	Role                      string     `json:"role"`
	Status                    string     `json:"status"`
	EnableExperimentalModels  bool       `json:"enable_experimental_models"`
	Theme                     string     `json:"theme,omitempty"`
	CreatedAt                 time.Time  `json:"created_at"`
	UpdatedAt                 time.Time  `json:"updated_at"`
	// DeletionScheduledFor is set while the account is scheduled for deletion and locked
	// (internal/accountdeletion). The client shows only the restore screen while it is set.
	DeletionScheduledFor *time.Time `json:"deletion_scheduled_for,omitempty"`
	// HasPassword is false when an identity provider manages the account's sign-in: there is no
	// password here to change or to confirm an email change with.
	HasPassword bool `json:"has_password"`
}

// TokenPair represents a pair of access and refresh tokens
type TokenPair struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
}

// LoginResponse represents the response after successful login
type LoginResponse struct {
	AccessToken  string       `json:"access_token"`
	RefreshToken string       `json:"refresh_token"`
	User         UserResponse `json:"user"`
}

// UpdatePasswordRequest represents the data needed to update a password
type UpdatePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

// UpdatePasswordResponse answers a password change. Changing the password ends the account's
// session, so the response carries the tokens of a new one for the client that made the change.
type UpdatePasswordResponse struct {
	Message string `json:"message"`
	// AccessToken and RefreshToken are empty when the new session could not be started; the client
	// then signs in again when its access token expires.
	AccessToken  string `json:"access_token,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
}

// UpdateUserRequest represents the data needed to update user profile. A name left out (nil) is
// kept, and an empty one is cleared. An empty email or timezone is kept, since neither may be blank.
type UpdateUserRequest struct {
	Email     string  `json:"email,omitempty"`
	FirstName *string `json:"first_name,omitempty"`
	LastName  *string `json:"last_name,omitempty"`
	Timezone  string  `json:"timezone,omitempty"`
	// CurrentPassword confirms a change of Email; other changes do not need it.
	CurrentPassword string `json:"current_password,omitempty"`
}

// RefreshTokenRequest represents a request to refresh an access token
type RefreshTokenRequest struct {
	RefreshToken string `json:"refresh_token"`
}

// RefreshTokenResponse represents the response to a refresh token request
type RefreshTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
}

// AdminUpdateUserRequest represents the data needed to update a user (admin only)
type AdminUpdateUserRequest struct {
	Username  string `json:"username,omitempty"`
	Email     string `json:"email,omitempty"`
	FirstName string `json:"first_name,omitempty"`
	LastName  string `json:"last_name,omitempty"`
	Timezone  string `json:"timezone,omitempty"`
	Role      string `json:"role,omitempty"`
	Status    string `json:"status,omitempty"`
}

// TimezoneChange is one change of a user's browser-reported timezone (ADR 0x054).
type TimezoneChange = modeltypes.TimezoneChange

// CurrentTimezoneReport is the answer to a browser timezone report: the timezone jobs that follow
// the user run in now, and whether following is paused.
type CurrentTimezoneReport struct {
	CurrentTimezone string `json:"current_timezone,omitempty"`
	// FollowingPausedAt is set while following is paused (the report was not applied).
	FollowingPausedAt *time.Time `json:"timezone_following_paused_at,omitempty"`
	// PausedNow is true when this report is the one that paused following.
	PausedNow bool `json:"paused_now,omitempty"`
}
