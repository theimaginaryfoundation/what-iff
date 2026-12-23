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

// The reply was edited shorter meanwhile: everything it has now went out.
func TestAReplySentPartwayAndCutShortIsDone(t *testing.T) {
	h := newHarness(t)
	replyID := uuid.New()
	h.store.messages[replyID] = &models.ChatMessage{ID: replyID, Message: strings.Repeat("a", 4100)}
	h.discord.errs, h.discord.partial = []error{ErrNoAccess}, 2
	h.svc.post(h.ctx, *h.target, replyhook.Event{MessageID: replyID}, "c", "", nil)
	require.Len(t, h.discord.allPosts(), 2)
	h.store.messages[replyID].Message = "short"
	h.svc.post(h.ctx, *h.target, replyhook.Event{MessageID: replyID}, "c", "", nil)
	assert.Len(t, h.discord.allPosts(), 2)
	assert.Equal(t, models.DiscordLinkSent, h.store.outbound()[0].Status)
}
