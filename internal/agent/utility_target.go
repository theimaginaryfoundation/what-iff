package agent

// Which model a utility call runs on. utility_call.go describes the whole flow.

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/backgroundpolicy"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/providerkeys"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
	"go.uber.org/zap"
)

// ErrUtilityRoleOff and ErrUtilityRoleNotSet are a utility call that didn't run because of its
// role's choice; the call fails with a models.UtilityRoleUnavailableError naming the role.
var (
	ErrUtilityRoleOff    = models.ErrUtilityRoleOff
	ErrUtilityRoleNotSet = models.ErrUtilityRoleNotSet
)

// utilityTarget is the model a utility call runs on.
type utilityTarget struct {
	name string
	// provider is the model row's provider, the connection's preset for a connection model,
	// or empty to infer it from the name.
	provider string
	// connection reaches a model from an OpenRouter, local or Custom connection; nil for a
	// model on a built-in provider's own path.
	connection *ConnectionEndpoint
	// reasoningSupport is the model row's reasoning support, the admin's override included;
	// empty derives it from the provider and name.
	reasoningSupport models.ReasoningSupport
	// reasoningEffort and serviceTier are what the role's choice asks for; empty leaves the
	// model's and the API's defaults.
	reasoningEffort models.ReasoningEffort
	serviceTier     models.UtilityServiceTier
	// kind is the model's kind (ADR 0x052): chat for the text roles, transcription for
	// dictation.
	kind models.ModelKind
}

// chatContext is the part of a chat context the provider helpers route on, for a call that
// has no chat of its own. Its reasoning effort is the role's, limited to what the model
// supports, as a chat turn's is.
func (t utilityTarget) chatContext() *chatContext {
	c := &chatContext{model: t.name, modelProvider: t.provider, connection: t.connection, modelReasoningSupport: t.reasoningSupport}
	c.reasoningEffort = models.EffectiveReasoningEffort(c.reasoningSupport(), t.reasoningEffort)
	return c
}

// usesResponsesAPI reports whether the target is on OpenAI's own Responses API, the only one
// that can continue a stored conversation.
func (t utilityTarget) usesResponsesAPI() bool {
	return t.connection == nil && models.UsesOpenAIResponsesAPI(t.provider, t.name)
}

// resolveUtilityTarget is the model chosen for role by the personality the work is for, or else by
// the account the context is for, or else by the deployment (ADR 0x027 section 6).
//
// A choice that can't be used (turned off, deleted with its connection, its connection
// unreachable, its key gone) falls back to the next scope's, logged and counted; past the last,
// the call fails with why the last one couldn't be used. A role switched off at the first scope
// that chose for it is ErrUtilityRoleOff, and one no scope chose is ErrUtilityRoleNotSet. A
// failed read of the settings fails the call.
func (a *Agent) resolveUtilityTarget(ctx context.Context, role provider.UtilityRole) (utilityTarget, error) {
	if a.ds == nil {
		return utilityTarget{}, &models.UtilityRoleUnavailableError{Role: role, Err: ErrUtilityRoleNotSet}
	}
	userID, _ := middleware.GetUserIDFromContext(ctx)
	settings, err := a.ds.ListUtilityModelSettings(ctx, userID)
	if err != nil {
		a.recordUtilityFallback(ctx, role, "", uuid.Nil, err)
		return utilityTarget{}, fmt.Errorf("read utility model settings: %w", err)
	}
	var unusable error
	// settle tells the run how the role's choice went: a fallback notice only when an unusable
	// choice was passed over for one that ran, and a cleared one otherwise. A role whose every
	// choice was unusable says so through its steps' own notices instead.
	settle := func(ranOnFallback bool) {
		run := backgroundRunFrom(ctx)
		if ranOnFallback && choiceUnusable(unusable) && ctx.Err() == nil {
			run.failed(models.BackgroundNotice{Step: models.BackgroundFallbackStep(role), Code: models.BackgroundNoticeModelUnavailable})
			return
		}
		run.succeeded(models.BackgroundFallbackStep(role))
	}
	for _, s := range a.utilityChoices(ctx, role, settings) {
		if s.Off() {
			settle(false)
			return utilityTarget{}, &models.UtilityRoleUnavailableError{Role: role, Err: ErrUtilityRoleOff}
		}
		t, err := a.settingTarget(ctx, userID, s)
		if err == nil {
			settle(unusable != nil)
			return t, nil
		}
		a.recordUtilityFallback(ctx, role, s.Scope, *s.ModelID, err)
		unusable = err
	}
	settle(false)
	if unusable != nil && !choiceUnusable(unusable) {
		// The last choice couldn't be checked (a database error, say): that says nothing about
		// the choice, so it isn't the account's to fix.
		return utilityTarget{}, fmt.Errorf("resolve %s model: %w", role, unusable)
	}
	if unusable != nil {
		return utilityTarget{}, &models.UtilityRoleUnavailableError{Role: role, Err: fmt.Errorf("%w: %w", models.ErrUtilityModelUnavailable, unusable)}
	}
	return utilityTarget{}, &models.UtilityRoleUnavailableError{Role: role, Err: ErrUtilityRoleNotSet}
}

// accountsSupplyKeys is whether accounts bring their own keys, and so pay for their background work.
func (a *Agent) accountsSupplyKeys() bool {
	return a.keyResolver == nil || a.keyResolver.AccountsSupplyKeys()
}

// utilityChoices are the choices that count for role, first wins: the personality's background
// model, the account's choice, the deployment's.
//
// Where the deployment supplies the keys, it pays, so the first two count only for background work
// a linked policy lets accounts choose for (internal/backgroundpolicy), and only as a model: an
// account's Off, whatever it stored before, doesn't. Nor does an account's model for a role the
// deployment switched off (models.DeploymentSwitchedOff): that would run work the deployment chose
// not to pay for. A personality says which model does the work, not whether it is done, so a role
// that is switched off stays off.
func (a *Agent) utilityChoices(ctx context.Context, role provider.UtilityRole, settings []models.UtilityModelSetting) []models.UtilityModelSetting {
	accountPays := a.accountsSupplyKeys()
	accountsChoose := accountPays || (backgroundpolicy.AccountsChoose(accountPays) && role.ModelKind() == models.ModelKindChat &&
		!models.DeploymentSwitchedOff(settings, role))
	var choices []models.UtilityModelSetting
	for _, scope := range []models.UtilityScope{models.UtilityScopeAccount, models.UtilityScopeDeployment} {
		for _, s := range settings {
			if s.Role != role || s.Scope != scope {
				continue
			}
			if scope == models.UtilityScopeAccount && (!accountsChoose || (!accountPays && s.Off())) {
				continue
			}
			choices = append(choices, s)
		}
	}
	modelID := personalityModelFrom(ctx)
	if modelID == nil || !accountsChoose || !role.FollowsPersonality() || (len(choices) > 0 && choices[0].Off()) {
		return choices
	}
	own := models.UtilityModelSetting{Scope: models.UtilityScopePersonality, Role: role, ModelID: modelID}
	return append([]models.UtilityModelSetting{own}, choices...)
}

// settingTarget is the model a setting chose, if it can still be used.
func (a *Agent) settingTarget(ctx context.Context, userID uuid.UUID, s models.UtilityModelSetting) (utilityTarget, error) {
	m, err := a.ds.GetModel(ctx, *s.ModelID)
	if errors.Is(err, datastore.ErrModelNotFound) {
		return utilityTarget{}, ErrModelDisabled
	}
	if err != nil {
		return utilityTarget{}, err
	}
	if m.EffectiveKind() != s.Role.ModelKind() {
		// Chosen before the model's kind was known, or written around the checks: unusable,
		// as a model turned off is.
		return utilityTarget{}, fmt.Errorf("%w: %s is a %s model", ErrModelDisabled, m.Name, m.EffectiveKind())
	}
	if s.Scope != models.UtilityScopeDeployment {
		// Asked at every call, not only when the choice was saved: a model's price can change.
		if err := backgroundpolicy.Check(a.accountsSupplyKeys(), m); err != nil {
			return utilityTarget{}, fmt.Errorf("%w: %s", err, m.Name)
		}
		if !a.accountsSupplyKeys() {
			// The deployment pays: how the model works is not the account's to raise.
			s.ReasoningEffort, s.ServiceTier = "", models.UtilityServiceTierDefault
		}
	}
	conn, err := a.connectionFor(ctx, userID, m)
	if err != nil {
		return utilityTarget{}, err
	}
	if conn == nil {
		if err := a.catalogChoiceUsable(ctx, userID, s.Scope, m); err != nil {
			return utilityTarget{}, err
		}
	}
	t := utilityTarget{name: m.Name, provider: m.Provider, connection: conn, reasoningSupport: m.ReasoningSupport,
		reasoningEffort: s.ReasoningEffort, serviceTier: s.ServiceTier, kind: m.EffectiveKind()}
	if conn != nil {
		t.provider = conn.Preset
	}
	return t, nil
}

// choiceUnusable reports whether err says a chosen model can't be used, rather than that the
// settings couldn't be read: the account can fix the first by choosing again.
func choiceUnusable(err error) bool {
	var missing *providerkeys.NotConfiguredError
	return errors.Is(err, ErrModelDisabled) || errors.Is(err, ErrConnectionUnavailable) ||
		errors.Is(err, backgroundpolicy.ErrModelNotAllowed) ||
		errors.Is(err, datastore.ErrExperimentalModelNotAllowed) || errors.As(err, &missing)
}

// recordUtilityFallback logs and counts a role passing over a choice it couldn't use, or
// settings it couldn't read (an empty scope).
func (a *Agent) recordUtilityFallback(ctx context.Context, role provider.UtilityRole, scope models.UtilityScope, modelID uuid.UUID, err error) {
	reason := "unreadable"
	if scope != "" {
		reason = "unavailable"
	}
	fields := []zap.Field{zap.String("role", string(role)), zap.String("scope", string(scope))}
	if modelID != uuid.Nil {
		fields = append(fields, zap.String("model_id", modelID.String()))
	}
	a.logger.Warn("utility role is passing over a choice it can't use", append(fields,
		zap.String("reason", reason),
		zap.Error(err))...)
	a.metrics().Add(ctx, telemetry.UtilityModelFallbacks, 1,
		telemetry.AttrUtilityRole.String(string(role)),
		telemetry.AttrUtilityScope.String(string(scope)),
		telemetry.AttrReason.String(reason))
}

// utilityTargetFor is the model a role's calls run on: the one pinned on the context, or else
// the chosen one (resolveUtilityTarget).
func (a *Agent) utilityTargetFor(ctx context.Context, role provider.UtilityRole) (utilityTarget, error) {
	if t, ok := pinnedUtilityTarget(ctx, role); ok {
		return t, nil
	}
	return a.resolveUtilityTarget(ctx, role)
}

// catalogChoiceUsable checks what a catalog model's choice was saved with and can lose since:
// a key for its provider, and, for an account's or personality's choice of an experimental model,
// the account's opt-in. Either lost makes the choice unusable, so the role falls back rather than failing at
// every call.
func (a *Agent) catalogChoiceUsable(ctx context.Context, userID uuid.UUID, scope models.UtilityScope, m *models.Model) error {
	p := models.ProviderForModel(m.Provider, m.Name)
	if a.keyResolver != nil && a.keyResolver.Key(ctx, p) == "" {
		return &providerkeys.NotConfiguredError{Provider: p}
	}
	if scope == models.UtilityScopeDeployment || !models.IsExperimentalModel(m) {
		return nil
	}
	u, err := a.ds.GetUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if !u.EnableExperimentalModels {
		return datastore.ErrExperimentalModelNotAllowed
	}
	return nil
}

// personalityModelKey carries the background model of the personality the work under a context is for.
type personalityModelKey struct{}

// withPersonalityModel makes the background work under ctx run on a personality's own model
// (Personality.BackgroundModelID), or, for a nil modelID, on the account's and deployment's
// choices, whatever an outer context said.
func withPersonalityModel(ctx context.Context, modelID *uuid.UUID) context.Context {
	if modelID == nil && personalityModelFrom(ctx) == nil {
		return ctx
	}
	return context.WithValue(ctx, personalityModelKey{}, modelID)
}

// personalityModelFrom is the model withPersonalityModel set on ctx, or nil.
func personalityModelFrom(ctx context.Context) *uuid.UUID {
	id, _ := ctx.Value(personalityModelKey{}).(*uuid.UUID)
	return id
}

// pinnedUtilityTargetKey carries a role's target, already resolved, on a context.
type pinnedUtilityTargetKey struct{ role provider.UtilityRole }

// withUtilityTarget pins role's calls under ctx to t, so they all run on one model however the
// settings change meanwhile. A checkpoint pins its memory model: its steps continue one stored
// response, which only the model that decided to chain off it can do.
func withUtilityTarget(ctx context.Context, role provider.UtilityRole, t utilityTarget) context.Context {
	return context.WithValue(ctx, pinnedUtilityTargetKey{role}, t)
}

// pinnedUtilityTarget is the target withUtilityTarget pinned for role on ctx, if any.
func pinnedUtilityTarget(ctx context.Context, role provider.UtilityRole) (utilityTarget, bool) {
	t, ok := ctx.Value(pinnedUtilityTargetKey{role}).(utilityTarget)
	return t, ok
}
