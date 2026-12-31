package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// resolvedChatModel is the effective model for a chat turn.
type resolvedChatModel struct {
	name     string
	provider string
	// subscriptionTier is the model's raw SubscriptionTier string ("" when unknown);
	// the meter classifies it for gating.
	subscriptionTier string
	visionSupport    bool
	// reasoningSupport is the model row's reasoning support (its admin override, or derived);
	// "" when there is no row, and derived from the name.
	reasoningSupport models.ReasoningSupport
	// row is the model's row, nil when there is none.
	row *models.Model
}

// resolvedFromRow is the model a turn runs on, from its row.
func resolvedFromRow(dbModel *models.Model) resolvedChatModel {
	provider := string(models.ProviderForModel(dbModel.Provider, dbModel.Name))
	if provider == "" && dbModel.ConnectionID != nil {
		// A provider connection's model (ADR 0x027): keep its preset, so it is
		// reached through its connection and never falls through to another path.
		provider = dbModel.Provider
	}
	return resolvedChatModel{
		name:             dbModel.Name,
		provider:         provider,
		subscriptionTier: dbModel.SubscriptionTier,
		visionSupport:    dbModel.VisionSupport,
		reasoningSupport: dbModel.ReasoningSupport,
		row:              dbModel,
	}
}

// resolveModelForChat loads the effective model for a chat turn. model_id on the
// chat row is authoritative; model_name is a fallback only when the ID lookup fails.
func (a *Agent) resolveModelForChat(ctx context.Context, parentChat *models.Chat) resolvedChatModel {
	fallback := func(name string) resolvedChatModel {
		// No DB row: default provider/tier. Do not infer provider from the name —
		// stale or orphan names must not route to experimental providers without a
		// catalog row. Vision comes from the seed catalog so the default model keeps images.
		r := resolvedChatModel{name: name, provider: string(models.ModelProviderOpenAI)}
		if cfg := models.CatalogModel(name); cfg != nil {
			r.visionSupport = cfg.VisionSupport
		}
		return r
	}

	if parentChat == nil {
		return a.fallbackModel(ctx, uuid.Nil, fallback)
	}

	var dbModel *models.Model
	if a.ds != nil && parentChat.ModelID != uuid.Nil {
		if m, err := a.ds.GetModel(ctx, parentChat.ModelID); err == nil {
			dbModel = m
		} else if !errors.Is(err, datastore.ErrModelNotFound) {
			a.logger.Warn("chat model_id lookup failed; falling back to model_name or default",
				zap.String("chat_id", parentChat.ID.String()),
				zap.String("model_id", parentChat.ModelID.String()),
				zap.Error(err),
			)
		} else if disabled, derr := a.ds.GetDisabledConnectionModel(ctx, parentChat.ModelID); derr == nil {
			// A connection model the account turned off: the turn fails clearly
			// (connectionFor) instead of being sent somewhere by its name.
			return resolvedChatModel{name: disabled.Name, provider: disabled.Provider, row: disabled}
		} else {
			a.logger.Warn("chat model_id lookup failed; falling back to model_name or default",
				zap.String("chat_id", parentChat.ID.String()),
				zap.String("model_id", parentChat.ModelID.String()),
				zap.Error(err),
			)
		}
	}
	if dbModel == nil && a.ds != nil {
		if name := strings.TrimSpace(parentChat.ModelName); name != "" {
			if m, err := a.ds.GetModelByName(ctx, name); err == nil {
				dbModel = m
			} else if !errors.Is(err, datastore.ErrModelNotFound) {
				a.logger.Warn("chat model_name lookup failed",
					zap.String("chat_id", parentChat.ID.String()),
					zap.String("model_name", name),
					zap.Error(err),
				)
			}
		}
	}
	if dbModel != nil {
		return resolvedFromRow(dbModel)
	}

	if name := strings.TrimSpace(parentChat.ModelName); name != "" {
		// A chat whose model row went away (a provider connection's, deleted with its
		// connection) keeps only the name, which no catalog knows: use the default
		// model rather than send that name to a provider it never belonged to.
		if parentChat.ModelID == uuid.Nil && models.CatalogModel(name) == nil {
			a.logger.Info("chat's model is gone; using the default model",
				zap.String("chat_id", parentChat.ID.String()),
				zap.String("model_name", name))
			return a.fallbackModel(ctx, parentChat.UserID, fallback)
		}
		return fallback(name)
	}

	if parentChat.ModelID != uuid.Nil {
		a.logger.Warn("chat has model_id but model row is missing; using default model",
			zap.String("chat_id", parentChat.ID.String()),
			zap.String("model_id", parentChat.ModelID.String()),
		)
	}
	return a.fallbackModel(ctx, parentChat.UserID, fallback)
}

// fallbackModel is what a turn runs on when its chat names no model it can
// use: the account's default model, then the deployment's. It is empty when
// there is neither, as for an account on a self-hosted install that has not
// enabled a model yet (ADR 0x027); prepareChatContext then fails the turn with
// ErrNoModelSelected. Without a datastore it is the built-in default name.
func (a *Agent) fallbackModel(ctx context.Context, userID uuid.UUID, byName func(string) resolvedChatModel) resolvedChatModel {
	if a.ds == nil {
		return byName(defaultModel)
	}
	// A missing model or preference is an answer ("no model"); anything else is
	// the datastore failing, logged so it isn't mistaken for an account with no model.
	logUnexpected := func(what string, err error) {
		if err != nil && !errors.Is(err, datastore.ErrModelNotFound) {
			a.logger.Warn("default model lookup failed", zap.String("lookup", what), zap.String("user_id", userID.String()), zap.Error(err))
		}
	}
	if userID != uuid.Nil {
		prefs, err := a.ds.GetUserPreferences(ctx, userID)
		logUnexpected("preferences", err)
		if err == nil && prefs.DefaultModelID != uuid.Nil {
			m, err := a.ds.GetModel(ctx, prefs.DefaultModelID)
			logUnexpected("account default", err)
			if err == nil {
				return resolvedFromRow(m)
			}
		}
	}
	m, err := a.ds.GetModelByName(ctx, a.ds.ResolveDefaultModelName(ctx))
	logUnexpected("deployment default", err)
	if err == nil {
		return resolvedFromRow(m)
	}
	return resolvedChatModel{}
}

func (a *Agent) assertUserCanRunChatModel(ctx context.Context, userID uuid.UUID, parentChat *models.Chat, modelProvider string) error {
	if a.ds == nil || parentChat == nil || !models.IsExperimentalProvider(modelProvider) {
		return nil
	}
	if parentChat.ModelID == uuid.Nil {
		return nil
	}
	u, err := a.ds.GetUserByID(ctx, userID)
	if err != nil {
		return fmt.Errorf("failed to load user for experimental model check: %w", err)
	}
	if u.EnableExperimentalModels {
		return nil
	}
	a.logger.Info("experimental model not allowed for user",
		zap.String("user_id", userID.String()),
		zap.String("chat_id", parentChat.ID.String()),
		zap.String("model_provider", modelProvider),
	)
	return fmt.Errorf("experimental model provider %q: %w", modelProvider, datastore.ErrExperimentalModelNotAllowed)
}
