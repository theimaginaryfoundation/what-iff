package browser

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFresh_IgnoresNewReferencesAndCountsRepeats(t *testing.T) {
	t.Parallel()
	got := fresh([]string{`[e1] button "Go"`, "hi"}, []string{`[e9] button "Go"`, "hi", "hi", "  new"})
	assert.Equal(t, []string{"hi", "  new"}, got)
}

func TestLatest_KeepsTheEnd(t *testing.T) {
	t.Parallel()
	got := latest([]string{strings.Repeat("a", 50), strings.Repeat("b", 50), "end"}, 60)
	assert.NotContains(t, got, "aaa")
	assert.Contains(t, got, "bbb")
	assert.Contains(t, got, "end")
	assert.Contains(t, got, "1 earlier")
}

// A chat with a long history: the reply comes after a pause, in pieces, far below what one read
// shows. This is the page that kept an agent waiting until it was stopped by hand.
func TestWait_ReturnsAReplyThatIsWrittenSlowly(t *testing.T) {
	t.Parallel()
	h := newHostile(t, map[string]string{"/": `<html lang=en><main></main><button aria-label="Send" onclick="send()">Send</button><script>
		const main = document.querySelector('main');
		const say = t => { const p = document.createElement('p'); p.textContent = t; main.append(p); return p };
		for (let i = 0; i < 400; i++) say('Old message ' + i + ' with enough words in it to fill a page');
		const button = document.querySelector('button');
		function send() {
			say('My question');
			button.setAttribute('aria-label', 'Stop response');
			setTimeout(() => { const p = say('It'); let n = 0;
				const go = setInterval(() => { p.textContent += ' word' + n; if (++n == 8) { p.textContent += ' done.'; clearInterval(go); button.setAttribute('aria-label', 'Send'); } }, 400) }, 4000);
		}
	</script>`})
	out := h.visit("/")
	h.approveBoth()
	require.NotContains(t, out, "Old message 399", "the end is past what a read shows")
	h.must(Action{Kind: "click", NodeID: h.ref(h.must(Action{Kind: "read", Find: "Send"}), "Send")})
	start := time.Now()
	got := h.must(Action{Kind: "wait", Wait: 40 * time.Second})
	assert.Contains(t, got, "stopped changing")
	assert.Contains(t, got, "My question")
	assert.Contains(t, got, "word7 done.")
	assert.NotContains(t, got, "Old message")
	assert.Less(t, time.Since(start), 25*time.Second)
}

func TestWait_ForATextAndInVain(t *testing.T) {
	t.Parallel()
	h := newHostile(t, map[string]string{
		"/":     `<html lang=en><p>Searching</p><p id=n>0</p><script>let n = 0; setInterval(() => document.getElementById('n').textContent = ++n, 300); setTimeout(() => document.body.append('3 flights found'), 2000)</script>`,
		"/dead": `<html lang=en><p>Nobody home</p>`,
		"/slow": `<html lang=en><p>Paying</p><script>setTimeout(() => location.href = '/dead', 1500)</script>`,
	})
	h.visit("/")
	got := h.must(Action{Kind: "wait", Wait: 30 * time.Second, Find: "flights FOUND"})
	assert.Contains(t, got, "is there")
	assert.Contains(t, got, "3 flights found")
	assert.Contains(t, h.must(Action{Kind: "wait", Wait: 2 * time.Second}), "still changing")

	h.visit("/slow")
	assert.Contains(t, h.must(Action{Kind: "wait", Wait: 20 * time.Second}), "Nobody home")
	for i := range waitsInVain {
		got = h.must(Action{Kind: "wait", Wait: time.Second})
		assert.Contains(t, got, "Nothing changed")
		assert.Equal(t, i == waitsInVain-1, strings.Contains(got, "Stop waiting"))
	}
}
