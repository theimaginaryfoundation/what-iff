package models

import (
	"time"

	"github.com/google/uuid"
)

// Chat represents a named chat session that allows users to maintain specific contexts for particular tasks
type Chat struct {
	ID                uuid.UUID  `json:"id"`
	UserID            uuid.UUID  `json:"user_id"`
	Name              string     `json:"name"`
	UnreadCount       int        `json:"unread_count"`
	LastMessageTime   *time.Time `json:"last_message_time,omitempty"`
	ResponseID        *string    `json:"-"`
	CheckpointSummary string     `json:"-"`
	// CheckpointUserMessageCount stores the total number of assistant messages at the time of the last checkpoint.
	// It is used by the checkpoint decision policy (postprocessing_policy.go) to determine *when* to
	// trigger the next checkpoint based on message cadence.
	CheckpointUserMessageCount int `json:"-"`
	// LastCheckpointAt is where the live history window starts after the last checkpoint: just after
	// the last message its summary covers (not when the checkpoint finished; see
	// agent.checkpointWindowStart). It is used as a DB range cursor to scope history fetches to the
	// current checkpoint period (messages with sent_at >= LastCheckpointAt). Both this and CheckpointUserMessageCount are always written
	// atomically in UpdateChatCheckpointStateAndClearResponseID — they represent the same event and
	// will never drift relative to each other.
	LastCheckpointAt *time.Time `json:"-"`
	ModelID          uuid.UUID  `json:"model_id"`
	ModelName        string     `json:"model_name,omitempty"`
	ToolsEnabled     bool       `json:"-"`
	DisabledTools    []string   `json:"disabled_tools,omitempty"`
	Tags             []string   `json:"tags,omitempty"`
	// IsFavorite is nil when the field was not provided (PATCH semantics).
	// When non-nil, it reflects an explicit true/false from the caller.
	IsFavorite *bool `json:"is_favorite,omitempty"`
	// VoiceAutoplay overrides the personality's voice autoplay for this chat (ADR 0x052 §9):
	// nil follows the personality. Set on its own route.
	VoiceAutoplay   *bool     `json:"voice_autoplay"`
	PersonalityID   uuid.UUID `json:"personality_id"`
	PersonalityName string    `json:"personality_name,omitempty"`
	// PersonalityExpressionsEnabled is populated from the personality edge on GetChat
	// (not stored on the chat row). Defaults to true when no personality is assigned.
	PersonalityExpressionsEnabled bool `json:"-"`
	// ContextDepth overrides the personality's context depth for this chat (ADR 0x056); nil
	// follows the personality. SetContextDepth marks it as sent on an update (nil then clears).
	ContextDepth    *ContextDepth `json:"context_depth"`
	SetContextDepth bool          `json:"-"`
	// PersonalityContextDepth is the personality's context depth, populated from the personality
	// edge on GetChat (not stored on the chat row). See EffectiveContextDepth.
	PersonalityContextDepth *ContextDepth `json:"-"`
	// PersonalityBackgroundModelID is the model the personality's background work runs on,
	// populated like PersonalityContextDepth; nil follows the account's and deployment's choices.
	PersonalityBackgroundModelID *uuid.UUID `json:"-"`
	SystemPrompt                 string     `json:"-"`
	Scratchpad                   string     `json:"-"`
	// ActiveMoodID is the effective mood currently used for response generation.
	ActiveMoodID *uuid.UUID `json:"active_mood_id,omitempty"`
	// IsAutoMood controls mood selection policy (true = auto, false = manually pinned mood).
	IsAutoMood bool `json:"is_auto_mood"`
	// Archived reflects stored archive state when loaded from the DB (non-nil).
	// Nil means "omit on UpdateChat" so PATCH callers that do not send archived preserve the row.
	Archived *bool `json:"archived,omitempty"`
	// Source is the origin of an imported chat (e.g. "openai", "anthropic"). Internal-only; not exposed in JSON.
	Source *string `json:"-"`
	// ImportHash is the per-conversation dedup key used by the import pipeline. Internal-only; not exposed in JSON.
	ImportHash *string `json:"-"`
	// ContextScope is how much of the account the chat may read (ContextScope). A sandbox cannot
	// read anything outside itself (memories other than those created in it, other conversations,
	// the personality scratchpad, account-wide files, jobs, skills or personalities), writes only
	// Chat-scoped memories, and starts with its heavier tools off and no connectors. It is chosen
	// when the chat is created: a chat can leave the sandbox later, never enter one. CreateChat
	// applies it; UpdateChat applies it only when SetContextScope is true. Empty reads as account.
	ContextScope ContextScope `json:"context_scope"`
	// SetContextScope marks ContextScope as an explicit change on UpdateChat. Internal writers
	// (turn bookkeeping, naming) save a copy of the chat they loaded at the start of the turn;
	// without this flag they cannot write back a stale value over a change the user made while
	// the turn ran. Only the chat HTTP handlers set it.
	SetContextScope bool `json:"-"`
	// GroupID is the folder or shared sandbox the chat is in (ChatGroup, ADR 0x069); nil for none.
	// CreateChat applies it: a chat created in a shared sandbox is sandboxed. UpdateChat applies it
	// only when SetGroup is true (nil then takes the chat out of its folder).
	GroupID  *uuid.UUID `json:"group_id"`
	SetGroup bool       `json:"-"`
	// GroupContextScope is the group's own scope, populated from the group edge (not stored on the
	// chat row): sandbox when the group is a shared sandbox. See SharesSandbox.
	GroupContextScope ContextScope `json:"-"`
	// RehydrationState tracks lazy summarization of imported threads on unarchive:
	// "" (none) / "pending" / "processing" / "ready" / "failed". Surfaced read-only so the UI can
	// show a "preparing thread" affordance while the summary is generated.
	RehydrationState string `json:"rehydration_state,omitempty"`
	// TurnSettingValues are the thread's reasoning effort and agent loop (ADR 0x026), seeded at
	// creation from the personality or account default and thread-local after. CreateChat
	// applies them as given (nil seeds); UpdateChat writes each only when its Set flag is true.
	TurnSettingValues
	// SetReasoningEffort / SetAgentLoop mark an explicit change on UpdateChat, for the same reason
	// as SetContextScope. Only the chat HTTP handlers set them.
	SetReasoningEffort bool      `json:"-"`
	SetAgentLoop       bool      `json:"-"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
	// IsFirstChat is an internal-only flag set by CreateChat to indicate whether
	// this row is the user's first chat at creation time.
	IsFirstChat bool `json:"-"`
	// ForkedFromChatID / ForkedFromMessageID record branch lineage ("What if…" forks): the thread
	// and message this chat diverged from. Nil for non-branch threads; the parent may be deleted.
	ForkedFromChatID    *uuid.UUID `json:"forked_from_chat_id,omitempty"`
	ForkedFromMessageID *uuid.UUID `json:"forked_from_message_id,omitempty"`
}

// IsSandboxed reports whether the chat is a sandbox. Every sandbox rule asks this one accessor
// (or the helpers built on it), so the boundary can later be redefined, for example as a project,
// without touching the call sites.
func (c *Chat) IsSandboxed() bool {
	return c != nil && c.ContextScope == ContextScopeSandbox
}

// SharesSandbox reports whether the chat is in a shared sandbox: sandboxed, and in a group that is a
// shared sandbox. Its scratchpad is then the shared sandbox's. A sandboxed chat in a plain folder is
// still on its own.
func (c *Chat) SharesSandbox() bool {
	return c.IsSandboxed() && c.GroupID != nil && c.GroupContextScope == ContextScopeSandbox
}

// ChatFilters defines filters for listing chats
type ChatFilters struct {
	Name          *string    `json:"name,omitempty"`
	Query         *string    `json:"query,omitempty"`
	Tag           *string    `json:"tag,omitempty"`
	PersonalityID *uuid.UUID `json:"personality_id,omitempty"`
	IsFavorite    *bool      `json:"is_favorite,omitempty"`
	// Archived, when non-nil, filters list results: true = only archived, false = only non-archived.
	// When nil, list endpoints default to non-archived threads only.
	Archived *bool `json:"archived,omitempty"`
	// IncludeArchived disables the default archived=false predicate so callers can
	// discover both active and archived threads without changing HTTP list behavior.
	// IDs takes precedence: explicit IDs always bypass archive filtering.
	IncludeArchived bool       `json:"-"`
	MinDate         *time.Time `json:"min_date,omitempty"`
	MaxDate         *time.Time `json:"max_date,omitempty"`
	// Source, when set, filters to chats imported from that source (e.g. ChatSourceOpenAI,
	// ChatSourceAnthropic). Used by the post-import thread picker to list just-imported threads.
	Source *string `json:"source,omitempty"`
	// IDs, when set, restricts results to these chat IDs (still scoped to the authenticated user).
	IDs []uuid.UUID `json:"ids,omitempty"`
	// HasMessages, when true, excludes empty shells (no chat messages yet). Uses last_message_time
	// IS NOT NULL — that field is set on first message create.
	HasMessages *bool `json:"has_messages,omitempty"`
	// GroupID, when set, keeps the chats in this folder or shared sandbox. Ungrouped, when true,
	// keeps the chats in none.
	GroupID   *uuid.UUID `json:"group_id,omitempty"`
	Ungrouped bool       `json:"ungrouped,omitempty"`
}

// ChatExport is the user-facing export of a chat
type ChatExport struct {
	ID              uuid.UUID  `json:"id"`
	Name            string     `json:"name"`
	LastMessageTime *time.Time `json:"last_message_time,omitempty"`
	ModelName       string     `json:"model_name"`
	PersonalityName string     `json:"personality_name"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// ChatContext is what the context panel shows for a chat. PersonalityID and ContextScope say which
// scratchpad ActiveScratchpad is: that personality's own, or the one it keeps in a sandboxed chat.
// A save sends them back, so text read from one scratchpad is never written over another.
type ChatContext struct {
	ChatID           uuid.UUID    `json:"chat_id"`
	PersonalityID    uuid.UUID    `json:"personality_id,omitzero"`
	ContextScope     ContextScope `json:"context_scope"`
	ActiveScratchpad string       `json:"active_scratchpad"`
	Summary          string       `json:"summary"`
}
