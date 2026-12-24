package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/browser/cdp"
)

// Tab is one open tab.
type Tab struct {
	ID     string `json:"id"`
	URL    string `json:"url"`
	Title  string `json:"title"`
	Active bool   `json:"active"`
	opener string
}

// listTabs lists a browser's tabs. contextID limits it to one person's on a shared Chromium.
func listTabs(ctx context.Context, conn *cdp.Conn, contextID string) ([]Tab, error) {
	var found struct {
		Targets []struct {
			ID        string `json:"targetId"`
			Type      string `json:"type"`
			URL       string `json:"url"`
			Title     string `json:"title"`
			ContextID string `json:"browserContextId"`
			OpenerID  string `json:"openerId"`
		} `json:"targetInfos"`
	}
	if err := conn.Call(ctx, "", "Target.getTargets", nil, &found); err != nil {
		return nil, err
	}
	var tabs []Tab
	for _, t := range found.Targets {
		if t.Type == "page" && (contextID == "" || t.ContextID == contextID) {
			tabs = append(tabs, Tab{ID: t.ID, URL: t.URL, Title: t.Title, opener: t.OpenerID})
		}
	}
	return tabs, nil
}

// Page acts on one tab over a connection of its own. It is made for one call or one live view and
// closed after it; the tab stays.
type Page struct {
	conn      *cdp.Conn
	remote    Remote
	sessionID string

	mu      sync.Mutex
	dialogs []string
	// dialogOpen is whether the page is blocked by a message box this connection was told of.
	dialogOpen atomic.Bool
	boxes      messageBoxes
	// reopened is whether the tab was stuck and replaced by one with the same address.
	reopened bool
}

// messageBox is a page's alert, confirm or prompt.
type messageBox struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Default string `json:"defaultPrompt"`
}

// messageBoxes passes a page's boxes on, and keeps one that opens before anyone asked for them:
// the page does nothing until it is answered, so it must not be missed.
type messageBoxes struct {
	mu   sync.Mutex
	open *messageBox
	tell func(messageBox)
}

func (m *messageBoxes) opened(b messageBox) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tell == nil {
		m.open = &b
		return
	}
	m.tell(b)
}

// to passes boxes to tell, which must not block, from the one that is open now if there is one.
func (m *messageBoxes) to(tell func(messageBox)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tell = tell
	if tell != nil && m.open != nil {
		tell(*m.open)
		m.open = nil
	}
}

// attachWait is how long a tab gets to answer. One with a message box that opened while nothing
// was connected never does, and nothing connected later can answer the box.
const attachWait = 8 * time.Second

var errStuck = errors.New("the page doesn't respond")

// errNotOurs is a tab of somebody else's browser.
var errNotOurs = errors.New("not one of this browser's tabs")

// attach connects to the tab in front.
func attach(ctx context.Context, conn *cdp.Conn, r Remote) (*Page, error) {
	if r.ContextID != "" {
		var got struct {
			Info struct {
				ContextID string `json:"browserContextId"`
			} `json:"targetInfo"`
		}
		if err := conn.Call(ctx, "", "Target.getTargetInfo", map[string]any{"targetId": r.TargetID}, &got); err != nil {
			return nil, err
		}
		if got.Info.ContextID != r.ContextID {
			return nil, errNotOurs
		}
	}
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	if err := conn.Call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": r.TargetID, "flatten": true}, &attached); err != nil {
		return nil, err
	}
	p := &Page{conn: conn, remote: r, sessionID: attached.SessionID}
	wait, cancel := context.WithTimeout(ctx, attachWait)
	defer cancel()
	conn.OnEvent(func(e cdp.Event) {
		if e.SessionID == p.sessionID && e.Method == "Page.javascriptDialogOpening" {
			var box messageBox
			_ = json.Unmarshal(e.Params, &box)
			p.dialogOpen.Store(true)
			p.boxes.opened(box)
			cancel() // The page answers nothing more until the box is dealt with.
		} else if e.SessionID == p.sessionID && e.Method == "Page.javascriptDialogClosed" {
			p.dialogOpen.Store(false)
		}
	})
	// The setting lasts as long as the connection that made it, so every one makes it.
	deny := map[string]any{"behavior": "deny"}
	if r.ContextID != "" {
		deny["browserContextId"] = r.ContextID
	}
	if err := conn.Call(ctx, "", "Browser.setDownloadBehavior", deny, nil); err != nil {
		return nil, err
	}
	// A tab behind another isn't drawn, and answers slowly.
	err := p.call(wait, "Page.bringToFront", nil, nil)
	if err == nil {
		err = p.call(wait, "Page.enable", nil, nil)
	}
	if err == nil { // The page itself answers, not only its tab.
		err = p.call(wait, "Runtime.evaluate", map[string]any{"expression": "0"}, nil)
	}
	if err != nil && !p.dialogOpen.Load() {
		if wait.Err() != nil && ctx.Err() == nil {
			return nil, errStuck
		}
		return nil, err
	}
	return p, nil
}

func (p *Page) call(ctx context.Context, method string, params, out any) error {
	return p.conn.Call(ctx, p.sessionID, method, params, out)
}

// post sends a command without waiting for it (cdp.Conn.Post).
func (p *Page) post(method string, params any) error { return p.conn.Post(p.sessionID, method, params) }

// Close ends the connection, not the tab. A message box still open is answered no first: only a
// connection that saw it open can answer it, so the page would stay blocked for whoever comes next.
func (p *Page) Close() {
	if p.dialogOpen.Load() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = p.call(ctx, "Page.handleJavaScriptDialog", map[string]any{"accept": false}, nil)
	}
	p.conn.Close()
}

// answerDialogs keeps a page's alert or question from blocking the agent's action: an alert is
// acknowledged, a question is answered no, and both are reported with the action's result.
func (p *Page) answerDialogs(ctx context.Context) (stop func()) {
	p.boxes.to(func(d messageBox) {
		accept := d.Type == "alert" || d.Type == "beforeunload"
		note := fmt.Sprintf("The page showed a message: %q.", truncate(d.Message, 300))
		if !accept {
			note = fmt.Sprintf("The page asked %q and was answered no. If the answer should be yes, use hand_over so the user can do this step.", truncate(d.Message, 300))
		}
		p.mu.Lock()
		p.dialogs = append(p.dialogs, note)
		p.mu.Unlock()
		go func() { _ = p.call(ctx, "Page.handleJavaScriptDialog", map[string]any{"accept": accept}, nil) }()
	})
	return func() { p.boxes.to(nil) }
}

func (p *Page) takeDialogs() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := p.dialogs
	p.dialogs = nil
	return out
}

type frame struct {
	ID       string `json:"id"`
	LoaderID string `json:"loaderId"`
	URL      string `json:"url"`
}

type frameTree struct {
	Frame    frame       `json:"frame"`
	Children []frameTree `json:"childFrames"`
}

// maxFrames bounds the frames read on one page; ad-heavy pages have dozens.
const maxFrames = 20

// frames returns the page's frames, the main one first.
func (p *Page) frames(ctx context.Context) ([]frame, error) {
	var got struct {
		Tree frameTree `json:"frameTree"`
	}
	if err := p.call(ctx, "Page.getFrameTree", nil, &got); err != nil {
		return nil, err
	}
	var out []frame
	var walk func(frameTree)
	walk = func(t frameTree) {
		if len(out) < maxFrames {
			out = append(out, t.Frame)
		}
		for _, c := range t.Children {
			walk(c)
		}
	}
	walk(got.Tree)
	return out, nil
}

// Location is where the page is: its address, and the id of the document shown there.
type Location struct {
	URL        string
	DocumentID string
}

func (p *Page) location(ctx context.Context) (Location, error) {
	frames, err := p.frames(ctx)
	if err != nil {
		return Location{}, err
	}
	return Location{URL: frames[0].URL, DocumentID: frames[0].LoaderID}, nil
}

type remoteValue struct {
	ObjectID string          `json:"objectId"`
	Value    json.RawMessage `json:"value"`
}

type evaluation struct {
	Result    remoteValue `json:"result"`
	Exception *struct {
		Text string `json:"text"`
	} `json:"exceptionDetails"`
}

// world is an isolated script world in a frame.
func (p *Page) world(ctx context.Context, frameID string) (int64, error) {
	var got struct {
		ID int64 `json:"executionContextId"`
	}
	err := p.call(ctx, "Page.createIsolatedWorld", map[string]any{"frameId": frameID, "worldName": "whatiff"}, &got)
	return got.ID, err
}

// eval runs an expression in the main frame's isolated world.
func (p *Page) eval(ctx context.Context, expression string, out any) error {
	frames, err := p.frames(ctx)
	if err != nil {
		return err
	}
	world, err := p.world(ctx, frames[0].ID)
	if err != nil {
		return err
	}
	var got evaluation
	if err := p.call(ctx, "Runtime.evaluate", map[string]any{"expression": expression, "contextId": world, "returnByValue": true}, &got); err != nil {
		return err
	}
	return got.decode(out)
}

func (e evaluation) decode(out any) error {
	if e.Exception != nil {
		return fmt.Errorf("page script failed: %s", e.Exception.Text)
	}
	if out == nil || len(e.Result.Value) == 0 {
		return nil
	}
	return json.Unmarshal(e.Result.Value, out)
}

// node is an element held for a few calls.
type node struct {
	objectID string
	frame    frame
	// main is whether it is in the page itself rather than in a frame.
	main bool
}

// errStale tells the model its reference no longer names anything.
var errStale = errors.New("that reference is from an earlier version of the page; call read again and use a reference from it")

// resolve finds a node by its DOM id, in an isolated world of whichever frame it is in.
func (p *Page) resolve(ctx context.Context, nodeID int64) (*node, error) {
	frames, err := p.frames(ctx)
	if err != nil {
		return nil, err
	}
	for i, f := range frames {
		world, err := p.world(ctx, f.ID)
		if err != nil {
			continue // Another site's frame: it isn't reachable from this tab's session.
		}
		var got struct {
			Object remoteValue `json:"object"`
		}
		err = p.call(ctx, "DOM.resolveNode", map[string]any{"backendNodeId": nodeID, "executionContextId": world}, &got)
		if err != nil || got.Object.ObjectID == "" {
			continue
		}
		n := &node{objectID: got.Object.ObjectID, frame: f, main: i == 0}
		// A frame's node also resolves in its parent's world when both are the same site. Only in
		// its own does a position in the frame mean what it says.
		var own bool
		if err := p.run(ctx, n, `function () { return this.ownerDocument === document }`, &own); err == nil && own {
			return n, nil
		}
	}
	return nil, errStale
}

// run calls function (JavaScript) with n as this.
func (p *Page) run(ctx context.Context, n *node, function string, out any, args ...any) error {
	params := map[string]any{"objectId": n.objectID, "functionDeclaration": function, "returnByValue": true}
	if len(args) > 0 {
		list := make([]map[string]any, len(args))
		for i, a := range args {
			list[i] = map[string]any{"value": a}
		}
		params["arguments"] = list
	}
	var got evaluation
	if err := p.call(ctx, "Runtime.callFunctionOn", params, &got); err != nil {
		return err
	}
	return got.decode(out)
}

func (p *Page) describe(ctx context.Context, n *node) (Element, error) {
	var e Element
	err := p.run(ctx, n, describeJS, &e)
	return e, err
}

// nodeAt finds what is at a point of the page. For another site's frame that is the frame itself:
// its contents can't be read from here.
func (p *Page) nodeAt(ctx context.Context, x, y float64) (*node, error) {
	// The lookup counts from the top of the document, everything else from the top of the window.
	left, top, err := p.scrolled(ctx)
	if err != nil {
		return nil, err
	}
	for range 5 {
		var hit struct {
			NodeID int64 `json:"backendNodeId"`
		}
		missed := p.call(ctx, "DOM.getNodeForLocation", map[string]any{"x": int(x) + left, "y": int(y) + top, "includeUserAgentShadowDOM": false}, &hit)
		wasLeft, wasTop := left, top
		if left, top, err = p.scrolled(ctx); err != nil {
			return nil, err
		}
		if left != wasLeft || top != wasTop {
			continue // It scrolled in between, so that was another point.
		}
		if missed != nil {
			return nil, errors.New("there is nothing at that point")
		}
		return p.resolve(ctx, hit.NodeID)
	}
	return nil, errors.New("the page keeps scrolling; wait a moment and try again")
}

// scrolled is how far the page is scrolled.
func (p *Page) scrolled(ctx context.Context) (left, top int, err error) {
	var got struct {
		Viewport struct {
			X int `json:"pageX"`
			Y int `json:"pageY"`
		} `json:"cssLayoutViewport"`
	}
	err = p.call(ctx, "Page.getLayoutMetrics", nil, &got)
	return got.Viewport.X, got.Viewport.Y, err
}

// focused describes the element that has the keyboard focus.
func (p *Page) focused(ctx context.Context) (Element, error) {
	frames, err := p.frames(ctx)
	if err != nil {
		return Element{}, err
	}
	const active = `(() => { let a = document.activeElement; while (a && a.shadowRoot && a.shadowRoot.activeElement) a = a.shadowRoot.activeElement; return a; })()`
	for _, f := range frames {
		world, err := p.world(ctx, f.ID)
		if err != nil {
			continue
		}
		var got evaluation
		if err := p.call(ctx, "Runtime.evaluate", map[string]any{"expression": active, "contextId": world}, &got); err != nil {
			return Element{}, err
		}
		if got.Result.ObjectID == "" {
			continue
		}
		e, err := p.describe(ctx, &node{objectID: got.Result.ObjectID, frame: f})
		if err != nil {
			return Element{}, err
		}
		if e.Tag == "iframe" {
			// The focus is inside a frame: a later one of ours describes it, and if none does it
			// is another site's.
			if inner, ok := p.focusedInside(ctx, frames, f.ID); ok {
				return inner, nil
			}
			return Element{Tag: "iframe", Opaque: true}, nil
		}
		return e, nil
	}
	return Element{Tag: "body"}, nil
}

func (p *Page) focusedInside(ctx context.Context, frames []frame, outer string) (Element, bool) {
	for _, f := range frames {
		if f.ID == outer {
			continue
		}
		world, err := p.world(ctx, f.ID)
		if err != nil {
			continue
		}
		var got evaluation
		err = p.call(ctx, "Runtime.evaluate", map[string]any{"expression": `document.hasFocus() && document.activeElement !== document.body ? document.activeElement : null`, "contextId": world}, &got)
		if err != nil || got.Result.ObjectID == "" {
			continue
		}
		if e, err := p.describe(ctx, &node{objectID: got.Result.ObjectID, frame: f}); err == nil && e.Tag != "iframe" {
			return e, true
		}
	}
	return Element{}, false
}

// point is where to press n, in the page's viewport.
func (p *Page) point(ctx context.Context, n *node) (x, y float64, err error) {
	var got struct {
		X, Y    float64
		Gone    bool
		Hidden  bool
		Covered string
	}
	if err := p.run(ctx, n, pointJS, &got); err != nil {
		return 0, 0, err
	}
	switch {
	case got.Gone:
		return 0, 0, errStale
	case got.Hidden:
		return 0, 0, errors.New("that element isn't visible on the page right now")
	case got.Covered != "":
		return 0, 0, fmt.Errorf("that element is covered by something else (%q); deal with that first, such as closing a pop-up", got.Covered)
	}
	if n.main {
		return got.X, got.Y, nil
	}
	dx, dy, err := p.frameOffset(ctx, n.frame.ID)
	return got.X + dx, got.Y + dy, err
}

// frameOffset is where a frame's contents start in the page's viewport.
func (p *Page) frameOffset(ctx context.Context, frameID string) (float64, float64, error) {
	var owner struct {
		NodeID int64 `json:"backendNodeId"`
	}
	if err := p.call(ctx, "DOM.getFrameOwner", map[string]any{"frameId": frameID}, &owner); err != nil {
		return 0, 0, err
	}
	var box struct {
		Model struct {
			Content []float64 `json:"content"`
		} `json:"model"`
	}
	if err := p.call(ctx, "DOM.getBoxModel", map[string]any{"backendNodeId": owner.NodeID}, &box); err != nil {
		return 0, 0, err
	}
	if len(box.Model.Content) < 2 {
		return 0, 0, errors.New("the frame isn't visible")
	}
	return box.Model.Content[0], box.Model.Content[1], nil
}

func (p *Page) mouse(ctx context.Context, kind string, x, y float64, extra map[string]any) error {
	params := map[string]any{"type": kind, "x": x, "y": y}
	for k, v := range extra {
		params[k] = v
	}
	return p.call(ctx, "Input.dispatchMouseEvent", params, nil)
}

// clickHere presses the button where the mouse already is.
func (p *Page) clickHere(ctx context.Context, x, y float64) error {
	press := map[string]any{"button": "left", "clickCount": 1, "buttons": 1}
	if err := p.mouse(ctx, "mousePressed", x, y, press); err != nil {
		return err
	}
	return p.mouse(ctx, "mouseReleased", x, y, map[string]any{"button": "left", "clickCount": 1})
}

// agentKeys are the keys the press action takes.
var agentKeys = map[string]struct {
	code    string
	keyCode int
	text    string
}{
	"Enter": {"Enter", 13, "\r"}, "Tab": {"Tab", 9, ""}, "Escape": {"Escape", 27, ""}, "Space": {"Space", 32, " "},
	"Backspace": {"Backspace", 8, ""}, "Delete": {"Delete", 46, ""},
	"ArrowUp": {"ArrowUp", 38, ""}, "ArrowDown": {"ArrowDown", 40, ""}, "ArrowLeft": {"ArrowLeft", 37, ""}, "ArrowRight": {"ArrowRight", 39, ""},
	"PageUp": {"PageUp", 33, ""}, "PageDown": {"PageDown", 34, ""}, "Home": {"Home", 36, ""}, "End": {"End", 35, ""},
}

func (p *Page) press(ctx context.Context, name string) error {
	k := agentKeys[name]
	key := name
	if name == "Space" {
		key = " "
	}
	params := map[string]any{"type": "rawKeyDown", "key": key, "code": k.code, "windowsVirtualKeyCode": k.keyCode}
	if k.text != "" {
		params["type"], params["text"] = "keyDown", k.text
	}
	if err := p.call(ctx, "Input.dispatchKeyEvent", params, nil); err != nil {
		return err
	}
	return p.call(ctx, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": key, "code": k.code, "windowsVirtualKeyCode": k.keyCode}, nil)
}

// navigate opens an address in the tab.
func (p *Page) navigate(ctx context.Context, address string) error {
	var got struct {
		ErrorText string `json:"errorText"`
	}
	if err := p.call(ctx, "Page.navigate", map[string]any{"url": address}, &got); err != nil {
		return err
	}
	if got.ErrorText != "" && got.ErrorText != "net::ERR_ABORTED" {
		return fmt.Errorf("the page didn't load (%s)", strings.TrimPrefix(got.ErrorText, "net::"))
	}
	return nil
}

// history moves back (-1) or forward (+1), and reports whether there was anywhere to go.
func (p *Page) history(ctx context.Context, by int) (bool, error) {
	var h struct {
		Index   int `json:"currentIndex"`
		Entries []struct {
			ID  int    `json:"id"`
			URL string `json:"url"`
		} `json:"entries"`
	}
	if err := p.call(ctx, "Page.getNavigationHistory", nil, &h); err != nil {
		return false, err
	}
	to := h.Index + by
	if to < 0 || to >= len(h.Entries) || (by < 0 && h.Entries[to].URL == "about:blank") {
		return false, nil
	}
	return true, p.call(ctx, "Page.navigateToHistoryEntry", map[string]any{"entryId": h.Entries[to].ID}, nil)
}

const (
	settleFirst = 200 * time.Millisecond
	settleMax   = 10 * time.Second
)

// settle waits for a page to finish loading after something was done to it, and gives up quietly:
// some pages never finish.
func (p *Page) settle(ctx context.Context) {
	deadline := time.Now().Add(settleMax)
	wait := settleFirst
	for quiet := 0; quiet < 2 && time.Now().Before(deadline); {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = 150 * time.Millisecond
		var state string
		// A document being replaced fails the script: it is not settled either.
		if err := p.eval(ctx, "document.readyState", &state); err == nil && state == "complete" {
			quiet++
		} else {
			quiet = 0
		}
	}
}
