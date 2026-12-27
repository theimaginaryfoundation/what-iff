package browser

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"go.uber.org/zap"
)

// dropDownWait is how long to look for where a frame lies before a click on its drop-down is passed
// on as an ordinary one. Tests on a busy machine allow more.
var dropDownWait = 500 * time.Millisecond

// receive handles the client's messages in order until the connection ends. What is typed is
// never logged.
func (l *live) receive(ctx context.Context) {
	for {
		_ = l.ws.SetReadDeadline(time.Now().Add(3 * liveKeepAlive))
		l.ws.SetPongHandler(func(string) error { return l.ws.SetReadDeadline(time.Now().Add(3 * liveKeepAlive)) })
		var in liveInput
		if err := l.ws.ReadJSON(&in); err != nil {
			return
		}
		callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		err := l.handle(callCtx, in)
		cancel()
		if err != nil && ctx.Err() == nil {
			var shown userError
			if errors.As(err, &shown) {
				_ = l.send(livePrompt{Type: "error", Message: shown.Error()})
			} else {
				l.s.logger.Debug("live view input failed", zap.String("type", in.Type), zap.Error(err))
			}
		}
	}
}

// userError is a failure worth showing in the pane.
type userError struct{ error }

func (l *live) handle(ctx context.Context, in liveInput) error {
	if in.Type != "ack" && in.Type != "resize" && (in.Type != "mouse" || in.Event != "move") {
		l.touch(ctx)
	}
	if in.Type == "key" || in.Type == "copy" || (in.Type == "mouse" && (in.Event == "down" || in.Event == "up")) {
		l.mu.Lock()
		l.acted = time.Now()
		l.mu.Unlock()
	}
	page := l.page.Load()
	if page.dialogOpen.Load() && (in.Type == "mouse" || in.Type == "key" || in.Type == "text" || in.Type == "copy" || in.Type == "choose") {
		return nil // The page takes nothing until its message box is answered, which must not wait behind this.
	}
	switch in.Type {
	case "ack":
		l.mu.Lock()
		l.ready = true
		l.mu.Unlock()
		l.signal()
		return nil
	case "resize":
		return l.resize(ctx, in.Width, in.Height)
	case "mouse":
		return l.mouse(ctx, page, in)
	case "key":
		return l.key(page, in)
	case "text":
		return page.post("Input.insertText", map[string]any{"text": in.Text})
	case "copy":
		text, err := page.selection(ctx)
		if err != nil {
			return err
		}
		if text == "" {
			// A page that draws its own text, like a document editor, knows what is selected itself.
			return page.post("Input.dispatchKeyEvent", map[string]any{"type": "rawKeyDown", "key": "c", "code": "KeyC", "windowsVirtualKeyCode": 67, "modifiers": 2, "commands": []string{"copy"}})
		}
		return l.send(livePrompt{Type: "copied", Text: truncate(text, maxCopyChars)})
	case "navigate":
		address, err := AddressOrSearch(in.URL)
		if err != nil {
			return userError{err}
		}
		if err := page.navigate(ctx, address); err != nil {
			return userError{err}
		}
		return nil
	case "back", "forward":
		by := 1
		if in.Type == "back" {
			by = -1
		}
		_, err := page.history(ctx, by)
		return err
	case "reload":
		return page.call(ctx, "Page.reload", nil, nil)
	case "tab", "close_tab":
		tabs, err := listTabs(ctx, page.conn, l.session.ContextID)
		if err != nil || !slices.ContainsFunc(tabs, func(t Tab) bool { return t.ID == in.Tab }) { // Only this browser's own.
			return err
		}
		if in.Type == "tab" {
			return l.s.store.UpdateBrowserSession(ctx, l.session.ID, datastore.BrowserSessionUpdate{TargetID: &in.Tab})
		}
		if len(tabs) < 2 {
			return nil
		}
		return page.conn.Call(ctx, "", "Target.closeTarget", map[string]any{"targetId": in.Tab}, nil)
	case "control":
		return l.s.SetControl(ctx, l.session, in.Control)
	case "forget_site":
		loc, err := page.location(ctx)
		if err != nil {
			return err
		}
		return l.s.store.ForgetBrowserSite(ctx, l.session.UserID, Site(loc.URL))
	case "dialog":
		return page.call(ctx, "Page.handleJavaScriptDialog", map[string]any{"accept": in.Accept, "promptText": in.Text}, nil)
	case "choose":
		return l.choose(ctx, page, in.Option)
	}
	return nil
}

// touch keeps the browser open while the person uses it, without a write for every key.
func (l *live) touch(ctx context.Context) {
	l.mu.Lock()
	recent := time.Since(l.touched) < 15*time.Second
	if !recent {
		l.touched = time.Now()
	}
	l.mu.Unlock()
	if !recent {
		_ = l.s.store.UpdateBrowserSession(ctx, l.session.ID, datastore.BrowserSessionUpdate{})
	}
}

var mouseEvents = map[string]string{"move": "mouseMoved", "down": "mousePressed", "up": "mouseReleased", "wheel": "mouseWheel"}

func (l *live) mouse(ctx context.Context, page *Page, in liveInput) error {
	kind, ok := mouseEvents[in.Event]
	if !ok {
		return nil
	}
	if in.Event == "down" && in.Button == "left" {
		// The browser draws a drop-down's list outside the picture, so the pane shows it.
		if shown, err := l.openList(ctx, page, in.X, in.Y); err != nil || shown {
			return err
		}
	}
	params := map[string]any{"type": kind, "x": in.X, "y": in.Y, "modifiers": in.Modifiers, "buttons": in.Buttons}
	switch in.Event {
	case "wheel":
		params["deltaX"], params["deltaY"] = in.DX, in.DY
	case "down", "up":
		params["button"], params["clickCount"] = "left", max(1, min(3, in.ClickCount))
		if in.Button == "right" || in.Button == "middle" {
			params["button"] = in.Button
		}
	default:
		if in.Buttons&1 != 0 {
			params["button"] = "left"
		}
	}
	return page.post("Input.dispatchMouseEvent", params)
}

func (l *live) key(page *Page, in liveInput) error {
	params := map[string]any{"key": in.Key, "code": in.Code, "windowsVirtualKeyCode": in.KeyCode, "modifiers": in.Modifiers}
	switch {
	case in.Event == "up":
		params["type"] = "keyUp"
	case in.Text != "":
		params["type"], params["text"] = "keyDown", in.Text
	default:
		params["type"] = "rawKeyDown"
	}
	// Ctrl+A and the like are editing commands, which a key event alone doesn't run.
	const ctrl, meta = 2, 4
	if in.Event != "up" && in.Modifiers&(ctrl|meta) != 0 {
		commands := map[string]string{"a": "selectAll", "z": "undo", "y": "redo", "x": "cut"}
		if c, ok := commands[in.Key]; ok {
			params["commands"] = []string{c}
		}
	}
	return page.post("Input.dispatchKeyEvent", params)
}

// openList sends the options of the drop-down at a point, if there is one.
func (l *live) openList(ctx context.Context, page *Page, x, y float64) (bool, error) {
	// A page that is busy, or has just opened a message box, must not hold up what comes next.
	wait := dropDownWait
	outer := ctx
	ctx, cancel := context.WithTimeout(outer, wait)
	defer cancel()
	n, err := page.nodeAt(ctx, x, y)
	if err != nil {
		return false, nil // Nothing readable there: an ordinary click.
	}
	var got struct {
		Options []string
		Rect    []float64
	}
	if err := page.run(ctx, n, `function () {
		const el = (this.nodeType === 1 ? this : this.parentElement)?.closest('select');
		if (!el || el.multiple || el.size > 1 || el.disabled) return { Options: null };
		el.focus();
		const r = el.getBoundingClientRect();
		return { Options: [...el.options].slice(0, 500).map(o => (o.disabled ? '' : o.textContent.trim().slice(0, 200) || ' ')), Rect: [r.left, r.top, r.width, r.height] };
	}`, &got); err != nil || got.Options == nil {
		return false, nil
	}
	if n.frame.parent != nil && len(got.Rect) == 4 {
		place, cancel := context.WithTimeout(outer, wait)
		defer cancel()
		dx, dy, err := page.frameOffset(place, n.frame)
		if err != nil {
			return false, nil
		}
		got.Rect[0], got.Rect[1] = got.Rect[0]+dx, got.Rect[1]+dy
	}
	l.mu.Lock()
	l.list = n
	l.mu.Unlock()
	return true, l.send(livePrompt{Type: "options", Options: got.Options, Rect: got.Rect})
}

func (l *live) choose(ctx context.Context, page *Page, option int) error {
	l.mu.Lock()
	n := l.list
	l.list = nil
	l.mu.Unlock()
	if n == nil {
		return nil
	}
	return page.run(ctx, n, `function (i) {
		const el = (this.nodeType === 1 ? this : this.parentElement)?.closest('select');
		if (!el || !el.options[i] || el.options[i].disabled) return;
		el.selectedIndex = i;
		el.dispatchEvent(new Event('input', { bubbles: true }));
		el.dispatchEvent(new Event('change', { bubbles: true }));
	}`, nil, option)
}
