package slackrelay

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/relaykit"
	"github.com/theimaginaryfoundation/what-iff/internal/replyhook"
)

// The restart half of the store: links are kept as the datastore keeps them, and no job is known.

func (f *fakeStore) UnansweredSlackLinks(context.Context, time.Time) ([]models.SlackMessageLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []models.SlackMessageLink
	for _, l := range f.links {
		if l.Direction == "inbound" && l.Status == models.SlackLinkReceived {
			out = append(out, *l)
		}
	}
	return out, nil
}

func (f *fakeStore) ClaimSlackNotice(ctx context.Context, id uuid.UUID) (bool, error) {
	time.Sleep(f.claimTakes)
	if err := ctx.Err(); err != nil {
		return false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range f.links {
		if l.ID == id && l.Status == models.SlackLinkReceived {
			l.Status = models.SlackLinkFailed
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeStore) ReleaseSlackNotice(ctx context.Context, id uuid.UUID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range f.links {
		if l.ID == id {
			l.Status = models.SlackLinkReceived
		}
	}
	return nil
}

func (f *fakeStore) SettleSlackTurn(_ context.Context, turn uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range f.links {
		if l.ChatMessageID != nil && *l.ChatMessageID == turn && l.Status == models.SlackLinkReceived {
			l.Status = models.SlackLinkSent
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
	for _, p := range h.slack.sent() {
		out = append(out, p.Text)
	}
	return out
}

func TestARestartIsToldOnceToEachPersonInAThread(t *testing.T) {
	h := newHarness(t)
	h.store.target.Binding.AnswerAgents = true
	running := h.msg("UALICE", "<@UVIX> one")
	h.deliver(t, running)
	h.waitTurns(t, 1)
	later := h.msg("UALICE", "<@UVIX> two")
	bob := h.msg("UBOB", "<@UVIX> three")
	inThread := h.msg("UALICE", "<@UVIX> four")
	inThread.ThreadTS = "100.000001"
	nova := h.msg("UNOVA", "<@UVIX> five")
	nova.BotID, nova.BotProfile = "BNOVA", &BotProfile{Name: "Nova"}
	for _, m := range []Message{later, bob, inThread, nova} {
		h.deliver(t, m)
	}

	h.stop(t)

	var told []string
	for _, p := range h.slack.sent() {
		assert.Equal(t, NoticeRestarted, p.Text)
		told = append(told, p.ThreadTS)
	}
	assert.ElementsMatch(t, []string{later.TS, bob.TS, "100.000001"}, told, "never the app, nor Alice twice in the channel")
	assert.Equal(t, 1, h.turns.count(), "no turn starts on a stopping server")
}

// The older message's turn has ended, and its context with it, by the time the notice arrives that
// covers both.
func TestARestartNoticeCoversATurnThatEndedBeforeIt(t *testing.T) {
	h := newHarness(t)
	h.store.claimTakes = 30 * time.Millisecond
	h.deliver(t, h.msg("UALICE", "<@UVIX> one"))
	h.waitTurns(t, 1)
	h.deliver(t, h.msg("UALICE", "<@UVIX> two"))

	h.stop(t)

	assert.Equal(t, []string{NoticeRestarted}, h.said())
	left, err := h.store.UnansweredSlackLinks(h.ctx, time.Time{})
	require.NoError(t, err)
	assert.Empty(t, left)
	h.store.job = &models.Job{ID: uuid.New(), Status: models.JobStatusFailed}
	next := &Service{Store: h.store, Slack: h.slack, Turns: h.turns, Logger: h.svc.Logger,
		Recovery: relaykit.RecoveryTiming{Every: 5 * time.Millisecond, Stale: time.Millisecond}}
	next.Recover(h.ctx, make(chan struct{})) // ends by itself
	assert.Equal(t, []string{NoticeRestarted}, h.said(), "the next server has nobody to tell")
}

// The reply hook can come after the notice: whoever was told to ask again does not get both.
func TestAReplyThatComesAfterTheRestartNoticeIsNotPosted(t *testing.T) {
	h := newHarness(t)
	h.svc.Stopping.Grace = 20 * time.Millisecond
	h.deliver(t, h.msg("UALICE", "<@UVIX> hello"))
	h.waitTurns(t, 1)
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

// Slack refusing the notice leaves the mention for the next server.
func TestARefusedRestartNoticeIsGivenByTheNextServer(t *testing.T) {
	h := newHarness(t)
	h.deliver(t, h.msg("UALICE", "<@UVIX> hello"))
	h.waitTurns(t, 1)
	h.slack.errs = []error{&Error{Method: "chat.postMessage", Code: "ratelimited"}}
	h.stop(t)
	require.Empty(t, h.slack.sent())

	next := &Service{Store: h.store, Slack: h.slack, Turns: h.turns, Logger: h.svc.Logger}
	h.store.job = &models.Job{ID: uuid.New(), Status: models.JobStatusFailed}
	until := make(chan struct{})
	go next.Recover(h.ctx, until)
	require.Eventually(t, func() bool { return len(h.slack.sent()) == 1 }, time.Second, 5*time.Millisecond)
	close(until)
	assert.Equal(t, NoticeRestarted, h.slack.sent()[0].Text)
}

// The agent marks a turn complete before it calls the reply hooks, which may never run on a server
// that stops.
func TestATurnThatEndsWhileStoppingIsAnsweredWithoutTheReplyHook(t *testing.T) {
	h := newHarness(t)
	h.svc.PollEvery, h.svc.Stopping.Grace = 5*time.Millisecond, time.Minute
	h.deliver(t, h.msg("UALICE", "<@UVIX> hello"))
	h.waitTurns(t, 1)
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

func (s closingStore) RecordInboundSlackMessage(ctx context.Context, in models.SlackInbound) (*models.SlackMessageLink, bool, error) {
	s.svc.turns.Close()
	return s.fakeStore.RecordInboundSlackMessage(ctx, in)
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
			h.svc.runInbound(h.ctx, []inboundWork{{target: h.store.target, msg: h.msg("UALICE", "<@UVIX> hello")}})

			assert.Zero(t, h.turns.count())
			assert.Equal(t, []string{NoticeRestarted}, h.said())
		})
	}
}

// A post the stopping server gives up on is recorded as failed, or the next server would leave it.
func TestAPostGivenUpOnMayBeSentByTheNextServer(t *testing.T) {
	h := newHarness(t)
	h.svc.RetryBackoff = time.Hour
	h.slack.errs = []error{&net.OpError{Op: "dial", Err: errors.New("no route")}}
	h.deliver(t, h.msg("UALICE", "<@UVIX> hello"))
	h.waitTurns(t, 1)
	posted := make(chan struct{})
	go func() {
		defer close(posted)
		h.replyTo(t, 0, "Hello!")
	}()
	require.Eventually(t, func() bool {
		h.slack.mu.Lock()
		defer h.slack.mu.Unlock()
		return len(h.slack.errs) == 0
	}, time.Second, 5*time.Millisecond)

	h.stop(t)
	<-posted

	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	for _, l := range h.store.links {
		if l.Direction == "outbound" {
			assert.Equal(t, models.SlackLinkFailed, l.Status)
			return
		}
	}
	assert.Fail(t, "the post was never claimed")
}

// The owner asked for that reply to be posted, not for whichever comes next.
func TestAPostAskedForIsNotLeftToALaterReply(t *testing.T) {
	h := newHarness(t)
	h.stop(t)
	h.store.pending = []uuid.UUID{h.store.target.Binding.ID}

	h.svc.OnReply(h.ctx, replyhook.Event{UserID: h.store.target.App.OwnerID, ChatID: h.store.target.Binding.ChatID, MessageID: uuid.New()})

	assert.Empty(t, h.said())
	assert.Empty(t, h.store.pending)
}

// Its platform will not send it again, and nobody else has seen it.
func TestAMentionThatComesWhileStoppingIsAskedToAskAgain(t *testing.T) {
	h := newHarness(t)
	h.svc.defaults()
	h.svc.turns.Close()

	h.deliver(t, h.msg("UALICE", "<@UVIX> hello"))

	assert.Equal(t, []string{NoticeRestarted}, h.said())
	assert.Len(t, h.store.links, 1, "recorded, so a second delivery is not answered")
}

// An app's bot is never told, so the person before it in the batch is. Each of them is taken: a
// restart later on had nothing to do with it.
func TestAFailedTurnIsToldToItsNewestPerson(t *testing.T) {
	h := newHarness(t)
	h.svc.defaults()
	h.svc.PollEvery = 5 * time.Millisecond
	h.store.target.Binding.AnswerAgents = true
	h.store.running = &models.Job{Status: models.JobStatusFailed}
	alice, bob, nova := h.msg("UALICE", "<@UVIX> one"), h.msg("UBOB", "<@UVIX> two"), h.msg("UNOVA", "<@UVIX> three")
	nova.BotID, nova.BotProfile = "BNOVA", &BotProfile{Name: "Nova"}

	h.svc.runInbound(h.ctx, []inboundWork{{target: h.store.target, msg: alice}, {target: h.store.target, msg: bob}, {target: h.store.target, msg: nova}})

	posts := h.slack.sent()
	require.Len(t, posts, 1)
	assert.Equal(t, []string{NoticeFailed, bob.TS}, []string{posts[0].Text, posts[0].ThreadTS})
	left, err := h.store.UnansweredSlackLinks(h.ctx, time.Time{})
	require.NoError(t, err)
	assert.Empty(t, left)
}
