package models

import (
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

// MessageOrigin represents the origin of a chat message
type MessageOrigin string

// Message origin constants
const (
	MessageOriginUser      MessageOrigin = "User"
	MessageOriginAssistant MessageOrigin = "Assistant"
)

// MessageOriginFilter represents a filter for counting messages by origin
type MessageOriginFilter string

// Message origin filter constants
const (
	MessageOriginFilterAll       MessageOriginFilter = "ALL"
	MessageOriginFilterUser      MessageOriginFilter = "USER"
	MessageOriginFilterAssistant MessageOriginFilter = "ASSISTANT"
)

// MessageReadStatus represents read state for a chat message.
type MessageReadStatus string

const (
	MessageReadStatusRead   MessageReadStatus = "read"
	MessageReadStatusUnread MessageReadStatus = "unread"
)

// AdditionalContextTypeMemory tags prefetched memory snippets persisted on a user message.
const AdditionalContextTypeMemory = "MEMORY"

// AdditionalContextTypeUserName tags the first-message line naming the user. It is profile data,
// not a stored memory: it has no memory id and is rendered with the memory context. A sandboxed
// chat keeps this type when it replays persisted context; it never trusts a MEMORY item's text to
// decide that something is the name line.
const AdditionalContextTypeUserName = "USER_NAME"

// AdditionalContextTypeFileComment tags the document comment a user's message was sent from (ADR
// 0x046): the file, what the thread is on and the thread so far. It belongs to that message, so it
// is rendered in the message's own turn rather than merged with the rest of the context, and the
// rewrite of a message's context after inference keeps it.
const AdditionalContextTypeFileComment = "FILE_COMMENT"

// AdditionalContextItem is a typed snippet (e.g. semantic-search memories) attached to a
// message so later turns can rehydrate the same model context.
type AdditionalContextItem struct {
	Type     string     `json:"type"`
	Content  string     `json:"content"`
	MemoryID *uuid.UUID `json:"memory_id,omitempty"`
	Scope    string     `json:"scope,omitempty"`
	// Ref is the handle a retrieved item (ADR 0x056) is fetched with in full, such as
	// "entity:alex" or "summary:<conversation-id>". It identifies the item for dedupe, since its
	// rendered snippet changes as the source does. "" on other items.
	Ref string `json:"ref,omitempty"`
}

// Retrieved context item types (ADR 0x056): items pre-turn retrieval added besides memories,
// rendered as snippets with the handle that fetches the rest.
const (
	// AdditionalContextTypeEntity is an entity page snippet (entity_get).
	AdditionalContextTypeEntity = "ENTITY"
	// AdditionalContextTypeSummary is another conversation's checkpoint summary snippet
	// (find_context fetch summary:<conversation-id>).
	AdditionalContextTypeSummary = "SUMMARY"
	// AdditionalContextTypeFilePointer is a pointer to an agent file, without its content
	// (agent_file_read).
	AdditionalContextTypeFilePointer = "FILE_POINTER"
)

// IsRetrievedContextType reports whether t is one of the retrieved context item types.
func IsRetrievedContextType(t string) bool {
	switch t {
	case AdditionalContextTypeEntity, AdditionalContextTypeSummary, AdditionalContextTypeFilePointer:
		return true
	}
	return false
}

type ChatMessage struct {
	// Steer is request-only (not stored on the message): the message was sent while an earlier turn
	// in the chat was still running, for that turn to take in (ADR 0x042). See Job.Steer.
	Steer bool `json:"-"`
	// TurnOptions is request-only too, and never stored: per-turn settings for the turn this
	// message starts (see TurnOptions). Nil on every ordinary message.
	TurnOptions *TurnOptions `json:"-"`
	// ModerationChecked is in-memory only: the build's moderation check (if any) already passed
	// this message on the path that started its run, so the run does not check it again.
	ModerationChecked bool `json:"-"`
	// ExcludeFromMemory is set (stored, never in the API) on both messages of a turn sent with
	// memory saving off (TurnOptions.MemorySave false): a checkpoint whose conversation includes a
	// flagged message extracts no memories. A partial reply saved when such a turn is stopped or
	// fails is not flagged; its user message is. False on every ordinary message.
	ExcludeFromMemory bool `json:"-"`
	// SupersededAt is set (stored, never in the API) when the message was taken back: its turn was
	// superseded, or it is the reply of a turn that was regenerated (see agent.SupersedeTurn and
	// agent.RegenerateTurn). A superseded message is kept as a past version, but it is left out of
	// the model's context, history listings and later memory extraction. Nil on a live message.
	SupersededAt *time.Time `json:"-"`
	// SupersededBy is the reply that replaced this one when its turn was regenerated, set once the
	// new reply is saved; nil when nothing replaced it (a turn taken back outright).
	SupersededBy          *uuid.UUID        `json:"-"`
	ID                    uuid.UUID         `json:"id"`
	ChatID                uuid.UUID         `json:"chat_id"`
	Message               string            `json:"message"`
	Origin                MessageOrigin     `json:"origin"`
	ReadStatus            MessageReadStatus `json:"read_status"`
	ResponseID            *string           `json:"-"`
	GenerationModel       string            `json:"generation_model,omitempty"`
	GenerationPersonality string            `json:"generation_personality,omitempty"`
	GenerationMoodID      *uuid.UUID        `json:"generation_mood_id,omitempty"`
	// GenerationMoodName is the display name of the mood active when this message was generated.
	GenerationMoodName string `json:"generation_mood_name,omitempty"`
	// GenerationMoodThumbnail is the base64-encoded JPEG portrait of the mood active when this
	// message was generated. Populated on load so the chat UI can render per-message portraits.
	GenerationMoodThumbnail string `json:"generation_mood_thumbnail,omitempty"`
	// GenerationExpressionKey / ImageURL / Label are set when an expression portrait was chosen for this
	// assistant message. Label comes from the expression row at load time. Reasoning is persisted by the
	// expression classifier when a portrait was chosen. Omitted when absent or when the expression row was deleted.
	GenerationExpressionKey *string `json:"generation_expression_key,omitempty"`
	// GenerationExpressionImageID is the gallery file attachment for the portrait (agent continuity / multimodal).
	GenerationExpressionImageID   *uuid.UUID              `json:"generation_expression_image_id,omitempty"`
	GenerationExpressionImageURL  *string                 `json:"generation_expression_image_url,omitempty"`
	GenerationExpressionLabel     *string                 `json:"generation_expression_label,omitempty"`
	GenerationExpressionReasoning *string                 `json:"generation_expression_reasoning,omitempty"`
	SentAt                        time.Time               `json:"sent_at"`
	Tokens                        int64                   `json:"-"`
	Attachments                   []*FileAttachment       `json:"attachments,omitempty"`
	Rituals                       []*Ritual               `json:"rituals,omitempty"`
	ToolCalls                     []*ToolCall             `json:"tool_calls,omitempty"`
	AdditionalContext             []AdditionalContextItem `json:"-"`
	// CommentRefs are the document comments the message is about (ADR 0x046): on a user's message
	// the comment it was sent from, on the agent's the comments it made or replied to.
	CommentRefs []modeltypes.CommentRef `json:"comment_refs,omitempty"`
	// FinalRoundOffset is where an assistant reply's final round starts in Message, in
	// bytes (ADR 0x052 §6): the text before it was written before a tool call, and is
	// shown but not read aloud. Zero for a reply with no tool rounds.
	FinalRoundOffset int `json:"final_round_offset,omitempty"`
	// PreambleCommentary is true when the text before FinalRoundOffset was all labelled
	// commentary by the vendor (OpenAI Responses phase): narration the final answer restates,
	// which the chat folds into collapsed progress notes. False for every other reply, whose
	// text between tool calls is shown inline.
	PreambleCommentary bool `json:"preamble_commentary,omitempty"`
	// ContextBreakdown is a snapshot of the model context assembled for this assistant turn
	// (segment-by-segment token estimates + budget). Set on assistant messages when captured
	// at generation time; nil on user messages and older assistant messages.
	ContextBreakdown *modeltypes.ContextBreakdown `json:"context_breakdown,omitempty"`
	// ModelReasoning is the provider-reported reasoning/thinking text for an assistant turn
	// (GLM thinking blocks, MiMo reasoning_content), joined across the turn's tool rounds.
	// Display-only: the context builder never replays it to the model. Nil when the
	// provider reported none.
	ModelReasoning *string `json:"model_reasoning,omitempty"`
	// AgentRun is the structured record of an Advanced-loop turn (steps, plan, end reason; ADR
	// 0x026). Nil on Standard turns, which keep their reasoning in ModelReasoning.
	AgentRun *modeltypes.AgentRun `json:"agent_run,omitempty"`
	// JobRun is the agent job a scheduled run's reply was written for, with the prompt it ran (ADR
	// 0x040). Display only, like ModelReasoning; nil on every other message.
	JobRun *modeltypes.JobRun `json:"job_run,omitempty"`
	// LastErrorMessage is set when async generation failed for this user turn; cleared on successful delivery.
	LastErrorMessage *string `json:"last_error_message,omitempty"`
	// LastErrorCode is a stable code for LastErrorMessage when it has one (for
	// example provider_not_configured); set and cleared with it.
	LastErrorCode *string `json:"last_error_code,omitempty"`
	// CheckpointCompletedAt is set on assistant messages after a successful checkpoint (scratchpad, memories, summary).
	CheckpointCompletedAt *time.Time `json:"checkpoint_completed_at,omitempty"`
	// Bookmarked is a user-flagged marker for navigating long threads. Either origin can be bookmarked.
	Bookmarked bool `json:"bookmarked"`
}

// ChatMessageBookmarkRequest is the PATCH body for toggling a message bookmark.
type ChatMessageBookmarkRequest struct {
	Bookmarked bool `json:"bookmarked"`
}

// ChatMessageBookmark is a lightweight bookmark entry for the thread navigator: enough to
// label the jump target without shipping the full message (and its edges) for every bookmark.
type ChatMessageBookmark struct {
	ID      uuid.UUID     `json:"id"`
	Origin  MessageOrigin `json:"origin"`
	Snippet string        `json:"snippet"`
	SentAt  time.Time     `json:"sent_at"`
}

// bookmarkSnippetMaxRunes bounds the navigator label length.
const bookmarkSnippetMaxRunes = 140

// BookmarkPageDefault is the bounded default for non-UI bookmark consumers, such as agent tools.
const BookmarkPageDefault = 25

// BookmarkSnippet renders a single-line, length-bounded preview of a message for the
// bookmark navigator (collapses whitespace, appends an ellipsis when truncated).
func BookmarkSnippet(message string) string {
	collapsed := strings.Join(strings.Fields(message), " ")
	runes := []rune(collapsed)
	if len(runes) <= bookmarkSnippetMaxRunes {
		return collapsed
	}
	return strings.TrimSpace(string(runes[:bookmarkSnippetMaxRunes])) + "…"
}

type ChatMessageFilters struct {
	Origin  *MessageOrigin `json:"origin,omitempty"`
	Query   *string        `json:"query,omitempty"`
	MinDate *time.Time     `json:"min_date,omitempty"`
	MaxDate *time.Time     `json:"max_date,omitempty"`
	// SkipTotal leaves PaginatedResponse.TotalCount at zero instead of counting every matching
	// message in the chat, a full pass over a long chat. Set it when the caller only needs the
	// page; an empty NextCursor already says nothing older remains.
	SkipTotal bool `json:"-"`
	// IncludeSuperseded also lists messages that were taken back (ChatMessage.SupersededAt). Off by
	// default, so a superseded message is hidden everywhere messages are listed, the model's
	// history included; nothing sets it yet (how past versions are shown is decided later).
	IncludeSuperseded bool `json:"-"`
}

type ChatMessageResponse struct {
	ID    uuid.UUID `json:"id"`
	JobID string    `json:"job_id"`
	Type  string    `json:"type"`
}

// ActiveChatMessageJobResponse is returned when a non-terminal turn job exists for a user turn
// or, from the thread-level lookup, for a chat.
type ActiveChatMessageJobResponse struct {
	JobID  uuid.UUID `json:"job_id"`
	Status JobStatus `json:"status"`
	// JobType is the kind of turn: chat_message (a user's message) or agent_job_run (a scheduled
	// job or webhook run). Set by the thread-level lookup (GET /chat/{chatId}/active-job).
	JobType string `json:"job_type,omitempty"`
	// MessageID is the user turn the job answers; set by the thread-level lookup
	// (GET /chat/{chatId}/active-job), where the caller does not already know it. Absent for a
	// run with no saved user message (a scheduled job's prompt is never saved).
	MessageID *uuid.UUID `json:"message_id,omitempty"`
	// JobRun is the agent job a scheduled run is for (ADR 0x040), from its queue ticket. Only a
	// scheduled run has one: a webhook background run or the onboarding welcome is a chat-keyed
	// agent_job_run too, but no job's run, so the client tells them apart by it.
	JobRun *JobRun `json:"job_run,omitempty"`
}

// ChatMessageExport is the user-facing export of a chat message
type ChatMessageExport struct {
	Message     string        `json:"message"`
	Origin      MessageOrigin `json:"origin"`
	SentAt      time.Time     `json:"sent_at"`
	Attachments []string      `json:"attachments,omitempty"`
	Rituals     []string      `json:"rituals,omitempty"`
	ToolCalls   []string      `json:"tool_calls,omitempty"`
}
