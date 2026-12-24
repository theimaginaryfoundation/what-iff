package buzzrelay

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/buzzrelay/nostr"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/relaykit"
	"github.com/theimaginaryfoundation/what-iff/internal/replyhook"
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

func (f *fakeStore) ClaimBuzzNotice(ctx context.Context, id uuid.UUID) (bool, error) {
	time.Sleep(f.claimTakes)
	if err := ctx.Err(); err != nil {
		return false, err
	}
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

func (f *fakeStore) ReleaseBuzzNotice(ctx context.Context, id uuid.UUID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range f.links {
		if l.ID == id {
			l.Status = models.BuzzLinkReceived
		}
	}
	return nil
}

func (f *fakeStore) SettleBuzzTurn(_ context.Context, turn uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range f.links {
		if l.ChatMessageID != nil && *l.ChatMessageID == turn && l.Status == models.BuzzLinkReceived {
			l.Status = models.BuzzLinkSent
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
	h.svc.Stopping.Grace = time.Nanosecond
	ctx, cancel := context.WithTimeout(h.ctx, 5*time.Second)
	defer cancel()
	disconnected := false
	h.svc.Drain(ctx, func(context.Context) { disconnected = true })
	assert.True(t, disconnected)
	require.NoError(t, ctx.Err(), "the drain ended by itself")
}

// said is what the persona posted.
func (h *harness) said() []string {
	var out []string
	for _, m := range h.relay.messages() {
		out = append(out, m.Content)
	}
	return out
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

// The older message's turn has ended, and its context with it, by the time the notice arrives that
// covers both.
func TestARestartNoticeCoversATurnThatEndedBeforeIt(t *testing.T) {
	h := newHarness(t)
	h.store.claimTakes = 30 * time.Millisecond
	h.svc.TurnTimeout = time.Minute
	h.svc.HandleEvent(h.ctx, h.target.Binding.ID, h.say(t, h.alice, "@Vix one", nil, h.agent.PublicKey()))
	require.Eventually(t, func() bool { return h.turns.count() == 1 }, time.Second, 5*time.Millisecond)
	h.svc.HandleEvent(h.ctx, h.target.Binding.ID, h.say(t, h.alice, "@Vix two", nil, h.agent.PublicKey()))

	h.stop(t)

	assert.Equal(t, []string{NoticeRestarted}, h.said())
	left, err := h.store.UnansweredBuzzLinks(h.ctx, time.Time{})
	require.NoError(t, err)
	assert.Empty(t, left)
	h.store.job = &models.Job{ID: uuid.New(), Status: models.JobStatusFailed}
	next := &Service{Store: h.store, Relay: h.relay, Turns: h.turns, Logger: h.svc.Logger,
		Recovery: relaykit.RecoveryTiming{Every: 5 * time.Millisecond, Stale: time.Millisecond}}
	next.Recover(h.ctx, make(chan struct{})) // ends by itself
	assert.Equal(t, []string{NoticeRestarted}, h.said(), "the next server has nobody to tell")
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

// The reply hook can come after the notice: whoever was told to ask again does not get both.
func TestAReplyThatComesAfterTheRestartNoticeIsNotPosted(t *testing.T) {
	h := newHarness(t)
	h.svc.Stopping.Grace = 20 * time.Millisecond
	h.svc.TurnTimeout = time.Minute
	h.svc.HandleEvent(h.ctx, h.target.Binding.ID, h.say(t, h.alice, "@Vix hello", nil, h.agent.PublicKey()))
	require.Eventually(t, func() bool { return h.store.inboundAttached() == 1 }, time.Second, 5*time.Millisecond)
	_, busy, ok := h.svc.Stopping.Begin(h.ctx) // something else keeps the drain going
	require.True(t, ok)
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		ctx, cancel := context.WithTimeout(h.ctx, 5*time.Second)
		defer cancel()
		h.svc.Drain(ctx, func(context.Context) {})
	}()
	require.Eventually(t, func() bool { return len(h.said()) == 1 }, time.Second, 5*time.Millisecond)

	h.replyTo(t, 0, "Hello!")
	busy()
	<-drained

	assert.Equal(t, []string{NoticeRestarted}, h.said())
}

// The agent marks a turn complete before it calls the reply hooks, which may never run on a server
// that stops.
func TestATurnThatEndsWhileStoppingIsAnsweredWithoutTheReplyHook(t *testing.T) {
	h := newHarness(t)
	h.svc.PollEvery, h.svc.Stopping.Grace = 5*time.Millisecond, time.Minute
	h.svc.TurnTimeout = time.Minute
	h.svc.HandleEvent(h.ctx, h.target.Binding.ID, h.say(t, h.alice, "@Vix hello", nil, h.agent.PublicKey()))
	require.Eventually(t, func() bool { return h.store.inboundAttached() == 1 }, time.Second, 5*time.Millisecond)
	reply := uuid.New()
	h.store.mu.Lock()
	h.store.messages[reply] = &models.ChatMessage{ID: reply, Message: "Hello!"}
	h.store.mu.Unlock()

	ctx, cancel := context.WithTimeout(h.ctx, 5*time.Second)
	defer cancel()
	h.svc.Drain(ctx, func(context.Context) {
		h.store.mu.Lock()
		defer h.store.mu.Unlock()
		h.store.running = &models.Job{Status: models.JobStatusComplete, ResultID: &reply}
	})

	require.NoError(t, ctx.Err(), "the drain ended with the turn")
	assert.Equal(t, []string{"Hello!"}, h.said())
}

// closingStore closes the queue once a mention is recorded, as a server that begins to stop just then.
type closingStore struct {
	*fakeStore
	svc *Service
}

func (s closingStore) RecordInboundBuzzMessage(ctx context.Context, in models.BuzzInbound) (*models.BuzzMessageLink, bool, error) {
	s.svc.turns.Close()
	return s.fakeStore.RecordInboundBuzzMessage(ctx, in)
}

func TestNoTurnStartsOnceTheServerIsStopping(t *testing.T) {
	for name, close := range map[string]func(*harness){
		"before the mention is recorded": func(h *harness) { h.svc.turns.Close() },
		"while it is":                    func(h *harness) { h.svc.Store = closingStore{h.store, h.svc} },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.svc.defaults()
			close(h)
			h.svc.runInbound(h.ctx, []inboundWork{{target: h.target, ev: h.say(t, h.alice, "@Vix hello", nil, h.agent.PublicKey())}})

			assert.Zero(t, h.turns.count())
			assert.Equal(t, []string{NoticeRestarted}, h.said())
		})
	}
}

// A post the stopping server gives up on is recorded as failed, or the next server would leave it.
func TestAPostGivenUpOnMayBeSentByTheNextServer(t *testing.T) {
	h := newHarness(t)
	h.svc.RetryBackoff = time.Hour
	h.svc.TurnTimeout = time.Minute
	h.svc.HandleEvent(h.ctx, h.target.Binding.ID, h.say(t, h.alice, "@Vix hello", nil, h.agent.PublicKey()))
	require.Eventually(t, func() bool { return h.store.inboundAttached() == 1 }, time.Second, 5*time.Millisecond)
	require.Eventually(t, func() bool { // the typing pulse, which goes the same way
		h.relay.mu.Lock()
		defer h.relay.mu.Unlock()
		return len(h.relay.published) == 1
	}, time.Second, 5*time.Millisecond)
	h.relay.mu.Lock()
	h.relay.errs = []error{&net.OpError{Op: "dial", Err: errors.New("no route")}}
	h.relay.mu.Unlock()
	posted := make(chan struct{})
	go func() {
		defer close(posted)
		h.replyTo(t, 0, "Hello!")
	}()
	require.Eventually(t, func() bool {
		h.relay.mu.Lock()
		defer h.relay.mu.Unlock()
		return len(h.relay.errs) == 0
	}, time.Second, 5*time.Millisecond)

	h.stop(t)
	<-posted

	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	for _, l := range h.store.links {
		if l.Direction == "outbound" {
			assert.Equal(t, models.BuzzLinkFailed, l.Status)
			return
		}
	}
	assert.Fail(t, "the post was never claimed")
}

// The owner asked for that reply to be posted, not for whichever comes next.
func TestAPostAskedForIsNotLeftToALaterReply(t *testing.T) {
	h := newHarness(t)
	h.stop(t)
	h.store.pending = []uuid.UUID{h.target.Binding.ID}

	h.svc.OnReply(h.ctx, replyhook.Event{UserID: h.target.Agent.OwnerID, ChatID: h.target.Binding.ChatID, MessageID: uuid.New()})

	assert.Empty(t, h.said())
	assert.Empty(t, h.store.pending)
}
