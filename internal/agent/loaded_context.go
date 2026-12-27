package agent

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// The compaction log records the non-memory context a conversation segment loaded, next to its
// memories (#623): retrieved items (ADR 0x056) and what entity_get, agent_file_read and
// find_context read. The items are collected as the turn's context is built (retrieved ones) and
// from the saved tool calls of the segment, then snapshotted when a checkpoint opens its
// CompactionEvent. Each is an excerpt: the log shows what the model saw, it does not store it again.

// retrievedLoadedContext maps pre-turn retrieved items (ENTITY / SUMMARY / FILE_POINTER) to
// loaded-context items. Items without text are left out.
func retrievedLoadedContext(items []models.AdditionalContextItem) []models.CompactionLoadedContext {
	var out []models.CompactionLoadedContext
	for _, it := range items {
		typ, ok := loadedContextTypeForRetrieved(it.Type)
		if !ok || strings.TrimSpace(it.Content) == "" {
			continue
		}
		out = append(out, models.CompactionLoadedContext{
			Type:    typ,
			Ref:     it.Ref,
			Via:     models.CompactionContextViaRetrieved,
			Content: it.Content,
		})
	}
	return out
}

func loadedContextTypeForRetrieved(t string) (string, bool) {
	switch t {
	case models.AdditionalContextTypeEntity:
		return models.CompactionContextEntity, true
	case models.AdditionalContextTypeSummary:
		return models.CompactionContextSummary, true
	case models.AdditionalContextTypeFilePointer:
		return models.CompactionContextFile, true
	}
	return "", false
}

// toolLoadedContext reads the non-memory context out of saved tool calls: entity pages from
// entity_get, files from agent_file_read, and files, summaries and conversations from find_context.
// A failed or empty call loaded nothing. Memories (find_context's) are not here; they are in the
// loaded-memory list.
func toolLoadedContext(calls []*models.ToolCall) []models.CompactionLoadedContext {
	var out []models.CompactionLoadedContext
	for _, tc := range calls {
		if tc == nil || strings.TrimSpace(tc.ToolError) != "" || strings.TrimSpace(tc.ToolOutput) == "" {
			continue
		}
		switch tc.ToolName {
		case tools.EntityGetToolSpec.Name:
			out = append(out, entityGetLoadedContext(tc)...)
		case tools.AgentFileReadToolSpec.Name:
			out = append(out, agentFileReadLoadedContext(tc)...)
		case tools.RecallToolSpec.Name:
			out = append(out, findContextLoadedContext(tc)...)
		}
	}
	return out
}

func entityGetLoadedContext(tc *models.ToolCall) []models.CompactionLoadedContext {
	var res struct {
		Entities []struct {
			Name  string `json:"name"`
			Found bool   `json:"found"`
			Body  string `json:"body"`
		} `json:"entities"`
	}
	if json.Unmarshal([]byte(tc.ToolOutput), &res) != nil {
		return nil
	}
	var out []models.CompactionLoadedContext
	for _, e := range res.Entities {
		if !e.Found || strings.TrimSpace(e.Name) == "" {
			continue
		}
		item := models.CompactionLoadedContext{
			Type:    models.CompactionContextEntity,
			Name:    e.Name,
			Via:     tc.ToolName,
			Content: e.Body,
		}
		// The ref matches a retrieved item's ("entity:<key>"), so the same page read both ways is one row.
		if key, err := models.NormalizeEntityKey(e.Name); err == nil {
			item.Ref = "entity:" + key
		}
		out = append(out, item)
	}
	return out
}

func agentFileReadLoadedContext(tc *models.ToolCall) []models.CompactionLoadedContext {
	var res struct {
		File *struct {
			ID   string `json:"id"`
			Path string `json:"path"`
		} `json:"file"`
		Content *string `json:"content"`
	}
	if json.Unmarshal([]byte(tc.ToolOutput), &res) != nil || res.File == nil || res.File.ID == "" {
		return nil
	}
	item := models.CompactionLoadedContext{
		Type: models.CompactionContextFile,
		Ref:  "file:" + res.File.ID,
		Name: res.File.Path,
		Via:  tc.ToolName,
	}
	if res.Content != nil {
		item.Content = *res.Content
	}
	return []models.CompactionLoadedContext{item}
}

// findContextLoadedContext reads a find_context result's chunks and conversations. Its memories are
// skipped (the loaded-memory list has them).
func findContextLoadedContext(tc *models.ToolCall) []models.CompactionLoadedContext {
	var res struct {
		Chunks []struct {
			SourceType     string `json:"source_type"`
			Name           string `json:"name"`
			AttachmentID   string `json:"attachment_id"`
			ConversationID string `json:"conversation_id"`
			Text           string `json:"text"`
		} `json:"chunks"`
		Conversations []struct {
			ConversationID   string `json:"conversation_id"`
			ConversationName string `json:"conversation_name"`
			Summary          string `json:"summary"`
			Messages         []struct {
				Origin string `json:"origin"`
				Text   string `json:"text"`
			} `json:"messages"`
		} `json:"conversations"`
	}
	if json.Unmarshal([]byte(tc.ToolOutput), &res) != nil {
		return nil
	}
	var out []models.CompactionLoadedContext
	for _, c := range res.Chunks {
		item := models.CompactionLoadedContext{Name: c.Name, Via: tc.ToolName, Content: c.Text}
		switch c.SourceType {
		case "file":
			item.Type = models.CompactionContextFile
			if c.AttachmentID != "" {
				item.Ref = "file:" + c.AttachmentID
			}
		case "summary":
			item.Type = models.CompactionContextSummary
			if c.ConversationID != "" {
				item.Ref = "summary:" + c.ConversationID
			}
		case "conversation":
			item.Type = models.CompactionContextThread
			// A bookmark is a conversation chunk too, all named "bookmark": the ID keeps two apart.
			if c.ConversationID != "" {
				item.Ref = "conversation:" + c.ConversationID
			}
		default:
			continue
		}
		out = append(out, item)
	}
	for _, c := range res.Conversations {
		// The summary and the messages are listed apart, so each lands in its own section.
		if strings.TrimSpace(c.Summary) != "" {
			summary := models.CompactionLoadedContext{
				Type:    models.CompactionContextSummary,
				Name:    c.ConversationName,
				Via:     tc.ToolName,
				Content: c.Summary,
			}
			if c.ConversationID != "" {
				summary.Ref = "summary:" + c.ConversationID
			}
			out = append(out, summary)
		}
		if len(c.Messages) == 0 {
			continue
		}
		item := models.CompactionLoadedContext{
			Type: models.CompactionContextThread,
			Name: c.ConversationName,
			Via:  tc.ToolName,
		}
		if c.ConversationID != "" {
			item.Ref = "conversation:" + c.ConversationID
		}
		lines := make([]string, 0, len(c.Messages))
		for _, m := range c.Messages {
			lines = append(lines, m.Origin+": "+m.Text)
		}
		item.Content = strings.Join(lines, "\n")
		out = append(out, item)
	}
	return out
}

// toolCallsOf lists the tool calls saved on messages, in order.
func toolCallsOf(msgs []*models.ChatMessage) []*models.ToolCall {
	var out []*models.ToolCall
	for _, m := range msgs {
		if m != nil {
			out = append(out, m.ToolCalls...)
		}
	}
	return out
}

// compactionLoadedContext is the segment's non-memory context for a checkpoint's audit record:
// what the context held when it was built (retrieved items, and tool reads from earlier turns of
// the segment) plus this turn's own tool calls. One row per item, a repeat read folded into the
// first, each excerpted and at most models.CompactionContextMaxItems in all.
func compactionLoadedContext(modelContext *provider.ModelContext, turnToolCalls []*models.ToolCall) []models.CompactionLoadedContext {
	var held []models.CompactionLoadedContext
	if modelContext != nil {
		held = modelContext.LoadedContext
	}
	return mergeLoadedContext(held, toolLoadedContext(turnToolCalls))
}

// mergeLoadedContext folds lists, oldest first, into one deduped, excerpted list. An item is the
// same item when its type and ref (or, with no ref, name) match; a later sighting with other text
// adds to the excerpt, room permitting, so two chunks of one file show both.
func mergeLoadedContext(lists ...[]models.CompactionLoadedContext) []models.CompactionLoadedContext {
	var out []models.CompactionLoadedContext
	index := map[string]int{}
	for _, list := range lists {
		for _, it := range list {
			id := it.Ref
			if id == "" {
				id = "name:" + strings.ToLower(strings.TrimSpace(it.Name))
			}
			if id == "name:" && strings.TrimSpace(it.Content) == "" {
				continue
			}
			key := it.Type + "\x00" + id
			it.Content = strings.TrimSpace(it.Content)
			if i, ok := index[key]; ok {
				out[i].Content = joinExcerpts(out[i].Content, it.Content)
				continue
			}
			if len(out) >= models.CompactionContextMaxItems {
				continue
			}
			it.Content = excerptRunes(it.Content, models.CompactionContextExcerptRunes)
			index[key] = len(out)
			out = append(out, it)
		}
	}
	return out
}

// excerptMatchRunes is how much of a text's start must already be in an excerpt for the text to count
// as seen.
const excerptMatchRunes = 40

// joinExcerpts appends more to an item's excerpt when it adds something and the excerpt has room.
// When more is the excerpt's own text at greater length (an item seen first as a snippet, then in
// full), it takes the excerpt's place.
func joinExcerpts(have, more string) string {
	more = strings.TrimSpace(more)
	if more == "" || strings.Contains(have, more) {
		return have
	}
	if start := []rune(more); len(start) > excerptMatchRunes && strings.Contains(have, string(start[:excerptMatchRunes])) {
		if strings.HasPrefix(more, strings.TrimSuffix(have, "…")) {
			return excerptRunes(more, models.CompactionContextExcerptRunes)
		}
		return have
	}
	room := models.CompactionContextExcerptRunes - utf8.RuneCountInString(have) - 3
	if room < 20 {
		return have
	}
	if have == "" {
		return excerptRunes(more, models.CompactionContextExcerptRunes)
	}
	return have + " … " + excerptRunes(more, room)
}

// excerptRunes cuts s to at most n runes, marking the cut.
func excerptRunes(s string, n int) string {
	s = strings.TrimSpace(s)
	if n <= 0 || utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimRight(string(r[:n-1]), " \n\t") + "…"
}
