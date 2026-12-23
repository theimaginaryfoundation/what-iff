package models

import "github.com/theimaginaryfoundation/what-iff/internal/modeltypes"

// The extraction self-notes log (ADR 0x058) lives in modeltypes so the CompactionEvent ent schema
// can store it as a typed JSON column; these aliases are its names in the rest of the code.
type (
	ExtractionLog          = modeltypes.ExtractionLog
	ExtractionMode         = modeltypes.ExtractionMode
	ExtractionStatus       = modeltypes.ExtractionStatus
	ExtractionLogEntryKind = modeltypes.ExtractionLogEntryKind
	ExtractionLogEntry     = modeltypes.ExtractionLogEntry
)

const (
	ExtractionModeLoop      = modeltypes.ExtractionModeLoop
	ExtractionModeSingle    = modeltypes.ExtractionModeSingle
	ExtractionStatusRunning = modeltypes.ExtractionStatusRunning
	ExtractionStatusDone    = modeltypes.ExtractionStatusDone
	ExtractionStatusCapped  = modeltypes.ExtractionStatusCapped
	ExtractionStatusFailed  = modeltypes.ExtractionStatusFailed
	ExtractionEntryTool     = modeltypes.ExtractionEntryTool
	ExtractionEntryIntent   = modeltypes.ExtractionEntryIntent
	ExtractionEntrySkip     = modeltypes.ExtractionEntrySkip
	ExtractionEntryNote     = modeltypes.ExtractionEntryNote
	ExtractionEntryPage     = modeltypes.ExtractionEntryPage
)
