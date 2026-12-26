package models

import (
	"time"

	"github.com/google/uuid"
)

// JobTypeAccountExport is the Job.job_type for a user's full-account export. It reuses the generic
// Job entity/queue (like chat_import); the export runs in-process and writes progress onto
// Job.progress. The download link itself is delivered ONLY by email (a deliberate control: app
// access alone cannot exfiltrate a full account), so it is never placed on the job.
const JobTypeAccountExport = "account_export"
const JobTypeAccountImport = "account_import"

// JobTypeAccountFilesExport is the Job.job_type for a user's files export: the bytes of their
// uploaded and generated files, in one or more ZIP parts, separate from the account export (which
// carries only a files inventory). Same delivery and progress shape as account_export.
const JobTypeAccountFilesExport = "account_files_export"

// Account-export progress phases (stored on Job.progress as AccountExportProgress.Phase).
const (
	AccountExportPhaseQueued    = "queued"
	AccountExportPhaseBuilding  = "building"
	AccountExportPhaseUploading = "uploading"
	AccountExportPhaseComplete  = "complete"
	AccountExportPhaseFailed    = "failed"
)

// AccountExportProgress is the JSON payload on Job.progress for account_export jobs. It intentionally
// carries no download URL — the link is emailed, not surfaced in the API — only the phase, section
// counts, and a user-safe message.
type AccountExportProgress struct {
	Phase   string         `json:"phase"`
	Counts  map[string]int `json:"counts,omitempty"`
	Message string         `json:"message,omitempty"`
	// Parts and Bytes are set by the files export: the ZIP parts written so far and the file bytes
	// archived so far.
	Parts int   `json:"parts,omitempty"`
	Bytes int64 `json:"bytes,omitempty"`
}

// AccountImportResult summarizes an account import.
type AccountImportResult struct {
	Conversations ImportResult        `json:"conversations"`
	Memories      MemoryImportResult  `json:"memories"`
	Personalities SectionImportCounts `json:"personalities"`
	Entities      SectionImportCounts `json:"entities"`
	Skills        SectionImportCounts `json:"skills"`
	Modes         SectionImportCounts `json:"modes"`
	Jobs          SectionImportCounts `json:"jobs"`
	Warnings      []string            `json:"warnings,omitempty"`
}

// AccountImportPhaseFailed is the phase of an account import that ended in failure.
const AccountImportPhaseFailed = "failed"

// AccountImportProgress is persisted on an account_import Job while the staged archive is restored.
// A failed import without a Result never began restoring: it was refused, or gave up waiting its turn.
type AccountImportProgress struct {
	Phase         string               `json:"phase"`
	Message       string               `json:"message,omitempty"`
	Counts        map[string]int       `json:"counts,omitempty"`
	Conversations ImportResult         `json:"conversations"`
	Memories      MemoryImportResult   `json:"memories"`
	Personalities SectionImportCounts  `json:"personalities"`
	Warnings      []string             `json:"warnings,omitempty"`
	Result        *AccountImportResult `json:"result,omitempty"`
}

// SectionImportCounts is a simple created/skipped tally for a straightforward import section.
type SectionImportCounts struct {
	Created int `json:"created"`
	Skipped int `json:"skipped"`
}

// AccountActivityEntry is one row of a user's import/export activity log, projected from the audit
// log. Message is the human-readable summary; Metadata contains its structured, safe-to-display
// fields (counts and outcome) extracted by the datastore from the persisted audit row.
type AccountActivityEntry struct {
	OccurredAt time.Time      `json:"occurred_at"`
	Category   string         `json:"category"`
	Action     string         `json:"action"`
	Message    string         `json:"message"`
	Metadata   map[string]any `json:"metadata,omitempty"`
}

// AccountImportSelection narrows which items of an export are restored. It is OPTIONAL on
// POST /account/import (sent as a JSON `selection` multipart field); when absent, the whole
// export is restored (backward-compatible). The IDs are the SOURCE ids as they appear in the
// export ZIP — personality ids and conversation uuids — which the client reads from the archive
// to build its selection ledger.
//
// A selection that IS present is authoritative: only the listed personalities and conversations
// are restored (empty list ⇒ none). Memories are all-or-nothing via IncludeMemories, since an
// account can carry thousands and itemizing them is impractical; entity pages, which are what
// agents remember too, go with them. IncludeSetup does the same for skills, modes and jobs; a
// client that predates it leaves them out.
type AccountImportSelection struct {
	PersonalityIDs  []uuid.UUID `json:"personality_ids"`
	ConversationIDs []uuid.UUID `json:"conversation_ids"`
	IncludeMemories bool        `json:"include_memories"`
	IncludeSetup    bool        `json:"include_setup"`
}
