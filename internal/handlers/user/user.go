package user

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/reauth"
	"github.com/theimaginaryfoundation/what-iff/internal/signup"
	"github.com/theimaginaryfoundation/what-iff/internal/signuprequest"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
	"github.com/theimaginaryfoundation/what-iff/internal/userhooks"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"go.uber.org/zap"
)

type userStore interface {
	CreateUser(ctx context.Context, userReq models.UserRegisterRequest) (*models.UserResponse, *models.TokenPair, error)
	GetUserByCredentials(ctx context.Context, loginReq models.UserLoginRequest) (*models.UserResponse, *models.TokenPair, error)
	GetUserByID(ctx context.Context, userID uuid.UUID) (*models.UserResponse, error)
	UpdateUserProfile(ctx context.Context, userID uuid.UUID, updateReq models.UpdateUserRequest) (*models.UserResponse, error)
	SetUserCurrentTimezoneAt(ctx context.Context, userID uuid.UUID, tz string, reportedAt time.Time) (models.CurrentTimezoneReport, error)
	ResumeTimezoneFollowing(ctx context.Context, userID uuid.UUID) error
	UpdateUserPassword(ctx context.Context, userID uuid.UUID, passwordReq models.UpdatePasswordRequest) error
	// StartUserSession issues tokens for a user the request has already authenticated.
	StartUserSession(ctx context.Context, userID uuid.UUID) (*models.TokenPair, error)
	DeleteUser(ctx context.Context, userID uuid.UUID) error
	RefreshUserToken(ctx context.Context, refreshToken string) (*models.TokenPair, error)
	GetUserPreferences(ctx context.Context, userID uuid.UUID) (*models.UserPreferences, error)
	UpdateUserPreferences(ctx context.Context, userID uuid.UUID, prefs models.UserPreferences) (*models.UserPreferences, error)
	GetUsageStats(ctx context.Context, startDate, endDate time.Time, userID uuid.UUID) (*models.UsageStats, error)
	// ListUserFileAttachmentObjectRefs and ReferencedFileAttachmentKeys back the stored-object
	// cleanup after account deletion when the file store cannot list a prefix.
	ListUserFileAttachmentObjectRefs(ctx context.Context, userID uuid.UUID) ([]models.FileAttachment, error)
	storage.AttachmentKeyRefs
}

// Handler handles user-related API requests
type Handler struct {
	store       userStore
	logger      *zap.Logger
	environment string
	// signupPolicy limits which email domains may register (SIGNUP_ALLOWED_DOMAINS). The zero
	// value accepts every address.
	signupPolicy signup.Policy
	// fileStore holds the user's uploads; account deletion removes users/{id}/ and exports/{id}/. Nil
	// (no store configured) skips that cleanup.
	fileStore storage.FileStore
	// imageGenerationProviders lists the image vendors the caller holds a key for,
	// reported with the user's preferences. Nil reports none.
	imageGenerationProviders func(ctx context.Context) []string
	// reauth confirms the account's owner before its email changes, and limits wrong current
	// passwords there and on a password change. Nil refuses every email change and limits nothing.
	reauth *reauth.Limited
	// purgeAccount, when set, is how DeleteUser deletes the account: the same full purge the
	// scheduled deletion runs (internal/accountdeletion), covering tables no cascade reaches.
	purgeAccount func(ctx context.Context, userID uuid.UUID) error
	// immediateDeletionOff refuses DeleteUser: outside test and regression deployments an
	// account is deleted only through the verified flow under /account/deletion.
	immediateDeletionOff bool
	// limits holds the sign-in and registration limits. Nil limits nothing.
	limits *attemptLimits
}

// NewHandler creates a new Handler instance.
func NewHandler(store userStore, logger *zap.Logger, environment string) *Handler {
	return &Handler{
		store:       store,
		logger:      logger,
		environment: strings.ToLower(strings.TrimSpace(environment)),
	}
}

// WithSignupPolicy limits registration to the policy's email domains. Pass the policy given to
// Datastore.SetSignupPolicy, so local registration and external sign-ups follow one rule.
func (h *Handler) WithSignupPolicy(p signup.Policy) *Handler {
	h.signupPolicy = p
	return h
}

// WithImageGenerationProviders sets how the image vendors reported as
// image_generation_providers on the preferences responses are found for a request.
func (h *Handler) WithImageGenerationProviders(providers func(ctx context.Context) []string) *Handler {
	h.imageGenerationProviders = providers
	return h
}

// WithImmediateDeletion makes DeleteUser delete the account through purge (the account-deletion
// purge) when allowed, and refuse it with 403 when not.
func (h *Handler) WithImmediateDeletion(purge func(ctx context.Context, userID uuid.UUID) error, allowed bool) *Handler {
	h.purgeAccount = purge
	h.immediateDeletionOff = !allowed
	return h
}

// WithReauth sets how the account's owner confirms a change of the account's email. Its limit on
// refused confirmations covers password changes too.
func (h *Handler) WithReauth(c *reauth.Limited) *Handler {
	h.reauth = c
	return h
}

// WithFileStore sets the store DeleteUser purges the account's uploaded files from.
func (h *Handler) WithFileStore(fs storage.FileStore) *Handler {
	h.fileStore = fs
	return h
}

// maxAccountBodyBytes bounds the bodies of the routes in this file. Register, login and refresh are
// open to anyone, so theirs is far below the default (handlerutils.MaxJSONBodyBytes): a few short
// fields, or one token.
const maxAccountBodyBytes = 16 << 10

// RegisterRoutes registers all profile-related routes
func (h *Handler) RegisterRoutes(router *mux.Router) {
	router.HandleFunc("/user/profile", h.GetProfile).Methods("GET")
	router.HandleFunc("/user/profile", h.UpdateProfile).Methods("PUT")
	router.HandleFunc("/user/current-timezone", h.SetCurrentTimezone).Methods("PUT")
	router.HandleFunc("/user/current-timezone/resume", h.ResumeTimezoneFollowing).Methods("POST")
	router.HandleFunc("/user/password", h.UpdatePassword).Methods("PUT")
	router.HandleFunc("/user/delete", h.DeleteUser).Methods("DELETE")
	router.HandleFunc("/user/refresh", h.RefreshToken).Methods("POST")
	router.HandleFunc("/user/usage", h.GetUsageStats).Methods("GET")
	router.HandleFunc("/user/preferences", h.GetUserPreferences).Methods("GET")
	router.HandleFunc("/user/preferences", h.UpdateUserPreferences).Methods("PUT")
}

// The lengths ent/schema/user.go allows a username, counted in bytes as it does.
const (
	minUsernameLength = 3
	maxUsernameLength = 50
)

// Register handles user registration
func (h *Handler) Register(w http.ResponseWriter, r *http.Request) {
	// Parse request body
	var req models.UserRegisterRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAccountBodyBytes)).Decode(&req); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request payload", err)
		return
	}

	// Validate required fields
	req.Email = strings.TrimSpace(req.Email)
	if req.Username == "" || req.Email == "" || req.Password == "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Username, email, and password are required", nil)
		return
	}

	if len(req.Username) < minUsernameLength || len(req.Username) > maxUsernameLength {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Username must be 3 to 50 characters", nil)
		return
	}
	if !validEmail(req.Email) {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Enter a valid email address", nil)
		return
	}
	if problem := newPasswordProblem(req.Password); problem != "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, problem, nil)
		return
	}

	// Registration is not gated on terms-of-service acceptance. Acceptance is
	// recorded only when a caller explicitly sets terms_accepted (the datastore
	// stamps terms_accepted_at only then), so a signup that provides none leaves
	// it null rather than recording consent that was never given.

	emailLower := strings.ToLower(req.Email)
	if h.environment == "prod" || h.environment == "production" {
		localPart, _, _ := strings.Cut(emailLower, "@")
		if strings.Contains(localPart, "+") {
			h.logger.Info("registration blocked - plus email aliases are not allowed in production", zap.String("email", req.Email))
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Email aliases with + are not allowed for signup", nil)
			return
		}
	}

	// Sign-up policy (SIGNUP_ALLOWED_DOMAINS). External sign-ups are checked as the account is
	// saved (datastore/signup_policy.go).
	if err := h.signupPolicy.Check(emailLower); err != nil {
		_, domain, _ := strings.Cut(emailLower, "@") // log the domain only, not the address
		h.logger.Info("registration blocked - email domain not allowed", zap.String("domain", domain))
		handlerutils.RespondWithError(w, h.logger, http.StatusForbidden, models.ErrCodeSignupRestricted, "Registration is currently restricted. Contact support if you believe this is an error.", nil)
		return
	}

	if !h.allowRegistration(w, r) {
		return
	}

	// Create user using datastore
	// The address is typed, not confirmed.
	user, tokenPair, err := h.store.CreateUser(signuprequest.With(r.Context(), r, false), req)
	if err != nil {
		var refused *datastore.SignupRefusedError
		if errors.As(err, &refused) {
			handlerutils.RespondWithError(w, h.logger, http.StatusForbidden, refused.Code, refused.Message, nil)
			return
		}
		switch err {
		case datastore.ErrUsernameExists:
			handlerutils.RespondWithError(w, h.logger, http.StatusConflict, handlerutils.CodeNotSet, "Username already taken", nil)
		case datastore.ErrEmailExists:
			handlerutils.RespondWithError(w, h.logger, http.StatusConflict, handlerutils.CodeNotSet, "Email already registered", nil)
		default:
			handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Error creating user", err)
		}
		return
	}

	// Run any post-registration hook the build registered (nil in the
	// open-source build, so registration has no extra side effects).
	if userhooks.OnRegistered != nil {
		userhooks.OnRegistered(r.Context(), user)
	}

	// Create response
	res := models.LoginResponse{
		AccessToken:  tokenPair.AccessToken,
		RefreshToken: tokenPair.RefreshToken,
		User:         *user,
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusCreated, res)
}

// Login handles user login
func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	// Parse request body
	var req models.UserLoginRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAccountBodyBytes)).Decode(&req); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request payload", err)
		return
	}

	notFailed, ok := h.beginSignIn(w, r, req.Username)
	if !ok {
		return
	}

	// Authenticate user using datastore
	user, tokenPair, err := h.store.GetUserByCredentials(r.Context(), req)
	if !errors.Is(err, datastore.ErrInvalidCredentials) {
		notFailed()
	}
	if err != nil {
		if err == datastore.ErrInvalidCredentials {
			handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Invalid credentials", nil)
		} else {
			handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Error during login", err)
		}
		return
	}

	// Create response
	res := models.LoginResponse{
		AccessToken:  tokenPair.AccessToken,
		RefreshToken: tokenPair.RefreshToken,
		User:         *user,
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, res)
}

// GetProfile handles getting the current user's profile
func (h *Handler) GetProfile(w http.ResponseWriter, r *http.Request) {
	// Get user ID from context (set by auth middleware)
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	// Get user profile using datastore
	user, err := h.store.GetUserByID(r.Context(), userID)
	if err != nil {
		if err == datastore.ErrUserNotFound {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "User not found", nil)
		} else {
			handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Error fetching user profile", err)
		}
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, user)
}

// UpdateProfile handles updating the current user's profile
func (h *Handler) UpdateProfile(w http.ResponseWriter, r *http.Request) {
	// Get user ID from context (set by auth middleware)
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	// Parse request body
	var req models.UpdateUserRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAccountBodyBytes)).Decode(&req); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request payload", err)
		return
	}

	if !h.allowEmailChange(w, r, userID, &req) {
		return
	}

	// Update user profile using datastore
	user, err := h.store.UpdateUserProfile(r.Context(), userID, req)
	if err != nil {
		switch err {
		case datastore.ErrUserNotFound:
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "User not found", nil)
		case datastore.ErrEmailExists:
			handlerutils.RespondWithError(w, h.logger, http.StatusConflict, handlerutils.CodeNotSet, "Email already in use", nil)
		case datastore.ErrInvalidTimezone:
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid timezone: must be a valid IANA timezone (e.g. America/New_York)", nil)
		default:
			handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Error updating user profile", err)
		}
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, user)
}

// UpdatePassword handles updating the current user's password
func (h *Handler) UpdatePassword(w http.ResponseWriter, r *http.Request) {
	// Get user ID from context (set by auth middleware)
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	// Parse request body
	var req models.UpdatePasswordRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAccountBodyBytes)).Decode(&req); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request payload", err)
		return
	}

	if problem := newPasswordProblem(req.NewPassword); problem != "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, problem, nil)
		return
	}

	// Update password using datastore, which checks the current one
	update := func() error { return h.store.UpdateUserPassword(r.Context(), userID, req) }
	var err error
	if h.reauth == nil {
		err = update()
	} else {
		err = h.reauth.Attempt(userID, datastore.ErrCurrentPassword, update)
	}
	if err != nil {
		if handlerutils.RespondIfTooManyAttempts(w, h.logger, err) {
			return
		}
		switch err {
		case datastore.ErrUserNotFound:
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "User not found", nil)
		case datastore.ErrExternalPasswordUnsupported:
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Password is managed by your identity provider", nil)
		case datastore.ErrCurrentPassword:
			// 403 and not 401: the session is valid, and clients answer a 401 by refreshing it and
			// sending the same password again, which would count twice towards the limit.
			handlerutils.RespondWithError(w, h.logger, http.StatusForbidden, models.ErrCodeReauthenticationRequired, "Current password is incorrect", nil)
		default:
			handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Error updating password", err)
		}
		return
	}

	res := models.UpdatePasswordResponse{Message: "Password updated successfully"}
	if tokens, err := h.store.StartUserSession(r.Context(), userID); err != nil {
		// The password is changed either way; without new tokens the client signs in again.
		h.logger.Warn("failed to start a session after a password change", zap.String("user_id", userID.String()), zap.Error(err))
	} else {
		res.AccessToken, res.RefreshToken = tokens.AccessToken, tokens.RefreshToken
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, res)
}

// DeleteUser handles deleting a user account
func (h *Handler) DeleteUser(w http.ResponseWriter, r *http.Request) {
	// Get user ID from context (set by auth middleware)
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	// Immediate deletion: no code, no grace period. Served only in test and regression
	// deployments (e2e clean-up); everywhere else an account is deleted through the verified,
	// restorable flow under /account/deletion.
	if h.immediateDeletionOff {
		handlerutils.RespondWithError(w, h.logger, http.StatusForbidden, handlerutils.CodeNotSet,
			"Deleting an account needs a code sent to its email: use Profile & Settings > Delete account", nil)
		return
	}
	if h.purgeAccount != nil {
		if err := h.purgeAccount(r.Context(), userID); err != nil {
			if errors.Is(err, datastore.ErrUserNotFound) {
				handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "User not found", nil)
				return
			}
			handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Error deleting user account", err)
			return
		}
		handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, map[string]string{"message": "User account deleted successfully"})
		return
	}

	// The cascade deletes every attachment row but none of the stored objects. PurgeUserObjects
	// removes users/{id}/ and exports/{id}/ and only falls back to these rows when the store cannot
	// list it. A failed read must not block the account deletion.
	var attachments []models.FileAttachment
	if h.fileStore != nil {
		var err error
		if attachments, err = h.store.ListUserFileAttachmentObjectRefs(r.Context(), userID); err != nil {
			h.logger.Warn("failed to list attachments for account object cleanup",
				zap.String("user_id", userID.String()), zap.Error(err))
		}
	}

	// Delete user using datastore
	err := h.store.DeleteUser(r.Context(), userID)
	if err != nil {
		if err == datastore.ErrUserNotFound {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "User not found", nil)
		} else {
			handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Error deleting user account", err)
		}
		return
	}

	// Best effort: the account is gone either way; anything not removed is left orphaned.
	storage.PurgeUserObjects(context.WithoutCancel(r.Context()), h.logger, h.fileStore, h.store, userID, attachments)

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, map[string]string{"message": "User account deleted successfully"})
}

// GetUserByID gets a user by ID (admin only)
func (h *Handler) GetUserByID(w http.ResponseWriter, r *http.Request) {
	// Extract user ID from request (e.g., from URL path parameter)
	idStr := r.PathValue("id")
	if idStr == "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "User ID is required", nil)
		return
	}

	// Parse the ID
	userID, err := uuid.Parse(idStr)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid user ID", err)
		return
	}

	// Get user using datastore
	user, err := h.store.GetUserByID(r.Context(), userID)
	if err != nil {
		if err == datastore.ErrUserNotFound {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "User not found", nil)
		} else {
			handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Error fetching user", err)
		}
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, user)
}

// RefreshToken handles refreshing an access token using a valid refresh token
func (h *Handler) RefreshToken(w http.ResponseWriter, r *http.Request) {
	// Parse request body
	var req models.RefreshTokenRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAccountBodyBytes)).Decode(&req); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request payload", err)
		return
	}

	// Refresh token using datastore
	tokenPair, err := h.store.RefreshUserToken(r.Context(), req.RefreshToken)
	if err != nil {
		if errors.Is(err, datastore.ErrUserNotFound) || errors.Is(err, datastore.ErrInvalidCredentials) {
			handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Invalid refresh token", nil)
		} else {
			handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Error refreshing token", err)
		}
		return
	}

	// Create response
	res := models.RefreshTokenResponse{
		AccessToken:  tokenPair.AccessToken,
		RefreshToken: tokenPair.RefreshToken,
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, res)
}
