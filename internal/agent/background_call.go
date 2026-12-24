package agent

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
)

// CallSimple makes one call as a user on the model chosen for the account's simple background
// role, for a plugin (plugins.BackgroundCaller), and returns the reply's text.
//
// The model is the role's, read as the background calls read it: the account's choice, then the
// deployment's, past one that can't be used, with the setting's reasoning effort. The call is
// metered as a plugin completion (meteredCompleteOn): refused for an account scheduled for
// deletion, checked against the quota and recorded with the plugin's source.
func (a *Agent) CallSimple(ctx context.Context, req models.BackgroundCall) (string, error) {
	if err := a.refuseLockedAccount(ctx, req.UserID); err != nil {
		return "", err
	}
	t, tier, err := a.simpleTarget(ctx, req.UserID)
	if err != nil {
		return "", err
	}
	source := req.Source
	if source == "" {
		source = metering.TurnSourcePlugin
	}
	ctx = metering.WithTurnSource(ctx, source)
	// Tagged as a plugin completion, as Complete's calls are, so the decision stays attributable.
	ctx = telemetry.WithCallPath(ctx, telemetry.CallPathCompletion)
	out, err := a.meteredCompleteOn(ctx, t, tier, source, BackgroundCompletion(req))
	if err != nil {
		return "", err
	}
	return out.Text, nil
}

// simpleTarget is the model chosen for userID's simple background role, with its subscription
// tier for the meter: the first of the choices that count (utilityChoices) that can be used, as
// resolveUtilityTarget picks it. A role switched off at the first scope that chose for it, or
// chosen nowhere usable, is a models.UtilityRoleUnavailableError.
func (a *Agent) simpleTarget(ctx context.Context, userID uuid.UUID) (utilityTarget, string, error) {
	role := models.UtilityRoleSimple
	settings, err := a.ds.ListUtilityModelSettings(ctx, userID)
	if err != nil {
		return utilityTarget{}, "", fmt.Errorf("read utility model settings: %w", err)
	}
	var unusable error
	for _, s := range a.utilityChoices(ctx, role, settings) {
		if s.Off() {
			return utilityTarget{}, "", &models.UtilityRoleUnavailableError{Role: role, Err: ErrUtilityRoleOff}
		}
		t, err := a.settingTarget(ctx, userID, s)
		if err != nil {
			unusable = err
			continue
		}
		m, err := a.ds.GetModel(ctx, *s.ModelID)
		if err != nil {
			return utilityTarget{}, "", fmt.Errorf("read the simple role's model: %w", err)
		}
		return t, m.SubscriptionTier, nil
	}
	if unusable != nil {
		return utilityTarget{}, "", &models.UtilityRoleUnavailableError{Role: role, Err: fmt.Errorf("%w: %w", models.ErrUtilityModelUnavailable, unusable)}
	}
	return utilityTarget{}, "", &models.UtilityRoleUnavailableError{Role: role, Err: ErrUtilityRoleNotSet}
}

// BackgroundCompletion is the completion CallSimple makes for req.
func BackgroundCompletion(req models.BackgroundCall) models.CompletionRequest {
	return models.CompletionRequest{
		UserID: req.UserID,
		Messages: []models.CompletionMessage{
			{Role: models.CompletionRoleSystem, Text: req.Instructions},
			{Role: models.CompletionRoleUser, Text: req.Input},
		},
		MaxOutputTokens: req.MaxOutputTokens,
	}
}
