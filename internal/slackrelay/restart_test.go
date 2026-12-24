package slackrelay

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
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

func (f *fakeStore) ClaimSlackNotice(_ context.Context, id uuid.UUID) (bool, error) {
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

func (f *fakeStore) ReleaseSlackNotice(_ context.Context, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range f.links {
		if l.ID == id {
			l.Status = models.SlackLinkReceived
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
	require.Eventually(t, func() bool { return len(h.slack.sent()) == 1 }, time.Second, 5*time.Millisecond)

	h.replyTo(t, 0, "Hello!")
	busy()
	<-drained

	posts := h.slack.sent()
	require.Len(t, posts, 1)
	assert.Equal(t, NoticeRestarted, posts[0].Text)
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
