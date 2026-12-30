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

// compareToolCallOrder orders one turn's calls as they ran: by step, then time. Rows load in no
// particular order.
func compareToolCallOrder(a, b *models.ToolCall) int {
	return cmp.Or(cmp.Compare(a.Step, b.Step), a.CreatedAt.Compare(b.CreatedAt))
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
		if c := compareToolCallOrder(a, b); c != 0 {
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

// historyToolCallOutcomes are the status and action words a result may put in the record, each
// marked true when it means nothing happened. Any other value is left out: the record goes back to
// the model as app-written text, so it never carries a word a tool (an MCP server among them)
// chose freely.
var historyToolCallOutcomes = map[string]bool{
	// Statuses.
	"ok": false, "completed": false, "created": false, "updated": false, "deleted": false,
	"archived": false, "restored": false, "installed": false, "answered": false, "pending": false,
	"in_progress": false, "active": false, "paused": false, "ready": false, "later": false,
	"unchanged": false, "skipped": false,
	"declined": true, "no_answer": true, "failed": true, "conflict": true, "incomplete": true,
	"not_found": true,
	// Actions.
	"create": false, "update": false, "append": false, "add": false, "list": false, "delete": false,
	"read": false, "write": false, "move": false, "copy": false, "patch": false, "search": false,
	"reply": false, "resolve": false, "render": false, "validate": false, "layout": false,
	"set_label": false, "set_style": false, "add_node": false, "add_edge": false, "remove": false,
	"rename": false, "archive": false, "restore": false,
}

// summarizeHistoryToolCall is how a call ended, in a few words: the error, or the outcome its
// result reports (status, action, or success) with the name and short id of what it made or
// changed. Never the output itself: that stays in the persisted-results block.
//
// An MCP tool's result and error text come from its server, so for those only the outcome and id
// are kept: no error reason and no name.
func summarizeHistoryToolCall(tc *models.ToolCall) string {
	external := strings.HasPrefix(strings.TrimSpace(tc.ToolName), mcpToolNamePrefix)
	withReason := func(outcome, reason string) string {
		if external || reason == "" {
			return outcome
		}
		return outcome + ": " + clipRunes(reason, historyToolCallErrorRunes)
	}
	out := strings.TrimSpace(tc.ToolOutput)
	if e := strings.TrimSpace(tc.ToolError); e != "" {
		if !toolOutputReportsError(e) {
			return withReason("error", e)
		}
		// A tool's own {"error": ...} answer, saved as a failed call (what-iff#763): read it as
		// the result it is, so the reason is its error text rather than the raw JSON.
		out = e
	}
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
		s := strings.ToLower(stringField(res, key))
		if failure, known := historyToolCallOutcomes[s]; known {
			outcome, failed = s, failed || failure
			break
		}
	}
	if e := stringField(res, "error"); e != "" {
		// A result that reports an error and no failure of its own (entity_get's not-found, say)
		// still failed: never "ok: <error>".
		if !failed {
			outcome = "error"
		}
		return withReason(outcome, e)
	}
	if failed {
		return outcome
	}

	parts := []string{outcome}
	if !external {
		for _, key := range []string{"name", "title"} {
			if s := stringField(res, key); s != "" {
				parts = append(parts, fmt.Sprintf("%q", clipRunes(s, historyToolCallNameRunes)))
				break
			}
		}
	}
	if !historyToolCallsSkipID[tc.ToolName] {
		for _, key := range historyToolCallIDKeys {
			if id := shortID(stringField(res, key)); id != "" {
				parts = append(parts, "("+id+")")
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

// shortID is the first historyToolCallIDRunes characters of id, as ids are shown in the chat, or ""
// when id is not id-shaped (letters, digits, '-' and '_' only).
func shortID(id string) string {
	for _, r := range id {
		if !(r == '-' || r == '_' || ('0' <= r && r <= '9') || ('a' <= r && r <= 'z') || ('A' <= r && r <= 'Z')) {
			return ""
		}
	}
	if len(id) > historyToolCallIDRunes {
		return id[:historyToolCallIDRunes]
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
