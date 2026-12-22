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
	case days < 330:
		return fmt.Sprintf("about %d months", int(math.Round(days/30.44)))
	case days < 547.5:
		return "about a year"
	}
	return fmt.Sprintf("about %d years", max(2, int(math.Round(days/365.25))))
}

// previousSentAt is when the newest message sent before the turn's own (sent at sentAt) was sent,
// among the history and the carried-over turns: where the turn's message will sit in later history,
// so its note then is the note now. A reply saved after the message was sent (a job finishing
// while the message waited for its turn) is not the message before it. Zero when there is none, or
// when sentAt is zero.
func previousSentAt(sentAt time.Time, carryOver [][2]*models.ChatMessage, history []*models.ChatMessage) time.Time {
	var previous time.Time
	consider := func(msg *models.ChatMessage) {
		if msg != nil && msg.SentAt.Before(sentAt) && msg.SentAt.After(previous) {
			previous = msg.SentAt
		}
	}
	for _, msg := range history {
		consider(msg)
	}
	for _, turn := range carryOver {
		consider(turn[0])
		consider(turn[1])
	}
	return previous
}
