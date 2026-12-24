package discordrelay

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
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

// fakeDiscordAPI stands in for Discord's Create Message endpoint, behind the real REST client.
// Like Discord, it answers a repeated nonce from the same bot with the message it already
// created when enforce_nonce is set, and creates a second message otherwise.
type fakeDiscordAPI struct {
	mu       sync.Mutex
	messages []string          // the channel, oldest first
	byNonce  map[string]string // nonce -> message id
	requests int
	// afterAccept, when set, replaces the answer to an accepted request (its number, from 1):
	// the message exists, but the client does not learn so.
	afterAccept func(n int, req *http.Request) (*http.Response, error)
}

func httpAnswer(req *http.Request, status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Header: http.Header{},
		Body: io.NopCloser(strings.NewReader(body)), Request: req}
}

func (d *fakeDiscordAPI) RoundTrip(req *http.Request) (*http.Response, error) {
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	if media, params, _ := mime.ParseMediaType(req.Header.Get("Content-Type")); strings.HasPrefix(media, "multipart/") {
		part, err := multipart.NewReader(bytes.NewReader(raw), params["boundary"]).NextPart()
		if err != nil {
			return nil, err
		}
		if raw, err = io.ReadAll(part); err != nil { // payload_json comes first
			return nil, err
		}
	}
	var msg struct {
		Content      string `json:"content"`
		Nonce        string `json:"nonce"`
		EnforceNonce bool   `json:"enforce_nonce"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		return nil, err
	}
	d.mu.Lock()
	d.requests++
	n := d.requests
	if len(msg.Nonce) > 25 {
		d.mu.Unlock()
		return httpAnswer(req, http.StatusBadRequest, `{"message":"nonce too long"}`), nil
	}
	id, seen := d.byNonce[msg.Nonce]
	if !seen || !msg.EnforceNonce {
		d.messages = append(d.messages, msg.Content)
		id = fmt.Sprintf("d%d", len(d.messages))
		if msg.Nonce != "" {
			if d.byNonce == nil {
				d.byNonce = map[string]string{}
			}
			d.byNonce[msg.Nonce] = id
		}
	}
	d.mu.Unlock()
	if d.afterAccept != nil {
		if resp, err := d.afterAccept(n, req); resp != nil || err != nil {
			return resp, err
		}
	}
	return httpAnswer(req, http.StatusOK, `{"id":"`+id+`"}`), nil
}

func (d *fakeDiscordAPI) channel() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.messages...)
}

// overREST makes the harness post through the real REST client to api.
func (h *harness) overREST(t *testing.T, api *fakeDiscordAPI) {
	t.Helper()
	rest := NewREST()
	s, err := rest.session(h.target.Bot.Token)
	require.NoError(t, err)
	s.Client = &http.Client{Transport: api, Timeout: 100 * time.Millisecond}
	h.svc.Discord = rest
}

// Discord can take a message and the answer still be lost on the way back. The relay (and
// discordgo, on a 502) then sends it again; the channel must show it once (what-iff#694).
func TestAReplyWhoseAnswerIsLostIsPostedOnce(t *testing.T) {
	onFirst := func(f func(*http.Request) (*http.Response, error)) func(int, *http.Request) (*http.Response, error) {
		return func(n int, req *http.Request) (*http.Response, error) {
			if n > 1 {
				return nil, nil
			}
			return f(req)
		}
	}
	for name, lost := range map[string]func(*http.Request) (*http.Response, error){
		"the client times out": func(req *http.Request) (*http.Response, error) {
			<-req.Context().Done()
			return nil, req.Context().Err()
		},
		"the connection drops": func(*http.Request) (*http.Response, error) { return nil, io.ErrUnexpectedEOF },
		"the edge answers 502": func(req *http.Request) (*http.Response, error) {
			return httpAnswer(req, http.StatusBadGateway, "bad gateway"), nil
		},
		"the edge answers 504": func(req *http.Request) (*http.Response, error) {
			return httpAnswer(req, http.StatusGatewayTimeout, "timeout"), nil
		},
		"the body is cut short": func(req *http.Request) (*http.Response, error) {
			return httpAnswer(req, http.StatusOK, `{"id":`), nil
		},
	} {
		for _, withFile := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, file %v", name, withFile), func(t *testing.T) {
				h := newHarness(t)
				api := &fakeDiscordAPI{afterAccept: onFirst(lost)}
				h.overREST(t, api)
				replyID := uuid.New()
				reply := &models.ChatMessage{ID: replyID, Message: "only once"}
				if withFile {
					h.svc.Files = fakeFiles{"k": []byte("png")}
					reply.Attachments = []*models.FileAttachment{{ID: uuid.New(), Name: "a.png", S3Key: "k", FileType: "image/png"}}
				}
				h.store.messages[replyID] = reply

				h.svc.post(h.ctx, *h.target, replyhook.Event{MessageID: replyID}, "c", "m1", nil)

				assert.Equal(t, []string{"only once"}, api.channel())
				out := h.store.outbound()
				require.Len(t, out, 1)
				assert.Equal(t, models.DiscordLinkSent, out[0].Status)
				assert.Equal(t, []string{"d1"}, out[0].PostedMessageIDs, "the message Discord kept is the one recorded")
			})
		}
	}
}

// The parts of one reply, and equal replies, are different messages: none may be taken for a
// repeat of another.
func TestEqualPartsAndRepliesAreAllPosted(t *testing.T) {
	h := newHarness(t)
	api := &fakeDiscordAPI{}
	h.overREST(t, api)
	para := strings.Repeat("a", 1990)
	for range 2 {
		id := uuid.New()
		h.store.messages[id] = &models.ChatMessage{ID: id, Message: para + "\n\n" + para}
		h.svc.post(h.ctx, *h.target, replyhook.Event{MessageID: id}, "c", "", nil)
	}
	assert.Equal(t, []string{para, para, para, para}, api.channel())
}

// Two sends of one reply at the same moment (its inbound tag and an armed post racing, or two
// API instances): the first to claim it posts it.
func TestTwoSendsAtOncePostTheReplyOnce(t *testing.T) {
	h := newHarness(t)
	replyID := uuid.New()
	h.store.messages[replyID] = &models.ChatMessage{ID: replyID, Message: "x"}
	hold := make(chan struct{})
	h.discord.hold = hold

	first := make(chan struct{})
	go func() {
		defer close(first)
		h.svc.post(h.ctx, *h.target, replyhook.Event{MessageID: replyID}, "c", "", nil)
	}()
	require.Eventually(t, func() bool { return len(h.store.outbound()) == 1 }, time.Second, time.Millisecond)
	second := make(chan struct{})
	go func() {
		defer close(second)
		h.svc.post(h.ctx, *h.target, replyhook.Event{MessageID: replyID}, "c", "", nil)
	}()
	select {
	case <-second:
	case <-time.After(50 * time.Millisecond): // it is sending too: let both finish
	}
	close(hold)
	<-first
	<-second
	assert.Len(t, h.discord.allPosts(), 1)
}

// The orphan race end to end: the reply finishes before the tag's link is attached, while the
// persona also called post_to_discord for its own channel.
func TestAReplyThatBeatsItsLinkWithAPostArmedIsPostedOnce(t *testing.T) {
	h := newHarness(t)
	chatID, bindingID := h.target.Binding.ChatID, h.target.Binding.ID
	userMsg, replyID := uuid.New(), uuid.New()
	h.store.messages[replyID] = &models.ChatMessage{ID: replyID, Message: "x"}
	h.store.pending[chatID] = []uuid.UUID{bindingID}
	h.svc.turns.MarkActive(chatID)
	link, _, err := h.store.RecordInboundDiscordMessage(h.ctx, models.DiscordInbound{BindingID: bindingID, DiscordMessageID: "m1", DiscordChannelID: "c"})
	require.NoError(t, err)
	hold := make(chan struct{})
	h.discord.hold = hold

	first := make(chan struct{})
	go func() {
		defer close(first)
		h.svc.OnReply(h.ctx, replyhook.Event{UserID: h.target.Bot.OwnerID, ChatID: chatID, MessageID: replyID, TriggerMessageID: &userMsg})
	}()
	require.Eventually(t, func() bool { return len(h.store.outbound()) == 1 }, time.Second, time.Millisecond, "the armed post is being sent")
	// runInbound attaches the link and takes the orphan.
	require.NoError(t, h.store.AttachDiscordLinkMessage(h.ctx, link.ID, userMsg))
	ev, ok := h.svc.takeOrphan(userMsg)
	require.True(t, ok)
	second := make(chan struct{})
	go func() {
		defer close(second)
		h.svc.OnReply(h.ctx, ev)
	}()
	select {
	case <-second:
	case <-time.After(50 * time.Millisecond):
	}
	close(hold)
	<-first
	<-second
	assert.Len(t, h.discord.allPosts(), 1)
}

// GPT writes a commentary message before a tool call, then an answer that restates it. The app
// folds the first away, so Discord must not show both.
func TestFoldedNarrationIsNotPosted(t *testing.T) {
	h := newHarness(t)
	notes := "The library opens at nine on Saturday; let me double-check.\n\n"
	answer := "The library opens at nine on Saturday."
	replyID := uuid.New()
	h.store.messages[replyID] = &models.ChatMessage{ID: replyID, Origin: models.MessageOriginAssistant, Message: notes + answer,
		FinalRoundOffset: len(notes), PreambleCommentary: true}
	h.svc.post(h.ctx, *h.target, replyhook.Event{MessageID: replyID}, "c", "", nil)
	assert.Equal(t, []post{{channel: "c", parts: []string{answer}}}, h.discord.allPosts())
}

// Both ways a rate limit is waited for, Discord's refusal and the budget its last answer said is used
// up, end with the context, so that a stopping server can still record that nothing was sent.
func TestAPostWaitingForARateLimitIsGivenUpInTime(t *testing.T) {
	limited := func(req *http.Request, status int, body string) *http.Response {
		resp := httpAnswer(req, status, body)
		resp.Header = http.Header{"X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Reset-After": {"3600"}}
		return resp
	}
	for name, tt := range map[string]struct {
		answer func(*http.Request) *http.Response
		before int // messages that went out first
	}{
		"refused": {answer: func(req *http.Request) *http.Response {
			return httpAnswer(req, http.StatusTooManyRequests, `{"message":"slow down","retry_after":3600}`)
		}},
		"used up": {before: 1, answer: func(req *http.Request) *http.Response { return limited(req, http.StatusOK, `{"id":"d1"}`) }},
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			rest := NewREST()
			rest.Client = &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
				calls++
				return tt.answer(req), nil
			})}
			for range tt.before {
				_, err := rest.Post(t.Context(), "tok", "c", "", []string{"first"}, []string{"n0"}, nil, nil)
				require.NoError(t, err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
			defer cancel()

			ids, err := rest.Post(ctx, "tok", "c", "", []string{"hello"}, []string{"n1"}, nil, nil)

			assert.Empty(t, ids)
			assert.ErrorIs(t, err, context.DeadlineExceeded)
			assert.True(t, notTaken(err), "another server may send it")
			assert.Equal(t, 1, calls)
		})
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
