package agent

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Replayed history is text only: a past assistant turn comes back as its reply, with the tool
// rounds that ran inside it gone, and the persisted-results block (tool_context_injection.go)
// leaves out write acks and everything outside the history window. A reply that called a tool and
// one that only claimed to then read the same, and a model shown both learns to write the claim
// without the call. historyToolCallsNote gives each replayed turn that called tools a short record
// of what it called and how each call ended, kept by the app from the stored tool rows.

const (
	// historyToolCallsNotePrefix opens the record. It says who wrote it so the model does not take
	// it for its own words (and copy it into replies) or for the user's.
	historyToolCallsNotePrefix = "Tool calls that ran during the assistant reply above, as recorded by the app (not written by the assistant; ids shortened): "
	// maxHistoryToolCallsChars caps the list part of one turn's record. Calls past it are counted,
	// not listed.
	maxHistoryToolCallsChars = 360
	// historyToolCallErrorRunes and historyToolCallNameRunes cap an error reason and a created
	// thing's name in an entry.
	historyToolCallErrorRunes = 60
	historyToolCallNameRunes  = 40
	historyToolCallIDRunes    = 8
)

// historyToolCallIDKeys are the result fields an entry takes its id from, in order of preference.
var historyToolCallIDKeys = []string{"id", "memory_id", "agent_job_id", "entity_id", "personality_id", "mode_id", "attachment_id", "file_id"}

// historyToolCallsSkipID are tools whose result ids name the thing they act on behalf of, not what
// they made, so the entry leaves the id out (update_scratchpad's personality_id is the owner's).
var historyToolCallsSkipID = map[string]bool{
	tools.UpdateScratchpadToolSpec.Name: true,
}

// appendHistoryToolCalls adds msg's record after its replayed turn, when msg is an assistant turn
// that called tools. It is cacheable like the turn itself: it is derived only from stored rows,
// so it is the same on every rebuild and the history prefix stays stable.
func appendHistoryToolCalls(modelCtx *provider.ModelContext, msg *models.ChatMessage) {
	if modelCtx == nil || msg == nil || msg.Origin != models.MessageOriginAssistant {
		return
	}
	if note := historyToolCallsNote(msg.ToolCalls); note != "" {
		modelCtx.Append(provider.SegmentKindHistoryToolCalls, provider.RoleDeveloper, note, true)
	}
}

// historyToolCallsNote renders calls as one line, e.g.
//
//	create_personality → created "Wren" (bc6a7c8b); update_scratchpad → ok ×2
//
// after historyToolCallsNotePrefix, or "" when there are none to show. The display-only
// "Load Memory" / "Load Context" rows are not calls the model made, so they are left out.
// Calls are ordered by step, time and id rather than as loaded, so the line never changes
// between rebuilds.
func historyToolCallsNote(calls []*models.ToolCall) string {
	ordered := make([]*models.ToolCall, 0, len(calls))
	for _, tc := range calls {
		if tc == nil || isEnrichmentToolCallName(tc.ToolName) || strings.TrimSpace(tc.ToolName) == "" {
			continue
		}
		ordered = append(ordered, tc)
	}
	if len(ordered) == 0 {
		return ""
	}
	slices.SortStableFunc(ordered, func(a, b *models.ToolCall) int {
		if c := cmp.Compare(a.Step, b.Step); c != 0 {
			return c
		}
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID.String(), b.ID.String())
	})

	// Consecutive identical entries collapse into one with a count.
	type entry struct {
		text  string
		count int
	}
	var entries []entry
	for _, tc := range ordered {
		text := strings.TrimSpace(tc.ToolName) + " → " + summarizeHistoryToolCall(tc)
		if n := len(entries); n > 0 && entries[n-1].text == text {
			entries[n-1].count++
			continue
		}
		entries = append(entries, entry{text: text, count: 1})
	}

	var b strings.Builder
	for i, e := range entries {
		text := e.text
		if e.count > 1 {
			text += fmt.Sprintf(" ×%d", e.count)
		}
		sep := ""
		if i > 0 {
			sep = "; "
		}
		if b.Len() > 0 && b.Len()+len(sep)+len(text) > maxHistoryToolCallsChars {
			rest := 0
			for _, r := range entries[i:] {
				rest += r.count
			}
			fmt.Fprintf(&b, "; +%d more", rest)
			break
		}
		b.WriteString(sep)
		b.WriteString(text)
	}
	return historyToolCallsNotePrefix + b.String()
}

func isEnrichmentToolCallName(name string) bool {
	name = strings.TrimSpace(name)
	return name == memoryEnrichmentToolCallName || name == contextEnrichmentToolCallName
}

// summarizeHistoryToolCall is how a call ended, in a few words: the error, or the outcome its
// result reports (status, action, or success) with the name and short id of what it made or
// changed. Never the output itself: that stays in the persisted-results block.
func summarizeHistoryToolCall(tc *models.ToolCall) string {
	if e := strings.TrimSpace(tc.ToolError); e != "" {
		return "error: " + clipRunes(e, historyToolCallErrorRunes)
	}
	out := strings.TrimSpace(tc.ToolOutput)
	if out == "" {
		return "no result"
	}
	var res map[string]any
	if !strings.HasPrefix(out, "{") || json.Unmarshal([]byte(out), &res) != nil {
		return "ok"
	}

	outcome := "ok"
	failed := false
	if success, ok := res["success"].(bool); ok && !success {
		outcome, failed = "failed", true
	}
	if approved, ok := res["approved"].(bool); ok && !approved {
		outcome, failed = "not approved", true
	}
	for _, key := range []string{"status", "action"} {
		if s := stringField(res, key); s != "" {
			outcome = s
			break
		}
	}
	if e := stringField(res, "error"); e != "" {
		return outcome + ": " + clipRunes(e, historyToolCallErrorRunes)
	}
	if failed {
		return outcome
	}

	parts := []string{outcome}
	for _, key := range []string{"name", "title"} {
		if s := stringField(res, key); s != "" {
			parts = append(parts, fmt.Sprintf("%q", clipRunes(s, historyToolCallNameRunes)))
			break
		}
	}
	if !historyToolCallsSkipID[tc.ToolName] {
		for _, key := range historyToolCallIDKeys {
			if s := stringField(res, key); s != "" {
				parts = append(parts, "("+shortID(s)+")")
				break
			}
		}
	}
	return strings.Join(parts, " ")
}

// stringField is res[key] as a single-line trimmed string, or "" when it is not a string.
func stringField(res map[string]any, key string) string {
	s, _ := res[key].(string)
	return strings.Join(strings.Fields(s), " ")
}

// shortID is the first historyToolCallIDRunes runes of id, as ids are shown in the chat.
func shortID(id string) string {
	if r := []rune(id); len(r) > historyToolCallIDRunes {
		return string(r[:historyToolCallIDRunes])
	}
	return id
}

// clipRunes is s on one line, cut to n runes with "…" when longer.
func clipRunes(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}
