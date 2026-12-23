package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
)

// The extraction loop's tools (ADR 0x058). Tier 1 is find_context (read), create_memory (staged),
// archive_memory, update_memory, and log_note (the self-notes log).
//
// Tier 2's entity writes are not a tool: create_memory takes the fact's subjects (about), and the
// facts the merge step stores go through the unified save (memory_pages.go), as in the one-shot
// extraction. The rest of Tier 2 (agent-file writes, one-off jobs) plugs in by adding an
// extractionTool to extractionTools: its spec, whether a chat is offered it, and a run function that
// does the work and records what it did with box.record. Anything added must stay
// maintenance-shaped: never the scratchpad, nothing user-facing, spending or social.
// TestExtractionToolsetIsNarrow pins the list.

// extractionTool is one tool the extraction loop offers.
type extractionTool struct {
	spec tools.FunctionToolSpec
	// offered reports whether the loop offers the tool in this chat; nil means always.
	offered func(chatCtx *chatContext) bool
	// run executes a call. It returns the tool's output for the model and whether it failed, and
	// records its own log entries.
	run func(ctx context.Context, box *extractionToolbox, input []byte) (out string, isErr bool)
}

// extractionToolbox is one extraction run's tools and what they did: the memories staged for the
// merge step, the loaded memories archived or corrected, and the self-notes log.
type extractionToolbox struct {
	a       *Agent
	chatCtx *chatContext
	tools   map[string]extractionTool
	order   []string
	round   int

	staged   []models.ExtractedMemory
	archived map[uuid.UUID]struct{}
	updated  map[uuid.UUID]string
	log      *models.ExtractionLog
}

const (
	extractionCreateMemoryTool = "create_memory"
	extractionLogNoteTool      = "log_note"
	// maxExtractionNoteRunes caps one log_note entry.
	maxExtractionNoteRunes = 500
)

// newExtractionToolbox builds the toolset for one run in chatCtx's chat.
func (a *Agent) newExtractionToolbox(chatCtx *chatContext) *extractionToolbox {
	box := &extractionToolbox{
		a:        a,
		chatCtx:  chatCtx,
		tools:    map[string]extractionTool{},
		archived: map[uuid.UUID]struct{}{},
		updated:  map[uuid.UUID]string{},
		log:      &models.ExtractionLog{},
	}
	for _, t := range extractionTools() {
		if t.offered != nil && !t.offered(chatCtx) {
			continue
		}
		box.tools[t.spec.Name] = t
		box.order = append(box.order, t.spec.Name)
	}
	return box
}

// extractionTools is every tool the loop can offer, in the order it offers them.
func extractionTools() []extractionTool {
	notSandboxed := func(c *chatContext) bool { return !c.chat.IsSandboxed() }
	return []extractionTool{
		{spec: tools.RecallToolSpec, run: runExtractionFindContext},
		{spec: extractionCreateMemorySpec, run: runExtractionCreateMemory},
		// A sandboxed chat may change only memories it created, and these two touch the owner's;
		// the tools refuse there anyway, so they are not offered.
		{spec: tools.ArchiveMemoryToolSpec, offered: notSandboxed, run: runExtractionArchiveMemory},
		{spec: tools.UpdateMemoryToolSpec, offered: notSandboxed, run: runExtractionUpdateMemory},
		{spec: extractionLogNoteSpec, run: runExtractionLogNote},
	}
}

// specs are the tool definitions sent to the model.
func (b *extractionToolbox) specs() []tools.FunctionToolSpec {
	out := make([]tools.FunctionToolSpec, 0, len(b.order))
	for _, name := range b.order {
		spec := b.tools[name].spec
		if name == extractionCreateMemoryTool {
			switch {
			case b.chatCtx.externalMemoryChat():
				spec = extractionCreateRelayMemorySpec
			case b.chatCtx.filesEntityPages():
				spec = extractionCreatePagedMemorySpec
			}
		}
		out = append(out, spec)
	}
	return out
}

// execute runs one tool call of a round. A tool the loop does not offer is refused, and recorded:
// the model asking for one is worth seeing in the log.
func (b *extractionToolbox) execute(ctx context.Context, round int, use provider.ToolUse) provider.ToolResult {
	b.round = round
	t, ok := b.tools[use.Name]
	if !ok {
		msg := fmt.Sprintf("%s is not available during memory extraction; the tools are: %s", use.Name, strings.Join(b.order, ", "))
		b.record(models.ExtractionLogEntry{Kind: models.ExtractionEntryTool, Tool: use.Name, Summary: "refused: not an extraction tool", Error: msg})
		return provider.ToolResult{Output: toolErrorJSON(msg), IsErr: true}
	}
	out, isErr := t.run(ctx, b, use.Input)
	return provider.ToolResult{Output: out, IsErr: isErr}
}

// record appends an entry to the log, stamped with the current round.
func (b *extractionToolbox) record(e models.ExtractionLogEntry) {
	if b.log == nil {
		return
	}
	e.Round = b.round
	b.log.Entries = append(b.log.Entries, e)
}

// applyToLoadedMemories brings the chat's loaded memories up to date with what the loop did, so the
// merge step neither folds an archived memory nor works from a corrected one's old text.
func (b *extractionToolbox) applyToLoadedMemories() {
	if len(b.archived) == 0 && len(b.updated) == 0 {
		return
	}
	live := make([]*models.Memory, 0, len(b.chatCtx.liveMemories))
	for _, mem := range b.chatCtx.liveMemories {
		if mem == nil {
			continue
		}
		if _, gone := b.archived[mem.ID]; gone {
			continue
		}
		if content, ok := b.updated[mem.ID]; ok {
			cp := *mem
			cp.Content = content
			mem = &cp
		}
		live = append(live, mem)
	}
	b.chatCtx.liveMemories = live
}

func toolErrorJSON(msg string) string {
	b, _ := json.Marshal(map[string]string{"error": msg})
	return string(b)
}

// --- find_context ---

func runExtractionFindContext(ctx context.Context, b *extractionToolbox, input []byte) (string, bool) {
	var args struct {
		Mode   string `json:"mode"`
		Query  string `json:"query"`
		Target string `json:"target"`
	}
	_ = json.Unmarshal(input, &args)
	what := strings.TrimSpace(args.Query)
	if what == "" {
		what = strings.TrimSpace(args.Target)
	}
	entry := models.ExtractionLogEntry{Kind: models.ExtractionEntryTool, Tool: tools.RecallToolSpec.Name,
		Summary: strings.TrimSpace(args.Mode + ": " + what)}
	if b.a.recallTool == nil {
		entry.Error = "find_context is not configured"
		b.record(entry)
		return toolErrorJSON(entry.Error), true
	}
	out, memories, _, err := b.a.recallTool.Recall(ctx, b.chatCtx.chat, input)
	if err != nil {
		entry.Error = err.Error()
		b.record(entry)
		return toolErrorJSON("find_context failed: " + err.Error()), true
	}
	// What it found joins the loaded set, so the merge step can fold duplicates of it too.
	b.chatCtx.addLoadedMemories(memories)
	for _, m := range memories {
		if m != nil {
			entry.MemoryIDs = append(entry.MemoryIDs, m.ID)
		}
	}
	b.record(entry)
	return out, false
}

// --- create_memory (staged) ---

const extractionCreateMemoryDescription = `Save one new long-term memory. It is not written at once: after you finish, every memory you saved goes through the merge step, which folds it into any near-duplicate already stored.

Before saving something that may already be stored, check with find_context (mode "search"); if it is there and still right, skip it and say so with log_note (kind "skip"). If a stored memory is close but wrong, correct it with update_memory instead of saving a second one.

One fact per memory, in plain words, specific and durable. Not a log of what happened in the conversation.`

var extractionCreateMemoryProperties = map[string]interface{}{
	"content": map[string]interface{}{
		"type":        "string",
		"description": "The memory itself: the fact, preference or decision, not a description of the conversation.",
	},
	"scope": map[string]interface{}{
		"type":        "string",
		"enum":        []string{"User", "Chat"},
		"description": "User: true across conversations (who the user is, what they prefer). Chat: specific to this conversation (its project, decisions, constraints).",
	},
	"confidence": map[string]interface{}{
		"type":        "string",
		"enum":        []string{"low", "medium", "high"},
		"description": "high: very likely true and durable; medium: probably true, may drift; low: uncertain or short-lived.",
	},
}

var extractionCreateMemorySpec = tools.FunctionToolSpec{
	Name:        extractionCreateMemoryTool,
	Description: extractionCreateMemoryDescription,
	Properties:  extractionCreateMemoryProperties,
	Required:    []string{"content", "scope", "confidence"},
}

// extractionCreateRelayMemorySpec is create_memory in a relay thread, where each memory names the
// person it came from (as the one-shot relay schema does).
var extractionCreateRelayMemorySpec = func() tools.FunctionToolSpec {
	props := make(map[string]interface{}, len(extractionCreateMemoryProperties)+1)
	for k, v := range extractionCreateMemoryProperties {
		props[k] = v
	}
	props["speaker"] = map[string]interface{}{
		"type":        "string",
		"description": "The display name of the person this memory came from, exactly as labelled in their message. Empty when unclear or when it is your own observation.",
	}
	return tools.FunctionToolSpec{
		Name:        extractionCreateMemoryTool,
		Description: extractionCreateMemoryDescription,
		Properties:  props,
		Required:    []string{"content", "scope", "confidence", "speaker"},
	}
}()

// extractionCreatePagedMemorySpec is create_memory where facts also go on entity pages: each memory
// may name its subjects, as the one-shot checkpoint schema does.
var extractionCreatePagedMemorySpec = func() tools.FunctionToolSpec {
	props := make(map[string]interface{}, len(extractionCreateMemoryProperties)+1)
	for k, v := range extractionCreateMemoryProperties {
		props[k] = v
	}
	props["about"] = map[string]interface{}{
		"type":        "array",
		"items":       map[string]interface{}{"type": "string"},
		"description": "Up to 3 names of the specific people, places, projects or things this memory is about, as you would title a page about each (for example \"Dana Lee\" or \"Project Orchard\"). The fact is also added to each one's page, created if there is none. Never the user or yourself, and not general topics. Leave it out for a Chat memory.",
	}
	return tools.FunctionToolSpec{
		Name:        extractionCreateMemoryTool,
		Description: extractionCreateMemoryDescription,
		Properties:  props,
		Required:    []string{"content", "scope", "confidence"},
	}
}()

func runExtractionCreateMemory(_ context.Context, b *extractionToolbox, input []byte) (string, bool) {
	var args struct {
		Content    string   `json:"content"`
		Scope      string   `json:"scope"`
		Confidence string   `json:"confidence"`
		Speaker    string   `json:"speaker"`
		About      []string `json:"about"`
	}
	entry := models.ExtractionLogEntry{Kind: models.ExtractionEntryTool, Tool: extractionCreateMemoryTool}
	fail := func(msg string) (string, bool) {
		entry.Error = msg
		b.record(entry)
		return toolErrorJSON(msg), true
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return fail(fmt.Sprintf("invalid arguments: %v", err))
	}
	content := strings.TrimSpace(args.Content)
	if content == "" {
		return fail("content is required")
	}
	entry.Summary = content
	scope := args.Scope
	if scope != "User" && scope != "Chat" {
		return fail(`scope must be "User" or "Chat"`)
	}
	conf := models.MemoryConfidence(strings.ToLower(strings.TrimSpace(args.Confidence)))
	switch conf {
	case "low", "medium", "high":
	default:
		conf = "medium"
	}
	mem := models.ExtractedMemory{Content: content, Scope: scope, Confidence: conf}
	if b.chatCtx.externalMemoryChat() {
		mem.Speaker = strings.TrimSpace(args.Speaker)
	}
	if b.chatCtx.filesEntityPages() {
		mem.About = args.About
	}
	b.staged = append(b.staged, mem)
	b.record(entry)
	out, _ := json.Marshal(map[string]any{
		"success": true,
		"staged":  len(b.staged),
		"note":    "Saved for the merge step, which runs after you finish.",
	})
	return string(out), false
}

// --- archive_memory ---

func runExtractionArchiveMemory(ctx context.Context, b *extractionToolbox, input []byte) (string, bool) {
	var args struct {
		MemoryID string `json:"memory_id"`
		Reason   string `json:"reason"`
	}
	_ = json.Unmarshal(input, &args)
	entry := models.ExtractionLogEntry{Kind: models.ExtractionEntryTool, Tool: tools.ArchiveMemoryToolSpec.Name, Summary: strings.TrimSpace(args.Reason)}
	out, err := b.a.extractionArchiveTool().Archive(ctx, b.chatCtx.chat, b.chatCtx.externalMemoryChat(), input)
	if err != nil {
		entry.Error = err.Error()
		b.record(entry)
		return toolErrorJSON("archive_memory failed: " + err.Error()), true
	}
	var res struct {
		Success  bool   `json:"success"`
		MemoryID string `json:"memory_id"`
		Content  string `json:"content"`
		Error    string `json:"error"`
	}
	_ = json.Unmarshal([]byte(out), &res)
	if !res.Success {
		entry.Error = res.Error
		b.record(entry)
		return out, true
	}
	if id, err := uuid.Parse(strings.TrimPrefix(res.MemoryID, "memory:")); err == nil {
		entry.MemoryIDs = []uuid.UUID{id}
		b.archived[id] = struct{}{}
	}
	entry.Before = res.Content
	b.record(entry)
	return out, false
}

// extractionArchiveTool is the agent's archive_memory, or one over its datastore when the agent was
// built without one.
func (a *Agent) extractionArchiveTool() *tools.ArchiveMemoryTool {
	if a.archiveMemoryTool != nil {
		return a.archiveMemoryTool
	}
	return tools.NewArchiveMemoryTool(a.ds, a.logger)
}

// --- update_memory ---

func runExtractionUpdateMemory(ctx context.Context, b *extractionToolbox, input []byte) (string, bool) {
	entry := models.ExtractionLogEntry{Kind: models.ExtractionEntryTool, Tool: tools.UpdateMemoryToolSpec.Name}
	out, update, err := b.a.updateMemoryTool().Update(ctx, b.chatCtx.chat, b.chatCtx.externalMemoryChat(), input)
	if err != nil {
		entry.Error = err.Error()
		b.record(entry)
		return toolErrorJSON("update_memory failed: " + err.Error()), true
	}
	if update == nil {
		var res struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal([]byte(out), &res)
		entry.Error = res.Error
		b.record(entry)
		return out, true
	}
	entry.MemoryIDs = []uuid.UUID{update.MemoryID}
	entry.Before = update.Before
	entry.Summary = update.After
	if update.Reason != "" {
		entry.Summary += " (" + update.Reason + ")"
	}
	b.updated[update.MemoryID] = update.After
	b.record(entry)
	return out, false
}

// updateMemoryTool is update_memory over the agent's datastore and embedder.
func (a *Agent) updateMemoryTool() *tools.UpdateMemoryTool {
	var embed func(ctx context.Context, text string) ([]float32, error)
	if a.memoryTool != nil {
		embed = a.memoryTool.CreateEmbedding
	}
	return tools.NewUpdateMemoryTool(a.ds, embed, a.logger)
}

// --- log_note (self-notes) ---

var extractionLogNoteSpec = tools.FunctionToolSpec{
	Name: extractionLogNoteTool,
	Description: `Write a line in this extraction's log, which the user can read to see what you did and why. Your tool calls are logged for you; use this for what they don't show:
- intent: what you are about to check or change, before you do it.
- skip: something you decided not to save or change, and why ("already stored as memory:<uuid>", "small talk", "not durable").
- note: anything else worth having on the record, such as a contradiction you noticed but left alone.
Keep each note to a sentence.`,
	Properties: map[string]interface{}{
		"kind": map[string]interface{}{
			"type": "string",
			"enum": []string{"intent", "skip", "note"},
		},
		"text": map[string]interface{}{
			"type":        "string",
			"description": "The note, in one sentence.",
		},
		"memory_ids": map[string]interface{}{
			"type":        "array",
			"items":       map[string]interface{}{"type": "string"},
			"description": "Memories the note is about (memory:<uuid>), if any.",
		},
	},
	Required: []string{"kind", "text"},
}

func runExtractionLogNote(_ context.Context, b *extractionToolbox, input []byte) (string, bool) {
	var args struct {
		Kind      string   `json:"kind"`
		Text      string   `json:"text"`
		MemoryIDs []string `json:"memory_ids"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return toolErrorJSON(fmt.Sprintf("invalid arguments: %v", err)), true
	}
	text := strings.TrimSpace(args.Text)
	if text == "" {
		return toolErrorJSON("text is required"), true
	}
	if utf8.RuneCountInString(text) > maxExtractionNoteRunes {
		text = truncateRunes(text, maxExtractionNoteRunes)
	}
	kind := models.ExtractionEntryNote
	switch args.Kind {
	case "intent":
		kind = models.ExtractionEntryIntent
	case "skip":
		kind = models.ExtractionEntrySkip
	}
	entry := models.ExtractionLogEntry{Kind: kind, Summary: text}
	for _, raw := range args.MemoryIDs {
		if id, err := uuid.Parse(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "memory:"))); err == nil {
			entry.MemoryIDs = append(entry.MemoryIDs, id)
		}
	}
	b.record(entry)
	return `{"success":true}`, false
}
