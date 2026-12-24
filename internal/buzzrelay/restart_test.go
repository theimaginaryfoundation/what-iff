package buzzrelay

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/buzzrelay/nostr"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// The restart half of the store: links are kept as the datastore keeps them, and no job is known.

func (f *fakeStore) UnansweredBuzzLinks(context.Context, time.Time) ([]models.BuzzMessageLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []models.BuzzMessageLink
	for _, l := range f.links {
		if l.Direction == "inbound" && l.Status == models.BuzzLinkReceived {
			out = append(out, *l)
		}
	}
	return out, nil
}

func (f *fakeStore) ClaimBuzzNotice(_ context.Context, id uuid.UUID) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range f.links {
		if l.ID == id && l.Status == models.BuzzLinkReceived {
			l.Status = models.BuzzLinkFailed
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeStore) ReleaseBuzzNotice(_ context.Context, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range f.links {
		if l.ID == id {
			l.Status = models.BuzzLinkReceived
		}
	}
	return nil
}

func (f *fakeStore) LatestTurnJob(context.Context, uuid.UUID) (*models.Job, error) {
	return f.job, nil
}

// stop drains the relay as a stopping server does, with hardly any time for running turns.
func (h *harness) stop(t *testing.T) {
	t.Helper()
	h.svc.Stopping.Grace = 20 * time.Millisecond
	ctx, cancel := context.WithTimeout(h.ctx, 5*time.Second)
	defer cancel()
	disconnected := false
	h.svc.Drain(ctx, func(context.Context) { disconnected = true })
	assert.True(t, disconnected)
	require.NoError(t, ctx.Err(), "the drain ended by itself")
}

func TestARestartIsToldOnceToEachPersonInAThread(t *testing.T) {
	h := newHarness(t)
	h.store.target.Binding.AnswerAgents = true
	h.svc.TurnTimeout = time.Minute
	bob, _ := nostr.GenerateKeys()
	h.relay.profiles[bob.PublicKey()], h.relay.keys[bob.PublicKey()] = Profile{DisplayName: "bob"}, bob
	nova, _ := nostr.GenerateKeys()
	h.relay.profiles[nova.PublicKey()], h.relay.keys[nova.PublicKey()] = Profile{DisplayName: "Nova", Bot: true}, nova
	mention := h.agent.PublicKey()
	h.svc.HandleEvent(h.ctx, h.target.Binding.ID, h.say(t, h.alice, "@Vix one", nil, mention))
	require.Eventually(t, func() bool { return h.turns.count() == 1 }, time.Second, 5*time.Millisecond)
	later := h.say(t, h.alice, "@Vix two", nil, mention)
	bobs := h.say(t, bob, "@Vix three", nil, mention)
	inThread := h.say(t, h.alice, "@Vix four", &ThreadRef{Root: bobs.ID, Parent: bobs.ID}, mention)
	novas := h.say(t, nova, "@Vix five", nil, mention)
	for _, ev := range []nostr.Event{later, bobs, inThread, novas} {
		h.svc.HandleEvent(h.ctx, h.target.Binding.ID, ev)
	}

	h.stop(t)

	var told []string
	for _, m := range h.relay.messages() {
		assert.Equal(t, NoticeRestarted, m.Content)
		told = append(told, ThreadOf(m).Parent)
	}
	assert.ElementsMatch(t, []string{later.ID, bobs.ID, inThread.ID}, told, "never the agent, nor Alice twice in the channel")
	assert.Equal(t, 1, h.turns.count(), "no turn starts on a stopping server")
}

// The next server asks the community for the last minute again, so a mention that comes while this
// one stops is left to it: recorded here, it would be answered nowhere.
func TestAMentionThatComesWhileStoppingIsLeftToTheNextServer(t *testing.T) {
	h := newHarness(t)
	h.svc.defaults()
	h.svc.turns.Close()
	h.svc.HandleEvent(h.ctx, h.target.Binding.ID, h.say(t, h.alice, "@Vix hello", nil, h.agent.PublicKey()))
	assert.Empty(t, h.store.links)
	assert.Empty(t, h.relay.messages())
}
