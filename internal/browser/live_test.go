package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

type viewer struct {
	t        *testing.T
	ws       *websocket.Conn
	messages chan map[string]any
	pictures chan []byte
}

func (r *rig) view() *viewer {
	r.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r.t.Cleanup(cancel)
	session, err := r.service.Get(ctx, r.user, r.chat)
	require.NoError(r.t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		ws, err := (&websocket.Upgrader{}).Upgrade(w, q, nil)
		if err == nil {
			r.service.Live(ctx, ws, session)
		}
	}))
	r.t.Cleanup(srv.Close)
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	require.NoError(r.t, err)
	r.t.Cleanup(func() { _ = ws.Close() })
	v := &viewer{t: r.t, ws: ws, messages: make(chan map[string]any, 200), pictures: make(chan []byte, 200)}
	go func() {
		defer close(v.messages)
		for {
			kind, data, err := ws.ReadMessage()
			if err != nil {
				return
			}
			if kind == websocket.BinaryMessage {
				v.pictures <- data
				continue
			}
			var m map[string]any
			_ = json.Unmarshal(data, &m)
			v.messages <- m
		}
	}()
	return v
}

func (v *viewer) send(m map[string]any) {
	v.t.Helper()
	require.NoError(v.t, v.ws.WriteJSON(m))
}

func (v *viewer) until(what string, ok func(map[string]any) bool) map[string]any {
	v.t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case m, open := <-v.messages:
			require.True(v.t, open, "the view ended while waiting for %s", what)
			if ok(m) {
				return m
			}
		case <-deadline:
			v.t.Fatalf("no %s", what)
		}
	}
}

func (v *viewer) state(what string, ok func(map[string]any) bool) map[string]any {
	v.t.Helper()
	return v.until(what, func(m map[string]any) bool { return m["type"] == "state" && ok(m) })
}

func (v *viewer) click(x, y float64) {
	v.send(map[string]any{"type": "mouse", "event": "down", "button": "left", "buttons": 1, "x": x, "y": y})
	v.send(map[string]any{"type": "mouse", "event": "up", "button": "left", "x": x, "y": y})
}

func TestLive_PicturesFollowTheClient(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.open("/")
	v := r.view()
	v.send(map[string]any{"type": "resize", "width": 700, "height": 500})
	seen := 0
	require.Eventually(t, func() bool {
		select {
		case data := <-v.pictures:
			seen++
			img, err := jpeg.Decode(bytes.NewReader(data))
			require.NoError(t, err)
			v.send(map[string]any{"type": "ack"})
			return img.Bounds().Dx() == 700 && img.Bounds().Dy() == 500
		default:
			return false
		}
	}, 10*time.Second, 20*time.Millisecond, "a picture at the size asked for")

	// Without an acknowledgement at most one more comes, however much the page changes.
	time.Sleep(300 * time.Millisecond)
	for len(v.pictures) > 0 {
		<-v.pictures
	}
	for i := 0; i < 4; i++ {
		v.send(map[string]any{"type": "mouse", "event": "wheel", "x": 100, "y": 100, "dy": 60 - 120*(i%2)})
		time.Sleep(100 * time.Millisecond)
	}
	assert.LessOrEqual(t, len(v.pictures), 1)
}

func TestLive_ThePersonCanBrowse(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.open("/")
	v := r.view()
	v.send(map[string]any{"type": "resize", "width": 900, "height": 700})
	v.state("the shop", func(m map[string]any) bool { return m["title"] == "Shop" })

	at := func(selector string) (x, y float64) {
		s, err := r.service.Get(context.Background(), r.user, r.chat)
		require.NoError(t, err)
		p, err := r.service.connect(context.Background(), s)
		require.NoError(t, err)
		defer p.Close()
		var c []float64
		require.NoError(t, p.eval(context.Background(), `(() => { const r = document.querySelector('`+selector+`').getBoundingClientRect(); return [r.left + r.width / 2, r.top + r.height / 2]; })()`, &c))
		return c[0], c[1]
	}
	x, y := at("[name=name]")
	v.click(x, y)
	for _, k := range "Hi" {
		v.send(map[string]any{"type": "key", "event": "down", "key": string(k), "text": string(k), "key_code": int(k)})
		v.send(map[string]any{"type": "key", "event": "up", "key": string(k), "key_code": int(k)})
	}
	v.send(map[string]any{"type": "text", "text": " there"})
	require.Eventually(t, func() bool { return strings.Contains(r.must(Action{Kind: "read"}), `"Hi there"`) }, 8*time.Second, 200*time.Millisecond,
		"the agent sees what the person typed")

	x, y = at("select")
	v.click(x, y)
	list := v.until("the drop-down's options", func(m map[string]any) bool { return m["type"] == "options" })
	assert.Equal(t, []any{"Small", "Large"}, list["options"])
	v.send(map[string]any{"type": "choose", "option": 1})
	require.Eventually(t, func() bool { return strings.Contains(r.must(Action{Kind: "read"}), `= "Large"`) }, 8*time.Second, 200*time.Millisecond)

	x, y = at("button[onclick^=confirm]")
	v.click(x, y)
	v.until("the page's question", func(m map[string]any) bool { return m["type"] == "dialog" && m["message"] == "Really?" })
	v.send(map[string]any{"type": "dialog", "accept": true})
	v.state("the answer", func(m map[string]any) bool { return m["title"] == "yes" })

	v.send(map[string]any{"type": "navigate", "url": r.site.URL + "/next"})
	st := v.state("the next page", func(m map[string]any) bool { return m["title"] == "Second" })
	assert.Equal(t, true, st["can_back"])
	v.send(map[string]any{"type": "back"})
	v.state("the shop again", func(m map[string]any) bool { return m["url"] == r.site.URL+"/" })

	x, y = at(`a[target]`)
	v.click(x, y)
	st = v.state("the new tab in front", func(m map[string]any) bool { return m["title"] == "Help" })
	assert.Len(t, st["tabs"], 2)
	assert.Contains(t, r.must(Action{Kind: "read"}), "Help centre", "the agent sees the tab the person sees")

	v.send(map[string]any{"type": "navigate", "url": "file:///etc/passwd"})
	v.until("a refusal", func(m map[string]any) bool { return m["type"] == "error" })
}

func TestLive_ShowsTheAgentAndHandsOver(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	out := r.open("/")
	r.approveSite()
	v := r.view()
	v.state("the shop", func(m map[string]any) bool { return m["title"] == "Shop" })
	r.must(Action{Kind: "click", NodeID: r.ref(out, "Show more")})
	st := v.state("the agent's click", func(m map[string]any) bool {
		a, _ := m["activity"].(map[string]any)
		return a != nil && strings.Contains(a["label"].(string), "Show more")
	})
	assert.Equal(t, true, st["activity"].(map[string]any)["point"])

	v.send(map[string]any{"type": "control", "control": models.BrowserControlUser})
	v.state("the person in control", func(m map[string]any) bool { return m["control"] == "user" })
	_, err := r.do(Action{Kind: "read"})
	require.ErrorIs(t, err, errUserControl)

	s, err := r.service.Get(context.Background(), r.user, r.chat)
	require.NoError(t, err)
	require.NoError(t, r.service.Close(context.Background(), s, ClosedIdle))
	v.until("the end", func(m map[string]any) bool { return m["type"] == "closed" })
}

func TestTicketWorksOnce(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	s, err := r.service.Open(ctx, r.user, r.chat)
	require.NoError(t, err)
	ticket, err := r.service.Ticket(ctx, s)
	require.NoError(t, err)
	got, err := r.service.Redeem(ctx, ticket)
	require.NoError(t, err)
	assert.Equal(t, s.ID, got.ID)
	_, err = r.service.Redeem(ctx, ticket)
	require.ErrorIs(t, err, ErrNotOpen)
}

// A page's message box blocks its page. If the view that was showing it goes away, the page must not
// stay blocked: it is answered no, and the next view works.
func TestLive_AMessageBoxEndsWithTheView(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.open("/")
	r.approveSite()
	v := r.view()
	v.send(map[string]any{"type": "resize", "width": 900, "height": 700})
	v.state("the shop", func(m map[string]any) bool { return m["title"] == "Shop" })
	s, err := r.service.Get(context.Background(), r.user, r.chat)
	require.NoError(t, err)
	p, err := r.service.connect(context.Background(), s)
	require.NoError(t, err)
	require.NoError(t, p.eval(context.Background(), `(() => { setTimeout(() => { document.title = confirm("Still there?") ? "yes" : "no" }, 300) })()`, nil))
	p.Close()
	v.until("the question", func(m map[string]any) bool { return m["type"] == "dialog" })
	_ = v.ws.Close()

	r.view().state("the page, answered no", func(m map[string]any) bool { return m["title"] == "no" })
	assert.Contains(t, r.must(Action{Kind: "read"}), "Title: no")
}

// Another site is another process, which starts without what was set up in the last one.
func TestLive_CopyingWorksAfterGoingToAnotherSite(t *testing.T) {
	t.Parallel()
	h := newHostile(t, map[string]string{
		"/":  `<html lang=en><title>First</title>`,
		"/b": `<html lang=en><title>Second</title><body style="margin:0"><button style="position:absolute;left:0;top:0;width:200px;height:40px" onclick="navigator.clipboard.writeText('over there')">Copy</button>`,
	})
	h.visit("/")
	v := h.view()
	v.state("the page", func(m map[string]any) bool { return m["title"] == "First" })
	v.send(map[string]any{"type": "navigate", "url": h.other() + "/b"})
	v.state("the other site", func(m map[string]any) bool { return m["title"] == "Second" })
	v.click(100, 20)
	got := v.until("the copy", func(m map[string]any) bool { return m["type"] == "copied" })
	assert.Equal(t, "over there", got["text"])
}

func TestLive_WhatThePageCopiesReachesThePerson(t *testing.T) {
	t.Parallel()
	const at = `position:absolute;left:0;width:200px;height:40px;margin:0;border:0;top:`
	h := newHostile(t, map[string]string{
		"/": `<html lang=en><title>Copying</title><body style="margin:0"><button style="` + at + `0" onclick="navigator.clipboard.writeText('from the button')">Copy</button>
			<button style="` + at + `50px" onclick="const r=document.createRange();r.selectNodeContents(words);getSelection().removeAllRanges();getSelection().addRange(r);document.execCommand('copy')">Old way</button>
			<p id=words style="` + at + `100px">some words</p><a href="https://example.com/x" style="` + at + `150px;display:block">A link</a>
			<iframe src="OTHER/in" style="` + at + `200px;height:100px"></iframe>
			<button style="` + at + `310px" onclick="setTimeout(()=>navigator.clipboard.writeText('much later'),6000)">Later</button>`,
		"/in": `<html lang=en><body style="margin:0"><button style="` + at + `0" onclick="navigator.clipboard.writeText('from the frame')">Copy</button><p style="` + at + `50px">framed</p>`,
	})
	h.visit("/")
	v := h.view()
	v.send(map[string]any{"type": "resize", "width": 900, "height": 700})
	v.state("the page", func(m map[string]any) bool { return m["title"] == "Copying" && m["approved"] == true })
	copied := func(want string) {
		t.Helper()
		got := v.until("copy of "+want, func(m map[string]any) bool { return m["type"] == "copied" })
		assert.Equal(t, want, got["text"])
	}
	v.click(100, 20)
	copied("from the button")
	v.click(100, 70)
	copied("some words")
	v.click(100, 220)
	copied("from the frame")
	for range 2 { // Twice in one place selects the word.
		v.send(map[string]any{"type": "mouse", "event": "down", "button": "left", "buttons": 1, "click_count": 2, "x": 20, "y": 256})
		v.send(map[string]any{"type": "mouse", "event": "up", "button": "left", "click_count": 2, "x": 20, "y": 256})
	}
	v.send(map[string]any{"type": "copy"})
	copied("framed")

	v.send(map[string]any{"type": "mouse", "event": "down", "button": "right", "buttons": 2, "x": 20, "y": 158})
	v.send(map[string]any{"type": "mouse", "event": "up", "button": "right", "x": 20, "y": 158})
	menu := v.until("the menu", func(m map[string]any) bool { return m["type"] == "menu" })
	assert.Equal(t, "https://example.com/x", menu["url"])

	v.send(map[string]any{"type": "forget_site"})
	v.state("the approval gone", func(m map[string]any) bool { return m["approved"] == false })

	v.click(100, 330)
	select {
	case <-time.After(7 * time.Second):
	case <-t.Context().Done():
	}
	for {
		select {
		case m := <-v.messages:
			assert.NotEqual(t, "copied", m["type"], "long after the press it is the page's idea, not the person's")
			continue
		default:
		}
		break
	}
}
