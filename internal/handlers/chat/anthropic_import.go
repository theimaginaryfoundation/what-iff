package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Supported import export formats.
const (
	importFormatOpenAI    = "openai"
	importFormatAnthropic = "anthropic"
)

// formatProbe captures the discriminating keys of one conversation in an export so we can route to
// the correct parser. OpenAI exports key messages under a "mapping" graph and carry a
// "conversation_id"; Anthropic exports carry a flat "chat_messages" array. Only the presence of a
// key matters, so the values are not decoded: a malformed one must not decide the format.
type formatProbe struct {
	Mapping        json.RawMessage `json:"mapping"`
	ConversationID json.RawMessage `json:"conversation_id"`
	ChatMessages   json.RawMessage `json:"chat_messages"`
}

// format returns the export format the conversation shows, or "" when it has none of the keys.
func (p formatProbe) format() string {
	switch {
	case len(p.ChatMessages) > 0:
		return importFormatAnthropic
	case len(p.Mapping) > 0 || len(p.ConversationID) > 0:
		return importFormatOpenAI
	default:
		return ""
	}
}

// detectImportFormat sniffs the leading JSON structure to decide which parser to use. It reads up
// to the first conversation that shows its format, normally the first one, so a broken entry at the
// start does not turn the export away. Callers must re-open / seek the source to the start before
// parsing for real.
func detectImportFormat(r io.Reader) (string, error) {
	dec := json.NewDecoder(r)
	tok, err := dec.Token()
	if err != nil {
		return "", fmt.Errorf("reading first JSON token: %w", err)
	}

	delim, ok := tok.(json.Delim)
	if !ok {
		return "", errors.New("unrecognized export: expected a JSON array or object at top level")
	}

	switch delim {
	case '[':
		if !dec.More() {
			return "", errors.New("export contains no conversations")
		}
		sawObject := false
		for dec.More() {
			var elem json.RawMessage
			if err := dec.Decode(&elem); err != nil {
				return "", fmt.Errorf("probing conversations: %w", err)
			}
			var probe formatProbe
			if err := json.Unmarshal(elem, &probe); err != nil {
				continue // not an object; the parser reports it
			}
			sawObject = true
			if format := probe.format(); format != "" {
				return format, nil
			}
		}
		if !sawObject {
			return "", errors.New("unrecognized export: the array has no conversations")
		}
		// Nothing tells the formats apart, so there is nothing for either parser to import.
		return importFormatOpenAI, nil
	case '{':
		// Object-wrapped archive (e.g. {"conversations": [...]}). Only OpenAI exports use this shape.
		return importFormatOpenAI, nil
	default:
		return "", errors.New("unrecognized export: unexpected top-level JSON")
	}
}

// anthropicConversation mirrors the relevant fields of an Anthropic conversations.json entry.
type anthropicConversation struct {
	UUID         string             `json:"uuid"`
	Name         string             `json:"name"`
	CreatedAt    time.Time          `json:"created_at"`
	ChatMessages []anthropicMessage `json:"chat_messages"`
}

type anthropicMessage struct {
	Sender    string                  `json:"sender"` // "human" | "assistant"
	Text      string                  `json:"text"`
	CreatedAt time.Time               `json:"created_at"`
	Content   []anthropicContentBlock `json:"content"`
}

type anthropicContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// messageText returns the human/assistant-visible text for a message, preferring the flattened
// top-level "text" and falling back to concatenating "text"-type content blocks (tool blocks ignored).
func (m anthropicMessage) messageText() string {
	if m.Text != "" {
		return m.Text
	}
	var combined string
	for _, b := range m.Content {
		if b.Type == "text" && b.Text != "" {
			if combined != "" {
				combined += "\n"
			}
			combined += b.Text
		}
	}
	return combined
}

// parseAnthropicArchive stream-decodes an Anthropic conversations.json export into role-filtered
// ImportConversations ready for persistence, returning per-conversation parse errors separately,
// and how many conversations those errors lost (one with no messages to import is not a loss).
// now must be in UTC and is used as the fallback when a timestamp is absent.
func parseAnthropicArchive(ctx context.Context, r io.Reader, now time.Time) (convs []models.ImportConversation, errs []string, failed int, err error) {
	now = now.UTC()
	dec := json.NewDecoder(r)

	tok, err := dec.Token()
	if err != nil {
		return nil, nil, 0, fmt.Errorf("reading first JSON token: %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '[' {
		return nil, nil, 0, errors.New("expected a JSON array of conversations")
	}

	for idx := 1; dec.More(); idx++ {
		if err := ctx.Err(); err != nil {
			return convs, errs, failed, err
		}

		var elem json.RawMessage
		if err := dec.Decode(&elem); err != nil {
			// Decoding into a json.RawMessage only fails when the stream itself is
			// malformed or truncated, never because a single conversation is
			// unsupported. json.Decoder keeps that error permanently while More()
			// goes on reporting data, so skipping the entry and continuing would
			// spin forever and grow errs without bound. Stop and report instead.
			return convs, errs, failed, fmt.Errorf("conversation entry %d: %w", idx, err)
		}

		var raw anthropicConversation
		if err := json.Unmarshal(elem, &raw); err != nil {
			errs = append(errs, fmt.Sprintf("conversation entry %d: malformed or unsupported entry; skipped", idx))
			failed++
			continue
		}

		conv, convErrs, lost := prepareAnthropicConversation(raw, now)
		errs = append(errs, convErrs...)
		if conv != nil {
			convs = append(convs, *conv)
		}
		if lost {
			failed++
		}
	}

	return convs, errs, failed, nil
}

// anthropicImportOrigin maps a Claude export chat_messages[].sender to a persistable MessageOrigin.
// ok=false means the message is not imported; knownSkip=true for expected non-chat senders.
func anthropicImportOrigin(sender string) (origin models.MessageOrigin, ok bool, knownSkip bool) {
	switch sender {
	case "human":
		return models.MessageOriginUser, true, false
	case "assistant":
		return models.MessageOriginAssistant, true, false
	case "system", "tool":
		return "", false, true
	default:
		return "", false, false
	}
}

// prepareAnthropicConversation maps a single raw Anthropic conversation to an ImportConversation,
// applying the same role-filtering and title-fallback rules as the OpenAI path. Returns nil when the
// conversation has no usable messages or no stable ID; lost is true only for the second, which has
// messages that will not be imported.
func prepareAnthropicConversation(raw anthropicConversation, now time.Time) (conv *models.ImportConversation, errs []string, lost bool) {
	ts := now
	if !raw.CreatedAt.IsZero() {
		ts = raw.CreatedAt.UTC()
	}
	title := models.NormalizeImportedTitle(raw.Name, "Imported chat "+ts.Format("2006-01-02 15:04"))

	var (
		msgs         []models.ChatMessage
		unknownRoles int
	)
	for _, m := range raw.ChatMessages {
		origin, ok, knownSkip := anthropicImportOrigin(m.Sender)
		if !ok {
			if !knownSkip {
				unknownRoles++
			}
			continue
		}

		text := m.messageText()
		if text == "" {
			continue
		}

		sentAt := now
		if !m.CreatedAt.IsZero() {
			sentAt = m.CreatedAt.UTC()
		}

		msgs = append(msgs, models.ChatMessage{
			Message:    text,
			Origin:     origin,
			ReadStatus: models.MessageReadStatusRead,
			SentAt:     sentAt,
		})
	}

	if unknownRoles > 0 {
		errs = append(errs, fmt.Sprintf("conversation %q: dropped %d message(s) with unknown/unsupported senders", models.TruncateImportTitle(title), unknownRoles))
	}

	if len(msgs) == 0 {
		errs = append(errs, fmt.Sprintf("conversation %q: no human/assistant messages after filtering; skipped", models.TruncateImportTitle(title)))
		return nil, errs, false
	}

	if raw.UUID == "" {
		errs = append(errs, fmt.Sprintf("conversation %q: missing conversation UUID; skipped", models.TruncateImportTitle(title)))
		return nil, errs, true
	}

	createdAt := now
	if !raw.CreatedAt.IsZero() {
		createdAt = raw.CreatedAt.UTC()
	}

	return &models.ImportConversation{
		Title:      title,
		CreatedAt:  createdAt,
		Source:     models.ChatSourceAnthropic,
		ImportHash: models.ConversationImportHash(raw.UUID),
		Messages:   msgs,
	}, errs, false
}
