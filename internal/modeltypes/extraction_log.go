package modeltypes

import (
	"time"

	"github.com/google/uuid"
)

// ExtractionLog is the self-notes log of one checkpoint's memory extraction (ADR 0x058): what the
// extraction loop did, with which tools, which memories it touched, and what it chose to skip and
// why. It is an audit receipt, not knowledge: it lives on the checkpoint's CompactionEvent, never in
// the memory store, so recall never returns it.
//
// The loop writes it intent-first: the header goes in with Status running before the first model
// call, and the whole log is written again after every round. A loop that dies part way leaves
// Status running and the rounds it finished, so the receipt shows where it stopped.
type ExtractionLog struct {
	// Mode is how extraction ran: ExtractionModeLoop, or ExtractionModeSingle when the loop could
	// not start and the one-shot extraction ran instead.
	Mode      ExtractionMode   `json:"mode"`
	Status    ExtractionStatus `json:"status"`
	Model     string           `json:"model,omitempty"`
	MaxRounds int              `json:"max_rounds,omitempty"`
	// Rounds is how many model calls the loop made.
	Rounds int `json:"rounds"`
	// Outcome is the model's closing note: what it did, in a line or two.
	Outcome    string               `json:"outcome,omitempty"`
	Error      string               `json:"error,omitempty"`
	Entries    []ExtractionLogEntry `json:"entries,omitempty"`
	StartedAt  time.Time            `json:"started_at"`
	FinishedAt *time.Time           `json:"finished_at,omitempty"`
}

// ExtractionMode is how a checkpoint's memory extraction ran.
type ExtractionMode string

const (
	// ExtractionModeLoop is the bounded tool loop (ADR 0x058).
	ExtractionModeLoop ExtractionMode = "loop"
	// ExtractionModeSingle is the one-shot structured extraction: the loop's fallback, or an
	// account without the loop, whose log then holds only page entries.
	ExtractionModeSingle ExtractionMode = "single"
)

// ExtractionStatus is where an extraction run stands.
type ExtractionStatus string

const (
	// ExtractionStatusRunning is a run that has not finished. Seen on a finished checkpoint, it
	// means the run died part way.
	ExtractionStatusRunning ExtractionStatus = "running"
	// ExtractionStatusDone is a run the model ended by calling no more tools.
	ExtractionStatusDone ExtractionStatus = "done"
	// ExtractionStatusCapped is a run stopped at its round cap.
	ExtractionStatusCapped ExtractionStatus = "capped"
	// ExtractionStatusFailed is a run a model call or a write ended early.
	ExtractionStatusFailed ExtractionStatus = "failed"
)

// ExtractionLogEntryKind is what an extraction log entry records.
type ExtractionLogEntryKind string

const (
	// ExtractionEntryTool is one tool call, recorded by the loop itself (not by the model).
	ExtractionEntryTool ExtractionLogEntryKind = "tool"
	// ExtractionEntryIntent is the model's note of what it means to do.
	ExtractionEntryIntent ExtractionLogEntryKind = "intent"
	// ExtractionEntrySkip is something the model chose not to save or change, with why.
	ExtractionEntrySkip ExtractionLogEntryKind = "skip"
	// ExtractionEntryNote is any other observation the model wants on the record.
	ExtractionEntryNote ExtractionLogEntryKind = "note"
	// ExtractionEntryPage is what happened to one entity page a new memory was filed under
	// (ADR 0x059), recorded after the memories are stored. It belongs to no round (Round is 0).
	ExtractionEntryPage ExtractionLogEntryKind = "page"
)

// ExtractionLogEntry is one line of an extraction log.
type ExtractionLogEntry struct {
	// Round is the model call (1-based) the entry came from; 0 for a page entry.
	Round int                    `json:"round"`
	Kind  ExtractionLogEntryKind `json:"kind"`
	// Tool is the tool called, for a tool entry.
	Tool string `json:"tool,omitempty"`
	// Page and PageAction are, for a page entry, the page's name and what happened to it: created,
	// appended, unchanged or skipped. Summary is then the fact, or why the page was left as it was.
	Page       string `json:"page,omitempty"`
	PageAction string `json:"page_action,omitempty"`
	// Summary says what happened in one line: the memory saved, the reason for an archive, the
	// query searched, the reason for a skip.
	Summary string `json:"summary"`
	// MemoryIDs are the memories the entry touched or refers to.
	MemoryIDs []uuid.UUID `json:"memory_ids,omitempty"`
	// Before is a memory's content before an update; Summary then carries the new content.
	Before string `json:"before,omitempty"`
	// Error is the tool's refusal or failure, when it had one.
	Error string `json:"error,omitempty"`
}
