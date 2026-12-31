package discordrelay

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/replyhook"
)

// fakeBackground answers every listening check with answer, and keeps what it was asked.
type fakeBackground struct {
	mu     sync.Mutex
	answer string
	err    error
	calls  []models.BackgroundCall
	// hold, when set, keeps each call waiting until it is closed.
	hold   chan struct{}
	panics bool
}

func (b *fakeBackground) CallSimple(_ context.Context, req models.BackgroundCall) (string, error) {
	b.mu.Lock()
	b.calls = append(b.calls, req)
	hold := b.hold
	b.mu.Unlock()
	if hold != nil {
		<-hold
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.panics {
		panic("cannot read this")
	}
	return b.answer, b.err
}

func (b *fakeBackground) asked() []models.BackgroundCall {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]models.BackgroundCall(nil), b.calls...)
}

// listening turns listening on in the harness's channel with fast timings, and answers its
// checks with answer.
func (h *harness) listening(t *testing.T, answer string) *fakeBackground {
	t.Helper()
	bg := &fakeBackground{answer: answer}
	h.svc.Background = bg
	h.svc.Listening = ListenTiming{Recent: time.Minute, LullRecent: 20 * time.Millisecond, MaxRecent: 200 * time.Millisecond,
		LullQuiet: 20 * time.Millisecond, MaxQuiet: 200 * time.Millisecond, Gap: time.Nanosecond, Keep: time.Minute}
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	h.target.Binding.Listen = true
	h.target.Binding.ListenDailyChecks = 20
	return bg
}

// chatter is an untagged message in the bound channel.
func (h *harness) chatter(id, author, content string) InboundMessage {
	return InboundMessage{ID: id, GuildID: "g", ChannelID: "c", AuthorID: author, AuthorName: "user" + author, Content: content}
}

func TestOnlyTheOneWordJoinJoins(t *testing.T) {
	for _, answer := range []string{"JOIN", " join\n", "JOIN.", `"JOIN"`, "**JOIN**", "`JOIN`"} {
		assert.True(t, saysJoin(answer), "%q", answer)
	}
	for _, answer := range []string{"", "WAIT", "JOINING", "JOINED", "JOIN or WAIT", "JOIN: they asked a question", "Don't JOIN"} {
		assert.False(t, saysJoin(answer), "%q", answer)
	}
}

func TestListeningJoinsTheConversationAfterALull(t *testing.T) {
	h := newHarness(t)
	h.store.personaName = "Vix"
	bg := h.listening(t, "JOIN")

	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.chatter("m1", "222", "anyone know a good pasta recipe?"))
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.chatter("m2", "333", "carbonara, obviously"))
	h.reply(t, 0, "Cacio e pepe, if you ask me.")

	turns := h.turns.started()
	require.Len(t, turns, 1)
	assert.Contains(t, turns[0].Message.Message, "anyone know a good pasta recipe?")
	assert.Contains(t, turns[0].Message.Message, "carbonara, obviously")
	asked := bg.asked()
	require.Len(t, asked, 1, "one check for the lull, not one per message")
	assert.Contains(t, asked[0].Instructions, "Vix")
	assert.Equal(t, h.target.Bot.OwnerID, asked[0].UserID)
	assert.Equal(t, TurnSource, asked[0].Source)
	assert.True(t, strings.HasPrefix(turns[0].Message.Message, listenNote), "the persona is told nobody tagged it")
	require.Eventually(t, func() bool { return len(h.discord.allPosts()) == 1 }, time.Second, 5*time.Millisecond)
	assert.Empty(t, h.discord.allPosts()[0].replyTo, "an ordinary message, not a reply that pings the last speaker")
}

func TestATagDuringACheckStopsItsJoin(t *testing.T) {
	h := newHarness(t)
	bg := h.listening(t, "JOIN")
	hold := make(chan struct{})
	bg.hold = hold

	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.chatter("m1", "222", "anyone around?"))
	require.Eventually(t, func() bool { return len(bg.asked()) == 1 }, time.Second, 5*time.Millisecond, "the check is running")
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.tag("m2"))
	h.reply(t, 0, "hi!")
	close(hold)
	assert.Never(t, func() bool { return len(h.turns.started()) > 1 }, 200*time.Millisecond, 5*time.Millisecond,
		"the tag answered the place, so the check's JOIN is dropped")
}

func TestAWaitedConversationIsForgottenOnceItExpires(t *testing.T) {
	h := newHarness(t)
	bg := h.listening(t, "WAIT")
	h.svc.Listening.Keep = 100 * time.Millisecond

	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.chatter("m1", "222", "quiet day"))
	require.Eventually(t, func() bool { return len(bg.asked()) == 1 }, time.Second, 5*time.Millisecond)
	require.Eventually(t, func() bool {
		h.svc.listenMu.Lock()
		defer h.svc.listenMu.Unlock()
		return len(h.svc.listening) == 0
	}, time.Second, 5*time.Millisecond, "nothing is kept past Keep, even when the channel goes quiet")
}

func TestListeningWaitsAndOffersTheWholeConversationNextTime(t *testing.T) {
	h := newHarness(t)
	bg := h.listening(t, "WAIT")

	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.chatter("m1", "222", "morning all"))
	require.Eventually(t, func() bool { return len(bg.asked()) == 1 }, time.Second, 5*time.Millisecond)
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.chatter("m2", "333", "morning!"))
	require.Eventually(t, func() bool { return len(bg.asked()) == 2 }, time.Second, 5*time.Millisecond)

	h.noTurnStarted(t)
	assert.Contains(t, bg.asked()[1].Input, "morning all", "a waited-on message stays as context")
	assert.Contains(t, bg.asked()[1].Input, "morning!")
}

func TestListeningIsOffByDefault(t *testing.T) {
	h := newHarness(t)
	bg := &fakeBackground{answer: "JOIN"}
	h.svc.Background = bg
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.chatter("m1", "222", "hello?"))
	assert.Never(t, func() bool { return len(bg.asked()) > 0 }, 100*time.Millisecond, 5*time.Millisecond, "the switch is off")
}

func TestListeningStopsAtTheDailyCap(t *testing.T) {
	h := newHarness(t)
	bg := h.listening(t, "WAIT")
	h.store.mu.Lock()
	h.target.Binding.ListenDailyChecks = 1
	h.store.mu.Unlock()
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.chatter("m1", "222", "hello?"))
	require.Eventually(t, func() bool { return len(bg.asked()) == 1 }, time.Second, 5*time.Millisecond)
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.chatter("m2", "222", "anyone?"))
	assert.Never(t, func() bool { return len(bg.asked()) > 1 }, 150*time.Millisecond, 5*time.Millisecond, "the day's one check is used")
}

func TestListeningSkipsPeopleTheBindingDoesNotAnswer(t *testing.T) {
	h := newHarness(t)
	bg := h.listening(t, "JOIN")
	h.store.mu.Lock()
	h.target.Binding.DenyUserIDs = []string{"999"}
	h.store.mu.Unlock()

	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.chatter("m1", "999", "secret plans"))
	assert.Never(t, func() bool { return len(bg.asked()) > 0 }, 100*time.Millisecond, 5*time.Millisecond)
	bot := h.chatter("m2", "444", "beep")
	bot.AuthorIsBot = true
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, bot)
	assert.Never(t, func() bool { return len(bg.asked()) > 0 }, 100*time.Millisecond, 5*time.Millisecond, "other bots only with answer_agents")
}

func TestATagAnswersThePlaceSoItsConversationIsNotCheckedAgain(t *testing.T) {
	h := newHarness(t)
	bg := h.listening(t, "JOIN")
	h.svc.Listening.LullQuiet = 150 * time.Millisecond

	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.chatter("m1", "222", "so anyway"))
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.tag("m2"))
	h.reply(t, 0, "hi!")
	assert.Never(t, func() bool { return len(bg.asked()) > 0 }, 250*time.Millisecond, 5*time.Millisecond)
	require.Len(t, h.turns.started(), 1)
}

func TestJoiningPingsNobodyWhenANoteIsWaiting(t *testing.T) {
	h := newHarness(t)
	h.listening(t, "JOIN")
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.tag("m1"))
	h.reply(t, 0, "hi alice")
	h.svc.HandleDelete(h.ctx, h.target.Bot.ID, DeletedMessages{ChannelID: "c", IDs: []string{"m1"}})

	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.chatter("m2", "333", "are hot dogs sandwiches?"))
	h.replyToTurn(t, 1, "No.")
	prompt := h.turns.started()[1].Message.Message
	assert.True(t, strings.HasPrefix(prompt, listenNote), prompt)
	assert.Contains(t, prompt, "was deleted", "the note still reaches the persona")
	require.Eventually(t, func() bool { return len(h.discord.allPosts()) == 2 }, time.Second, 5*time.Millisecond)
	assert.Empty(t, h.discord.allPosts()[1].replyTo, "an ordinary message, not a reply")
}

func TestATagTakesTheOverheardConversationAlong(t *testing.T) {
	h := newHarness(t)
	bg := h.listening(t, "JOIN")
	h.svc.Listening.LullQuiet = time.Hour
	h.svc.Listening.MaxQuiet = time.Hour

	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.chatter("m1", "333", "random thought: are hot dogs sandwiches?"))
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.tag("m2"))
	h.reply(t, 0, "Not a sandwich.")

	turns := h.turns.started()
	require.Len(t, turns, 1)
	prompt := turns[0].Message.Message
	assert.True(t, strings.HasPrefix(prompt, fmt.Sprintf(listenTagNote, 2)), "the persona is told which message addressed it")
	assert.Contains(t, prompt, "are hot dogs sandwiches?")
	assert.Contains(t, prompt, "hello")
	assert.Empty(t, bg.asked(), "no check: the tag answered the place")
	require.Eventually(t, func() bool { return len(h.discord.allPosts()) == 1 }, time.Second, 5*time.Millisecond)
	assert.Equal(t, "m2", h.discord.allPosts()[0].replyTo, "the reply still goes to the tag")
}

// Overheard files must not take the room of the tag's own, and the newest of them come first.
func TestATagsOwnFilesComeBeforeTheNewestOverheardOnes(t *testing.T) {
	h := newHarness(t)
	h.listening(t, "JOIN")
	h.svc.Listening.LullQuiet = time.Hour
	h.svc.Listening.MaxQuiet = time.Hour
	h.withFiles()

	for i := range MaxInboundAttachments {
		msg := h.chatter(fmt.Sprintf("m%d", i), "333", "look at this")
		msg.Attachments = []Attachment{{Filename: fmt.Sprintf("holiday%d.png", i), URL: "u"}}
		h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, msg)
	}
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.tagWithFiles("m9", Attachment{Filename: "question.png", URL: "u"}))

	msg := h.startedMessage(t)
	var names []string
	for _, a := range msg.Attachments {
		names = append(names, a.Name)
	}
	assert.Equal(t, []string{"holiday1.png", "holiday2.png", "holiday3.png", "holiday4.png", "question.png"}, names,
		"only the oldest is left out, and the rest keep the conversation's order")
	assert.Contains(t, msg.Message, `[File "holiday0.png" was not added: at most 5 files are added at a time]`)
}

func TestAPictureWithoutAWordIsKeptForATagButGetsNoCheckOfItsOwn(t *testing.T) {
	h := newHarness(t)
	bg := h.listening(t, "JOIN")
	h.withFiles()

	picture := h.chatter("m1", "333", "")
	picture.Attachments = []Attachment{{Filename: "cat.png", URL: "u"}}
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, picture)
	assert.Never(t, func() bool { return len(bg.asked()) > 0 }, 150*time.Millisecond, 5*time.Millisecond)

	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.tag("m2"))
	msg := h.startedMessage(t)
	require.Len(t, msg.Attachments, 1)
	assert.Equal(t, "cat.png", msg.Attachments[0].Name)
}

func TestChatterDuringAReplyWaitsForItThenGetsItsCheck(t *testing.T) {
	h := newHarness(t)
	bg := h.listening(t, "WAIT")

	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.tag("m1"))
	require.Eventually(t, func() bool { return len(h.turns.started()) == 1 }, time.Second, 5*time.Millisecond)
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.chatter("m2", "333", "and what about Y?"))
	assert.Never(t, func() bool { return len(bg.asked()) > 0 }, 150*time.Millisecond, 5*time.Millisecond,
		"no check while the tag's reply is on its way: it may answer this, and a JOIN would land behind it")

	h.reply(t, 0, "X is fine.")
	require.Eventually(t, func() bool { return len(bg.asked()) == 1 }, time.Second, 5*time.Millisecond,
		"once the reply is out, what was said while it was typing still gets its check")
	assert.Contains(t, bg.asked()[0].Input, "and what about Y?")
}

func TestAFollowUpIsCheckedEvenWhenItsTimerFiresDuringTheReply(t *testing.T) {
	h := newHarness(t)
	bg := h.listening(t, "WAIT")
	// The follow-up's latest check time passes while the reply is still on its way, so its timer
	// fires while the place is busy: it must try again rather than wait for another message.
	h.svc.Listening.MaxQuiet, h.svc.Listening.MaxRecent = time.Millisecond, time.Millisecond

	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.tag("m1"))
	require.Eventually(t, func() bool { return len(h.turns.started()) == 1 }, time.Second, 5*time.Millisecond)
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.chatter("m2", "333", "and what about Y?"))
	time.Sleep(50 * time.Millisecond)
	assert.Empty(t, bg.asked(), "no check while the reply is on its way")
	h.reply(t, 0, "X is fine.")
	require.Eventually(t, func() bool { return len(bg.asked()) == 1 }, time.Second, 5*time.Millisecond)
}

func TestContextIsDroppedWithTheNameThatCarriedIt(t *testing.T) {
	h := newHarness(t)
	h.store.personaName = "Vix"
	h.setAnswerName(true)
	bg := h.listening(t, "JOIN")
	h.svc.Listening.LullQuiet, h.svc.Listening.MaxQuiet = time.Hour, time.Hour

	// A tag's turn keeps the thread busy, so what follows waits in the queue.
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.tag("m1"))
	require.Eventually(t, func() bool { return len(h.turns.started()) == 1 }, time.Second, 5*time.Millisecond)
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.chatter("m2", "333", "pizza tonight?"))
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.named("m3", "what do you think, vix?"))
	h.setAnswerName(false)
	h.reply(t, 0, "hi")

	assert.Never(t, func() bool { return len(h.turns.started()) > 1 }, 200*time.Millisecond, 5*time.Millisecond,
		"without the name that carried it, the overheard message is not a turn of its own")
	assert.Empty(t, bg.asked())
}

func TestContextIsDroppedWhenItsTagWasAlreadyAnswered(t *testing.T) {
	h := newHarness(t)
	bg := h.listening(t, "JOIN")
	h.svc.Listening.LullQuiet, h.svc.Listening.MaxQuiet = time.Hour, time.Hour

	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.tag("m1"))
	require.Eventually(t, func() bool { return len(h.turns.started()) == 1 }, time.Second, 5*time.Millisecond)
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.chatter("m2", "333", "pizza tonight?"))
	// Discord redelivers the tag after the relay forgot taking it (a restart): it takes the chatter
	// along, then turns out to be answered already.
	h.svc.edits.mu.Lock()
	h.svc.edits.tagged = nil
	h.svc.edits.mu.Unlock()
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.tag("m1"))
	h.reply(t, 0, "hi")

	assert.Never(t, func() bool { return len(h.turns.started()) > 1 }, 200*time.Millisecond, 5*time.Millisecond,
		"the overheard message is not answered on its own")
	assert.Empty(t, bg.asked())
}

func TestABotThisInstanceNoLongerHoldsSpendsNoCheck(t *testing.T) {
	h := newHarness(t)
	bg := h.listening(t, "JOIN")
	h.svc.Connected = func(uuid.UUID) bool { return false }

	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.chatter("m1", "222", "anyone?"))
	assert.Never(t, func() bool { return len(bg.asked()) > 0 }, 150*time.Millisecond, 5*time.Millisecond)
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	assert.Zero(t, h.store.listenChecks[h.target.Binding.ID], "no check spent")
}

func TestARegeneratedListeningReplyIsStillAnOrdinaryMessage(t *testing.T) {
	h := newHarness(t)
	h.listening(t, "JOIN")
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.chatter("m1", "222", "anyone know a good pasta recipe?"))
	h.reply(t, 0, "Cacio e pepe.")
	require.Eventually(t, func() bool { return len(h.discord.allPosts()) == 1 }, time.Second, 5*time.Millisecond)

	// A regenerated reply: a new message for the same saved trigger.
	trigger := h.triggerFor(0)
	replyID := uuid.New()
	h.store.mu.Lock()
	h.store.messages[replyID] = &models.ChatMessage{ID: replyID, ChatID: h.target.Binding.ChatID, Message: "Carbonara."}
	h.store.mu.Unlock()
	h.svc.OnReply(h.ctx, replyhook.Event{UserID: h.target.Bot.OwnerID, ChatID: h.target.Binding.ChatID, MessageID: replyID, TriggerMessageID: &trigger})
	require.Eventually(t, func() bool { return len(h.discord.allPosts()) == 2 }, time.Second, 5*time.Millisecond)
	assert.Empty(t, h.discord.allPosts()[1].replyTo, "still an ordinary message: nobody is pinged")
}

func TestAFailedListeningTurnPostsNoNotice(t *testing.T) {
	h := newHarness(t)
	bg := h.listening(t, "JOIN")
	h.turns.mu.Lock()
	h.turns.err = errors.New("out of credit")
	h.turns.mu.Unlock()

	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.chatter("m1", "222", "what's up"))
	require.Eventually(t, func() bool { return len(bg.asked()) == 1 }, time.Second, 5*time.Millisecond)
	assert.Never(t, func() bool { return len(h.discord.allPosts()) > 0 }, 150*time.Millisecond, 5*time.Millisecond,
		"nobody asked the bot, so nobody is told it could not answer")
}

func TestListeningGoesOnAfterACheckThatPanics(t *testing.T) {
	h := newHarness(t)
	bg := h.listening(t, "JOIN")
	bg.panics = true
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.chatter("m1", "222", "hm"))
	require.Eventually(t, func() bool { return len(bg.asked()) == 1 }, time.Second, 5*time.Millisecond)

	bg.mu.Lock()
	bg.panics = false
	bg.mu.Unlock()
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.chatter("m2", "222", "anyone?"))
	h.reply(t, 0, "Here.")
	assert.Contains(t, h.turns.started()[0].Message.Message, "anyone?")
}

// A panic is recovered further up, so it must not leave the lock that every tag and check takes.
func TestAPanicUnderTheListeningLockLetsItGo(t *testing.T) {
	h := newHarness(t)
	h.svc.defaults()
	counts := h.svc.turns.Counts
	h.svc.turns.Counts = func(inboundWork) bool { panic("cannot count this") }
	require.Panics(t, func() { h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.tag("m1")) })
	require.True(t, h.svc.listenMu.TryLock(), "a tag")
	h.svc.listenMu.Unlock()

	require.Panics(t, func() { h.svc.checkListen(h.ctx, "no such place", nil, 0) })
	require.True(t, h.svc.listenMu.TryLock(), "a check")
	h.svc.listenMu.Unlock()

	h.svc.turns.Counts = counts
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.tag("m2"))
	h.reply(t, 0, "Here.")
}

func TestListeningDoesNotCheckWhenTheModelFails(t *testing.T) {
	h := newHarness(t)
	bg := h.listening(t, "")
	bg.err = fmt.Errorf("no model")
	h.svc.HandleInbound(h.ctx, h.target.Bot.ID, testBotUser, h.chatter("m1", "222", "hm"))
	require.Eventually(t, func() bool { return len(bg.asked()) == 1 }, time.Second, 5*time.Millisecond)
	h.noTurnStarted(t)
}
