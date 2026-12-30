package datastore

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/ent"
	entmodel "github.com/theimaginaryfoundation/what-iff/ent/model"
	"github.com/theimaginaryfoundation/what-iff/ent/providerconnection"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

var (
	ErrModelNotFound               = errors.New("model not found")
	ErrExperimentalModelNotAllowed = errors.New("experimental model not allowed for this user")
	ErrModelNameExists             = errors.New("model name already exists")
	ErrInvalidModelName            = errors.New("invalid model name")
	ErrInvalidProvider             = errors.New("invalid model provider")
	ErrInvalidSubscriptionTier     = errors.New("invalid model subscription tier")
	ErrInvalidReasoningSupport     = errors.New("invalid model reasoning support override")
	ErrInvalidSpeechPrice          = fmt.Errorf("a speech price must be between 0 and %d", maxSpeechPrice)
)

func toModelModel(e *ent.Model) *models.Model {
	m := &models.Model{
		ID:                 e.ID,
		Name:               e.Name,
		DisplayName:        e.DisplayName,
		Description:        e.Description,
		Provider:           string(e.Provider),
		ToolSupport:        e.ToolSupport,
		VisionSupport:      e.VisionSupport != nil && *e.VisionSupport,
		BaseCreditsPerSlab: e.BaseCreditsPerSlab,
		CreditsPer1kChars:  e.CreditsPer1kChars,
		CreditsPerMinute:   e.CreditsPerMinute,
		SubscriptionTier:   string(e.SubscriptionTier),
		Deleted:            e.Deleted,
		IsDefault:          e.IsDefault,
		ConnectionID:       e.ConnectionID,
		Kind:               models.ModelKind(e.Kind),
		SpeechVoices:       e.SpeechVoices,
	}
	if m.Kind == models.ModelKindSpeech {
		known, ok := models.LookupKnownSpeechModel(models.ModelProvider(m.Provider), m.Name)
		m.SpeechStyle = !ok || known.Style
		if ok {
			m.AvailableVoices = known.Voices
		}
	}
	if conn := e.Edges.Connection; conn != nil {
		m.ConnectionName = conn.Name
	}
	if e.ReasoningSupportOverride != nil {
		o := models.ReasoningSupport(*e.ReasoningSupportOverride)
		if o.Valid() {
			m.ReasoningSupportOverride = &o
		}
	}
	m.ReasoningSupport = models.ReasoningSupportWithOverride(m.ReasoningSupportOverride, m.Provider, m.Name)
	return m
}

// defaultBaseCreditsPerSlab is the fallback per-slab base credit for a model row
// that has none configured. It must match the ent schema default for
// models.base_credits_per_slab (see ent/schema/model.go, Default(1)).
const defaultBaseCreditsPerSlab int64 = 1

func normalizeBaseCreditsPerSlab(v int64) int64 {
	if v < 1 {
		return defaultBaseCreditsPerSlab
	}
	return v
}

func normalizeModelSubscriptionTier(raw string) (entmodel.SubscriptionTier, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return entmodel.SubscriptionTierHigh, nil
	case string(entmodel.SubscriptionTierLow):
		return entmodel.SubscriptionTierLow, nil
	case string(entmodel.SubscriptionTierMedium):
		return entmodel.SubscriptionTierMedium, nil
	case string(entmodel.SubscriptionTierHigh):
		return entmodel.SubscriptionTierHigh, nil
	case string(entmodel.SubscriptionTierUltra):
		return entmodel.SubscriptionTierUltra, nil
	default:
		return "", ErrInvalidSubscriptionTier
	}
}

func normalizeModelProvider(raw string) (entmodel.Provider, error) {
	provider := strings.TrimSpace(strings.ToLower(raw))
	if provider == "" {
		return entmodel.ProviderOpenai, nil
	}
	switch provider {
	case string(entmodel.ProviderOpenai):
		return entmodel.ProviderOpenai, nil
	case string(entmodel.ProviderAnthropic):
		return entmodel.ProviderAnthropic, nil
	case string(entmodel.ProviderZai):
		return entmodel.ProviderZai, nil
	case string(entmodel.ProviderGoogle):
		return entmodel.ProviderGoogle, nil
	case string(entmodel.ProviderMistral):
		return entmodel.ProviderMistral, nil
	case string(entmodel.ProviderDeepseek):
		return entmodel.ProviderDeepseek, nil
	case string(entmodel.ProviderQwen):
		return entmodel.ProviderQwen, nil
	case string(entmodel.ProviderXiaomi):
		return entmodel.ProviderXiaomi, nil
	case string(entmodel.ProviderMeta):
		return entmodel.ProviderMeta, nil
	case string(entmodel.ProviderMoonshot):
		return entmodel.ProviderMoonshot, nil
	default:
		return "", ErrInvalidProvider
	}
}

func (d *Datastore) ListModels(ctx context.Context) ([]*models.Model, error) {
	// Start transaction
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, err
	}

	// Rollback in case of error
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	// The deployment's own catalog only: models from an account's provider
	// connections are that account's, and ListModelsForUser adds them.
	dbModels, err := tx.Model.Query().
		Where(entmodel.Deleted(false), entmodel.ConnectionIDIsNil(), entmodel.KindEQ(entmodel.KindChat)).
		All(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "models"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	err = tx.Commit()
	if err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, err
	}

	models := make([]*models.Model, len(dbModels))
	for i, dbModel := range dbModels {
		models[i] = toModelModel(dbModel)
	}

	return models, nil
}

func filterVisibleModels(all []*models.Model, allowExperimental bool) []*models.Model {
	if allowExperimental {
		return all
	}
	filtered := make([]*models.Model, 0, len(all))
	for _, m := range all {
		if !models.IsExperimentalModel(m) {
			filtered = append(filtered, m)
		}
	}
	return filtered
}

// ListModelsDefault returns the standard catalog for callers without experimental access
// (signed-out users and signed-in users with enable_experimental_models=false).
func (d *Datastore) ListModelsDefault(ctx context.Context) ([]*models.Model, error) {
	all, err := d.ListModels(ctx)
	if err != nil {
		return nil, err
	}
	return filterVisibleModels(all, false), nil
}

// ListModelsForUser returns active catalog models visible to the given user,
// followed by the models the user enabled on their own provider connections
// (ADR 0x027). Experimental providers are omitted unless
// enable_experimental_models is set.
// The gated set lives in models.IsExperimentalModelRecord (currently empty —
// graduated vendors are generally available; add new dogfood vendors there).
func (d *Datastore) ListModelsForUser(ctx context.Context, userID uuid.UUID) ([]*models.Model, error) {
	all, err := d.ListModels(ctx)
	if err != nil {
		return nil, err
	}
	u, err := d.dbClient.User.Get(ctx, userID)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrUserNotFound
		}
		d.logger.Error(i18n.T1("query.failed", "Entity", "user"), zap.Error(err))
		return nil, err
	}
	visible := all
	if !u.EnableExperimentalModels {
		visible = filterVisibleModels(all, false)
	}
	own, err := d.connectionModels(ctx, userID)
	if err != nil {
		return nil, err
	}
	return append(visible, own...), nil
}

// connectionModels returns the enabled models on the user's own provider
// connections.
func (d *Datastore) connectionModels(ctx context.Context, userID uuid.UUID) ([]*models.Model, error) {
	rows, err := d.dbClient.Model.Query().
		Where(
			entmodel.Deleted(false),
			entmodel.HasConnectionWith(providerconnection.UserID(userID)),
			entmodel.KindEQ(entmodel.KindChat),
		).
		WithConnection().
		Order(ent.Asc(entmodel.FieldDisplayName)).
		All(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "models"), zap.Error(err))
		return nil, err
	}
	out := make([]*models.Model, len(rows))
	for i, row := range rows {
		out[i] = toModelModel(row)
	}
	return out, nil
}

// ListAudioModelsForUser returns the speech or transcription models (kind) an
// account can use (ADR 0x052): the deployment's catalog ones, then those on the
// account's own provider connections, each by name. Chat lists never include
// them, and a chat kind is models.ErrInvalidModelKind: ListModelsForUser lists those.
func (d *Datastore) ListAudioModelsForUser(ctx context.Context, userID uuid.UUID, kind models.ModelKind) ([]*models.Model, error) {
	if !kind.IsAudio() {
		return nil, models.ErrInvalidModelKind
	}
	rows, err := d.dbClient.Model.Query().
		Where(
			entmodel.Deleted(false),
			entmodel.KindEQ(entmodel.Kind(kind)),
			entmodel.Or(
				entmodel.ConnectionIDIsNil(),
				entmodel.HasConnectionWith(providerconnection.UserID(userID)),
			),
		).
		WithConnection().
		Order(ent.Asc(entmodel.FieldDisplayName)).
		All(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "models"), zap.Error(err))
		return nil, err
	}
	out := make([]*models.Model, len(rows))
	for i, row := range rows {
		out[i] = toModelModel(row)
	}
	// The catalog first, keeping the query's name order within each group.
	sort.SliceStable(out, func(i, j int) bool { return out[i].ConnectionID == nil && out[j].ConnectionID != nil })
	return out, nil
}

func assertUserCanUseModelTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, modelID uuid.UUID) error {
	return assertUserCanUseModelOfKindTx(ctx, tx, userID, modelID, models.ModelKindChat)
}

// assertUserCanUseModelOfKindTx is assertUserCanUseModelTx for a model of kind:
// one of another kind does not exist to the check (ADR 0x052).
func assertUserCanUseModelOfKindTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, modelID uuid.UUID, kind models.ModelKind) error {
	if modelID == uuid.Nil {
		return nil
	}
	dbModel, err := tx.Model.Query().
		Where(entmodel.ID(modelID), entmodel.Deleted(false), entmodel.KindEQ(entmodel.Kind(kind))).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return ErrModelNotFound
		}
		return err
	}
	// A model from a provider connection is usable only by whoever owns the
	// connection; to anyone else it does not exist.
	if dbModel.ConnectionID != nil {
		owned, err := tx.ProviderConnection.Query().
			Where(providerconnection.ID(*dbModel.ConnectionID), providerconnection.UserID(userID)).
			Exist(ctx)
		if err != nil {
			return err
		}
		if !owned {
			return ErrModelNotFound
		}
		return nil
	}
	if !models.IsExperimentalModel(toModelModel(dbModel)) {
		return nil
	}
	u, err := tx.User.Get(ctx, userID)
	if err != nil {
		if ent.IsNotFound(err) {
			return ErrUserNotFound
		}
		return err
	}
	if !u.EnableExperimentalModels {
		return ErrExperimentalModelNotAllowed
	}
	return nil
}

func (d *Datastore) assertUserCanUseModel(ctx context.Context, tx *ent.Tx, userID uuid.UUID, modelID uuid.UUID) error {
	return assertUserCanUseModelTx(ctx, tx, userID, modelID)
}

// CheckUserCanUseModel runs the check that creating or updating a chat runs on its model, outside
// a write: nil when userID may pick modelID, else ErrModelNotFound (no such model, retired or
// deleted, or another account's connection model) or ErrExperimentalModelNotAllowed. A nil id is
// ErrModelNotFound here, since the caller is naming a model.
func (d *Datastore) CheckUserCanUseModel(ctx context.Context, userID, modelID uuid.UUID) error {
	if modelID == uuid.Nil {
		return ErrModelNotFound
	}
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return err
	}
	// Read-only: always rolled back.
	defer func() {
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
	}()
	return assertUserCanUseModelTx(ctx, tx, userID, modelID)
}

// CheckUserCanUseModelOfKind is CheckUserCanUseModel for a model of another kind: a voice
// for a personality, or a dictation model.
func (d *Datastore) CheckUserCanUseModelOfKind(ctx context.Context, userID, modelID uuid.UUID, kind models.ModelKind) error {
	if modelID == uuid.Nil {
		return ErrModelNotFound
	}
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // read-only
	return assertUserCanUseModelOfKindTx(ctx, tx, userID, modelID, kind)
}

// AdminPatchUserExperimentalModels toggles experimental model access for a user.
func (d *Datastore) AdminPatchUserExperimentalModels(ctx context.Context, userID uuid.UUID, enabled bool) (*models.UserResponse, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, err
	}

	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	u, err := tx.User.Query().
		Where(user.ID(userID)).
		WithRoles().
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, ErrUserNotFound
		}
		d.logger.Error(i18n.T("admin.user_get_failed"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	for _, role := range u.Edges.Roles {
		if role.Name == "super_admin" {
			d.logger.Warn(i18n.T1("admin.super_admin_modify_attempted", "UserID", userID.String()))
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, ErrCannotModifySuperAdmin
		}
	}

	if _, err := tx.User.UpdateOneID(userID).
		SetEnableExperimentalModels(enabled).
		Save(ctx); err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", "user"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	u, err = tx.User.Query().
		Where(user.ID(userID)).
		WithPreferences().
		WithRoles().
		Only(ctx)
	if err != nil {
		d.logger.Error(i18n.T("admin.user_prefs_load_failed"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, err
	}

	d.logger.Info(i18n.T1("admin.user_updated", "UserID", userID.String()))
	return toUserModel(u), nil
}

// GetModel retrieves an active (non-deleted) model by ID.
func (d *Datastore) GetModel(ctx context.Context, id uuid.UUID) (*models.Model, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, err
	}

	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	dbModel, err := tx.Model.Query().
		Where(entmodel.ID(id), entmodel.Deleted(false)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
				return nil, fmt.Errorf("model lookup failed and rollback failed: %w", errors.Join(err, rerr))
			}
			return nil, ErrModelNotFound
		}
		d.logger.Error(i18n.T1("query.failed", "Entity", "model"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, err
	}

	return toModelModel(dbModel), nil
}

// GetDisabledConnectionModel returns a provider connection's model that its
// account disabled (soft-deleted), or ErrModelNotFound. A chat or job can still
// name one, and is told it is disabled rather than routed elsewhere (ADR 0x027).
func (d *Datastore) GetDisabledConnectionModel(ctx context.Context, id uuid.UUID) (*models.Model, error) {
	row, err := d.dbClient.Model.Query().
		Where(entmodel.ID(id), entmodel.Deleted(true), entmodel.ConnectionIDNotNil()).
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrModelNotFound
	}
	if err != nil {
		return nil, err
	}
	return toModelModel(row), nil
}

// ModelRowExists reports whether a model row exists at all, deleted or not. A
// catalog model is only ever soft-deleted; a provider connection's is deleted
// with its connection, so a missing row means one of those is gone.
func (d *Datastore) ModelRowExists(ctx context.Context, id uuid.UUID) (bool, error) {
	return d.dbClient.Model.Query().Where(entmodel.ID(id)).Exist(ctx)
}

// GetModelByName returns a non-deleted catalog model by API name, or
// ErrModelNotFound. Only the deployment's own catalog: a name is not unique
// across accounts' provider connections (ADR 0x027), so those are found by id.
func (d *Datastore) GetModelByName(ctx context.Context, name string) (*models.Model, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, ErrModelNotFound
	}
	dbModel, err := d.dbClient.Model.Query().
		Where(entmodel.Name(name), entmodel.Deleted(false), entmodel.ConnectionIDIsNil(), entmodel.KindEQ(entmodel.KindChat)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrModelNotFound
		}
		d.logger.Error(i18n.T1("query.failed", "Entity", "model"), zap.Error(err))
		return nil, err
	}
	return toModelModel(dbModel), nil
}

// AdminListModels lists the deployment's catalog. The admin functions here see
// only the catalog: models on an account's own connections are that account's
// (ADR 0x027), so an admin can't list, rename, delete or make one the default.
func (d *Datastore) AdminListModels(ctx context.Context, deleted bool) ([]*models.Model, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, err
	}

	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	dbModels, err := tx.Model.Query().
		Where(entmodel.Deleted(deleted), entmodel.ConnectionIDIsNil()).
		Order(ent.Asc(entmodel.FieldDisplayName)).
		All(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "models"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, err
	}

	result := make([]*models.Model, len(dbModels))
	for i, dbModel := range dbModels {
		result[i] = toModelModel(dbModel)
	}

	return result, nil
}

func (d *Datastore) AdminGetModel(ctx context.Context, id uuid.UUID) (*models.Model, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, err
	}

	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	dbModel, err := tx.Model.Query().
		Where(entmodel.ID(id), entmodel.Deleted(false), entmodel.ConnectionIDIsNil()).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, ErrModelNotFound
		}
		d.logger.Error(i18n.T1("query.failed", "Entity", "model"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, err
	}

	return toModelModel(dbModel), nil
}

// AdminModelKind is the kind AdminCreateModel gives req: the known table's for a model it knows
// (on the provider an empty one defaults to), else the requested kind.
func AdminModelKind(req models.CreateModelRequest) (models.ModelKind, error) {
	providerValue, err := normalizeModelProvider(req.Provider)
	if err != nil {
		return "", err
	}
	kind, _, err := models.ResolveSpeechModel(models.ModelProvider(providerValue), strings.TrimSpace(req.Name), req.Kind, req.SpeechVoices)
	return kind, err
}

func (d *Datastore) AdminCreateModel(ctx context.Context, req models.CreateModelRequest) (*models.Model, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, err
	}

	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	name := strings.TrimSpace(req.Name)
	displayName := strings.TrimSpace(req.DisplayName)
	if name == "" || displayName == "" {
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, ErrInvalidModelName
	}
	providerValue, err := normalizeModelProvider(req.Provider)
	if err != nil {
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}
	subscriptionTier, err := normalizeModelSubscriptionTier(req.SubscriptionTier)
	if err != nil {
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	kind, voices, err := models.ResolveSpeechModel(models.ModelProvider(providerValue), name, req.Kind, req.SpeechVoices)
	if err != nil {
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}
	audio := kind.IsAudio()
	if !validSpeechPrice(req.CreditsPer1kChars) || !validSpeechPrice(req.CreditsPerMinute) {
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, ErrInvalidSpeechPrice
	}

	existing, err := tx.Model.Query().
		Where(entmodel.Name(name), entmodel.ConnectionIDIsNil()).
		Only(ctx)
	if err == nil {
		existingKind := models.ModelKind(existing.Kind)
		if existingKind == "" {
			existingKind = models.ModelKindChat
		}
		if existing.Deleted && existingKind != kind {
			// Chats, personalities and settings may still name the deleted row; restoring it as
			// another kind would hand them a model they can't run on.
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, fmt.Errorf("%w: a deleted %s model has this name; restore it as one or choose another name", models.ErrInvalidModelKind, existingKind)
		}
		if existing.Deleted {
			restored, rerr := tx.Model.UpdateOneID(existing.ID).
				SetDeleted(false).
				SetDisplayName(displayName).
				SetDescription(req.Description).
				SetProvider(providerValue).
				SetToolSupport(req.ToolSupport && !audio).
				SetVisionSupport(req.VisionSupport && !audio).
				SetBaseCreditsPerSlab(normalizeBaseCreditsPerSlab(req.BaseCreditsPerSlab)).
				SetSubscriptionTier(subscriptionTier).
				SetKind(entmodel.Kind(kind)).
				SetSpeechVoices(voices).
				SetCreditsPer1kChars(req.CreditsPer1kChars).
				SetCreditsPerMinute(req.CreditsPerMinute).
				Save(ctx)
			if rerr != nil {
				d.logger.Error(i18n.T1("update.failed", "Entity", "model"), zap.Error(rerr))
				if rbErr := tx.Rollback(); rbErr != nil {
					d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rbErr))
				}
				return nil, rerr
			}
			if cerr := tx.Commit(); cerr != nil {
				d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(cerr))
				return nil, cerr
			}
			out := toModelModel(restored)
			d.writeAuditLog(ctx, auditEntry{
				Category: auditCategoryModel,
				Action:   "restore",
				Message:  fmt.Sprintf("admin restored soft-deleted model id=%s name=%s", out.ID, out.Name),
				Metadata: map[string]any{
					"model_id":     out.ID.String(),
					"name":         out.Name,
					"display_name": out.DisplayName,
				},
			})
			return out, nil
		}
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, ErrModelNameExists
	}
	if !ent.IsNotFound(err) {
		d.logger.Error(i18n.T1("query.failed", "Entity", "model"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	dbModel, err := tx.Model.Create().
		SetName(name).
		SetDisplayName(displayName).
		SetDescription(req.Description).
		SetProvider(providerValue).
		SetToolSupport(req.ToolSupport && !audio).
		SetVisionSupport(req.VisionSupport && !audio).
		SetBaseCreditsPerSlab(normalizeBaseCreditsPerSlab(req.BaseCreditsPerSlab)).
		SetSubscriptionTier(subscriptionTier).
		SetKind(entmodel.Kind(kind)).
		SetSpeechVoices(voices).
		SetCreditsPer1kChars(req.CreditsPer1kChars).
		SetCreditsPerMinute(req.CreditsPerMinute).
		SetDeleted(false).
		Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("create.failed", "Entity", "model"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, err
	}

	out := toModelModel(dbModel)
	d.writeAuditLog(ctx, auditEntry{
		Category: auditCategoryModel,
		Action:   "create",
		Message:  fmt.Sprintf("admin created model id=%s name=%s", out.ID, out.Name),
		Metadata: map[string]any{
			"model_id":     out.ID.String(),
			"name":         out.Name,
			"display_name": out.DisplayName,
		},
	})
	return out, nil
}

func (d *Datastore) AdminUpdateModel(ctx context.Context, id uuid.UUID, req models.UpdateModelRequest) (*models.Model, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, err
	}

	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	current, err := tx.Model.Query().
		Where(entmodel.ID(id), entmodel.Deleted(false), entmodel.ConnectionIDIsNil()).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, ErrModelNotFound
		}
		d.logger.Error(i18n.T1("query.failed", "Entity", "model"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	update := tx.Model.UpdateOneID(current.ID)

	if req.Name != "" {
		name := strings.TrimSpace(req.Name)
		if name == "" {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, ErrInvalidModelName
		}
		if name != current.Name {
			exists, qerr := tx.Model.Query().
				Where(entmodel.Name(name), entmodel.Deleted(false), entmodel.ConnectionIDIsNil()).
				Exist(ctx)
			if qerr != nil {
				d.logger.Error(i18n.T1("query.failed", "Entity", "model"), zap.Error(qerr))
				if rerr := tx.Rollback(); rerr != nil {
					d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
				}
				return nil, qerr
			}
			if exists {
				if rerr := tx.Rollback(); rerr != nil {
					d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
				}
				return nil, ErrModelNameExists
			}
			update.SetName(name)
		}
	}

	if req.DisplayName != "" {
		displayName := strings.TrimSpace(req.DisplayName)
		if displayName != "" {
			update.SetDisplayName(displayName)
		}
	}

	if req.Description != "" {
		update.SetDescription(req.Description)
	}
	if req.Provider != "" {
		providerValue, perr := normalizeModelProvider(req.Provider)
		if perr != nil {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, perr
		}
		update.SetProvider(providerValue)
	}

	// A speech or transcription model takes no tools or images, as on create.
	audio := models.ModelKind(current.Kind).IsAudio()
	if req.ToolSupport != nil {
		update.SetToolSupport(*req.ToolSupport && !audio)
	}
	if req.VisionSupport != nil {
		update.SetVisionSupport(*req.VisionSupport && !audio)
	}
	if req.ReasoningSupportOverride != nil {
		if v := models.ReasoningSupport(*req.ReasoningSupportOverride); v == "" {
			update.ClearReasoningSupportOverride()
		} else if v.Valid() {
			update.SetReasoningSupportOverride(entmodel.ReasoningSupportOverride(v))
		} else {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, ErrInvalidReasoningSupport
		}
	}
	if req.BaseCreditsPerSlab != nil {
		update.SetBaseCreditsPerSlab(normalizeBaseCreditsPerSlab(*req.BaseCreditsPerSlab))
	}
	if req.CreditsPer1kChars != nil {
		if !validSpeechPrice(*req.CreditsPer1kChars) {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, ErrInvalidSpeechPrice
		}
		update.SetCreditsPer1kChars(*req.CreditsPer1kChars)
	}
	if req.CreditsPerMinute != nil {
		if !validSpeechPrice(*req.CreditsPerMinute) {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, ErrInvalidSpeechPrice
		}
		update.SetCreditsPerMinute(*req.CreditsPerMinute)
	}
	if req.SpeechVoices != nil {
		voices, verr := models.CheckSpeechVoices(models.ModelProvider(current.Provider), current.Name, req.SpeechVoices)
		// kind is NOT NULL with a chat default, so every row has one.
		if verr == nil && current.Kind != entmodel.KindSpeech {
			verr = models.ErrInvalidSpeechVoices
		}
		if verr != nil {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, verr
		}
		update.SetSpeechVoices(voices)
	}
	if req.SubscriptionTier != nil {
		subscriptionTier, err := normalizeModelSubscriptionTier(*req.SubscriptionTier)
		if err != nil {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, err
		}
		update.SetSubscriptionTier(subscriptionTier)
	}

	updated, err := update.Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", "model"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, err
	}

	out := toModelModel(updated)
	d.writeAuditLog(ctx, auditEntry{
		Category: auditCategoryModel,
		Action:   "update",
		Message:  fmt.Sprintf("admin updated model id=%s name=%s", out.ID, out.Name),
		Metadata: map[string]any{
			"model_id":     out.ID.String(),
			"name":         out.Name,
			"display_name": out.DisplayName,
		},
	})
	return out, nil
}

func (d *Datastore) AdminDeleteModel(ctx context.Context, id uuid.UUID) error {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return err
	}

	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	affected, err := tx.Model.Update().
		Where(entmodel.ID(id), entmodel.Deleted(false), entmodel.ConnectionIDIsNil()).
		SetDeleted(true).
		Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", "model"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return err
	}

	if affected == 0 {
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return ErrModelNotFound
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return err
	}

	d.writeAuditLog(ctx, auditEntry{
		Category: auditCategoryModel,
		Action:   "soft_delete",
		Message:  fmt.Sprintf("admin soft-deleted model id=%s", id),
		Metadata: map[string]any{"model_id": id.String()},
	})
	return nil
}

// AdminSetDefaultModel marks the given active model as the application-wide default.
// It clears the is_default flag from every other model in the same transaction so
// that at most one default is ever active, satisfying the "only one at a time" rule
// without relying on a partial unique index.
func (d *Datastore) AdminSetDefaultModel(ctx context.Context, id uuid.UUID) (*models.Model, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, err
	}

	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	// The target must exist and be active (soft-deleted models cannot be the default).
	if _, err := tx.Model.Query().
		Where(entmodel.ID(id), entmodel.Deleted(false), entmodel.ConnectionIDIsNil(), entmodel.KindEQ(entmodel.KindChat)).
		Only(ctx); err != nil {
		if ent.IsNotFound(err) {
			if rerr := tx.Rollback(); rerr != nil {
				d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
			}
			return nil, ErrModelNotFound
		}
		d.logger.Error(i18n.T1("query.failed", "Entity", "model"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	// Clear the flag from any other model currently marked default.
	if _, err := tx.Model.Update().
		Where(entmodel.IsDefault(true), entmodel.IDNEQ(id), entmodel.ConnectionIDIsNil()).
		SetIsDefault(false).
		Save(ctx); err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", "model"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	updated, err := tx.Model.UpdateOneID(id).SetIsDefault(true).Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", "model"), zap.Error(err))
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(rerr))
		}
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, err
	}

	out := toModelModel(updated)
	d.writeAuditLog(ctx, auditEntry{
		Category: auditCategoryModel,
		Action:   "set_default",
		Message:  fmt.Sprintf("admin set application default model id=%s name=%s", out.ID, out.Name),
		Metadata: map[string]any{
			"model_id": out.ID.String(),
			"name":     out.Name,
		},
	})
	return out, nil
}

// ResolveDefaultModelName returns the name of the application default model. The
// admin-configured default (is_default=true) wins; when none is set it falls back to
// the env/const bootstrap default. This is the single source of truth for "what is
// the default model" outside of a user-creation transaction.
func (d *Datastore) ResolveDefaultModelName(ctx context.Context) string {
	if m, err := d.dbClient.Model.Query().
		Where(entmodel.IsDefault(true), entmodel.Deleted(false), entmodel.ConnectionIDIsNil(), entmodel.KindEQ(entmodel.KindChat)).
		First(ctx); err == nil && m != nil {
		return m.Name
	}
	return getDefaultModelName()
}

// resolveDefaultModelTx resolves the model to seed a new user's preferences with,
// inside the user-creation transaction. Preference order: admin-configured default,
// then the env/const named default, then any active model, all from the
// deployment's own catalog. With no catalog it returns an ent not-found error,
// as it always has, so a caller that needs a default still fails cleanly; account
// creation treats that as "no default yet", until the account enables a model
// on one of its connections (ADR 0x027).
func resolveDefaultModelTx(ctx context.Context, tx *ent.Tx) (*ent.Model, error) {
	m, err := tx.Model.Query().
		Where(entmodel.IsDefault(true), entmodel.Deleted(false), entmodel.ConnectionIDIsNil(), entmodel.KindEQ(entmodel.KindChat)).
		First(ctx)
	switch {
	case err == nil:
		return m, nil
	case !ent.IsNotFound(err):
		return nil, err
	}
	m, err = tx.Model.Query().
		Where(entmodel.Name(getDefaultModelName()), entmodel.Deleted(false), entmodel.ConnectionIDIsNil(), entmodel.KindEQ(entmodel.KindChat)).
		Only(ctx)
	switch {
	case err == nil:
		return m, nil
	case !ent.IsNotFound(err):
		return nil, err
	}
	return tx.Model.Query().
		Where(entmodel.Deleted(false), entmodel.ConnectionIDIsNil(), entmodel.KindEQ(entmodel.KindChat)).
		First(ctx)
}

// maxSpeechPrice bounds a speech price, in credits per unit: far above any real one, and
// low enough that a track's total can never overflow when it is rounded to credits.
const maxSpeechPrice = 1_000_000

// validSpeechPrice is a price an admin can set: a number from zero to maxSpeechPrice.
func validSpeechPrice(p float64) bool {
	return p >= 0 && p <= maxSpeechPrice
}
