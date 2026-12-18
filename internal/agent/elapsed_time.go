package agent

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// elapsedNoteAfter is the shortest gap between a person's message and the message before it that
// its [sys:…] stamp mentions. Quick back-and-forth never shows the note; a break does.
const elapsedNoteAfter = time.Hour

// withElapsedNote adds to a rendered user message's [sys:…] stamp how long it came after the
// message before it in the thread, by anyone: "[sys:Thu 2026-12-17 14:02:11 -05:00, 2 days since
// the last message] …". Models read the stamp but rarely compare two of them, so without the note
// a reply two days later can carry on as if no time had passed.
//
// The same message always renders the same way, whether it is the turn's own message or a history
// message on a later turn (both pass the message rendered just before it), so the history stays a
// stable prompt-cache prefix. A message without a stamp, without a message before it, or after a
// gap shorter than elapsedNoteAfter is returned unchanged.
func withElapsedNote(rendered string, sentAt, previous time.Time) string {
	if sentAt.IsZero() || previous.IsZero() || !strings.HasPrefix(rendered, "[sys:") {
		return rendered
	}
	gap := sentAt.Sub(previous)
	if gap < elapsedNoteAfter {
		return rendered
	}
	end := strings.Index(rendered, "]")
	if end < 0 {
		return rendered
	}
	return rendered[:end] + ", " + elapsedGap(gap) + " since the last message" + rendered[end:]
}

// elapsedGap says a gap of at least an hour roughly, the way a person would: "about 3 hours",
// "2 days", "3 weeks", "about 4 months", "about 2 years".
func elapsedGap(gap time.Duration) string {
	hours := gap.Hours()
	days := hours / 24
	switch {
	case hours < 23.5:
		if n := int(math.Round(hours)); n > 1 {
			return fmt.Sprintf("about %d hours", n)
		}
		return "about an hour"
	case days < 13.5:
		if n := int(math.Round(days)); n > 1 {
			return fmt.Sprintf("%d days", n)
		}
		return "a day"
	case days < 59.5:
		return fmt.Sprintf("%d weeks", int(math.Round(days/7)))
	case days < 547.5:
		return fmt.Sprintf("about %d months", int(math.Round(days/30.44)))
	}
	if n := int(math.Round(days / 365.25)); n > 1 {
		return fmt.Sprintf("about %d years", n)
	}
	return "about a year"
}

// lastSentAt is when the message rendered last before the turn's own was sent: the newest
// history message, else the newest carried-over one. Zero when there is none.
func lastSentAt(carryOver [][2]*models.ChatMessage, history []*models.ChatMessage) time.Time {
	for i := len(history) - 1; i >= 0; i-- {
		if history[i] != nil {
			return history[i].SentAt
		}
	}
	for i := len(carryOver) - 1; i >= 0; i-- {
		for j := 1; j >= 0; j-- {
			if carryOver[i][j] != nil {
				return carryOver[i][j].SentAt
			}
		}
	}
	return time.Time{}
}
