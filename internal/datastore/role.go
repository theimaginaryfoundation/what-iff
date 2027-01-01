package datastore

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/ent"
	entrole "github.com/theimaginaryfoundation/what-iff/ent/role"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/utils"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

var (
	ErrRoleNotFound    = errors.New("role not found")
	ErrRoleNameExists  = errors.New("role name already exists")
	ErrInvalidRoleName = errors.New("invalid role name")
	// ErrBuiltinRole: the change would rename or delete a built-in role, or give another role a
	// built-in name.
	ErrBuiltinRole = errors.New("built-in role names are reserved")
)

// builtinRoleNames are the roles the code finds by name: sign-up gives "user", and the admin
// checks look for the other two.
var builtinRoleNames = []string{"user", "admin", "super_admin"}

// resemblesBuiltinRole reports whether name is a built-in role's name, ignoring case and
// surrounding spaces.
func resemblesBuiltinRole(name string) bool {
	return slices.Contains(builtinRoleNames, strings.ToLower(strings.TrimSpace(name)))
}

// Convert from Ent role to model
func toRoleModel(e *ent.Role) *models.Role {
	if e == nil {
		return nil
	}

	roleModel := models.Role{
		ID:        e.ID,
		Name:      e.Name,
		CreatedAt: e.CreatedAt,
		UpdatedAt: e.UpdatedAt,
	}

	// Convert empty string to nil for optional description
	if e.Description != "" {
		roleModel.Description = &e.Description
	}

	return &roleModel
}

// CreateRole creates a new role in the datastore
func (d *Datastore) CreateRole(ctx context.Context, req models.CreateRoleRequest) (*models.Role, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.Role, error) {
		if req.Name == "" {
			return nil, ErrInvalidRoleName
		}
		// The exact name may be created when it is missing (startup does not create super_admin).
		if resemblesBuiltinRole(req.Name) && !slices.Contains(builtinRoleNames, req.Name) {
			return nil, ErrBuiltinRole
		}

		exists, err := tx.Role.Query().
			Where(entrole.Name(req.Name)).
			Exist(ctx)
		if err != nil {
			d.logger.Error(i18n.T("role.name_check_failed"), zap.Error(err))
			return nil, err
		}

		if exists {
			return nil, ErrRoleNameExists
		}

		create := tx.Role.Create().
			SetName(req.Name)

		if req.Description != nil && *req.Description != "" {
			create.SetDescription(*req.Description)
		}

		entRole, err := create.Save(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("create.failed", "Entity", "role"), zap.Error(err))
			return nil, err
		}

		return toRoleModel(entRole), nil
	})
}

// GetRole retrieves a role by ID
func (d *Datastore) GetRole(ctx context.Context, roleID uuid.UUID) (*models.Role, error) {
	entRole, err := d.dbClient.Role.Query().
		Where(entrole.ID(roleID)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrRoleNotFound
		}
		d.logger.Error(i18n.T1("query.failed", "Entity", "role"), zap.Error(err))
		return nil, err
	}

	return toRoleModel(entRole), nil
}

// ListRoles returns a paginated list of roles
func (d *Datastore) ListRoles(ctx context.Context, pageNum, pageSize int, filters models.RoleFilters) (*models.PaginatedResponse, error) {
	query := d.dbClient.Role.Query()

	if filters.Search != nil && *filters.Search != "" {
		query = query.Where(
			entrole.Or(
				entrole.NameContainsFold(*filters.Search),
				entrole.DescriptionContainsFold(*filters.Search),
			),
		)
	}

	totalCount, err := query.Count(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("count.failed", "Entity", "roles"), zap.Error(err))
		return nil, err
	}

	pagination := utils.NormalizePagination(pageNum, pageSize)
	query = query.
		Offset(pagination.Offset).
		Limit(pagination.PageSize).
		Order(ent.Desc(entrole.FieldCreatedAt))

	entRoles, err := query.All(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("list.failed", "Entity", "roles"), zap.Error(err))
		return nil, err
	}

	roleModels := make([]any, len(entRoles))
	for i, entRole := range entRoles {
		roleModels[i] = toRoleModel(entRole)
	}

	return utils.BuildPaginatedResponse(roleModels, totalCount, pagination), nil
}

// UpdateRole updates an existing role
func (d *Datastore) UpdateRole(ctx context.Context, roleID uuid.UUID, req models.UpdateRoleRequest) (*models.Role, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.Role, error) {
		entRole, err := tx.Role.Query().
			Where(entrole.ID(roleID)).
			Only(ctx)
		if err != nil {
			if ent.IsNotFound(err) {
				return nil, ErrRoleNotFound
			}
			d.logger.Error(i18n.T1("query.failed", "Entity", "role"), zap.Error(err))
			return nil, err
		}

		// Check if name is being updated and if it conflicts
		if req.Name != nil && *req.Name != "" && *req.Name != entRole.Name {
			if slices.Contains(builtinRoleNames, entRole.Name) || resemblesBuiltinRole(*req.Name) {
				return nil, ErrBuiltinRole
			}
			exists, err := tx.Role.Query().
				Where(entrole.Name(*req.Name)).
				Exist(ctx)
			if err != nil {
				d.logger.Error(i18n.T("role.name_check_failed"), zap.Error(err))
				return nil, err
			}

			if exists {
				return nil, ErrRoleNameExists
			}
		}

		update := tx.Role.Update().
			Where(entrole.ID(roleID))

		if req.Name != nil && *req.Name != "" {
			update.SetName(*req.Name)
		}

		if req.Description != nil {
			if *req.Description == "" {
				update.ClearDescription()
			} else {
				update.SetDescription(*req.Description)
			}
		}

		_, err = update.Save(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("update.failed", "Entity", "role"), zap.Error(err))
			return nil, err
		}

		// Reload the role to get updated timestamps
		entRole, err = tx.Role.Query().
			Where(entrole.ID(roleID)).
			Only(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("reload.failed", "Entity", "role"), zap.Error(err))
			return nil, err
		}

		return toRoleModel(entRole), nil
	})
}

// DeleteRole deletes a role by ID. Built-in roles cannot be deleted.
func (d *Datastore) DeleteRole(ctx context.Context, roleID uuid.UUID) error {
	return d.inTx(ctx, func(tx *ent.Tx) error {
		entRole, err := tx.Role.Query().
			Where(entrole.ID(roleID)).
			Only(ctx)
		if err != nil {
			if ent.IsNotFound(err) {
				return ErrRoleNotFound
			}
			d.logger.Error(i18n.T("role.existence_check_failed"), zap.Error(err))
			return err
		}

		if slices.Contains(builtinRoleNames, entRole.Name) {
			return ErrBuiltinRole
		}

		err = tx.Role.DeleteOneID(roleID).Exec(ctx)

		if err != nil {
			d.logger.Error(i18n.T1("delete.failed", "Entity", "role"), zap.Error(err))
			return err
		}

		return nil
	})
}
