package database

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/model"
	entrole "github.com/theimaginaryfoundation/what-iff/ent/role"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/ent/userpreference"
	"github.com/theimaginaryfoundation/what-iff/internal/auth"
	appmodels "github.com/theimaginaryfoundation/what-iff/internal/models"

	"go.uber.org/zap"
)

// SeedModelCatalog reports whether boot seeds the catalog from
// models.AvailableModels (SeedCatalog) on a real provider backend. It is false:
// on a self-hosted install each account enables its own models on its
// connections, and ConvertSeededModels moves an older install's seeded models
// there (ADR 0x027). The mock and local test backends seed regardless. A build
// that wants a seeded catalog on a real backend, such as a development
// database, replaces it in an init().
//
// It is a function rather than a value because it is consulted after the
// server has loaded its configuration. A package init() runs before that, so a
// replacement that reads configuration sees it only when asked at call time.
var SeedModelCatalog = func() bool { return false }

// EnsureSeedData makes sure critical reference data exists before serving requests.
func EnsureSeedData(ctx context.Context, client *ent.Client, logger *zap.Logger) error {
	// Seed roles first (required for user creation)
	defaultUserRole, defaultAdminRole, err := ensureRoles(ctx, client, logger)
	if err != nil {
		return err
	}

	// Store default role IDs for later use (can be accessed via GetDefaultRole)
	_ = defaultUserRole
	_ = defaultAdminRole

	return nil
}

// RequireCatalogDefault fails fast unless DEFAULT_MODEL_NAME names an active
// catalog model. A deployment that supplies its own keys curates its catalog,
// which must hold its default; where accounts bring their own keys there may be
// no catalog at all, and each account has its own default.
func RequireCatalogDefault(ctx context.Context, client *ent.Client) error {
	defaultModelName := envOrDefault("DEFAULT_MODEL_NAME", appmodels.DefaultModelName)
	if _, err := client.Model.Query().
		Where(
			model.Name(defaultModelName),
			model.Deleted(false),
			model.ConnectionIDIsNil(),
		).
		Only(ctx); err != nil {
		return errors.New("default model not found in the catalog: " + defaultModelName)
	}
	return nil
}

// SeedCatalog seeds the model catalog from models.AvailableModels, as boot did
// before accounts chose their own models. The test backends (mock and local
// LLM) always call it: their end-to-end suites and visual baselines start from
// a fresh database and expect the seeded models. On a real backend it runs only
// where SeedModelCatalog says so.
func SeedCatalog(ctx context.Context, client *ent.Client, logger *zap.Logger) error {
	for _, modelConfig := range appmodels.AvailableModels {
		existing, err := client.Model.Query().Where(model.Name(modelConfig.Name), model.ConnectionIDIsNil()).Only(ctx)
		if err == nil {
			if existing.Deleted {
				logger.Info("Skipping seed for soft-deleted model", zap.String("name", modelConfig.Name))
				continue
			}
			desiredProvider := model.Provider(modelConfig.Provider)
			if existing.Provider != desiredProvider {
				if _, err := client.Model.UpdateOneID(existing.ID).
					SetProvider(desiredProvider).
					Save(ctx); err != nil {
					return err
				}
				logger.Info("Updated model provider from seed catalog",
					zap.String("name", modelConfig.Name),
					zap.String("provider", string(modelConfig.Provider)),
				)
			}
			continue
		}

		if !ent.IsNotFound(err) {
			return err
		}

		// Model doesn't exist - create it
		_, err = client.Model.Create().
			SetName(modelConfig.Name).
			SetDisplayName(modelConfig.DisplayName).
			SetDescription(modelConfig.Description).
			SetProvider(model.Provider(modelConfig.Provider)).
			SetToolSupport(modelConfig.ToolSupport).
			SetVisionSupport(modelConfig.VisionSupport).
			Save(ctx)
		if err != nil {
			return err
		}

		logger.Info("Seeded model", zap.String("name", modelConfig.Name))
	}

	return nil
}

func envOrDefault(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

// ensureRoles creates initial roles (user and admin) if they don't exist
// Returns the default user role and admin role
func ensureRoles(ctx context.Context, client *ent.Client, logger *zap.Logger) (*ent.Role, *ent.Role, error) {
	// Start transaction
	tx, err := client.Tx(ctx)
	if err != nil {
		logger.Error("failed to start transaction for role seeding", zap.Error(err))
		return nil, nil, err
	}

	// Rollback handling
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	// Ensure "user" role exists
	userRole, err := tx.Role.Query().Where(entrole.Name("user")).Only(ctx)
	if ent.IsNotFound(err) {
		// Create user role
		userRole, err = tx.Role.Create().
			SetName("user").
			SetDescription("Default user role with standard permissions").
			Save(ctx)
		if err != nil {
			logger.Error("failed to create user role", zap.Error(err))
			if rerr := tx.Rollback(); rerr != nil {
				logger.Error("failed to rollback transaction", zap.Error(rerr))
			}
			return nil, nil, err
		}
	} else if err != nil {
		logger.Error("failed to query user role", zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			logger.Error("failed to rollback transaction", zap.Error(rerr))
		}
		return nil, nil, err
	}

	// Ensure "admin" role exists
	adminRole, err := tx.Role.Query().Where(entrole.Name("admin")).Only(ctx)
	if ent.IsNotFound(err) {
		// Create admin role
		adminRole, err = tx.Role.Create().
			SetName("admin").
			SetDescription("Administrator role with elevated permissions").
			Save(ctx)
		if err != nil {
			logger.Error("failed to create admin role", zap.Error(err))
			if rerr := tx.Rollback(); rerr != nil {
				logger.Error("failed to rollback transaction", zap.Error(rerr))
			}
			return nil, nil, err
		}
	} else if err != nil {
		logger.Error("failed to query admin role", zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			logger.Error("failed to rollback transaction", zap.Error(rerr))
		}
		return nil, nil, err
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		logger.Error("failed to commit role seeding transaction", zap.Error(err))
		return nil, nil, err
	}

	// Reload roles from committed transaction to get fresh instances
	userRole, err = client.Role.Query().Where(entrole.Name("user")).Only(ctx)
	if err != nil {
		return nil, nil, err
	}

	adminRole, err = client.Role.Query().Where(entrole.Name("admin")).Only(ctx)
	if err != nil {
		return nil, nil, err
	}

	return userRole, adminRole, nil
}

// AdminProvisionResult reports what CreateOrPromoteAdmin did.
type AdminProvisionResult string

const (
	// AdminProvisionNone is the zero value, returned alongside a non-nil error;
	// callers must not treat it as a completed outcome.
	AdminProvisionNone AdminProvisionResult = ""
	// AdminProvisionCreated means a new admin user was created.
	AdminProvisionCreated AdminProvisionResult = "created"
	// AdminProvisionPromoted means an existing user gained the admin role
	// (password reset when requested and not provider-managed).
	AdminProvisionPromoted AdminProvisionResult = "promoted"
	// AdminProvisionAlreadyAdmin means the user already had the admin role and
	// nothing changed.
	AdminProvisionAlreadyAdmin AdminProvisionResult = "already_admin"
)

// CreateOrPromoteAdmin provisions an admin user with explicit
// create/promote/password-reset semantics, resolving the admin role and
// default model itself. Used by cmd/create-superuser (`make local-superuser`),
// which is the ONLY admin-provisioning entry point: the former SUPERADMIN_*
// boot path (ensureSuperAdmin) was removed after a security review flagged
// it, so no environment variable can mint an admin in a running deployment.
// CI test users come from the public register endpoint.
func CreateOrPromoteAdmin(ctx context.Context, client *ent.Client, logger *zap.Logger, email, password string) (AdminProvisionResult, error) {
	adminRole, err := client.Role.Query().Where(entrole.Name("admin")).Only(ctx)
	if err != nil {
		return AdminProvisionNone, fmt.Errorf("admin role not found; run seeding (EnsureSeedData) first: %w", err)
	}
	// The deployment's default model, if it has a catalog; without one the admin,
	// like any account, has no default until it enables a model (ADR 0x027).
	defaultModelName := envOrDefault("DEFAULT_MODEL_NAME", appmodels.DefaultModelName)
	defaultModel, err := client.Model.Query().
		Where(model.Name(defaultModelName), model.Deleted(false), model.ConnectionIDIsNil()).
		Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return AdminProvisionNone, fmt.Errorf("read default model %q: %w", defaultModelName, err)
	}
	return createOrPromoteAdmin(ctx, client, logger, defaultModel, adminRole, email, password)
}

// createOrPromoteAdmin creates the user with the admin role, or promotes an
// existing user (resetting the password unless it is provider-managed). A user
// that already holds the admin role is left untouched.
func createOrPromoteAdmin(ctx context.Context, client *ent.Client, logger *zap.Logger, defaultModel *ent.Model, adminRole *ent.Role, superAdminEmail, superAdminPassword string) (AdminProvisionResult, error) {
	// Start transaction
	tx, err := client.Tx(ctx)
	if err != nil {
		logger.Error("failed to start transaction for admin creation", zap.Error(err))
		return AdminProvisionNone, err
	}

	// Rollback handling
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	// Check if a user with this email already exists
	existingUser, err := tx.User.Query().
		Where(user.EmailEqualFold(superAdminEmail)).
		Only(ctx)

	if err == nil {
		// User exists - check if they have admin role
		existingUserWithRoles, err := tx.User.Query().
			Where(user.ID(existingUser.ID)).
			WithRoles().
			Only(ctx)
		if err != nil {
			logger.Error("failed to load user roles", zap.Error(err))
			if rerr := tx.Rollback(); rerr != nil {
				logger.Error("failed to rollback transaction", zap.Error(rerr))
			}
			return AdminProvisionNone, err
		}

		// Check if user already has admin role
		hasAdminRole := false
		for _, role := range existingUserWithRoles.Edges.Roles {
			if role.Name == "admin" {
				hasAdminRole = true
				break
			}
		}

		if hasAdminRole {
			logger.Debug("Admin user already exists with admin role, skipping")
			if rerr := tx.Rollback(); rerr != nil {
				logger.Error("failed to rollback transaction", zap.Error(rerr))
			}
			return AdminProvisionAlreadyAdmin, nil
		}

		// User exists but doesn't have admin role - add admin role
		logger.Info("Adding admin role to existing user")

		// Update password if provided and add admin role
		var updateBuilder = tx.User.UpdateOneID(existingUser.ID).
			AddRoleIDs(adminRole.ID).
			SetStatus(user.StatusActive)

		// Update password if it's not the external-auth placeholder
		if existingUser.PasswordHash != auth.ExternalAuthPasswordPlaceholder {
			passwordHash, err := auth.HashPassword(superAdminPassword)
			if err != nil {
				logger.Error("failed to hash admin password", zap.Error(err))
				if rerr := tx.Rollback(); rerr != nil {
					logger.Error("failed to rollback transaction", zap.Error(rerr))
				}
				return AdminProvisionNone, err
			}
			// A new password ends the account's existing session.
			updateBuilder = updateBuilder.SetPasswordHash(passwordHash).ClearRefreshTokenID()
		}

		_, err = updateBuilder.Save(ctx)
		if err != nil {
			logger.Error("failed to update user to admin role", zap.Error(err))
			if rerr := tx.Rollback(); rerr != nil {
				logger.Error("failed to rollback transaction", zap.Error(rerr))
			}
			return AdminProvisionNone, err
		}

		// Commit transaction
		if err := tx.Commit(); err != nil {
			logger.Error("failed to commit admin update transaction", zap.Error(err))
			return AdminProvisionNone, err
		}

		logger.Info("Successfully updated user to admin role")

		return AdminProvisionPromoted, nil
	}

	if !ent.IsNotFound(err) {
		// Real error (not "not found")
		logger.Error("failed to query user by email", zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			logger.Error("failed to rollback transaction", zap.Error(rerr))
		}
		return AdminProvisionNone, err
	}

	// User doesn't exist - create new admin user
	logger.Info("Creating new admin user")

	username, err := freeUsername(superAdminEmail, func(name string) (bool, error) {
		return tx.User.Query().Where(user.UsernameEqualFold(name)).Exist(ctx)
	})
	if err != nil {
		logger.Error("failed to choose a username", zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			logger.Error("failed to rollback transaction", zap.Error(rerr))
		}
		return AdminProvisionNone, err
	}

	// Hash the password
	passwordHash, err := auth.HashPassword(superAdminPassword)
	if err != nil {
		logger.Error("failed to hash admin password", zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			logger.Error("failed to rollback transaction", zap.Error(rerr))
		}
		return AdminProvisionNone, err
	}

	// Create admin user
	adminUser, err := tx.User.Create().
		SetUsername(username).
		SetEmail(superAdminEmail).
		SetPasswordHash(passwordHash).
		AddRoleIDs(adminRole.ID).
		SetStatus(user.StatusActive).
		SetFirstName("Admin").
		SetLastName("User").
		Save(ctx)
	if err != nil {
		logger.Error("failed to create admin user", zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			logger.Error("failed to rollback transaction", zap.Error(rerr))
		}
		return AdminProvisionNone, err
	}

	// Create user preferences for admin
	prefsCreate := tx.UserPreference.Create().
		SetUserID(adminUser.ID).
		SetTheme(userpreference.ThemeDark)
	if defaultModel != nil {
		prefsCreate.SetModelID(defaultModel.ID)
	}
	_, err = prefsCreate.Save(ctx)
	if err != nil {
		logger.Error("failed to create admin preferences", zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			logger.Error("failed to rollback transaction", zap.Error(rerr))
		}
		return AdminProvisionNone, err
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		logger.Error("failed to commit admin creation transaction", zap.Error(err))
		return AdminProvisionNone, err
	}

	logger.Info("Successfully created admin user")

	return AdminProvisionCreated, nil
}

// freeUsername makes a username from the part of email before the @, or "admin" when that part is
// too short or too long for one (a username has 3 to 50 characters). A taken name gets the first
// free number after it.
func freeUsername(email string, taken func(string) (bool, error)) (string, error) {
	base, _, _ := strings.Cut(email, "@")
	if len(base) < 3 || len(base) > 40 {
		base = "admin"
	}
	name := base
	for n := 2; ; n++ {
		used, err := taken(name)
		if err != nil {
			return "", fmt.Errorf("check username %q: %w", name, err)
		}
		if !used {
			return name, nil
		}
		name = base + strconv.Itoa(n)
	}
}
