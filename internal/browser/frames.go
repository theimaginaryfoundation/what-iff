package browser

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"slices"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/browser/cdp"
)

// A page can hold frames, and Chromium runs those of other sites in processes of their own. Such a
// frame isn't part of the tab's session: it has a session itself, with its own node ids and with
// positions counted from its own corner. This file finds the frames and translates between them.

type frame struct {
	ID       string `json:"id"`
	LoaderID string `json:"loaderId"`
	URL      string `json:"url"`

	session string
	// parent is the frame this one is in, nil for the page itself. For one with its own session it
	// is the outermost frame of the session it was found from.
	parent *frame
}

// apart is whether the frame has a session of its own.
func (f *frame) apart() bool { return f.parent != nil && f.parent.session != f.session }

// outermost is the frame that f's session belongs to.
func (f *frame) outermost() *frame {
	for f.parent != nil && !f.apart() {
		f = f.parent
	}
	return f
}

// key marks references to nodes of a frame outside the tab's session, where node ids start again
// from the bottom. It changes when the frame shows another document. The page's own have none.
func (f *frame) key() string {
	if f.outermost().parent == nil {
		return ""
	}
	return f.docKey()
}

// docKey stands for the document a frame shows.
func (f *frame) docKey() string {
	sum := sha256.Sum256([]byte(f.ID + "/" + f.LoaderID))
	return hex.EncodeToString(sum[:4])
}

// site is the site a frame belongs to. One without an address (srcdoc, data:) was written by the
// frame around it.
func (f *frame) site() string {
	for ; f != nil; f = f.parent {
		if s := Site(f.URL); s != "" {
			return s
		}
	}
	return ""
}

func origin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

const (
	// maxFrames bounds the frames read on one page; ad-heavy pages have dozens.
	maxFrames = 20
	// maxApart bounds the other sites' frames connected to.
	maxApart = 60
	// frameWait is how long another site's frame gets to answer: it must not hold up the page.
	frameWait = 3 * time.Second
)

// embedded is a frame with a session of its own.
type embedded struct{ session, from string }

// frameEvent keeps track of the frames that have a session. It runs on the read loop.
func (p *Page) frameEvent(e cdp.Event) {
	switch e.Method {
	case "Target.attachedToTarget":
		var got struct {
			SessionID string `json:"sessionId"`
			Info      struct {
				Type string `json:"type"`
			} `json:"targetInfo"`
		}
		if json.Unmarshal(e.Params, &got) == nil && got.Info.Type == "iframe" {
			p.mu.Lock()
			p.embedded = append(p.embedded, embedded{session: got.SessionID, from: e.SessionID})
			tell := p.onEmbedded
			p.mu.Unlock()
			if tell != nil {
				go tell(got.SessionID)
			}
		}
	case "Target.detachedFromTarget":
		var got struct {
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(e.Params, &got) == nil {
			p.mu.Lock()
			p.embedded = slices.DeleteFunc(p.embedded, func(c embedded) bool { return c.session == got.SessionID })
			p.mu.Unlock()
		}
	}
}

// lookInto connects to the frames in a session that have one of their own, now and as they appear.
func (p *Page) lookInto(ctx context.Context, session string) error {
	p.mu.Lock()
	done := p.looked[session]
	p.mu.Unlock()
	if done {
		return nil
	}
	err := p.callIn(ctx, session, "Target.setAutoAttach", map[string]any{
		"autoAttach": true, "waitForDebuggerOnStart": false, "flatten": true,
		"filter": []map[string]any{{"type": "iframe"}, {"exclude": true}},
	}, nil)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.looked == nil {
		p.looked = map[string]bool{}
	}
	p.looked[session] = true
	return nil
}

// frames returns the frames of the tab's own session, the page itself first.
func (p *Page) frames(ctx context.Context) ([]*frame, error) {
	return p.framesIn(ctx, p.sessionID, nil)
}

func (p *Page) framesIn(ctx context.Context, session string, parent *frame) ([]*frame, error) {
	type tree struct {
		Frame    frame             `json:"frame"`
		Children []json.RawMessage `json:"childFrames"`
	}
	var got struct {
		Tree json.RawMessage `json:"frameTree"`
	}
	if err := p.callIn(ctx, session, "Page.getFrameTree", nil, &got); err != nil {
		return nil, err
	}
	var out []*frame
	var walk func(json.RawMessage, *frame) error
	walk = func(raw json.RawMessage, parent *frame) error {
		var t tree
		if err := json.Unmarshal(raw, &t); err != nil {
			return err
		}
		if len(out) >= maxFrames {
			return nil
		}
		f := t.Frame
		f.session, f.parent = session, parent
		out = append(out, &f)
		for _, c := range t.Children {
			if err := walk(c, &f); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(got.Tree, parent); err != nil {
		return nil, err
	}
	return out, nil
}

// allFrames returns the frames of the tab's session and then those with sessions of their own.
// whole is false when the browser wouldn't connect to those.
func (p *Page) allFrames(ctx context.Context) (all []*frame, whole bool, err error) {
	all, err = p.frames(ctx)
	if err != nil {
		return nil, false, err
	}
	if err := p.lookInto(ctx, p.sessionID); err != nil {
		return all, false, ctx.Err()
	}
	outer := map[string]*frame{p.sessionID: all[0]}
	// Connecting to one can turn up others inside it, which are added behind it.
	for i := 0; i < maxApart; i++ {
		p.mu.Lock()
		if i >= len(p.embedded) {
			p.mu.Unlock()
			break
		}
		c := p.embedded[i]
		p.mu.Unlock()
		parent := outer[c.from]
		if parent == nil || outer[c.session] != nil {
			continue
		}
		wait, cancel := context.WithTimeout(ctx, frameWait)
		inside, err := p.framesIn(wait, c.session, parent)
		if err == nil {
			outer[c.session] = inside[0]
			all = append(all, inside...)
			_ = p.lookInto(wait, c.session)
		}
		cancel()
	}
	return all, true, ctx.Err()
}

// frameBox is where a frame's contents are, in the viewport of the session its element is in.
type frameBox struct {
	x, y, w, h float64
	// straight is whether the frame is shown as it is: not scaled, turned or skewed.
	straight bool
}

func (p *Page) ownerBox(ctx context.Context, f *frame) (frameBox, error) {
	session := f.parent.session
	var owner struct {
		NodeID int64 `json:"backendNodeId"`
	}
	if err := p.callIn(ctx, session, "DOM.getFrameOwner", map[string]any{"frameId": f.ID}, &owner); err != nil {
		return frameBox{}, err
	}
	var got struct {
		Model struct {
			Content []float64 `json:"content"`
		} `json:"model"`
	}
	if err := p.callIn(ctx, session, "DOM.getBoxModel", map[string]any{"backendNodeId": owner.NodeID}, &got); err != nil {
		return frameBox{}, err
	}
	q := got.Model.Content
	if len(q) < 8 {
		return frameBox{}, errors.New("the frame isn't visible")
	}
	left, right := min(q[0], q[2], q[4], q[6]), max(q[0], q[2], q[4], q[6])
	top, bottom := min(q[1], q[3], q[5], q[7]), max(q[1], q[3], q[5], q[7])
	b := frameBox{x: left, y: top, w: right - left, h: bottom - top, straight: true}
	for i, want := range []float64{left, top, right, top, right, bottom, left, bottom} {
		b.straight = b.straight && math.Abs(q[i]-want) < 0.01
	}
	return b, nil
}

var errAskew = errors.New("that part of the page is shown scaled or turned, so it can't be acted on by reference; use hand_over if it is needed")

// apartAt is where the contents of a frame with its own session start. It is an error if the frame
// isn't shown as it is, because a place in it can't be told then.
func (p *Page) apartAt(ctx context.Context, f *frame) (frameBox, error) {
	b, err := p.ownerBox(ctx, f)
	if err != nil {
		return b, err
	}
	var size [2]float64
	if err := p.evalIn(ctx, f, "[innerWidth, innerHeight]", &size); err != nil {
		return b, err
	}
	if !b.straight || math.Abs(size[0]-b.w) > 1 || math.Abs(size[1]-b.h) > 1 {
		return b, errAskew
	}
	// The browser puts such a frame on whole pixels.
	b.x, b.y = math.Round(b.x), math.Round(b.y)
	return b, nil
}

// frameOffset is where a frame's contents start in the page's viewport.
func (p *Page) frameOffset(ctx context.Context, f *frame) (x, y float64, err error) {
	for f.parent != nil {
		var b frameBox
		if f.apart() {
			b, err = p.apartAt(ctx, f)
			f = f.parent.outermost()
		} else {
			// Positions within a session all count from its outermost frame.
			b, err = p.ownerBox(ctx, f)
			f = f.outermost()
		}
		if err != nil {
			return 0, 0, err
		}
		x, y = x+b.x, y+b.y
	}
	return x, y, nil
}

// readable returns the other sites' frames that show something, the largest first: a sign-in box
// comes before the advertisements.
func (p *Page) readable(ctx context.Context, frames []*frame) []*frame {
	type sized struct {
		f    *frame
		area float64
	}
	var found []sized
	area := map[string]float64{}
	for _, f := range frames {
		out := f.outermost()
		if out.parent == nil {
			continue
		}
		if f == out {
			wait, cancel := context.WithTimeout(ctx, frameWait)
			// A card number's field can be a frame 20 pixels high; trackers are smaller.
			if b, err := p.ownerBox(wait, f); err == nil && b.w >= 10 && b.h >= 10 {
				area[f.session] = b.w * b.h
			}
			cancel()
		}
		if a := area[f.session]; a > 0 {
			found = append(found, sized{f, a})
		}
	}
	slices.SortStableFunc(found, func(a, b sized) int { return cmp.Compare(b.area, a.area) })
	out := make([]*frame, len(found))
	for i, s := range found {
		out[i] = s.f
	}
	return out
}

// watch runs paneJS in the page and its frames, now and as they come, and passes on what it says.
func (p *Page) watch(ctx context.Context, tell func(json.RawMessage)) error {
	p.conn.OnEvent(func(e cdp.Event) {
		var got struct {
			Name    string `json:"name"`
			Payload string `json:"payload"`
		}
		if e.Method == "Runtime.bindingCalled" && json.Unmarshal(e.Params, &got) == nil && got.Name == paneBinding {
			tell(json.RawMessage(got.Payload))
		}
	})
	bind := func(session string) error {
		return p.callIn(ctx, session, "Runtime.addBinding", map[string]any{"name": paneBinding}, nil)
	}
	// Going to another site starts a new process, and the script comes along but the binding doesn't.
	p.conn.OnEvent(func(e cdp.Event) {
		if e.Method == "Page.frameNavigated" {
			go func() { _ = bind(e.SessionID) }() // Not here: this is the connection's read loop.
		}
	})
	start := func(session string) error {
		if err := bind(session); err != nil {
			return err
		}
		if err := p.callIn(ctx, session, "Page.enable", nil, nil); err != nil {
			return err
		}
		if err := p.callIn(ctx, session, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": paneJS, "runImmediately": true}, nil); err != nil {
			return err
		}
		return p.lookInto(ctx, session)
	}
	p.mu.Lock()
	p.onEmbedded = func(session string) { _ = start(session) } // One that is gone again already is no loss.
	p.mu.Unlock()
	return start(p.sessionID)
}

// selection is the text the person has selected, in whichever frame has the focus.
func (p *Page) selection(ctx context.Context) (string, error) {
	_, f, err := p.focused(ctx)
	if err != nil {
		return "", err
	}
	for ; f != nil; f = f.parent {
		var text string
		if err := p.evalIn(ctx, f, selectionJS, &text); err != nil || text != "" {
			return text, err
		}
	}
	return "", nil
}
