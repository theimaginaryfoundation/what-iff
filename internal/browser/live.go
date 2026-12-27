package browser

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/theimaginaryfoundation/what-iff/internal/browser/cdp"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// The live view's protocol (ADR 0x066 §7). The server sends each picture as a binary message (a
// JPEG) and everything else as JSON; the client sends JSON. A picture is sent only after the
// client acknowledged the last, so a slow connection sees fewer of them, never old ones.

// liveState is what the pane shows around the picture.
type liveState struct {
	Type       string                  `json:"type"` // "state"
	URL        string                  `json:"url"`
	Title      string                  `json:"title"`
	CanBack    bool                    `json:"can_back"`
	CanForward bool                    `json:"can_forward"`
	Tabs       []Tab                   `json:"tabs"`
	Control    string                  `json:"control"`
	Activity   *models.BrowserActivity `json:"activity,omitempty"`
	// Approved is whether the agent may act on this site without asking, big steps excepted.
	Approved bool `json:"approved"`
}

// livePrompt is a message box or a list the page opened. The browser draws neither in the
// picture, so the pane shows them itself.
type livePrompt struct {
	Type    string    `json:"type"` // "dialog", "dialog_closed", "options", "copied", "menu", "error" or "closed"
	Kind    string    `json:"kind,omitempty"`
	Message string    `json:"message,omitempty"`
	Default string    `json:"default,omitempty"`
	Options []string  `json:"options,omitempty"`
	Rect    []float64 `json:"rect,omitempty"`
	Text    string    `json:"text,omitempty"`
	URL     string    `json:"url,omitempty"`
	Reason  string    `json:"reason,omitempty"`
}

// liveInput is a message from the client.
type liveInput struct {
	Type string `json:"type"`
	// Pointer and wheel.
	Event      string  `json:"event"`
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	DX         float64 `json:"dx"`
	DY         float64 `json:"dy"`
	Button     string  `json:"button"`
	Buttons    int     `json:"buttons"`
	ClickCount int     `json:"click_count"`
	Modifiers  int     `json:"modifiers"`
	// Keys.
	Key     string `json:"key"`
	Code    string `json:"code"`
	KeyCode int    `json:"key_code"`
	Text    string `json:"text"`
	// The rest.
	URL     string `json:"url"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Tab     string `json:"tab"`
	Control string `json:"control"`
	Accept  bool   `json:"accept"`
	Option  int    `json:"option"`
}

const (
	liveReadLimit  = 256 << 10 // a paste
	livePoll       = 500 * time.Millisecond
	liveKeepAlive  = 20 * time.Second
	liveWriteLimit = 10 * time.Second
	minViewWidth   = 320
	maxViewWidth   = 1600
	minViewHeight  = 240
	maxViewHeight  = 1400
)

// live is one open live view.
type live struct {
	s       *Service
	ws      *websocket.Conn
	writeMu sync.Mutex

	// page is the tab shown. moveMu is held while it changes or is resized, across calls to the
	// browser, so the connection's read loop (event) must never take it.
	page    atomic.Pointer[Page]
	moveMu  sync.Mutex
	session *models.BrowserSession
	width   int
	height  int

	// mu guards what is below and is never held across a call.
	mu sync.Mutex
	// frame is the newest picture not yet sent, and ready whether the client can take one.
	frame   []byte
	frameID int
	ready   bool
	// list is the drop-down the client is choosing from.
	list    *node
	touched time.Time
	// acted is when the person last pressed something.
	acted time.Time

	wake chan struct{}
	// tabs are the tabs seen so far, to tell a new one. Only run uses it.
	tabs map[string]bool
}

func (l *live) knew(tabID string) bool { return l.tabs == nil || l.tabs[tabID] }

func (l *live) remember(tabs []Tab) {
	l.tabs = map[string]bool{}
	for _, t := range tabs {
		l.tabs[t.ID] = true
	}
}

// Redeem spends a live view ticket.
func (s *Service) Redeem(ctx context.Context, ticket string) (*models.BrowserSession, error) {
	return s.store.RedeemBrowserTicket(ctx, hashTicket(ticket))
}

// Live runs a live view of session over ws until either side ends it. It closes ws.
func (s *Service) Live(ctx context.Context, ws *websocket.Conn, session *models.BrowserSession) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer func() { _ = ws.Close() }()
	ws.SetReadLimit(liveReadLimit)
	l := &live{s: s, ws: ws, session: session, ready: true, wake: make(chan struct{}, 1)}
	if err := l.follow(ctx, session.TargetID); err != nil {
		l.end(err)
		return
	}
	defer func() { l.page.Load().Close() }()
	go func() {
		defer cancel()
		l.receive(ctx)
	}()
	l.run(ctx)
}

func (l *live) send(v any) error {
	l.writeMu.Lock()
	defer l.writeMu.Unlock()
	_ = l.ws.SetWriteDeadline(time.Now().Add(liveWriteLimit))
	return l.ws.WriteJSON(v)
}

func (l *live) end(err error) {
	reason := "error"
	if errors.Is(err, ErrGone) || errors.Is(err, ErrNotOpen) {
		reason = "gone"
	}
	_ = l.send(livePrompt{Type: "closed", Reason: reason})
}

// follow shows another tab: it attaches to it and restarts the picture.
func (l *live) follow(ctx context.Context, targetID string) error {
	l.moveMu.Lock()
	defer l.moveMu.Unlock()
	session := *l.session
	session.TargetID = targetID
	page, err := l.s.connect(ctx, &session)
	if err != nil {
		return err
	}
	old := l.page.Swap(page)
	l.mu.Lock()
	l.list, l.frame = nil, nil
	l.mu.Unlock()
	if old != nil {
		old.Close()
	}
	page.conn.OnEvent(func(e cdp.Event) { l.event(page, e) })
	page.boxes.to(func(b messageBox) {
		go func() {
			_ = l.send(livePrompt{Type: "dialog", Kind: b.Type, Message: truncate(b.Message, 1000), Default: truncate(b.Default, 1000)})
		}()
	})
	if err := page.watch(ctx, func(m json.RawMessage) { l.fromPage(page, m) }); err != nil {
		l.s.logger.Warn("copying in a shared browser won't work", zap.Error(err))
	}
	if err := l.applySize(ctx); err != nil {
		return err
	}
	return page.call(ctx, "Page.startScreencast", map[string]any{"format": "jpeg", "quality": 70, "maxWidth": maxViewWidth, "maxHeight": maxViewHeight}, nil)
}

const (
	// actedFor is how long after a press what the page copies counts as the person's doing, as in
	// a browser of their own. A page may not fill their clipboard whenever it likes.
	actedFor     = 5 * time.Second
	maxCopyChars = 100_000
)

// fromPage takes what paneJS says, which any script in the page can say too. It runs on the
// connection's read loop.
func (l *live) fromPage(page *Page, raw json.RawMessage) {
	var m struct{ Type, Text, URL string }
	if json.Unmarshal(raw, &m) != nil || l.page.Load() != page {
		return
	}
	l.mu.Lock()
	recent := time.Since(l.acted) < actedFor
	l.mu.Unlock()
	if !recent {
		return
	}
	switch m.Type {
	case "copied":
		go func() { _ = l.send(livePrompt{Type: "copied", Text: truncate(m.Text, maxCopyChars)}) }()
	case "menu":
		go func() {
			_ = l.send(livePrompt{Type: "menu", Text: truncate(m.Text, maxCopyChars), URL: truncate(m.URL, maxURLBytes)})
		}()
	}
}

func (l *live) resize(ctx context.Context, width, height int) error {
	l.moveMu.Lock()
	defer l.moveMu.Unlock()
	l.width = min(max(width, minViewWidth), maxViewWidth)
	l.height = min(max(height, minViewHeight), maxViewHeight)
	return l.applySize(ctx)
}

// applySize runs with moveMu held.
func (l *live) applySize(ctx context.Context) error {
	if l.width == 0 {
		return nil
	}
	return l.page.Load().call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{
		"width": l.width, "height": l.height, "deviceScaleFactor": 1, "mobile": false,
	}, nil)
}

// event runs on the connection's read loop, so it only takes notes and hands work on.
func (l *live) event(page *Page, e cdp.Event) {
	if e.SessionID != page.sessionID {
		return
	}
	switch e.Method {
	case "Page.screencastFrame":
		var f struct {
			Data      []byte `json:"data"`
			SessionID int    `json:"sessionId"`
		}
		if json.Unmarshal(e.Params, &f) != nil {
			return
		}
		if l.page.Load() != page {
			return
		}
		l.mu.Lock()
		l.frame, l.frameID = f.Data, f.SessionID
		l.mu.Unlock()
		l.signal()
	case "Page.javascriptDialogClosed":
		go func() { _ = l.send(livePrompt{Type: "dialog_closed"}) }()
	}
}

func (l *live) signal() {
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// run sends pictures as they come and the state as it changes.
func (l *live) run(ctx context.Context) {
	poll := time.NewTicker(livePoll)
	defer poll.Stop()
	alive := time.NewTicker(liveKeepAlive)
	defer alive.Stop()
	var last liveState
	for {
		shown := l.page.Load()
		select {
		case <-ctx.Done():
			return
		case <-shown.conn.Done():
			// Moving to another tab ends the old connection too; that isn't the browser going away.
			if l.page.Load() != shown {
				continue
			}
			if err := l.follow(ctx, shown.remote.TargetID); err != nil {
				l.end(err)
				return
			}
		case <-l.wake:
			if err := l.sendFrame(ctx); err != nil {
				return
			}
		case <-alive.C:
			// A host ends a browser that gets no commands, and a still page causes none.
			_ = l.page.Load().call(ctx, "Page.getNavigationHistory", nil, nil)
			l.writeMu.Lock()
			err := l.ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(liveWriteLimit))
			l.writeMu.Unlock()
			if err != nil {
				return
			}
		case <-poll.C:
			state, err := l.state(ctx)
			if errors.Is(err, ErrNotOpen) || errors.Is(err, ErrGone) {
				l.end(err)
				return
			}
			if err != nil || reflect.DeepEqual(state, last) {
				continue
			}
			if l.send(state) != nil {
				return
			}
			last = state
		}
	}
}

func (l *live) sendFrame(ctx context.Context) error {
	l.mu.Lock()
	if !l.ready || l.frame == nil {
		l.mu.Unlock()
		return nil
	}
	data, id, page := l.frame, l.frameID, l.page.Load()
	l.frame, l.ready = nil, false
	l.mu.Unlock()
	l.writeMu.Lock()
	_ = l.ws.SetWriteDeadline(time.Now().Add(liveWriteLimit))
	err := l.ws.WriteMessage(websocket.BinaryMessage, data)
	l.writeMu.Unlock()
	if err != nil {
		return err
	}
	// Chromium draws the next picture once this one is acknowledged.
	_ = page.call(ctx, "Page.screencastFrameAck", map[string]any{"sessionId": id}, nil)
	return nil
}

// state reads the session (the agent may be working from another instance) and the tabs.
func (l *live) state(ctx context.Context) (liveState, error) {
	session, err := l.s.store.GetBrowserSession(ctx, l.session.ID)
	if err != nil {
		return liveState{}, err
	}
	page := l.page.Load()
	tabs, err := listTabs(ctx, page.conn, session.ContextID)
	if err != nil {
		return liveState{}, err
	}
	// A page the person opened in a new tab, or a tab that closed itself.
	front := session.TargetID
	found := false
	for _, tab := range tabs {
		found = found || tab.ID == front
	}
	if !found && len(tabs) > 0 {
		front = tabs[len(tabs)-1].ID
	}
	for _, tab := range tabs {
		if tab.opener == page.remote.TargetID && !l.knew(tab.ID) {
			front = tab.ID
		}
	}
	l.remember(tabs)
	if front != session.TargetID {
		if err := l.s.store.UpdateBrowserSession(ctx, session.ID, datastore.BrowserSessionUpdate{TargetID: &front}); err != nil {
			return liveState{}, err
		}
	}
	if front != page.remote.TargetID {
		if err := l.follow(ctx, front); err != nil {
			return liveState{}, err
		}
		page = l.page.Load()
	}
	out := liveState{Type: "state", Tabs: tabs, Control: session.Control, Activity: session.Activity}
	for i := range tabs {
		if tabs[i].ID == front {
			tabs[i].Active = true
			out.URL, out.Title = tabs[i].URL, tabs[i].Title
			out.Approved = session.SiteApproved(Site(tabs[i].URL))
		}
		tabs[i].opener = ""
	}
	var h struct {
		Index   int `json:"currentIndex"`
		Entries []struct {
			URL string `json:"url"`
		} `json:"entries"`
	}
	if err := page.call(ctx, "Page.getNavigationHistory", nil, &h); err != nil {
		return liveState{}, err
	}
	out.CanBack = h.Index > 0 && h.Index < len(h.Entries) && h.Entries[h.Index-1].URL != "about:blank"
	out.CanForward = h.Index+1 < len(h.Entries)
	return out, nil
}
