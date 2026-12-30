package models

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
)

// Import source identifiers persisted on Chat.source for imported threads.
const (
	ChatSourceOpenAI    = "openai"
	ChatSourceAnthropic = "anthropic"
	// ChatSourceRemoteSync marks a thread copied from another What Iff server by remote sync
	// (ADR 0x033). Like any imported thread, it is summarized lazily on first use.
	ChatSourceRemoteSync = "remote_sync"
)

// Rehydration lifecycle states for imported threads (Chat.rehydration_state).
const (
	RehydrationStateNone       = ""
	RehydrationStatePending    = "pending"
	RehydrationStateProcessing = "processing"
	RehydrationStateReady      = "ready"
	RehydrationStateFailed     = "failed"
	// RehydrationStateStale: the thread has a summary, but more messages arrived after it (remote
	// sync) than a reply reads past the summary. The next use folds them into the summary.
	RehydrationStateStale = "stale"
)

// ConversationImportHash is the import dedup key for a source conversation id: hex sha256 of the
// id as given. Chat imports, account imports and remote sync all use it, so a thread brought in by
// one is recognised by the others (a remote-sync mirror is skipped by a later account import, and
// an account-imported thread is adopted by remote sync instead of copied again).
func ConversationImportHash(conversationID string) string {
	sum := sha256.Sum256([]byte(conversationID))
	return hex.EncodeToString(sum[:])
}

// ImportResult summarizes a chat import run.
// Errors contains client-visible per-conversation error strings (capped at models.MaxImportErrors).
// Strings in this slice are crafted by both the handler and the datastore layer and must not
// include sensitive internal details (e.g. raw SQL errors, stack traces).
type ImportResult struct {
	Imported int      `json:"imported"`
	Skipped  int      `json:"skipped"`
	Errors   []string `json:"errors"`
	// ImportedIDs lists chat rows created in this run (append order). Used by the post-import picker.
	ImportedIDs []uuid.UUID `json:"imported_ids,omitempty"`
}

// ImportProgress is the JSON payload stored on Job.progress for chat_import jobs so the UI can
// render an active-looking progress indicator while the backend works through the export.
type ImportProgress struct {
	// Phase is a coarse stage label: "uploading"/"parsing"/"importing"/"complete"/"failed".
	Phase string `json:"phase"`
	// Source is the detected export origin ("openai"/"anthropic"), when known.
	Source string `json:"source,omitempty"`
	// Total is the number of conversations to import (known after parsing).
	Total int `json:"total"`
	// Imported and Skipped accumulate as conversations are persisted.
	Imported int `json:"imported"`
	Skipped  int `json:"skipped"`
	// Failed is the number of conversations that could not be read or saved (known on
	// phase=complete). Conversations with nothing to import are not counted.
	Failed int `json:"failed"`
	// ImportedIDs lists chat rows created in this run (present on phase=complete). Used by the
	// post-import picker so it only offers threads from the current import, not older archives.
	ImportedIDs []uuid.UUID `json:"imported_ids,omitempty"`
}

// ImportConversation is a parsed, role-filtered conversation ready for the datastore to persist.
type ImportConversation struct {
	Title     string
	CreatedAt time.Time
	// Source is the export origin persisted on the created chat (e.g. "openai", "anthropic").
	// Empty defaults to "openai" in the datastore for backward compatibility.
	Source string
	// ImportHash is sha256(conversationID) and must be unique per user; enforced by the
	// (owner_id, import_hash) unique index on the chats table. Using the export's own
	// conversation ID (not timestamps) ensures stable dedup across repeated imports.
	ImportHash string
	// SourceID, when set, is the export's original conversation UUID. Account exports carry the
	// source chat's own id here so a round-trip into the origin account can be deduped against the
	// native chat (which has no import_hash): if a chat with this id already exists for the user,
	// the conversation is skipped instead of creating a duplicate. External OpenAI/Anthropic imports
	// leave it nil (their conversation ids are not what-iff chat ids), so they are unaffected.
	SourceID *uuid.UUID
	Messages []ChatMessage

	// The fields below are set only by the Whatiff account importer. External conversation
	// imports intentionally retain the archived/lazy-rehydration defaults.
	PersonalityID              *uuid.UUID
	CheckpointSummary          string
	CheckpointUserMessageCount int
	LastCheckpointAt           *time.Time
	DisabledTools              []string
	Tags                       []string
	IsFavorite                 bool
	IsAutoMood                 bool
	// ContextScope restores the chat's context scope from an account export; absent (an export
	// from before scopes existed) reads as account.
	ContextScope ContextScope
	// SandboxScratchpads restore the scratchpads of a sandboxed chat, or of the shared sandbox it is
	// in, from an account export, keyed by destination personality ID (personalities the import did
	// not map are dropped).
	SandboxScratchpads map[uuid.UUID]string
	// Folder is the folder or shared sandbox the chat was exported from, nil for none.
	Folder *ImportFolder
	// TurnSettings restore the thread's reasoning effort and agent loop (ADR 0x026).
	TurnSettings TurnSettingValues
	// Archived is whether the thread comes in archived; nil (an export from before it was
	// recorded) archives a thread that isn't RestoreReady.
	Archived      *bool
	VoiceAutoplay *bool
	ContextDepth  *ContextDepth
	// ModelID and ActiveMoodID are rows of the target account. The mode is restored only when it
	// is attached to the thread's personality, as anywhere a mode is set.
	ModelID       *uuid.UUID
	ActiveMoodID  *uuid.UUID
	AccountExport bool
	// RestoreReady: the thread can be used as it is, with the summary it brings (if any), and
	// needs none made on first use.
	RestoreReady bool
}

// ImportFolder is a folder or shared sandbox in an account export (ADR 0x069). The import puts the
// chats that name it in the account's own folder with that ID, or in the one an earlier import made
// of it, or in a new one.
type ImportFolder struct {
	ID           uuid.UUID
	Name         string
	ContextScope ContextScope
	Hidden       bool
}

// MaxImportTitleLen is the maximum number of runes from a conversation title included in
// import error strings. Both the handler and the datastore use this constant to guarantee
// consistent user-visible message lengths.
const MaxImportTitleLen = 80

// TruncateImportTitle shortens s to at most MaxImportTitleLen runes for safe inclusion in
// import error strings. Handles multi-byte Unicode correctly by operating on runes.
func TruncateImportTitle(s string) string {
	runes := []rune(s)
	if len(runes) <= MaxImportTitleLen {
		return s
	}
	return string(runes[:MaxImportTitleLen]) + "…"
}

// MaxChatNameRunes is the most characters a chat's name may have. The Chat "name" field checks the
// same number, so longer names have to be refused or shortened before they are saved.
const MaxChatNameRunes = 200

// NormalizeImportedTitle prepares a title from an export for persistence. It trims surrounding
// whitespace, substitutes fallback when nothing usable is left, and shortens the result to fit
// MaxChatNameRunes.
//
// Both are required for the conversation to survive the import. A blank-but-not-empty title
// (a space, a tab, a zero-width character) passes Ent's NotEmpty check and lands as a thread
// with no visible name, and a title over the limit fails validation outright, which drops
// that single conversation with nothing but a server-side log to explain the absence.
func NormalizeImportedTitle(title, fallback string) string {
	t := strings.TrimFunc(title, isBlankRune)
	if t == "" {
		t = strings.TrimFunc(fallback, isBlankRune)
	}
	runes := []rune(t)
	if len(runes) <= MaxChatNameRunes {
		return t
	}
	// Leave room for the ellipsis that marks the title as shortened.
	return strings.TrimRightFunc(string(runes[:MaxChatNameRunes-1]), isBlankRune) + "…"
}

// isBlankRune reports whether r contributes nothing a reader can see. Ordinary whitespace is
// the obvious case; the format category (Cf) covers zero-width spaces, joiners and direction
// marks, which strings.TrimSpace leaves alone because they are not space characters. A title
// made only of those satisfies Ent's NotEmpty check while still showing up as an unnamed
// thread, so it has to fall back like an empty one.
func isBlankRune(r rune) bool {
	return unicode.IsSpace(r) || unicode.Is(unicode.Cf, r)
}
