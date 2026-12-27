package server

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/plugins"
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

// SupersedeTurn implements plugins.TurnReviser through agent.SupersedeTurn, and changes nothing for
// an account the build refuses.
func (s agentTurnStarter) SupersedeTurn(ctx context.Context, userID, userMessageID uuid.UUID) error {
	if userID == uuid.Nil || userMessageID == uuid.Nil {
		return errTurnMissingTarget
	}
	if err := s.agent.DataStore().CheckAccountAccess(ctx, userID); err != nil {
		return err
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

// CallSimple implements plugins.BackgroundCaller through agent.CallSimple, with the user's
// context on the call as a plugin turn has it: refused for an account scheduled for deletion,
// checked against the quota and metered like a plugin completion.
func (s agentTurnStarter) CallSimple(ctx context.Context, req models.BackgroundCall) (string, error) {
	if req.UserID == uuid.Nil {
		return "", errTurnMissingTarget
	}
	return s.agent.CallSimple(middleware.ContextWithUser(ctx, req.UserID, ""), req)
}

// Complete implements plugins.Completer through agent.Complete, with the user's context on
// the call as a plugin turn has it, and none for an account the build refuses.
func (s agentTurnStarter) Complete(ctx context.Context, req models.CompletionRequest) (*models.Completion, error) {
	if req.UserID == uuid.Nil {
		return nil, errTurnMissingTarget
	}
	if err := s.agent.DataStore().CheckAccountAccess(ctx, req.UserID); err != nil {
		return nil, err
	}
	return s.agent.Complete(middleware.ContextWithUser(ctx, req.UserID, ""), req)
}
