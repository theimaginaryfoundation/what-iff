package datastore

import (
	"context"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/chat"
	entfileattachment "github.com/theimaginaryfoundation/what-iff/ent/fileattachment"
	"github.com/theimaginaryfoundation/what-iff/ent/personality"
	"github.com/theimaginaryfoundation/what-iff/ent/predicate"
	entritual "github.com/theimaginaryfoundation/what-iff/ent/ritual"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/skills"
	"github.com/theimaginaryfoundation/what-iff/internal/utils"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// Convert from Ent ritual to model
func toRitualModel(e *ent.Ritual) *models.Ritual {
	if e == nil {
		return nil
	}

	license, compatibility := e.License, e.Compatibility
	meta := e.Metadata
	if meta == nil {
		meta = map[string]string{}
	}
	allowedTools := e.AllowedTools
	if allowedTools == nil {
		allowedTools = []string{}
	}
	disableModel, userInvocable := e.DisableModelInvocation, e.UserInvocable
	ritualModel := models.Ritual{
		ID:                     e.ID,
		Slug:                   e.Slug,
		Name:                   e.Name,
		Description:            e.Description,
		Content:                e.Content,
		Hotkeys:                e.Hotkeys,
		License:                &license,
		Compatibility:          &compatibility,
		Metadata:               &meta,
		AllowedTools:           &allowedTools,
		DisableModelInvocation: &disableModel,
		UserInvocable:          &userInvocable,
		CreatedAt:              e.CreatedAt,
		UpdatedAt:              e.UpdatedAt,
	}
	if len(e.Edges.McpServers) > 0 {
		ids := make([]uuid.UUID, len(e.Edges.McpServers))
		for i, server := range e.Edges.McpServers {
			ids[i] = server.ID
		}
		ritualModel.MCPServerIDs = &ids
	}

	if e.Edges.Personality != nil {
		ritualModel.PersonalityID = e.Edges.Personality.ID
	}

	return &ritualModel
}

// CreateRitual persists a new ritual to the datastore
func (d *Datastore) CreateRitual(ctx context.Context, userID uuid.UUID, ritual models.Ritual) (*models.Ritual, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.Ritual, error) {
		if err := d.ensureUserExistsTx(ctx, tx, userID); err != nil {
			return nil, err
		}

		// The slug is the skill's name in the Agent Skills sense; the handler derives it from the
		// display name when the request has none (skills.Normalize), so an empty one here is a bug.
		slug := strings.TrimSpace(ritual.Slug)
		if slug == "" {
			slug = skills.Slugify(ritual.Name)
		}
		taken, err := ritualSlugTaken(ctx, tx.Client(), userID, slug, uuid.Nil)
		if err != nil {
			d.logger.Error(i18n.T1("query.failed", "Entity", "ritual"), zap.Error(err))
			return nil, err
		}
		if taken {
			return nil, ErrRitualSlugTaken
		}

		create := tx.Ritual.Create().
			SetName(ritual.Name).
			SetSlug(slug).
			SetDescription(ritual.Description).
			SetContent(ritual.Content).
			SetHotkeys(ritual.Hotkeys).
			SetLicense(ritual.LicenseText()).
			SetCompatibility(ritual.CompatibilityText()).
			SetMetadata(ritual.MetadataMap()).
			SetAllowedTools(ritual.AllowedToolList()).
			SetDisableModelInvocation(!ritual.IsModelInvocable()).
			SetUserInvocable(ritual.IsUserInvocable()).
			SetOwnerID(userID)
		if ritual.MCPServerIDs != nil && len(*ritual.MCPServerIDs) > 0 {
			if err := d.validateUserOwnsMCPServerIDs(ctx, tx, userID, *ritual.MCPServerIDs); err != nil {
				return nil, err
			}
			create.AddMcpServerIDs((*ritual.MCPServerIDs)...)
		}

		if ritual.PersonalityID != uuid.Nil {
			if err := ensureUserOwnsPersonality(ctx, tx, userID, ritual.PersonalityID); err != nil {
				return nil, err
			}
			create.SetPersonalityID(ritual.PersonalityID)
		}

		entRitual, err := create.Save(ctx)
		if err != nil {
			if isRitualSlugConflict(err) {
				return nil, ErrRitualSlugTaken
			}
			d.logger.Error(i18n.T1("create.failed", "Entity", "ritual"), zap.Error(err))
			return nil, err
		}

		return d.savedRitualTx(ctx, tx, entRitual.ID)
	})
}

// savedRitualTx reads a skill back after a write, with the edges toRitualModel maps.
func (d *Datastore) savedRitualTx(ctx context.Context, tx *ent.Tx, id uuid.UUID) (*models.Ritual, error) {
	entRitual, err := tx.Ritual.Query().
		Where(entritual.ID(id)).
		WithOwner().
		WithPersonality().
		WithMcpServers().
		Only(ctx)
	if err != nil {
		d.logger.Error(i18n.T("ritual.relationships_load_failed"), zap.Error(err))
		return nil, err
	}
	return toRitualModel(entRitual), nil
}

// GetRitual retrieves a ritual from the datastore by ID
func (d *Datastore) GetRitual(ctx context.Context, userID, id uuid.UUID) (*models.Ritual, error) {
	entRitual, err := d.dbClient.Ritual.Query().
		Where(
			entritual.ID(id),
			entritual.HasOwnerWith(
				user.ID(userID),
			),
		).
		WithOwner().
		WithPersonality().
		WithMcpServers().
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			d.logger.Error(i18n.T2("ritual.not_found_or_unauthorized", "RitualID", id.String(), "UserID", userID.String()))
			return nil, ErrRitualNotFound
		}

		d.logger.Error(i18n.T1("query.failed", "Entity", "ritual"), zap.Error(err))
		return nil, err
	}

	return toRitualModel(entRitual), nil
}

// GetRitualsByIDs retrieves multiple rituals by their IDs for a specific user
// This method ensures the user owns all requested rituals for security
func (d *Datastore) GetRitualsByIDs(ctx context.Context, userID uuid.UUID, ritualIDs []uuid.UUID) ([]*models.Ritual, error) {
	if len(ritualIDs) == 0 {
		return []*models.Ritual{}, nil
	}

	// Query rituals with authorization check - only get rituals owned by the user
	entRituals, err := d.dbClient.Ritual.Query().
		Where(
			entritual.IDIn(ritualIDs...),
			entritual.HasOwnerWith(
				user.ID(userID),
			),
		).
		WithOwner().
		WithPersonality().
		WithMcpServers().
		All(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "rituals by IDs"), zap.Error(err))
		return nil, err
	}

	ritualModels := make([]*models.Ritual, len(entRituals))
	for i, entRitual := range entRituals {
		ritualModels[i] = toRitualModel(entRitual)
	}

	// Log if we didn't find all requested rituals (could indicate unauthorized access attempt or missing rituals)
	if len(ritualModels) != len(ritualIDs) {
		d.logger.Warn(i18n.T3("ritual.not_all_found", "UserID", userID.String(), "RequestedCount", len(ritualIDs), "FoundCount", len(ritualModels)))
	}

	return ritualModels, nil
}

// ListRituals returns a paginated list of rituals for a user that match optional filter criteria
func (d *Datastore) ListRituals(ctx context.Context, userID uuid.UUID, pageNum, pageSize int, filters models.RitualFilters) (*models.PaginatedResponse, error) {
	query := applyRitualFilters(d.dbClient.Ritual.Query(), filters).
		Where(entritual.HasOwnerWith(user.ID(userID)))

	if filters.Query != nil && *filters.Query != "" {
		query = query.Where(entritual.Or(entritual.SlugContainsFold(*filters.Query), ritualTextContains(*filters.Query)))
	}
	if filters.Slug != nil && *filters.Slug != "" {
		query = query.Where(entritual.Slug(*filters.Slug))
	}
	if filters.PersonalityID != nil {
		query = query.Where(entritual.HasPersonalityWith(personality.ID(*filters.PersonalityID)))
	}
	if len(filters.PersonalityIDs) > 0 {
		query = query.Where(entritual.HasPersonalityWith(personality.IDIn(filters.PersonalityIDs...)))
	}
	if filters.GlobalOnly != nil && *filters.GlobalOnly {
		query = query.Where(entritual.Not(entritual.HasPersonality()))
	}

	order := models.RitualSortCreatedDesc
	if filters.Sort != nil {
		order = *filters.Sort
	}
	return d.pageRituals(ctx, query, pageNum, pageSize, order)
}

// applyRitualFilters narrows query by the filters that mean the same in every list of skills: name,
// creation date and whether there are hotkeys.
func applyRitualFilters(query *ent.RitualQuery, filters models.RitualFilters) *ent.RitualQuery {
	if filters.Name != nil && *filters.Name != "" {
		query = query.Where(entritual.NameContainsFold(*filters.Name))
	}
	if filters.MinDate != nil {
		query = query.Where(entritual.CreatedAtGTE(*filters.MinDate))
	}
	if filters.MaxDate != nil {
		query = query.Where(entritual.CreatedAtLTE(*filters.MaxDate))
	}
	if filters.HasHotkeys != nil {
		if *filters.HasHotkeys {
			query = query.Where(entritual.HotkeysNEQ(""))
		} else {
			query = query.Where(entritual.HotkeysEQ(""))
		}
	}
	return query
}

// ritualTextContains matches a skill with text in its name, description or instructions.
func ritualTextContains(text string) predicate.Ritual {
	return entritual.Or(
		entritual.NameContainsFold(text),
		entritual.DescriptionContainsFold(text),
		entritual.ContentContainsFold(text),
	)
}

// pageRituals counts what query matches and returns one page of it; an unknown order is newest first.
func (d *Datastore) pageRituals(ctx context.Context, query *ent.RitualQuery, pageNum, pageSize int, order models.RitualSort) (*models.PaginatedResponse, error) {
	totalCount, err := query.Count(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("count.failed", "Entity", "rituals"), zap.Error(err))
		return nil, err
	}

	// The id breaks ties (names are not unique), so paging neither skips nor repeats a skill.
	switch order {
	case models.RitualSortNameAsc:
		query = query.Order(ent.Asc(entritual.FieldName, entritual.FieldID))
	case models.RitualSortUpdatedDesc:
		query = query.Order(ent.Desc(entritual.FieldUpdatedAt, entritual.FieldID))
	default:
		query = query.Order(ent.Desc(entritual.FieldCreatedAt, entritual.FieldID))
	}
	page := utils.NormalizePagination(pageNum, pageSize)
	entRituals, err := query.
		WithOwner().
		WithPersonality().
		WithMcpServers().
		Offset(page.Offset).
		Limit(page.PageSize).
		All(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("list.failed", "Entity", "rituals"), zap.Error(err))
		return nil, err
	}

	ritualModels := make([]any, len(entRituals))
	for i, entRitual := range entRituals {
		ritualModels[i] = toRitualModel(entRitual)
	}
	return &models.PaginatedResponse{
		Results:    ritualModels,
		TotalCount: totalCount,
		Page:       page.Page,
	}, nil
}

// UpdateRitual updates an existing ritual
func (d *Datastore) UpdateRitual(ctx context.Context, userID uuid.UUID, ritual models.Ritual) (*models.Ritual, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.Ritual, error) {
		// Check if ritual exists and belongs to the user; the current row's slug tells whether the
		// bundle files need refiling.
		current, err := tx.Ritual.Query().
			Where(
				entritual.ID(ritual.ID),
				entritual.HasOwnerWith(
					user.ID(userID),
				),
			).
			Only(ctx)
		if err != nil && !ent.IsNotFound(err) {
			d.logger.Error(i18n.T1("query.failed", "Entity", "ritual"), zap.Error(err))
			return nil, err
		}

		if current == nil {
			d.logger.Error(i18n.T2("ritual.not_found_or_unauthorized", "RitualID", ritual.ID.String(), "UserID", userID.String()))
			return nil, ErrRitualNotFound
		}

		if ritual.MCPServerIDs != nil {
			if err := d.validateUserOwnsMCPServerIDs(ctx, tx, userID, *ritual.MCPServerIDs); err != nil {
				return nil, err
			}
		}

		// An empty slug keeps the stored one.
		update := tx.Ritual.UpdateOneID(ritual.ID).
			SetName(ritual.Name).
			SetDescription(ritual.Description).
			SetContent(ritual.Content).
			SetHotkeys(ritual.Hotkeys)
		if slug := strings.TrimSpace(ritual.Slug); slug != "" {
			taken, err := ritualSlugTaken(ctx, tx.Client(), userID, slug, ritual.ID)
			if err != nil {
				d.logger.Error(i18n.T1("query.failed", "Entity", "ritual"), zap.Error(err))
				return nil, err
			}
			if taken {
				return nil, ErrRitualSlugTaken
			}
			update.SetSlug(slug)
		}
		setRitualOptionalFields(update, ritual)

		if ritual.PersonalityID != uuid.Nil {
			if err := ensureUserOwnsPersonality(ctx, tx, userID, ritual.PersonalityID); err != nil {
				return nil, err
			}
			update.SetPersonalityID(ritual.PersonalityID)
		} else {
			update.ClearPersonality()
		}

		entRitual, err := update.Save(ctx)
		if err != nil {
			if isRitualSlugConflict(err) {
				return nil, ErrRitualSlugTaken
			}
			d.logger.Error(i18n.T1("update.failed", "Entity", "ritual"), zap.Error(err))
			return nil, err
		}
		// The bundle's files are filed under skills/<slug>/…; a new slug moves them along (ADR 0x035 §3).
		if newSlug := strings.TrimSpace(ritual.Slug); newSlug != "" && newSlug != current.Slug {
			if err := moveSkillFilesToSlug(ctx, tx, ritual.ID, current.Slug, newSlug); err != nil {
				d.logger.Error("failed to refile a skill's files after its slug changed", zap.Error(err))
				return nil, err
			}
		}

		return d.savedRitualTx(ctx, tx, entRitual.ID)
	})
}

// setRitualOptionalFields writes the fields a request may leave out: nil keeps what is stored.
func setRitualOptionalFields(update *ent.RitualUpdateOne, ritual models.Ritual) {
	if ritual.License != nil {
		update.SetLicense(*ritual.License)
	}
	if ritual.Compatibility != nil {
		update.SetCompatibility(*ritual.Compatibility)
	}
	if ritual.Metadata != nil {
		update.SetMetadata(ritual.MetadataMap())
	}
	if ritual.AllowedTools != nil {
		update.SetAllowedTools(ritual.AllowedToolList())
	}
	if ritual.DisableModelInvocation != nil {
		update.SetDisableModelInvocation(*ritual.DisableModelInvocation)
	}
	if ritual.UserInvocable != nil {
		update.SetUserInvocable(*ritual.UserInvocable)
	}
	if ritual.MCPServerIDs != nil {
		update.ClearMcpServers().AddMcpServerIDs((*ritual.MCPServerIDs)...)
	}
}

// DeleteRitual deletes the user's skill; see DeleteRitualWithFiles, whose bundle rows it drops.
// Callers that can reach the object store should use DeleteRitualWithFiles and release them.
func (d *Datastore) DeleteRitual(ctx context.Context, userID, id uuid.UUID) error {
	_, err := d.DeleteRitualWithFiles(ctx, userID, id)
	return err
}

// DeleteRitualWithFiles deletes the user's skill and returns its bundle file rows, which the
// cascade removes without touching the object store, so the caller can release their objects
// (ADR 0x035 §3). The rows are read inside the delete's transaction with the skill's row locked,
// the lock bundle writes take, so a file uploaded concurrently is either returned or never written.
func (d *Datastore) DeleteRitualWithFiles(ctx context.Context, userID, id uuid.UUID) ([]models.FileAttachment, error) {
	return withSkillFilesTx(ctx, d, userID, id, func(tx *ent.Tx) ([]models.FileAttachment, error) {
		rows, err := tx.FileAttachment.Query().
			Where(entfileattachment.OriginEQ(entfileattachment.OriginSkill), entfileattachment.SkillID(id)).
			WithOwner().
			All(ctx)
		if err != nil {
			return nil, err
		}
		if err := handOverCopiesOf(ctx, tx, userID, entfileattachment.SkillID(id)); err != nil {
			return nil, err
		}
		if err := tx.Ritual.DeleteOneID(id).Exec(ctx); err != nil {
			d.logger.Error(i18n.T1("delete.failed", "Entity", "ritual"), zap.Error(err))
			return nil, err
		}
		files := make([]models.FileAttachment, 0, len(rows))
		for _, row := range rows {
			files = append(files, *toFileAttachmentModel(row))
		}
		return files, nil
	})
}

// GetAvailableRituals returns a paginated list of available rituals for a particular chat that match optional filter criteria
// Rituals are filtered to match the personality of the chat (or no personality if chat has no personality)
func (d *Datastore) GetAvailableRituals(ctx context.Context, userID, chatID uuid.UUID, pageNum, pageSize int, filters models.RitualFilters) (*models.PaginatedResponse, error) {
	dbChat, err := d.dbClient.Chat.Query().
		Where(chat.ID(chatID), chat.HasOwnerWith(user.ID(userID))).
		WithPersonality().
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			d.logger.Error(i18n.T2("ritual.chat_not_found_or_unauthorized", "ChatID", chatID.String(), "UserID", userID.String()))
			return nil, ErrChatNotFound
		}

		d.logger.Error(i18n.T1("query.failed", "Entity", "chat"), zap.Error(err))
		return nil, err
	}

	// This is the user's invocation surface (the /skill picker and hotkeys), so skills marked not
	// user-invocable are left out; the model may still load them (ADR 0x035 §1). The filters' own
	// personality is ignored: the chat decides it.
	query := applyRitualFilters(d.dbClient.Ritual.Query(), filters).
		Where(entritual.HasOwnerWith(user.ID(userID)), entritual.UserInvocable(true))
	inScope := entritual.Not(entritual.HasPersonality())
	if dbChat.Edges.Personality != nil {
		inScope = entritual.Or(entritual.HasPersonalityWith(personality.ID(dbChat.Edges.Personality.ID)), inScope)
	}
	query = query.Where(inScope)
	if filters.Query != nil && *filters.Query != "" {
		query = query.Where(ritualTextContains(*filters.Query))
	}
	return d.pageRituals(ctx, query, pageNum, pageSize, models.RitualSortCreatedDesc)
}

// ritualSlugTaken reports whether one of userID's other rituals (not excludeID) has slug.
func ritualSlugTaken(ctx context.Context, client *ent.Client, userID uuid.UUID, slug string, excludeID uuid.UUID) (bool, error) {
	q := client.Ritual.Query().Where(
		entritual.Slug(slug),
		entritual.HasOwnerWith(user.ID(userID)),
	)
	if excludeID != uuid.Nil {
		q = q.Where(entritual.IDNEQ(excludeID))
	}
	return q.Exist(ctx)
}

// RitualSlugTaken reports whether slug is already used by one of userID's rituals other than
// excludeID (uuid.Nil to check them all). Import uses it to pick a free slug.
func (d *Datastore) RitualSlugTaken(ctx context.Context, userID uuid.UUID, slug string, excludeID uuid.UUID) (bool, error) {
	return ritualSlugTaken(ctx, d.dbClient, userID, slug, excludeID)
}

// GetRitualBySlug returns userID's ritual with the given slug, or ErrRitualNotFound.
func (d *Datastore) GetRitualBySlug(ctx context.Context, userID uuid.UUID, slug string) (*models.Ritual, error) {
	entRitual, err := d.dbClient.Ritual.Query().
		Where(entritual.Slug(slug), entritual.HasOwnerWith(user.ID(userID))).
		WithPersonality().
		WithMcpServers().
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrRitualNotFound
		}
		d.logger.Error(i18n.T1("query.failed", "Entity", "ritual"), zap.Error(err))
		return nil, err
	}
	return toRitualModel(entRitual), nil
}

// ritualSlugIndex is the DB name of the per-owner slug index. Matching it in the driver error
// tells a slug race apart from any other constraint failure (a connector or personality foreign
// key), which must not be reported as "name taken". Postgres names the index; SQLite names the
// columns. If the index is renamed this must follow.
const ritualSlugIndex = "ritual_slug_user_rituals"

func isRitualSlugConflict(err error) bool {
	if !ent.IsConstraintError(err) {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, ritualSlugIndex) || strings.Contains(msg, "rituals.slug")
}
