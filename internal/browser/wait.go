package browser

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Waiting for a page that is working: a reply being written, results loading. The agent is told
// what is new, not given the page from its top again: in a long chat the answer is at the bottom,
// past what one read shows, and it would wait for something it had no way to see.

const (
	waitDefault = 15 * time.Second
	waitMax     = 45 * time.Second
	waitPoll    = 700 * time.Millisecond
	// waitQuiet is how long a page that changed must stay the same to count as done.
	waitQuiet = 3 * time.Second
	// waitsInVain is how many waits without any change are enough to stop trying.
	waitsInVain  = 3
	waitTailSize = 25
	keepSeen     = 2 * time.Hour
)

// busyJS is whether the page says it is still working.
const busyJS = `(() => {
  const seen = e => e.checkVisibility ? e.checkVisibility({ visibilityProperty: true, opacityProperty: true }) : e.offsetParent !== null;
  if ([...document.querySelectorAll('[aria-busy="true"]')].some(seen)) return true;
  return [...document.querySelectorAll('button, [role=button]')].some(e =>
    /^\s*stop (generating|responding|response|answering|streaming)\b/i.test(e.getAttribute('aria-label') || e.textContent || '') && seen(e));
})()`

// seenPages remembers what each open browser's page said when the agent last looked, so a wait can
// tell what is new. It is per instance: elsewhere, a wait compares with its own start.
type seenPages struct {
	mu    sync.Mutex
	pages map[uuid.UUID]seenPage
}

type seenPage struct {
	documentID string
	lines      []string
	// vain counts the waits in a row that saw nothing change.
	vain int
	at   time.Time
}

func (s *seenPages) get(id uuid.UUID, documentID string) (seenPage, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	page, ok := s.pages[id]
	return page, ok && page.documentID == documentID
}

func (s *seenPages) put(id uuid.UUID, page seenPage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pages == nil {
		s.pages = map[uuid.UUID]seenPage{}
	}
	page.at = time.Now()
	for other, p := range s.pages { // Those that another instance closed.
		if time.Since(p.at) > keepSeen {
			delete(s.pages, other)
		}
	}
	s.pages[id] = page
}

func (s *seenPages) forget(id uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pages, id)
}

var lineRef = regexp.MustCompile(`\[e\d+(-[0-9a-f]+)?\]`)

// fresh returns the lines that were not there before, whatever moved around them.
func fresh(before, now []string) []string {
	// A page that draws a part again gives the same text new references.
	bare := func(line string) string { return strings.TrimSpace(lineRef.ReplaceAllString(line, "")) }
	had := map[string]int{}
	for _, line := range before {
		had[bare(line)]++
	}
	var out []string
	for _, line := range now {
		if b := bare(line); had[b] > 0 {
			had[b]--
		} else {
			out = append(out, line)
		}
	}
	return out
}

func (s *Service) wait(ctx context.Context, session *models.BrowserSession, p *Page, a Action) (Result, error) {
	limit := a.Wait
	if limit <= 0 {
		limit = waitDefault
	}
	limit = min(max(limit, time.Second), waitMax)
	s.note(ctx, session, "Waiting for the page", nil)
	start := time.Now()
	loc, err := p.location(ctx)
	if err != nil {
		return Result{}, err
	}
	now, err := p.outline(ctx)
	if err != nil {
		return Result{}, err
	}
	base, known := s.seen.get(session.ID, loc.DocumentID)
	if !known {
		base = seenPage{documentID: loc.DocumentID, lines: now}
	}
	has := func(lines []string) bool {
		return a.Find != "" && slices.ContainsFunc(lines, func(line string) bool {
			return strings.Contains(strings.ToLower(line), strings.ToLower(a.Find))
		})
	}
	found, busy, moved := has(now), false, false
	var changed time.Time
	for !found && time.Since(start) < limit {
		began := time.Now()
		next, err := p.outline(ctx)
		if ctx.Err() != nil {
			return Result{}, context.Cause(ctx)
		}
		current, locErr := p.location(ctx)
		if locErr == nil && current.DocumentID != loc.DocumentID {
			moved = true
			break
		}
		if err == nil && locErr == nil { // Otherwise it is between two states; look again.
			if !slices.Equal(next, now) {
				now, changed = next, time.Now()
			}
			found = has(now)
			busy = false
			_ = p.eval(ctx, busyJS, &busy)
			if a.Find == "" && !changed.IsZero() && !busy && time.Since(changed) >= waitQuiet {
				break
			}
		}
		pause := max(waitPoll, 2*time.Since(began)) // A big page takes a while to read.
		select {
		case <-ctx.Done():
			return Result{}, context.Cause(ctx)
		case <-time.After(min(pause, max(time.Until(start.Add(limit)), 0))):
		}
	}
	waited := fmt.Sprintf("Waited %d seconds. ", max(1, int(time.Since(start).Round(time.Second).Seconds())))
	if moved {
		p.settle(ctx)
		return s.read(ctx, session, p, "", 0, waited+"A new page opened.")
	}
	lines := fresh(base.lines, now)
	settled := !changed.IsZero() && !busy && time.Since(changed) >= waitQuiet
	did := waited
	switch {
	case found:
		did += "The text you waited for is there."
	case busy:
		did += "The page is still working, so what it shows may be unfinished. Wait again for the rest."
	case a.Find != "":
		did += "The text you waited for did not appear."
	case settled:
		did += "The page changed and has now stopped changing."
	case !changed.IsZero():
		did += "The page is still changing, so what it shows may be unfinished. Wait again for the rest."
	default:
		did += "Nothing changed meanwhile."
	}
	vain := 0
	if changed.IsZero() && len(lines) == 0 && !found {
		vain = base.vain + 1
	}
	if vain >= waitsInVain {
		did += fmt.Sprintf(" That is %d waits in a row with nothing new. Stop waiting: tell the user what you were waiting for and that it hasn't come.", vain)
	}
	s.seen.put(session.ID, seenPage{documentID: loc.DocumentID, lines: now, vain: vain})
	s.saw(ctx, session, loc)
	heading := "New since you last looked:"
	if len(lines) == 0 {
		from := max(0, len(now)-waitTailSize)
		heading = fmt.Sprintf("Nothing new since you last looked. The page has %d lines and ends with:", len(now))
		lines = now[from:]
	}
	text := pageContent("Address: " + shorten(loc.URL, 500) + "\n" + heading + "\n" + latest(lines, readMaxChars))
	return Result{Text: did + "\n" + text}, nil
}

// latest keeps the end of the lines when they are too many: what came last is what was awaited.
func latest(lines []string, limit int) string {
	from, size := len(lines), 0
	for from > 0 {
		size += len(truncate(lines[from-1], 2000)) + 1
		if size > limit && from < len(lines) {
			break
		}
		from--
	}
	var b strings.Builder
	if from > 0 {
		fmt.Fprintf(&b, "(%d earlier new lines left out; read shows the whole page)\n", from)
	}
	for _, line := range lines[from:] {
		b.WriteString(truncate(line, 2000))
		b.WriteByte('\n')
	}
	return b.String()
}
