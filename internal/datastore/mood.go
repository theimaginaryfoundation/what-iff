package datastore

import (
	"context"
	"encoding/base64"
	"errors"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/ent"
	entfileattachment "github.com/theimaginaryfoundation/what-iff/ent/fileattachment"
	entmood "github.com/theimaginaryfoundation/what-iff/ent/mood"
	entpersonality "github.com/theimaginaryfoundation/what-iff/ent/personality"
	entritual "github.com/theimaginaryfoundation/what-iff/ent/ritual"
	entuser "github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

func toMoodModel(e *ent.Mood) *models.Mood {
	if e == nil {
		return nil
	}

	m := models.Mood{
		ID:               e.ID,
		Name:             e.Name,
		Description:      e.Description,
		PromptSnippet:    e.PromptSnippet,
		RecommendedModel: e.RecommendedModel,
		CreatedAt:        e.CreatedAt,
		UpdatedAt:        e.UpdatedAt,
	}

	if len(e.ThumbnailData) > 0 {
		m.ThumbnailData = base64.StdEncoding.EncodeToString(e.ThumbnailData)
	}

	for _, img := range e.Edges.Images {
		m.ImageIDs = append(m.ImageIDs, img.ID)
	}
	for _, r := range e.Edges.Rituals {
		m.RitualIDs = append(m.RitualIDs, r.ID)
	}
	for _, p := range e.Edges.Personalities {
		m.PersonalityIDs = append(m.PersonalityIDs, p.ID)
	}
	m.TurnSettingValues = turnSettingsFromEnt(e.ReasoningEffort, e.AgentLoop)

	return &m
}

// CreateMood persists a new mood for a user.
func (d *Datastore) CreateMood(ctx context.Context, userID uuid.UUID, req models.CreateMoodRequest) (*models.Mood, error) {
	return d.createMood(ctx, userID, req, nil)
}

// CreateAgentMood atomically saves an approved create_mode: the mode, its model and loop, and its
// attachment to the personality. Unlike manual CreateMood it requires an explicit loop; model is
// the model the person approved, "" for Auto (the thread's model).
func (d *Datastore) CreateAgentMood(ctx context.Context, userID, personalityID uuid.UUID, model string, req models.CreateMoodRequest) (*models.Mood, error) {
	if req.AgentLoop == nil {
		return nil, ErrInvalidRequestBody
	}
	if err := checkAgentModeSkillLimit(req.RitualIDs); err != nil {
		return nil, err
	}
	return d.createMood(ctx, userID, req, &agentMoodCreation{model: model, personalityID: personalityID})
}

// agentMoodCreation is non-nil only for agent-authorized creation. A single typed
// option prevents a manual caller from accidentally supplying agent-only settings.
type agentMoodCreation struct {
	model         string
	personalityID uuid.UUID
}

// createMood shares ownership checks and persistence. Manual creation passes nil
// and retains schema defaults. Agent creation requires a trusted model and loop,
// checks the skill limit and connector policy, and attaches only to an owned personality.
func (d *Datastore) createMood(ctx context.Context, userID uuid.UUID, req models.CreateMoodRequest, agent *agentMoodCreation) (*models.Mood, error) {
	// Preserve the existing manual API errors; classify unexpected agent storage failures.
	storageError := func(phase AgentConfigurationStoragePhase, err error) error {
		if agent != nil {
			return agentConfigurationStorageError(phase, err)
		}
		return err
	}
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, storageError(AgentConfigurationPhaseBegin, err)
	}
	defer d.rollbackAgentConfiguration(tx)

	if err := ensureUserOwnsImages(ctx, tx, userID, req.ImageIDs); err != nil {
		return nil, err
	}
	if agent == nil {
		if err := ensureUserOwnsRituals(ctx, tx, userID, req.RitualIDs); err != nil {
			return nil, err
		}
	} else if err := checkAgentMoodLinksTx(ctx, tx, userID, req, agent); err != nil {
		return nil, err
	}

	created, err := newMoodCreate(tx, userID, req, agent).Save(ctx)
	if err != nil {
		return nil, storageError(AgentConfigurationPhaseWrite, err)
	}
	result, err := tx.Mood.Query().
		Where(entmood.ID(created.ID)).
		WithPersonalities().
		WithImages().
		WithRituals().
		Only(ctx)
	if err != nil {
		return nil, storageError(AgentConfigurationPhaseReadback, err)
	}

	if err := tx.Commit(); err != nil {
		return nil, storageError(AgentConfigurationPhaseCommit, err)
	}
	return toMoodModel(result), nil
}

// checkAgentMoodLinksTx checks what an agent's mode links to: its skills, connectors included since
// the person approved the mode with them, and the personality it is attached to.
func checkAgentMoodLinksTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, req models.CreateMoodRequest, agent *agentMoodCreation) error {
	if err := checkAgentModeSkills(ctx, tx, userID, req.RitualIDs, nil, true); err != nil {
		return err
	}
	if agent.personalityID == uuid.Nil {
		return nil
	}
	err := ensureUserOwnsPersonality(ctx, tx, userID, agent.personalityID)
	if err != nil && !errors.Is(err, ErrPersonalityNotFound) {
		return agentConfigurationStorageError(AgentConfigurationPhaseLookup, err)
	}
	return err
}

// newMoodCreate sets every column and link a new mood starts with. An agent's mode takes only the
// model the person approved, never the request's; empty means Auto and keeps the schema's default.
func newMoodCreate(tx *ent.Tx, userID uuid.UUID, req models.CreateMoodRequest, agent *agentMoodCreation) *ent.MoodCreate {
	create := tx.Mood.Create().
		SetName(req.Name).
		SetDescription(req.Description).
		SetPromptSnippet(req.PromptSnippet).
		SetOwnerID(userID).
		SetNillableReasoningEffort(entEffort[entmood.ReasoningEffort](req.ReasoningEffort)).
		SetNillableAgentLoop(entLoop[entmood.AgentLoop](req.AgentLoop)).
		AddImageIDs(req.ImageIDs...).
		AddRitualIDs(req.RitualIDs...)

	model := req.RecommendedModel
	if agent != nil {
		model = agent.model
		if agent.personalityID != uuid.Nil {
			create.AddPersonalityIDs(agent.personalityID)
		}
	}
	if model != "" {
		create.SetRecommendedModel(model)
	}
	return create
}

// GetMood returns a mood by ID, verifying ownership.
func (d *Datastore) GetMood(ctx context.Context, userID, id uuid.UUID) (*models.Mood, error) {
	e, err := d.dbClient.Mood.Query().
		Where(entmood.ID(id), entmood.HasOwnerWith(entuser.ID(userID))).
		WithImages().
		WithRituals().
		WithPersonalities(func(q *ent.PersonalityQuery) { q.Select(entpersonality.FieldID) }).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrMoodNotFound
		}
		return nil, err
	}
	return toMoodModel(e), nil
}

// ListMoods returns a paginated list of moods owned by a user.
func (d *Datastore) ListMoods(ctx context.Context, userID uuid.UUID, pageNum, pageSize int, filters models.MoodFilters) (*models.PaginatedResponse, error) {
	query := d.dbClient.Mood.Query().
		Where(entmood.HasOwnerWith(entuser.ID(userID))).
		WithImages(func(q *ent.FileAttachmentQuery) { q.Select(entfileattachment.FieldID) }).
		WithRituals(func(q *ent.RitualQuery) { q.Select(entritual.FieldID) }).
		WithPersonalities(func(q *ent.PersonalityQuery) { q.Select(entpersonality.FieldID) })

	if filters.Name != nil && *filters.Name != "" {
		query = query.Where(entmood.NameContainsFold(*filters.Name))
	}
	if filters.MinDate != nil {
		query = query.Where(entmood.CreatedAtGTE(*filters.MinDate))
	}
	if filters.MaxDate != nil {
		query = query.Where(entmood.CreatedAtLTE(*filters.MaxDate))
	}

	total, err := query.Count(ctx)
	if err != nil {
		return nil, err
	}

	if pageNum < 1 {
		pageNum = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}

	moods, err := query.
		// The id settles ties, so reading page by page neither skips nor repeats a mood.
		Order(ent.Desc(entmood.FieldCreatedAt), ent.Desc(entmood.FieldID)).
		Offset((pageNum - 1) * pageSize).
		Limit(pageSize).
		All(ctx)
	if err != nil {
		return nil, err
	}

	results := make([]any, len(moods))
	for i, k := range moods {
		results[i] = toMoodModel(k)
	}

	return &models.PaginatedResponse{Results: results, TotalCount: total, Page: pageNum}, nil
}

// UpdateMood updates a mood's fields and (optionally) its image/ritual associations.
// ThumbnailData is updated separately via SetMoodThumbnail.
func (d *Datastore) UpdateMood(ctx context.Context, userID, id uuid.UUID, req models.UpdateMoodRequest) (*models.Mood, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.Mood, error) {
		if err := ensureUserOwnsMood(ctx, tx.Mood, userID, id); err != nil {
			return nil, err
		}
		if req.ImageIDs != nil {
			if err := ensureUserOwnsImages(ctx, tx, userID, *req.ImageIDs); err != nil {
				return nil, err
			}
		}
		if req.RitualIDs != nil {
			if err := ensureUserOwnsRituals(ctx, tx, userID, *req.RitualIDs); err != nil {
				return nil, err
			}
		}

		update := tx.Mood.UpdateOneID(id).
			SetName(req.Name).
			SetDescription(req.Description).
			SetPromptSnippet(req.PromptSnippet).
			SetRecommendedModel(req.RecommendedModel)
		applyTurnSettings[entmood.ReasoningEffort, entmood.AgentLoop](update, req.TurnSettingValues)

		if req.ImageIDs != nil {
			update.ClearImages().AddImageIDs(*req.ImageIDs...)
		}
		if req.RitualIDs != nil {
			update.ClearRituals().AddRitualIDs(*req.RitualIDs...)
		}

		if _, err := update.Save(ctx); err != nil {
			return nil, err
		}

		result, err := tx.Mood.Query().
			Where(entmood.ID(id)).
			WithImages().
			WithRituals().
			Only(ctx)
		if err != nil {
			return nil, err
		}

		return toMoodModel(result), nil
	})
}

// SetMoodThumbnail stores a JPEG thumbnail on the mood record (generated size is handler-defined).
func (d *Datastore) SetMoodThumbnail(ctx context.Context, id uuid.UUID, jpegData []byte) error {
	return d.dbClient.Mood.UpdateOneID(id).SetThumbnailData(jpegData).Exec(ctx)
}

// DeleteMood removes a mood.
func (d *Datastore) DeleteMood(ctx context.Context, userID, id uuid.UUID) error {
	return d.inTx(ctx, func(tx *ent.Tx) error {
		if err := ensureUserOwnsMood(ctx, tx.Mood, userID, id); err != nil {
			return err
		}
		return tx.Mood.DeleteOneID(id).Exec(ctx)
	})
}

// SetMoodPersonalities replaces all personality associations for a mood.
// The personality list is synced from the mood side via the M2M join table.
func (d *Datastore) SetMoodPersonalities(ctx context.Context, userID, moodID uuid.UUID, personalityIDs []uuid.UUID) error {
	if err := ensureUserOwnsMood(ctx, d.dbClient.Mood, userID, moodID); err != nil {
		return err
	}
	if len(personalityIDs) > 0 {
		owned, err := d.dbClient.Personality.Query().
			Where(entpersonality.IDIn(personalityIDs...), entpersonality.HasUserWith(entuser.ID(userID))).
			Count(ctx)
		if err != nil {
			return err
		}
		if owned != len(distinctIDs(personalityIDs)) {
			return ErrPersonalityNotFound
		}
	}
	return d.dbClient.Mood.UpdateOneID(moodID).ClearPersonalities().AddPersonalityIDs(personalityIDs...).Exec(ctx)
}

// ensureUserOwnsMood returns ErrMoodNotFound unless the mood is the user's.
func ensureUserOwnsMood(ctx context.Context, moods *ent.MoodClient, userID, moodID uuid.UUID) error {
	owned, err := moods.Query().
		Where(entmood.ID(moodID), entmood.HasOwnerWith(entuser.ID(userID))).
		Exist(ctx)
	if err != nil {
		return err
	}
	if !owned {
		return ErrMoodNotFound
	}
	return nil
}

// GetMoodsForPersonality returns all moods attached to a personality, with full details
// (including rituals for context injection).
func (d *Datastore) GetMoodsForPersonality(ctx context.Context, userID, personalityID uuid.UUID) ([]*models.Mood, error) {
	moods, err := d.dbClient.Mood.Query().
		Where(
			entmood.HasOwnerWith(entuser.ID(userID)),
			entmood.HasPersonalitiesWith(entpersonality.ID(personalityID)),
		).
		WithRituals(func(q *ent.RitualQuery) { q.Select(entritual.FieldID) }).
		All(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]*models.Mood, len(moods))
	for i, k := range moods {
		result[i] = toMoodModel(k)
	}
	return result, nil
}
