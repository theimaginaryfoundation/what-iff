package agent

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

var tzLocationCache sync.Map // map[string]*time.Location

// agentMessageTimestampLayout is the stable human-readable stamp injected on
// user messages as [sys:…]. Weekday short name + local date/time + numeric
// offset so agents can reason about day-of-week without parsing ISO-8601.
// Example: "Sun 2026-09-13 08:46:51 -04:00". This is intentionally not
// RFC3339; treat layout changes as a prompt/protocol change (update
// baseSystemPromptMechanics + docs together).
const agentMessageTimestampLayout = "Mon 2006-01-02 15:04:05 -07:00"

// formatUserMessageWithTime prefixes body with a [sys:…] timestamp tag using
// agentMessageTimestampLayout in the client's timezone.
// If t is zero the body is returned unchanged (no prefix injected for unknown times).
func formatUserMessageWithTime(t time.Time, tz string, body string) string {
	if t.IsZero() {
		return body
	}
	loc := resolveTimezoneLocation(tz)
	return fmt.Sprintf("[sys:%s] %s", t.In(loc).Format(agentMessageTimestampLayout), body)
}

func normalizeTimezoneName(tz string) string {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		return "UTC"
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return "UTC"
	}
	return tz
}

func resolveTimezoneLocation(tz string) *time.Location {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		return time.UTC
	}

	if cached, ok := tzLocationCache.Load(tz); ok {
		if loc, ok := cached.(*time.Location); ok && loc != nil {
			return loc
		}
	}

	loc, err := time.LoadLocation(tz)
	if err != nil || loc == nil {
		// If tz is invalid or not available in the runtime, fall back to UTC.
		loc = time.UTC
	}
	tzLocationCache.Store(tz, loc)
	return loc
}
