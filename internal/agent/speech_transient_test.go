package agent

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/apicontext"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// failConnections makes every connection lookup fail with err until the returned func is called.
func (f *speechFixture) failConnections(err error) (restore func()) {
	was := f.a.connections
	f.a.connections = ConnectionResolverFunc(func(context.Context, uuid.UUID, uuid.UUID) (ConnectionEndpoint, error) {
		return ConnectionEndpoint{}, err
	})
	return func() { f.a.connections = was }
}

// openTrack is an open track for the fixture's reply that no worker holds, as an instance that went
// away leaves it.
func (f *speechFixture) openTrack(t *testing.T) uuid.UUID {
	t.Helper()
	track, _, err := f.a.ds.FindOrCreateSpeechTrack(context.Background(), datastore.NewSpeechTrack{
		UserID: f.alice, ChatID: f.chat, MessageID: f.reply, ModelID: f.voiceModel.ID, Voice: "af_bella", VoiceKey: "k",
	})
	require.NoError(t, err)
	return track.ID
}

var errDatabaseAway = fmt.Errorf("%w: connection refused", ErrConnectionUnread)

// A read that fails says nothing about the voice or the reply, so the track stays open and the next
// poll carries on.
func TestSpeechTrack_AFailedReadLeavesTheTrackOpen(t *testing.T) {
	t.Parallel()
	for name, breakRead := range map[string]func(t *testing.T, f *speechFixture) (restore func()){
		"the voice's connection": func(_ *testing.T, f *speechFixture) func() { return f.failConnections(errDatabaseAway) },
		"the reply": func(t *testing.T, f *speechFixture) func() {
			rename := func(from, to string) {
				_, err := f.db.Exec("ALTER TABLE " + from + " RENAME TO " + to)
				require.NoError(t, err)
			}
			rename("chat_messages", "chat_messages_away")
			return func() { rename("chat_messages_away", "chat_messages") }
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newSpeechFixture(t, "Hello.", 0)
			ctx := apicontext.WithUserID(context.Background(), f.alice)
			id := f.openTrack(t)

			restore := breakRead(t, f)
			track, err := f.a.SpeechTrack(ctx, f.alice, id)
			require.NoError(t, err)
			require.Equal(t, models.SpeechTrackOpen, track.Status)
			require.Empty(t, track.ErrorCode)

			restore()
			require.Equal(t, models.SpeechTrackComplete, f.waitTrack(t, id).Status)
		})
	}
}

// A track that can't go on is failed with the reason, rather than polled forever.
func TestSpeechTrack_FailsWhenItsReplyOrVoiceIsGone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("reply deleted", func(t *testing.T) {
		t.Parallel()
		f := newSpeechFixture(t, "Hello.", 0)
		id := f.openTrack(t)
		require.NoError(t, f.ent.ChatMessage.DeleteOneID(f.reply).Exec(ctx))
		track, err := f.a.SpeechTrack(ctx, f.alice, id)
		require.NoError(t, err)
		require.Equal(t, models.SpeechTrackFailed, track.Status)
		require.Equal(t, "message_gone", track.ErrorCode)
	})
	t.Run("connection removed", func(t *testing.T) {
		t.Parallel()
		f := newSpeechFixture(t, "Hello.", 0)
		id := f.openTrack(t)
		f.failConnections(errors.New("no such provider connection"))
		track, err := f.a.SpeechTrack(ctx, f.alice, id)
		require.NoError(t, err)
		require.Equal(t, models.SpeechTrackFailed, track.Status)
		require.Equal(t, models.ErrCodeVoiceUnavailable, track.ErrorCode)
	})
}

// The claim is taken once, so a read that fails right after it must not cost the client the track:
// it gets the open track, and polling it resumes.
func TestClaimSpeech_AFailedReadLeavesTheClaimedTrackOpen(t *testing.T) {
	t.Parallel()
	f := newSpeechFixture(t, "unused", 0)
	f.autoplayOn(t)
	tr := f.startTurn(t)
	tr.write("Good morning.")
	tr.finish(t)
	<-tr.live.done
	restore := f.failConnections(errDatabaseAway)

	track, claimed, err := f.a.ClaimSpeech(tr.ctx, f.alice, *tr.job.SpeechTrackID)
	require.NoError(t, err)
	require.True(t, claimed)
	require.Equal(t, models.SpeechTrackOpen, track.Status)

	restore()
	require.Equal(t, models.SpeechTrackComplete, f.waitTrack(t, track.ID).Status)
}
