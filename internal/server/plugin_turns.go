package server

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/plugins"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
)

// agentTurnStarter is the plugins.TurnStarter the server hands to plugins. It
// builds the same user context the webhook auth middleware does, then starts the
// turn through agent.HandleUserMessage, the path the app and the webhook user
// mode take, so a plugin-started turn is saved, metered and finished like any
// other.
type agentTurnStarter struct {
	agent *agent.Agent
}

var errTurnMissingTarget = errors.New("plugin turn: user id and chat id (or message id) are required")

func (s agentTurnStarter) StartUserTurn(ctx context.Context, turn plugins.UserTurn) (*models.ChatMessageResponse, error) {
	if turn.UserID == uuid.Nil || turn.Message.ChatID == uuid.Nil {
		return nil, errTurnMissingTarget
	}
	ctx = middleware.ContextWithUser(ctx, turn.UserID, turn.Timezone)
	source := turn.Source
	if source == "" {
		source = metering.TurnSourcePlugin
	}
	ctx = metering.WithTurnSource(ctx, source)
	msg := turn.Message
	msg.Origin = models.MessageOriginUser
	return s.agent.HandleUserMessage(ctx, msg)
}

// SupersedeTurn implements plugins.TurnReviser through agent.SupersedeTurn.
func (s agentTurnStarter) SupersedeTurn(ctx context.Context, userID, userMessageID uuid.UUID) error {
	if userID == uuid.Nil || userMessageID == uuid.Nil {
		return errTurnMissingTarget
	}
	return s.agent.SupersedeTurn(ctx, userID, userMessageID)
}

// RegenerateTurn implements plugins.TurnReviser through agent.RegenerateTurn, with the same user
// context and turn source StartUserTurn builds.
func (s agentTurnStarter) RegenerateTurn(ctx context.Context, turn plugins.TurnRegeneration) (*models.ChatMessageResponse, error) {
	if turn.UserID == uuid.Nil || turn.UserMessageID == uuid.Nil {
		return nil, errTurnMissingTarget
	}
	ctx = middleware.ContextWithUser(ctx, turn.UserID, turn.Timezone)
	source := turn.Source
	if source == "" {
		source = metering.TurnSourcePlugin
	}
	ctx = metering.WithTurnSource(ctx, source)
	return s.agent.RegenerateTurn(ctx, turn.UserMessageID, turn.Options)
}

// CallSimple implements plugins.BackgroundCaller through agent.CallUtility on the simple role,
// with the user's context and the plugin's turn source on the call, as a plugin turn has them.
func (s agentTurnStarter) CallSimple(ctx context.Context, req models.BackgroundCall) (string, error) {
	if req.UserID == uuid.Nil {
		return "", errTurnMissingTarget
	}
	ctx = middleware.ContextWithUser(ctx, req.UserID, "")
	source := req.Source
	if source == "" {
		source = metering.TurnSourcePlugin
	}
	ctx = metering.WithTurnSource(ctx, source)
	return s.agent.CallUtility(ctx, provider.UtilityRequest{
		Role:            provider.UtilityRoleSimple,
		CallPath:        telemetry.CallPathPluginDecision,
		Instructions:    req.Instructions,
		Input:           req.Input,
		MaxOutputTokens: req.MaxOutputTokens,
		SafetyUserID:    req.UserID.String(),
	})
}

// Complete implements plugins.Completer through agent.Complete, with the user's context on
// the call as a plugin turn has it.
func (s agentTurnStarter) Complete(ctx context.Context, req models.CompletionRequest) (*models.Completion, error) {
	if req.UserID == uuid.Nil {
		return nil, errTurnMissingTarget
	}
	return s.agent.Complete(middleware.ContextWithUser(ctx, req.UserID, ""), req)
}
