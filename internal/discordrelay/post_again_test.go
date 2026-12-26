package discordrelay

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/replyhook"
)

// refusingAPI answers every request the same way without taking it, until it is let go.
type refusingAPI struct {
	api    *fakeDiscordAPI
	answer func(*http.Request) (*http.Response, error)
	// after is how many requests reach Discord before the refusals start.
	after int
}

func (r *refusingAPI) RoundTrip(req *http.Request) (*http.Response, error) {
	if r.answer != nil && r.after <= 0 {
		return r.answer(req)
	}
	r.after--
	return r.api.RoundTrip(req)
}

func dialRefused(*http.Request) (*http.Response, error) {
	return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
}

// overOutage makes the harness post through the real REST client to a Discord that is down.
func (h *harness) overOutage(t *testing.T, r *refusingAPI) {
	t.Helper()
	h.overREST(t, r.api)
	s, err := h.svc.Discord.(*REST).session(h.target.Bot.Token)
	require.NoError(t, err)
	s.Client = &http.Client{Transport: r}
}

func (h *harness) armedHook(replyID uuid.UUID) {
	h.store.mu.Lock()
	h.store.pending[h.target.Binding.ChatID] = []uuid.UUID{h.target.Binding.ID}
	h.store.mu.Unlock()
	h.svc.OnReply(h.ctx, replyhook.Event{UserID: h.target.Bot.OwnerID, ChatID: h.target.Binding.ChatID, MessageID: replyID})
}

// reconnect has the owner fix the channel a refused post marked broken: until then nothing is
// posted there.
func (h *harness) reconnect() {
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	h.target.Binding.Status = models.DiscordBindingActive
}

// A post that certainly left nothing in Discord is posted by the next hook, once.
func TestAFailedReplyIsPostedByALaterHook(t *testing.T) {
	status := func(code int) func(*http.Request) (*http.Response, error) {
		return func(req *http.Request) (*http.Response, error) { return httpAnswer(req, code, `{"message":"x"}`), nil }
	}
	requests := 0
	badGatewayThenDown := func(req *http.Request) (*http.Response, error) {
		if requests++; requests == 1 {
			return status(http.StatusBadGateway)(req)
		}
		return dialRefused(req)
	}
	for name, tt := range map[string]struct {
		answer func(*http.Request) (*http.Response, error)
		again  bool
	}{
		"no connection":             {dialRefused, true},
		"refused":                   {status(http.StatusBadRequest), true},
		"a 502":                     {status(http.StatusBadGateway), false},
		"a 502, then no connection": {badGatewayThenDown, false},
		"a 503":                     {status(http.StatusServiceUnavailable), false},
		"the answer is cut":         {func(*http.Request) (*http.Response, error) { return nil, io.ErrUnexpectedEOF }, false},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			discord := &refusingAPI{api: &fakeDiscordAPI{}, answer: tt.answer}
			h.overOutage(t, discord)
			replyID := uuid.New()
			h.store.messages[replyID] = &models.ChatMessage{ID: replyID, Message: "hello"}

			h.armedHook(replyID)
			assert.Empty(t, discord.api.channel())
			discord.answer = nil // Discord is back
			h.armedHook(replyID)
			h.armedHook(replyID)

			out := h.store.outbound()
			require.Len(t, out, 1)
			if tt.again {
				assert.Equal(t, []string{"hello"}, discord.api.channel())
				assert.Equal(t, models.DiscordLinkSent, out[0].Status)
			} else {
				assert.Empty(t, discord.api.channel(), "Discord may have taken it")
				assert.Equal(t, models.DiscordLinkPending, out[0].Status)
			}
		})
	}
}

// An earlier attempt that may have gone through counts, whatever the last one says.
func TestAnEarlierLostAnswerKeepsTheClaim(t *testing.T) {
	h := newHarness(t)
	replyID := uuid.New()
	h.store.messages[replyID] = &models.ChatMessage{ID: replyID, Message: "hello"}
	h.discord.errs = []error{context.DeadlineExceeded, ErrNoAccess}
	h.svc.post(h.ctx, *h.target, replyhook.Event{MessageID: replyID}, "c", "", nil)
	h.svc.post(h.ctx, *h.target, replyhook.Event{MessageID: replyID}, "c", "", nil)
	assert.Empty(t, h.discord.allPosts())
	assert.Equal(t, models.DiscordLinkPending, h.store.outbound()[0].Status)
}

// The parts that went out are not sent again, and the rest goes where they went.
func TestAReplySentPartwayIsFinishedByALaterHook(t *testing.T) {
	h := newHarness(t)
	discord := &refusingAPI{api: &fakeDiscordAPI{}, answer: dialRefused, after: 1}
	h.overOutage(t, discord)
	a, b := strings.Repeat("a", 1990), strings.Repeat("b", 1990)
	replyID := uuid.New()
	h.store.messages[replyID] = &models.ChatMessage{ID: replyID, Message: a + "\n\n" + b}

	h.svc.post(h.ctx, *h.target, replyhook.Event{MessageID: replyID}, "thread", "m1", nil)
	assert.Equal(t, []string{a}, discord.api.channel())
	out := h.store.outbound()
	require.Len(t, out, 1)
	assert.Equal(t, models.DiscordLinkFailed, out[0].Status)

	h.svc.Discord = h.discord // from here on, record where it posts
	h.armedHook(replyID)
	h.armedHook(replyID)
	assert.Equal(t, []post{{channel: "thread", parts: []string{b}}}, h.discord.allPosts())
	out = h.store.outbound()
	assert.Equal(t, models.DiscordLinkSent, out[0].Status)
	assert.Len(t, out[0].PostedMessageIDs, 2)
}

// Who can be tagged may change before a later hook finishes a reply. The parts are still cut in the
// same places, so nothing is lost or said twice.
func TestAReplyFinishedLaterIsCutTheSameWay(t *testing.T) {
	h := newHarness(t)
	h.target.Binding.AnswerAgents = true
	first, second := strings.Repeat("a", 1981)+" @Magpie", "And then, @Magpie, the rest. "+strings.Repeat("b", 1500)
	replyID := uuid.New()
	h.store.messages[replyID] = &models.ChatMessage{ID: replyID, Message: first + "\n\n" + second}
	ev := replyhook.Event{UserID: h.target.Bot.OwnerID, ChatID: h.target.Binding.ChatID, MessageID: replyID}

	h.discord.errs, h.discord.partial = []error{ErrNoAccess}, 1
	h.svc.post(h.ctx, *h.target, ev, "c", "", nil)
	h.reconnect()
	h.store.peers = []models.DiscordMentionable{{UserID: "123456789012345678", Name: "Magpie", Bot: true}}
	h.svc.post(h.ctx, *h.target, ev, "c", "", nil)

	var sent []string
	for _, p := range h.discord.allPosts() {
		sent = append(sent, p.parts...)
	}
	assert.Equal(t, []string{first, strings.Replace(second, "@Magpie", "<@123456789012345678>", 1)}, sent)
}

// A later hook that does not know what the reply answers cannot ask the loop guard, so it tags nobody.
func TestAReplyFinishedWithoutItsQuestionTagsNobody(t *testing.T) {
	h := newHarness(t)
	h.target.Binding.AnswerAgents = true
	h.store.peers = []models.DiscordMentionable{{UserID: "999", Name: "Magpie", Bot: true}}
	replyID := uuid.New()
	h.store.messages[replyID] = &models.ChatMessage{ID: replyID, Message: "@Magpie?"}
	ev := replyhook.Event{UserID: h.target.Bot.OwnerID, ChatID: h.target.Binding.ChatID, MessageID: replyID}
	answered := &models.DiscordMessageLink{ID: uuid.New(), BindingID: h.target.Binding.ID, AuthorID: "222", AgentDepth: 3}

	h.discord.errs = []error{ErrNoAccess}
	h.svc.post(h.ctx, *h.target, ev, "c", "", answered)
	h.reconnect()
	h.svc.post(h.ctx, *h.target, ev, "c", "", nil)

	posts := h.discord.allPosts()
	require.NotEmpty(t, posts)
	assert.Equal(t, []string{"@Magpie?"}, posts[len(posts)-1].parts)
}

// The reply was edited shorter meanwhile: everything it has now went out.
func TestAReplySentPartwayAndCutShortIsDone(t *testing.T) {
	h := newHarness(t)
	replyID := uuid.New()
	h.store.messages[replyID] = &models.ChatMessage{ID: replyID, Message: strings.Repeat("a", 4100)}
	h.discord.errs, h.discord.partial = []error{ErrNoAccess}, 2
	h.svc.post(h.ctx, *h.target, replyhook.Event{MessageID: replyID}, "c", "", nil)
	require.Len(t, h.discord.allPosts(), 2)
	h.reconnect()
	h.store.messages[replyID].Message = "short"
	h.svc.post(h.ctx, *h.target, replyhook.Event{MessageID: replyID}, "c", "", nil)
	assert.Len(t, h.discord.allPosts(), 2)
	assert.Equal(t, models.DiscordLinkSent, h.store.outbound()[0].Status)
}
