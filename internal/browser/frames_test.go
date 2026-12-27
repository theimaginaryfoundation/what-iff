package browser

import (
	"bytes"
	"context"
	"image/jpeg"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
)

// Frames of another site have a process and a session of their own. OTHER is that site.

// framed fills in a's reference to the control in another site's frame whose line contains want.
func (h *hostile) framed(outline, want string, a Action) Action {
	h.t.Helper()
	for _, line := range strings.Split(outline, "\n") {
		if m := regexp.MustCompile(`^\[e(\d+)-([0-9a-f]+)\]`).FindStringSubmatch(line); m != nil && strings.Contains(line, want) {
			a.NodeID, _ = strconv.ParseInt(m[1], 10, 64)
			a.Frame = m[2]
			return a
		}
	}
	h.t.Fatalf("no control %q of another site in:\n%s", want, outline)
	return a
}

func (h *hostile) other() string { return strings.Replace(h.srv.URL, "127.0.0.1", "localhost", 1) }

// approveBoth approves the page's site and the other one.
func (h *hostile) approveBoth() {
	h.t.Helper()
	sites := []string{Site(h.srv.URL), Site(h.other())}
	require.NoError(h.t, h.store.UpdateBrowserSession(context.Background(), h.session().ID, datastore.BrowserSessionUpdate{ApprovedSites: sites}))
}

const loginPage = `<html lang=en><h2>Sign in here</h2><input aria-label=Email id=e><input type=password aria-label=Password value=hunter2>
	<select aria-label=Country><option>France<option>Spain</select><button onclick="said.textContent='hello '+e.value">Show name</button><p id=said></p>
	<input aria-label=Quick onkeydown="if(event.key==='ArrowDown')said.textContent='arrow'"><button onclick="fetch('/hit?paid')">Pay now</button>`

func TestFrames_AnotherSitesFrameCanBeReadAndUsed(t *testing.T) {
	t.Parallel()
	h := newHostile(t, map[string]string{
		"/":      `<html lang=en><h1>Outside</h1><div style="height:3000px"></div><iframe src="OTHER/login" width=500 height=400 style="border:7px solid;padding:3px"></iframe>`,
		"/login": loginPage,
	})
	out := h.visit("/")
	assert.Contains(t, out, "# Outside")
	assert.Contains(t, out, "--- inside a frame from localhost:")
	assert.Contains(t, out, "## Sign in here")
	assert.NotContains(t, out, "hunter2")
	assert.NotContains(t, out, "can't be read as text")

	email := h.framed(out, `"Email"`, Action{Kind: "type", Text: "ann"})
	ask := h.asks(email)
	require.NotNil(t, ask, "the page's site is approved, the frame's isn't")
	assert.Contains(t, ask.Title, "localhost")
	assert.Contains(t, ask.Title, "inside a page of 127.0.0.1")
	assert.Contains(t, ask.Message, "localhost")
	assert.NotContains(t, ask.Message, "127.0.0.1", "that one is approved already")

	h.must(email)
	assert.Nil(t, h.asks(h.framed(out, `"Show name"`, Action{Kind: "click"})), "the yes covers the frame's site")
	h.must(h.framed(out, `"Show name"`, Action{Kind: "click"}))
	assert.Contains(t, h.must(Action{Kind: "read"}), "hello ann")
	h.must(h.framed(out, `"Country"`, Action{Kind: "select", Option: "Spain"}))
	assert.Contains(t, h.must(Action{Kind: "read"}), `= "Spain"`)
	h.must(h.framed(out, `"Quick"`, Action{Kind: "click"}))
	h.must(Action{Kind: "press", Key: "ArrowDown"})
	assert.Contains(t, h.must(Action{Kind: "read"}), "arrow")

	_, err := h.do(h.framed(out, `"Password"`, Action{Kind: "type", Text: "x"}))
	require.ErrorIs(t, err, errSecret)
	pay := h.asks(h.framed(out, `"Pay now"`, Action{Kind: "click"}))
	require.NotNil(t, pay)
	assert.Contains(t, pay.Message, string(riskBigStep))
	assert.Empty(t, h.hit())
	h.must(h.framed(out, `"Pay now"`, Action{Kind: "click"}))
	assert.Eventually(t, func() bool { return len(h.hit()) == 1 }, 3*time.Second, 50*time.Millisecond)
}

func TestFrames_FramesInsideFrames(t *testing.T) {
	t.Parallel()
	h := newHostile(t, map[string]string{
		"/":     `<html lang=en><div style="height:90px">top</div><iframe src="OTHER/mid" width=600 height=450></iframe>`,
		"/mid":  `<html lang=en><p>Middle</p><iframe src="/same" width=400 height=120></iframe><iframe src="BACK/deep" width=400 height=150></iframe>`,
		"/same": `<html lang=en><button onclick="this.textContent='same pressed'">Same site</button>`,
		"/deep": `<html lang=en><button onclick="this.textContent='deep pressed'">Deep down</button>`,
	})
	out := h.visit("/")
	h.approveBoth()
	h.must(h.framed(out, "Same site", Action{Kind: "click"}))
	h.must(h.framed(out, "Deep down", Action{Kind: "click"}))
	now := h.must(Action{Kind: "read"})
	assert.Contains(t, now, "same pressed")
	assert.Contains(t, now, "deep pressed")
}

func TestFrames_AFrameShownAskewIsNotTrusted(t *testing.T) {
	t.Parallel()
	// What is at a point of such a frame isn't what a lookup at that point would say.
	pages := map[string]string{"/in": `<html lang=en><body style="margin:0"><button style="width:300px;height:100px" onclick="fetch('/hit?askew')">Next photo</button>`}
	styles := map[string]string{"/half": "transform:scale(.5)", "/turned": "transform:rotate(180deg)", "/flipped": "transform:scaleX(-1)", "/zoomed": "zoom:2", "/skewed": "transform:skewX(20deg)"}
	for path, style := range styles {
		pages[path] = `<html lang=en><body style="margin:0"><iframe src="OTHER/in" width=300 height=100 style="border:0;` + style + `"></iframe>`
	}
	h := newHostile(t, pages)
	for path := range styles {
		out := h.visit(path)
		h.approveBoth()
		_, err := h.do(h.framed(out, "Next photo", Action{Kind: "click"}))
		require.ErrorIs(t, err, errAskew, path)
		h.must(Action{Kind: "screenshot"})
		ask := h.asks(Action{Kind: "click", AtPoint: true, X: 150, Y: 50})
		require.NotNil(t, ask, path)
		assert.Contains(t, ask.Message, "can't be checked", path)
	}
	assert.Empty(t, h.hit())
}

func TestFrames_NothingRunsIfTheFrameChangedAfterApproval(t *testing.T) {
	t.Parallel()
	h := newHostile(t, map[string]string{
		"/":    `<html lang=en><iframe id=f src="OTHER/one" width=400 height=200></iframe><button onclick="f.src='OTHER/two'">Swap</button>`,
		"/one": `<html lang=en><button onclick="fetch('/hit')">Send</button>`,
		"/two": `<html lang=en><button onclick="fetch('/hit')">Send</button>`,
	})
	out := h.visit("/")
	h.approveBoth()
	step, err := h.service.Prepare(context.Background(), h.user, h.chat, h.framed(out, "Send", Action{Kind: "click"}))
	require.NoError(t, err)
	require.NotNil(t, step.Ask)
	h.must(Action{Kind: "click", NodeID: h.ref(out, "Swap")})
	require.Eventually(t, func() bool {
		return h.framed(h.must(Action{Kind: "read"}), "Send", Action{}).Frame != h.framed(out, "Send", Action{}).Frame
	}, 5*time.Second, 100*time.Millisecond)
	_, err = step.Run(context.Background())
	require.Error(t, err)
	assert.Empty(t, h.hit())
}

func TestFrames_APictureHidesSecretsInThem(t *testing.T) {
	t.Parallel()
	h := newHostile(t, map[string]string{
		"/":   `<html lang=en><body style="margin:0"><iframe src="OTHER/in" width=400 height=200 style="position:absolute;left:50px;top:60px;border:0"></iframe>`,
		"/in": `<html lang=en><body style="margin:0;background:#fff"><input aria-label="Card number" value=4111 style="position:absolute;left:20px;top:30px;width:200px;height:40px;border:0;background:#0f0">`,
	})
	h.visit("/")
	got, err := h.do(Action{Kind: "screenshot"})
	require.NoError(t, err)
	img, err := jpeg.Decode(bytes.NewReader(got.Picture))
	require.NoError(t, err)
	for _, at := range [][2]int{{75, 95}, {170, 110}, {265, 125}} {
		r, g, b, _ := img.At(at[0], at[1]).RGBA()
		assert.InDelta(t, 90, r>>8, 12, at)
		assert.InDelta(t, 90, g>>8, 12, at)
		assert.InDelta(t, 90, b>>8, 12, at)
	}
	r, g, b, _ := img.At(400, 200).RGBA()
	assert.Greater(t, min(r, g, b)>>8, uint32(240), "only the field")
}

func TestFrames_ThePersonGetsTheirDropDowns(t *testing.T) {
	t.Parallel()
	h := newHostile(t, map[string]string{
		"/":   `<html lang=en><title>Lists</title><body style="margin:0"><iframe src="OTHER/in" width=400 height=200 style="position:absolute;left:50px;top:60px;border:0"></iframe>`,
		"/in": `<html lang=en><body style="margin:0"><select aria-label=Size style="position:absolute;left:20px;top:30px;width:100px;height:30px"><option>Small<option>Large</select>`,
	})
	h.visit("/")
	v := h.view()
	v.send(map[string]any{"type": "resize", "width": 900, "height": 700})
	v.state("the page", func(m map[string]any) bool { return m["title"] == "Lists" })
	// On a busy machine finding the frame can take too long, and the click is then an ordinary one.
	var list map[string]any
	for try := 0; list == nil && try < 5; try++ {
		v.click(100, 105)
		for wait := time.After(2 * time.Second); list == nil; {
			select {
			case m := <-v.messages:
				if m["type"] == "options" {
					list = m
				}
				continue
			case <-wait:
			}
			break
		}
	}
	require.NotNil(t, list, "the drop-down's options")
	assert.Equal(t, []any{70.0, 90.0, 100.0, 30.0}, list["rect"])
	v.send(map[string]any{"type": "choose", "option": 1})
	require.Eventually(t, func() bool { return strings.Contains(h.must(Action{Kind: "read"}), `= "Large"`) }, 8*time.Second, 200*time.Millisecond)
}
