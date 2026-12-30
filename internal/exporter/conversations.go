package exporter

import (
	"bytes"
	"encoding/json"
	"io"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// ConversationsFile is the repo path of the round-trippable conversation export. It uses the
// Anthropic (Claude) conversations.json shape, which our own importer parses in-house
// (internal/handlers/chat/anthropic_import.go) — so an exported bundle re-imports cleanly.
const ConversationsFile = "conversations.json"

// ConversationInput is a clean, id-stripped conversation ready for projection. The only identifier
// carried is ID, and it is emitted solely as the export "uuid" the importer hashes for dedup
// (sha256(uuid) → the (owner_id, import_hash) unique index). It is never persisted as a DB key on
// import, so an export loads into any account without collision. No message/context/tool-call
// Postgres ids, no response_id, no read_status.
type ConversationInput struct {
	ID                         uuid.UUID
	Title                      string
	CreatedAt                  time.Time
	Messages                   []MessageInput
	PersonalityID              *uuid.UUID
	CheckpointSummary          string
	CheckpointUserMessageCount int
	LastCheckpointAt           *time.Time
	DisabledTools              []string
	Tags                       []string
	IsFavorite                 bool
	IsAutoMood                 bool
	// ContextScope is the chat's context scope ("account" or "sandbox"); empty reads as account.
	ContextScope string
	// ReasoningEffort / AgentLoop are the thread's turn settings (ADR 0x026); empty is not set.
	ReasoningEffort string
	AgentLoop       string
	// SandboxScratchpads are the scratchpads a sandboxed chat reads, one per personality: its own, or
	// those of its shared sandbox. Every chat of a shared sandbox carries them, so that one exported or
	// imported without the others still has its notes.
	SandboxScratchpads []SandboxScratchpadInput
	// Folder is the folder or shared sandbox the chat is in; nil when it is in none.
	Folder *Folder
	// Archived is whether the thread is in the archive.
	Archived bool
	// NeedsSummary marks a thread that was itself imported and has not had its first-use summary
	// made, so the account it is imported into still has to make one.
	NeedsSummary bool
	// VoiceAutoplay is the thread's own read-aloud choice; nil follows the personality.
	VoiceAutoplay *bool
	// ContextDepth is the thread's own context depth (ADR 0x056); empty follows the personality.
	ContextDepth string
	// Model is the name of the thread's model; empty when it has none.
	Model string
	// ActiveModeID is the mode the thread is in.
	ActiveModeID *uuid.UUID
}

// Folder is a folder or shared sandbox (ADR 0x069), as written with each conversation in it. The
// archive has no list of them, so one without conversations is not exported.
type Folder struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	// ContextScope is "sandbox" for a shared sandbox; empty for a folder.
	ContextScope string `json:"context_scope,omitempty"`
	// Hidden is whether the owner took it out of the sidebar.
	Hidden bool `json:"hidden,omitempty"`
}

// SandboxScratchpadInput is the scratchpad a personality keeps in a sandbox.
type SandboxScratchpadInput struct {
	PersonalityID uuid.UUID
	Content       string
}

// exportSandboxScratchpad is a SandboxScratchpadInput as written to conversations.json.
type exportSandboxScratchpad struct {
	PersonalityID uuid.UUID `json:"personality_id"`
	Content       string    `json:"content"`
}

// MessageInput is one user/assistant message. Non-chat roles (system/tool) are filtered upstream.
type MessageInput struct {
	Origin models.MessageOrigin
	Text   string
	SentAt time.Time
	MessageExtras
}

// MessageExtras are the fields of a message the Anthropic shape has no place for. Each is omitted
// when it has its default, so an ordinary message exports as it always did.
type MessageExtras struct {
	// ExcludeFromMemory marks a message of a turn sent with memory saving off.
	ExcludeFromMemory bool `json:"whatiff_exclude_from_memory,omitempty"`
	Bookmarked        bool `json:"whatiff_bookmarked,omitempty"`
	// Model, Personality and ModeID are what the reply was written with (the first two by name).
	Model       string     `json:"whatiff_model,omitempty"`
	Personality string     `json:"whatiff_personality,omitempty"`
	ModeID      *uuid.UUID `json:"whatiff_mode_id,omitempty"`
	// FinalRoundOffset and PreambleCommentary are as on models.ChatMessage.
	FinalRoundOffset   int  `json:"whatiff_final_round_offset,omitempty"`
	PreambleCommentary bool `json:"whatiff_preamble_commentary,omitempty"`
}

// exportConversation mirrors an Anthropic conversations.json entry (the subset our importer reads).
type exportConversation struct {
	UUID                            string              `json:"uuid"`
	Name                            string              `json:"name"`
	CreatedAt                       time.Time           `json:"created_at"`
	ChatMessages                    []exportChatMessage `json:"chat_messages"`
	WhatiffPersonalityID            *uuid.UUID          `json:"whatiff_personality_id,omitempty"`
	WhatiffCheckpointSummary        string              `json:"whatiff_checkpoint_summary,omitempty"`
	WhatiffCheckpointUserMessageCnt int                 `json:"whatiff_checkpoint_user_message_count,omitempty"`
	WhatiffLastCheckpointAt         *time.Time          `json:"whatiff_last_checkpoint_at,omitempty"`
	WhatiffDisabledTools            []string            `json:"whatiff_disabled_tools,omitempty"`
	WhatiffTags                     []string            `json:"whatiff_tags,omitempty"`
	WhatiffIsFavorite               bool                `json:"whatiff_is_favorite,omitempty"`
	WhatiffIsAutoMood               bool                `json:"whatiff_is_auto_mood"`
	// Omitted for an ordinary (account-scoped) chat, so exports from before scopes existed and
	// ordinary chats look the same.
	WhatiffContextScope string `json:"whatiff_context_scope,omitempty"`
	// Omitted when not set, so exports of threads without turn settings look as before.
	WhatiffReasoningEffort string `json:"whatiff_reasoning_effort,omitempty"`
	WhatiffAgentLoop       string `json:"whatiff_agent_loop,omitempty"`
	// A sandboxed thread's scratchpads (one per personality); omitted when it has none.
	WhatiffSandboxScratchpads []exportSandboxScratchpad `json:"whatiff_sandbox_scratchpads,omitempty"`
	WhatiffFolder             *Folder                   `json:"whatiff_folder,omitempty"`
	// Always written: an export from before it existed has none, and its threads without a summary
	// are imported archived.
	WhatiffArchived      *bool      `json:"whatiff_archived,omitempty"`
	WhatiffNeedsSummary  bool       `json:"whatiff_needs_summary,omitempty"`
	WhatiffVoiceAutoplay *bool      `json:"whatiff_voice_autoplay,omitempty"`
	WhatiffContextDepth  string     `json:"whatiff_context_depth,omitempty"`
	WhatiffModel         string     `json:"whatiff_model,omitempty"`
	WhatiffActiveModeID  *uuid.UUID `json:"whatiff_active_mode_id,omitempty"`
}

type exportChatMessage struct {
	Sender    string    `json:"sender"` // "human" | "assistant"
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"created_at"`
	MessageExtras
}

// senderForOrigin maps our MessageOrigin to the Anthropic export sender vocabulary. ok=false drops
// the message from the export (mirrors the importer's role filter, keeping export/import symmetric).
func senderForOrigin(o models.MessageOrigin) (sender string, ok bool) {
	switch o {
	case models.MessageOriginUser:
		return "human", true
	case models.MessageOriginAssistant:
		return "assistant", true
	default:
		return "", false
	}
}

// WriteConversations projects convs into conversations.json on the tree. Output is deterministic:
// conversations are ordered by (CreatedAt, ID) and messages by (SentAt) as given, so identical
// account state yields byte-identical output and clean incremental commits. Empty-text and
// non-user/assistant messages are dropped; a conversation with no surviving messages is omitted.
func WriteConversations(tree Tree, convs []ConversationInput) error {
	b, err := BuildConversationsJSON(convs)
	if err != nil {
		return err
	}
	return tree.Write(ConversationsFile, b)
}

// ParsedConversation is a decoded conversations.json entry (import side). It mirrors the emitted
// Anthropic shape without pulling in the datastore's import model, so the exporter package stays
// dependency-light and owns both sides of the format.
type ParsedConversation struct {
	UUID                            string
	Name                            string
	CreatedAt                       time.Time
	Messages                        []ParsedMessage
	WhatiffPersonalityID            *uuid.UUID
	WhatiffCheckpointSummary        string
	WhatiffCheckpointUserMessageCnt int
	WhatiffLastCheckpointAt         *time.Time
	WhatiffDisabledTools            []string
	WhatiffTags                     []string
	WhatiffIsFavorite               bool
	WhatiffIsAutoMood               bool
	WhatiffContextScope             string
	WhatiffReasoningEffort          string
	WhatiffAgentLoop                string
	WhatiffSandboxScratchpads       []SandboxScratchpadInput
	WhatiffFolder                   *Folder
	// WhatiffArchived is nil in an export from before it was written.
	WhatiffArchived      *bool
	WhatiffNeedsSummary  bool
	WhatiffVoiceAutoplay *bool
	WhatiffContextDepth  string
	WhatiffModel         string
	WhatiffActiveModeID  *uuid.UUID
}

// ParsedMessage is one decoded message; Sender is "human" or "assistant".
type ParsedMessage struct {
	Sender    string
	Text      string
	CreatedAt time.Time
	MessageExtras
}

// ParseConversations decodes conversations.json (the exporter's own output) for re-import.
func ParseConversations(data []byte) ([]ParsedConversation, error) {
	var raw []exportConversation
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	out := make([]ParsedConversation, 0, len(raw))
	for _, c := range raw {
		msgs := make([]ParsedMessage, 0, len(c.ChatMessages))
		for _, m := range c.ChatMessages {
			msgs = append(msgs, ParsedMessage{Sender: m.Sender, Text: m.Text, CreatedAt: m.CreatedAt, MessageExtras: m.MessageExtras})
		}
		out = append(out, ParsedConversation{
			UUID:                            c.UUID,
			Name:                            c.Name,
			CreatedAt:                       c.CreatedAt,
			Messages:                        msgs,
			WhatiffPersonalityID:            c.WhatiffPersonalityID,
			WhatiffCheckpointSummary:        c.WhatiffCheckpointSummary,
			WhatiffCheckpointUserMessageCnt: c.WhatiffCheckpointUserMessageCnt,
			WhatiffLastCheckpointAt:         c.WhatiffLastCheckpointAt,
			WhatiffDisabledTools:            c.WhatiffDisabledTools,
			WhatiffTags:                     c.WhatiffTags,
			WhatiffIsFavorite:               c.WhatiffIsFavorite,
			WhatiffIsAutoMood:               c.WhatiffIsAutoMood,
			WhatiffContextScope:             c.WhatiffContextScope,
			WhatiffReasoningEffort:          c.WhatiffReasoningEffort,
			WhatiffAgentLoop:                c.WhatiffAgentLoop,
			WhatiffSandboxScratchpads:       parsedSandboxScratchpads(c.WhatiffSandboxScratchpads),
			WhatiffFolder:                   c.WhatiffFolder,
			WhatiffArchived:                 c.WhatiffArchived,
			WhatiffNeedsSummary:             c.WhatiffNeedsSummary,
			WhatiffVoiceAutoplay:            c.WhatiffVoiceAutoplay,
			WhatiffContextDepth:             c.WhatiffContextDepth,
			WhatiffModel:                    c.WhatiffModel,
			WhatiffActiveModeID:             c.WhatiffActiveModeID,
		})
	}
	return out, nil
}

// BuildConversationsJSON renders convs to the Anthropic conversations.json bytes. Exported so the
// projection and its round-trip test can share one code path.
func BuildConversationsJSON(convs []ConversationInput) ([]byte, error) {
	ordered := make([]ConversationInput, len(convs))
	copy(ordered, convs)
	sort.SliceStable(ordered, func(i, j int) bool {
		if !ordered[i].CreatedAt.Equal(ordered[j].CreatedAt) {
			return ordered[i].CreatedAt.Before(ordered[j].CreatedAt)
		}
		return ordered[i].ID.String() < ordered[j].ID.String()
	})

	var buf bytes.Buffer
	cw := NewConversationsWriter(&buf)
	for _, c := range ordered {
		if err := cw.Add(c); err != nil {
			return nil, err
		}
	}
	if err := cw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ConversationsWriter streams conversations.json one conversation at a time, so an export never
// holds every conversation at once. Callers Add conversations in (CreatedAt, ID) order, the order
// BuildConversationsJSON sorts into, then Close; the bytes are the same as BuildConversationsJSON's.
type ConversationsWriter struct {
	w       io.Writer
	written int
	scratch bytes.Buffer
}

// NewConversationsWriter starts a conversations.json stream on w.
func NewConversationsWriter(w io.Writer) *ConversationsWriter {
	return &ConversationsWriter{w: w}
}

// Add writes one conversation as the next array element. A conversation with no surviving messages
// is omitted, as in BuildConversationsJSON.
func (cw *ConversationsWriter) Add(c ConversationInput) error {
	conv, ok := projectConversation(c)
	if !ok {
		return nil
	}
	// Indented + HTML-escaping disabled: the bundle is meant to be read and diffed by humans and
	// coding agents, and message text routinely contains <, >, & that must not become \u escapes.
	// Each element is indented as it would be one level inside the array; the encoder leaves the
	// first line unprefixed and appends a newline, which the separators below account for.
	cw.scratch.Reset()
	enc := json.NewEncoder(&cw.scratch)
	enc.SetEscapeHTML(false)
	enc.SetIndent("  ", "  ")
	if err := enc.Encode(conv); err != nil {
		return err
	}
	sep := ",\n  "
	if cw.written == 0 {
		sep = "[\n  "
	}
	if _, err := io.WriteString(cw.w, sep); err != nil {
		return err
	}
	if _, err := cw.w.Write(bytes.TrimSuffix(cw.scratch.Bytes(), []byte("\n"))); err != nil {
		return err
	}
	cw.written++
	return nil
}

// Written is the number of conversations written so far: those Added minus any omitted for having
// no exportable messages.
func (cw *ConversationsWriter) Written() int { return cw.written }

// Close ends the array. It does not close the underlying writer.
func (cw *ConversationsWriter) Close() error {
	end := "\n]\n"
	if cw.written == 0 {
		end = "[]\n"
	}
	_, err := io.WriteString(cw.w, end)
	return err
}

// projectConversation maps c to its export shape. ok=false when no message survives the filter
// (empty text or a non-user/assistant role), which drops the conversation from the export.
func projectConversation(c ConversationInput) (exportConversation, bool) {
	msgs := make([]exportChatMessage, 0, len(c.Messages))
	for _, m := range c.Messages {
		sender, ok := senderForOrigin(m.Origin)
		if !ok || m.Text == "" {
			continue
		}
		msgs = append(msgs, exportChatMessage{
			Sender:        sender,
			Text:          m.Text,
			CreatedAt:     m.SentAt.UTC(),
			MessageExtras: m.MessageExtras,
		})
	}
	if len(msgs) == 0 {
		return exportConversation{}, false
	}
	return exportConversation{
		UUID:                            c.ID.String(),
		Name:                            c.Title,
		CreatedAt:                       c.CreatedAt.UTC(),
		ChatMessages:                    msgs,
		WhatiffPersonalityID:            c.PersonalityID,
		WhatiffCheckpointSummary:        c.CheckpointSummary,
		WhatiffCheckpointUserMessageCnt: c.CheckpointUserMessageCount,
		WhatiffLastCheckpointAt:         c.LastCheckpointAt,
		WhatiffDisabledTools:            c.DisabledTools,
		WhatiffTags:                     c.Tags,
		WhatiffIsFavorite:               c.IsFavorite,
		WhatiffIsAutoMood:               c.IsAutoMood,
		WhatiffContextScope:             exportedContextScope(c.ContextScope),
		WhatiffReasoningEffort:          c.ReasoningEffort,
		WhatiffAgentLoop:                c.AgentLoop,
		WhatiffSandboxScratchpads:       exportedSandboxScratchpads(c.SandboxScratchpads),
		WhatiffFolder:                   c.Folder,
		WhatiffArchived:                 &c.Archived,
		WhatiffNeedsSummary:             c.NeedsSummary,
		WhatiffVoiceAutoplay:            c.VoiceAutoplay,
		WhatiffContextDepth:             c.ContextDepth,
		WhatiffModel:                    c.Model,
		WhatiffActiveModeID:             c.ActiveModeID,
	}, true
}

// exportedSandboxScratchpads writes the non-empty scratchpads ordered by personality, so identical
// account state exports byte-identically; nil when there are none.
func exportedSandboxScratchpads(in []SandboxScratchpadInput) []exportSandboxScratchpad {
	var out []exportSandboxScratchpad
	for _, s := range in {
		if s.Content == "" {
			continue
		}
		out = append(out, exportSandboxScratchpad{PersonalityID: s.PersonalityID, Content: s.Content})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PersonalityID.String() < out[j].PersonalityID.String() })
	return out
}

func parsedSandboxScratchpads(in []exportSandboxScratchpad) []SandboxScratchpadInput {
	if len(in) == 0 {
		return nil
	}
	out := make([]SandboxScratchpadInput, len(in))
	for i, s := range in {
		out[i] = SandboxScratchpadInput{PersonalityID: s.PersonalityID, Content: s.Content}
	}
	return out
}

// exportedContextScope is the scope written to an export: nothing for the account default, so
// ordinary chats export as they always did.
func exportedContextScope(scope string) string {
	if scope == "" || scope == "account" {
		return ""
	}
	return scope
}
