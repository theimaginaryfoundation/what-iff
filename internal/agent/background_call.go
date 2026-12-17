package agent

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// CallSimple makes one call as a user on the model the account chose for its simple background
// role, for a plugin (plugins.BackgroundCaller), and returns the reply's text. It goes through
// Complete, so it is refused for an account scheduled for deletion, checked against the quota
// and metered with the plugin's source, like any plugin completion.
//
// The role's choice is read as the background calls read it (the account's, then the
// deployment's), but only the first one set is used: an unusable choice fails the call rather
// than falling back, since a plugin's decision can simply wait for the next one.
func (a *Agent) CallSimple(ctx context.Context, req models.BackgroundCall) (string, error) {
	if err := a.refuseLockedAccount(ctx, req.UserID); err != nil {
		return "", err
	}
	modelID, err := a.simpleModelID(ctx, req.UserID)
	if err != nil {
		return "", err
	}
	out, err := a.Complete(ctx, models.CompletionRequest{
		UserID:  req.UserID,
		ModelID: modelID,
		Messages: []models.CompletionMessage{
			{Role: models.CompletionRoleSystem, Text: req.Instructions},
			{Role: models.CompletionRoleUser, Text: req.Input},
		},
		MaxOutputTokens: req.MaxOutputTokens,
		Source:          req.Source,
	})
	if err != nil {
		return "", err
	}
	return out.Text, nil
}

// simpleModelID is the model chosen for userID's simple background role: the account's choice,
// then the deployment's (where accounts choose). A role switched off, or set nowhere, is a
// models.UtilityRoleUnavailableError.
func (a *Agent) simpleModelID(ctx context.Context, userID uuid.UUID) (uuid.UUID, error) {
	role := models.UtilityRoleSimple
	settings, err := a.ds.ListUtilityModelSettings(ctx, userID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("read utility model settings: %w", err)
	}
	for _, scope := range a.utilityScopes() {
		for _, s := range settings {
			if s.Role != role || s.Scope != scope {
				continue
			}
			if s.Off() {
				return uuid.Nil, &models.UtilityRoleUnavailableError{Role: role, Err: ErrUtilityRoleOff}
			}
			return *s.ModelID, nil
		}
	}
	return uuid.Nil, &models.UtilityRoleUnavailableError{Role: role, Err: ErrUtilityRoleNotSet}
}
