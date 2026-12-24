package agent

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// A retry for an account scheduled for deletion is refused like a new message: no job, no charge.
func TestRetryUserChatMessage_RefusesAnAccountScheduledForDeletion(t *testing.T) {
	f := newTurnMeteringFixture(t, true)
	res, err := f.a.HandleUserMessage(f.ctx, models.ChatMessage{ChatID: f.chat.ID, Message: "hello", Origin: models.MessageOriginUser})
	require.NoError(t, err)
	f.finish(t, res.JobID)
	f.client.User.UpdateOneID(f.chat.UserID).SetDeletionScheduledFor(time.Now().Add(time.Hour)).ExecX(context.Background())

	_, err = f.a.RetryUserChatMessage(f.ctx, f.chat.ID, res.ID)
	require.ErrorIs(t, err, datastore.ErrAccountPendingDeletion)
	require.Equal(t, 1, f.client.Job.Query().CountX(context.Background()))
	require.Len(t, f.meter.records, 1)
}

func TestComplete_RefusesAnAccountScheduledForDeletion(t *testing.T) {
	f := newConnectionFixture(t)
	rec := newChatCompletionsRecorder(t, http.StatusOK, chatCompletionTextBody("hi"))
	f.serve(f.aliceModel, ConnectionEndpoint{Preset: "custom", Flavor: ConnectionFlavorOpenAI, BaseURL: rec.srv.URL + "/v1", Key: "connection-key"})
	meter := &recordingMeter{allow: true}
	f.a.meter = meter
	f.ent.User.UpdateOneID(f.alice).SetDeletionScheduledFor(time.Now().Add(time.Hour)).ExecX(context.Background())

	_, err := f.a.Complete(context.Background(), models.CompletionRequest{UserID: f.alice, ModelID: f.aliceModel.ID, Messages: completionMessages})
	require.ErrorIs(t, err, datastore.ErrAccountPendingDeletion)
	require.Empty(t, rec.paths, "nothing was sent")
	require.Empty(t, meter.checks)
}
