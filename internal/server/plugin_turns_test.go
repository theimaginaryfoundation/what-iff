package server

import (
	"context"
	"errors"
	"testing"
	_ "unsafe" // for go:linkname

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/imageutil"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/plugins"
)

func TestAgentTurnStarterRejectsATurnWithoutAUserOrChat(t *testing.T) {
	// A nil agent proves the guard runs before any agent call.
	s := agentTurnStarter{}
	for name, turn := range map[string]plugins.UserTurn{
		"no user": {Message: models.ChatMessage{ChatID: uuid.New(), Message: "hi"}},
		"no chat": {UserID: uuid.New(), Message: models.ChatMessage{Message: "hi"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := s.StartUserTurn(context.Background(), turn)
			assert.ErrorIs(t, err, errTurnMissingTarget)
		})
	}
}

func TestAgentTurnStarterRejectsARevisionWithoutAUserOrMessage(t *testing.T) {
	// A nil agent proves the guard runs before any agent call.
	var s plugins.TurnReviser = agentTurnStarter{}
	assert.ErrorIs(t, s.SupersedeTurn(context.Background(), uuid.Nil, uuid.New()), errTurnMissingTarget)
	assert.ErrorIs(t, s.SupersedeTurn(context.Background(), uuid.New(), uuid.Nil), errTurnMissingTarget)
	_, err := s.RegenerateTurn(context.Background(), plugins.TurnRegeneration{UserMessageID: uuid.New()})
	assert.ErrorIs(t, err, errTurnMissingTarget)
	_, err = s.RegenerateTurn(context.Background(), plugins.TurnRegeneration{UserID: uuid.New()})
	assert.ErrorIs(t, err, errTurnMissingTarget)
}

func TestAgentCompleterRejectsACompletionWithoutAUser(t *testing.T) {
	// A nil agent proves the guard runs before any agent call.
	var s plugins.Completer = agentTurnStarter{}
	_, err := s.Complete(context.Background(), models.CompletionRequest{ModelID: uuid.New()})
	assert.ErrorIs(t, err, errTurnMissingTarget)
}

// The datastore's hook, which a build sets from inside that package.
//
//go:linkname checkAccountAccess github.com/theimaginaryfoundation/what-iff/internal/datastore.checkAccountAccess
var checkAccountAccess func(ctx context.Context, d *datastore.Datastore, userID uuid.UUID) error

func TestAgentCompleterChecksTheAccountFirst(t *testing.T) {
	prev := checkAccountAccess
	t.Cleanup(func() { checkAccountAccess = prev })
	complete := func(result error) error {
		checkAccountAccess = func(context.Context, *datastore.Datastore, uuid.UUID) error { return result }
		_, err := agentTurnStarter{agent: &agent.Agent{}}.Complete(context.Background(), models.CompletionRequest{UserID: uuid.New()})
		return err
	}
	refused := &datastore.AccountRefusedError{Code: "account_paused", Message: "This account is paused."}
	assert.ErrorIs(t, complete(refused), refused)
	assert.ErrorIs(t, complete(errors.New("db down")), datastore.ErrAccountCheckFailed)
	// Allowed: the agent gets the request, and turns it away for having no messages.
	assert.ErrorIs(t, complete(nil), models.ErrInvalidCompletionRequest)
}

func TestAgentTurnReviserLeavesARefusedAccountsTurnAlone(t *testing.T) {
	prev := checkAccountAccess
	t.Cleanup(func() { checkAccountAccess = prev })
	// The agent has no datastore, so a take-back that got past the check would panic.
	var s plugins.TurnReviser = agentTurnStarter{agent: &agent.Agent{}}
	refused := &datastore.AccountRefusedError{Code: "account_paused", Message: "This account is paused."}
	for hookErr, want := range map[error]error{refused: refused, errors.New("db down"): datastore.ErrAccountCheckFailed} {
		checkAccountAccess = func(context.Context, *datastore.Datastore, uuid.UUID) error { return hookErr }
		assert.ErrorIs(t, s.SupersedeTurn(context.Background(), uuid.New(), uuid.New()), want)
	}
}

func TestAgentBackgroundCallerRejectsACallWithoutAUser(t *testing.T) {
	// A nil agent proves the guard runs before any agent call.
	var s plugins.BackgroundCaller = agentTurnStarter{}
	_, err := s.CallSimple(context.Background(), models.BackgroundCall{Input: "JOIN or WAIT?"})
	assert.ErrorIs(t, err, errTurnMissingTarget)
}

func TestAgentAttachmentIngesterRejectsAFileWithoutAUserChatNameOrBytes(t *testing.T) {
	// A nil agent and datastore prove the guards run before either is touched.
	s := agentAttachmentIngester{}
	for name, up := range map[string]plugins.AttachmentUpload{
		"no user": {ChatID: uuid.New(), Name: "a.png", Data: []byte("x")},
		"no chat": {UserID: uuid.New(), Name: "a.png", Data: []byte("x")},
		"no name": {UserID: uuid.New(), ChatID: uuid.New(), Data: []byte("x")},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := s.IngestAttachment(context.Background(), up)
			assert.ErrorIs(t, err, errAttachmentMissingTarget)
		})
	}

	_, err := s.IngestAttachment(context.Background(), plugins.AttachmentUpload{UserID: uuid.New(), ChatID: uuid.New(), Name: "a.png"})
	assert.ErrorIs(t, err, errAttachmentEmpty)

	_, err = s.IngestAttachment(context.Background(), plugins.AttachmentUpload{UserID: uuid.New(), ChatID: uuid.New(), Name: "a.png", Data: []byte("x")})
	assert.ErrorIs(t, err, errAttachmentNotConfigured)
}

func TestPluginAttachmentErrorMapsRejectionsToThePluginSentinels(t *testing.T) {
	unsupported := pluginAttachmentError(&handlerutils.UploadError{Status: 400, Message: "Unsupported file type", Err: handlerutils.ErrUnsupportedFileType})
	assert.ErrorIs(t, unsupported, plugins.ErrAttachmentUnsupported)

	tooLarge := pluginAttachmentError(&handlerutils.UploadError{Status: 400, Message: "File too large", Err: handlerutils.ErrFileTooLarge})
	assert.ErrorIs(t, tooLarge, plugins.ErrAttachmentTooLarge)

	tooManyPixels := pluginAttachmentError(&handlerutils.UploadError{Status: 400, Message: "x", Err: imageutil.ErrTooLarge})
	assert.ErrorIs(t, tooManyPixels, plugins.ErrAttachmentTooLarge)

	internal := errors.New("s3 down")
	got := pluginAttachmentError(&handlerutils.UploadError{Status: 500, Message: "x", Err: internal})
	assert.NotErrorIs(t, got, plugins.ErrAttachmentUnsupported)
	assert.NotErrorIs(t, got, plugins.ErrAttachmentTooLarge)
}
