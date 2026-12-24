package discordrelay

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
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

func (f *fakeStore) UnansweredDiscordLinks(context.Context, time.Time) ([]models.DiscordMessageLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	waiting := map[uuid.UUID]bool{} // turns with someone who was not told
	for _, l := range f.links {
		if l.ChatMessageID != nil && l.Status == models.DiscordLinkReceived {
			waiting[*l.ChatMessageID] = true
		}
	}
	var out []models.DiscordMessageLink
	for _, l := range f.links {
		if l.Direction == "inbound" && (l.Status == models.DiscordLinkReceived || l.ChatMessageID != nil && waiting[*l.ChatMessageID]) {
			out = append(out, *l)
		}
	}
	slices.SortFunc(out, func(a, b models.DiscordMessageLink) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out, nil
}

func (f *fakeStore) ClaimDiscordNotice(ctx context.Context, id uuid.UUID) (bool, error) {
	time.Sleep(f.claimTakes)
	if err := ctx.Err(); err != nil {
		return false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range f.links {
		if l.ID == id && l.Status == models.DiscordLinkReceived {
			l.Status = models.DiscordLinkFailed
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeStore) ReleaseDiscordNotice(ctx context.Context, id uuid.UUID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range f.links {
		if l.ID == id {
			l.Status = models.DiscordLinkReceived
		}
	}
	return nil
}

func (f *fakeStore) SettleDiscordTurn(_ context.Context, turn uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range f.links {
		if l.ChatMessageID != nil && *l.ChatMessageID == turn && l.Status == models.DiscordLinkReceived {
			l.Status = models.DiscordLinkSent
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
	for _, p := range h.discord.allPosts() {
		out = append(out, p.parts...)
	}
	return out
}

func TestARestartIsToldOnceToEachPersonWhoTaggedTheBot(t *testing.T) {
	h := newHarness(t)
	h.listening(t, "WAIT")
	h.svc.TurnTimeout = time.Minute
	h.target.Binding.AnswerAgents = true
	say := func(m InboundMessage) { h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, m) }
	say(h.tag("m1"))
	require.Eventually(t, func() bool { return len(h.turns.started()) == 1 }, time.Second, 5*time.Millisecond)
	say(h.chatter("m2", "333", "I was only talking"))
	say(h.tag("m3"))
	bob := h.tag("m4")
	bob.AuthorID, bob.AuthorName = "444", "bob"
	say(bob)
	nova := h.tag("m5")
	nova.AuthorID, nova.AuthorIsBot = "555", true
	say(nova)
	inThread := h.tag("m6")
	inThread.ChannelID, inThread.ParentChannelID = "thread", "c"
	say(inThread)

	h.stop(t)

	var told []string
	for _, p := range h.discord.allPosts() {
		assert.Equal(t, []string{NoticeRestarted}, p.parts)
		told = append(told, p.replyTo)
	}
	assert.ElementsMatch(t, []string{"m3", "m4", "m6"}, told)
	assert.Len(t, h.turns.started(), 1, "no turn starts on a stopping server")
}

// The older message's turn has ended, and its context with it, by the time the notice arrives that
// covers both.
func TestARestartNoticeCoversATurnThatEndedBeforeIt(t *testing.T) {
	h := newHarness(t)
	h.store.claimTakes = 30 * time.Millisecond
	h.svc.TurnTimeout = time.Minute
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.tag("m1"))
	require.Eventually(t, func() bool { return len(h.turns.started()) == 1 }, time.Second, 5*time.Millisecond)
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.tag("m2"))

	h.stop(t)

	assert.Equal(t, []string{NoticeRestarted}, h.said())
	left, err := h.store.UnansweredDiscordLinks(h.ctx, time.Time{})
	require.NoError(t, err)
	assert.Empty(t, left)
	h.store.job = &models.Job{ID: uuid.New(), Status: models.JobStatusFailed}
	next := &Service{Store: h.store, Discord: h.discord, Turns: h.turns, Logger: h.svc.Logger,
		Recovery: relaykit.RecoveryTiming{Every: 5 * time.Millisecond, Stale: time.Millisecond}}
	next.Recover(h.ctx, make(chan struct{})) // ends by itself
	assert.Equal(t, []string{NoticeRestarted}, h.said(), "the next server has nobody to tell")
}

func TestANewLeaderTellsOnlyThoseWhoAskedThePersona(t *testing.T) {
	for _, tt := range []struct {
		name, turn string // turn is the saved user message; "" is one that never began
		listen     bool
		depth      int  // of the newest message
		told       bool // the newest message's author was
		want       []string
	}{
		{name: "tags", turn: "alice: one\nbob: two", want: []string{"m2", "m1"}},
		{name: "a conversation it joined", turn: listenNote + "\nalice: one\nbob: two"},
		{name: "a tag after talk it overheard", turn: "(a note)\n" + fmt.Sprintf(listenTagNote, 2) + "\nalice: one\nbob: two", want: []string{"m2"}},
		{name: "talk it overheard before a tag whose author was told", turn: fmt.Sprintf(listenTagNote, 2) + "\nalice: one\nbob: two", told: true},
		{name: "tags, one author told", turn: "alice: one\nbob: two", told: true, want: []string{"m1"}},
		{name: "another bot", turn: "alice: one\nnova: two", depth: 1, want: []string{"m1"}},
		{name: "tags whose turn never began", want: []string{"m2", "m1"}},
		{name: "messages of a listening channel whose turn never began", listen: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			h.target.Binding.Listen = tt.listen
			h.store.job = &models.Job{ID: uuid.New(), Status: models.JobStatusFailed}
			turn := uuid.New()
			h.store.messages[turn] = &models.ChatMessage{ID: turn, Message: tt.turn}
			for i, author := range []string{"222", "444"} {
				at := time.Now().Add(time.Duration(i-600) * time.Second)
				id, name := uuid.New(), fmt.Sprint("m", i+1)
				l := &models.DiscordMessageLink{ID: id, BindingID: h.target.Binding.ID, Direction: "inbound", DiscordMessageID: &name,
					DiscordChannelID: "c", AuthorID: author, Status: models.DiscordLinkReceived, CreatedAt: at}
				if tt.turn != "" {
					l.ChatMessageID = &turn
				}
				if i == 1 {
					l.AgentDepth = tt.depth
					if tt.told {
						l.Status = models.DiscordLinkFailed
					}
				}
				h.store.links[id] = l
			}
			h.svc.Recovery.Every, h.svc.Recovery.Stale = 5*time.Millisecond, time.Millisecond
			h.svc.Recover(h.ctx, make(chan struct{})) // ends by itself

			var told []string
			for _, p := range h.discord.allPosts() {
				assert.Equal(t, []string{NoticeRestarted}, p.parts)
				told = append(told, p.replyTo)
			}
			assert.ElementsMatch(t, tt.want, told)
		})
	}
}

// A bot paused since, or one whose connection is not up yet, stays quiet.
func TestANewLeaderPostsNothingForABotThatIsNotConnected(t *testing.T) {
	h := newHarness(t)
	h.svc.Connected = func(uuid.UUID) bool { return false }
	h.store.job = &models.Job{ID: uuid.New(), Status: models.JobStatusFailed}
	turn, id, name := uuid.New(), uuid.New(), "m1"
	h.store.messages[turn] = &models.ChatMessage{ID: turn, Message: "alice: one"}
	h.store.links[id] = &models.DiscordMessageLink{ID: id, BindingID: h.target.Binding.ID, Direction: "inbound", ChatMessageID: &turn,
		DiscordMessageID: &name, DiscordChannelID: "c", AuthorID: "222", Status: models.DiscordLinkReceived, CreatedAt: time.Now().Add(-time.Minute)}
	h.svc.Recovery.Every, h.svc.Recovery.Stale = 5*time.Millisecond, time.Millisecond
	h.svc.Recover(h.ctx, make(chan struct{}))
	assert.Empty(t, h.discord.allPosts())
}

// What a persona wrote while it was paused stays in the app, also once it is resumed.
func TestANewLeaderLeavesAPausedBotsReplyInTheApp(t *testing.T) {
	h := newHarness(t)
	turn, id, reply, name := uuid.New(), uuid.New(), uuid.New(), "m1"
	h.store.job = &models.Job{ID: uuid.New(), UserID: h.target.Bot.OwnerID, Status: models.JobStatusComplete, ResultID: &reply}
	h.store.messages[turn] = &models.ChatMessage{ID: turn, Message: "alice: one"}
	h.store.messages[reply] = &models.ChatMessage{ID: reply, Message: "too late"}
	h.store.links[id] = &models.DiscordMessageLink{ID: id, BindingID: h.target.Binding.ID, Direction: "inbound", ChatMessageID: &turn,
		DiscordMessageID: &name, DiscordChannelID: "c", AuthorID: "222", Status: models.DiscordLinkReceived, CreatedAt: time.Now().Add(-time.Minute)}
	h.svc.Recovery.Every, h.svc.Recovery.Stale = 5*time.Millisecond, time.Millisecond

	h.target.Bot.Status = models.DiscordBotDisabled
	h.svc.Recover(h.ctx, make(chan struct{}))
	h.target.Bot.Status = models.DiscordBotActive
	h.svc.Recover(h.ctx, make(chan struct{}))

	assert.Empty(t, h.discord.allPosts())
}

// The reply hook can come after the notice: whoever was told to ask again does not get both.
func TestAReplyThatComesAfterTheRestartNoticeIsNotPosted(t *testing.T) {
	h := newHarness(t)
	h.svc.Stopping.Grace = 20 * time.Millisecond
	h.svc.TurnTimeout = time.Minute
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.tag("m1"))
	require.Eventually(t, func() bool { return h.inboundAttached(0) }, time.Second, 5*time.Millisecond)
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

	h.reply(t, 0, "Hello!")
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
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.tag("m1"))
	require.Eventually(t, func() bool { return h.inboundAttached(0) }, time.Second, 5*time.Millisecond)
	reply := uuid.New()
	h.store.mu.Lock()
	h.store.messages[reply] = &models.ChatMessage{ID: reply, Message: "Hello!"}
	h.store.mu.Unlock()

	ctx, cancel := context.WithTimeout(h.ctx, 5*time.Second)
	defer cancel()
	h.svc.Drain(ctx, func(context.Context) {
		h.store.mu.Lock()
		defer h.store.mu.Unlock()
		for _, job := range h.store.jobs {
			job.Status, job.ResultID = models.JobStatusComplete, &reply
		}
	})

	require.NoError(t, ctx.Err(), "the drain ended with the turn")
	assert.Equal(t, []string{"Hello!"}, h.said())
}

// closingStore closes the queue once a tag is recorded, as a server that begins to stop just then.
type closingStore struct {
	*fakeStore
	svc *Service
}

func (s closingStore) RecordInboundDiscordMessage(ctx context.Context, in models.DiscordInbound) (*models.DiscordMessageLink, bool, error) {
	s.svc.turns.Close()
	return s.fakeStore.RecordInboundDiscordMessage(ctx, in)
}

func TestNoTurnStartsOnceTheServerIsStopping(t *testing.T) {
	for name, close := range map[string]func(*harness){
		"before the tag is recorded": func(h *harness) { h.svc.turns.Close() },
		"while it is":                func(h *harness) { h.svc.Store = closingStore{h.store, h.svc} },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.svc.defaults()
			close(h)
			h.svc.runInbound(h.ctx, []inboundWork{{target: *h.target, msg: h.tag("m1"), reason: TriggerMention}})

			assert.Zero(t, len(h.turns.started()))
			assert.Equal(t, []string{NoticeRestarted}, h.said())
		})
	}
}

// A post the stopping server gives up on is recorded as failed, or the next server would leave it.
func TestAPostGivenUpOnMayBeSentByTheNextServer(t *testing.T) {
	h := newHarness(t)
	h.svc.RetryBackoff = time.Hour
	h.discord.errs = []error{&net.OpError{Op: "dial", Err: errors.New("no route")}}
	h.svc.TurnTimeout = time.Minute
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.tag("m1"))
	require.Eventually(t, func() bool { return h.inboundAttached(0) }, time.Second, 5*time.Millisecond)
	posted := make(chan struct{})
	go func() {
		defer close(posted)
		h.reply(t, 0, "Hello!")
	}()
	require.Eventually(t, func() bool {
		h.discord.mu.Lock()
		defer h.discord.mu.Unlock()
		return len(h.discord.errs) == 0
	}, time.Second, 5*time.Millisecond)

	h.stop(t)
	<-posted

	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	for _, l := range h.store.links {
		if l.Direction == "outbound" {
			assert.Equal(t, models.DiscordLinkFailed, l.Status)
			return
		}
	}
	assert.Fail(t, "the post was never claimed")
}

// The owner asked for that reply to be posted, not for whichever comes next.
func TestAPostAskedForIsNotLeftToALaterReply(t *testing.T) {
	h := newHarness(t)
	h.stop(t)
	h.store.pending[h.target.Binding.ChatID] = []uuid.UUID{h.target.Binding.ID}

	h.svc.OnReply(h.ctx, replyhook.Event{UserID: h.target.Bot.OwnerID, ChatID: h.target.Binding.ChatID, MessageID: uuid.New()})

	assert.Empty(t, h.said())
	assert.Empty(t, h.store.pending)
}

// Its platform will not send it again, and nobody else has seen it.
func TestATagThatComesWhileStoppingIsAskedToAskAgain(t *testing.T) {
	h := newHarness(t)
	h.svc.defaults()
	h.svc.turns.Close()

	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.tag("m1"))

	assert.Equal(t, []string{NoticeRestarted}, h.said())
	assert.Len(t, h.store.links, 1, "recorded, so a second delivery is not answered")
}
