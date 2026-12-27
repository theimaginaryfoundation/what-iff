package models

import (
	"strings"
	"time"

	"github.com/google/uuid"
)

type MemoryLevel string

const (
	MemoryLevelGlobal      MemoryLevel = "global"
	MemoryLevelPersonality MemoryLevel = "personality"
	MemoryLevelThread      MemoryLevel = "thread"
	MemoryLevelSummary     MemoryLevel = "summary"
)

type MemoryType string

const (
	MemoryTypeContext MemoryType = "Context"
)

type MemoryStatus string

const (
	MemoryStatusActive   MemoryStatus = "active"
	MemoryStatusInactive MemoryStatus = "inactive"
)

// MemoryConfidence is the coarse confidence bucket the extraction/merge LLM emits. Buckets
// calibrate far better than raw floats, so the model keeps producing these — but they are stored
// as a float (see Memory.Confidence) for granularity + forward-compat.
type MemoryConfidence string

const (
	MemoryConfidenceLow    MemoryConfidence = "low"
	MemoryConfidenceMedium MemoryConfidence = "medium"
	MemoryConfidenceHigh   MemoryConfidence = "high"
)

// DefaultMemoryConfidence is the stored float anchor for medium/unknown confidence.
const DefaultMemoryConfidence = 0.6

// ParseMemoryConfidence reads a model's confidence answer as one of the three buckets, or empty when
// it is none of them: not every provider enforces a schema's enum.
func ParseMemoryConfidence(s string) MemoryConfidence {
	switch c := MemoryConfidence(strings.ToLower(strings.TrimSpace(s))); c {
	case MemoryConfidenceLow, MemoryConfidenceMedium, MemoryConfidenceHigh:
		return c
	default:
		return ""
	}
}

// Float maps a coarse confidence bucket to its stored float anchor in [0,1].
func (c MemoryConfidence) Float() float64 {
	switch c {
	case MemoryConfidenceLow:
		return 0.3
	case MemoryConfidenceHigh:
		return 0.9
	default:
		return DefaultMemoryConfidence
	}
}

// MemoryConfidenceFromFloat buckets a stored float back into a coarse label — used for display and
// for the LLM-facing pipeline, which still reasons in buckets.
func MemoryConfidenceFromFloat(f float64) MemoryConfidence {
	switch {
	case f < 0.45:
		return MemoryConfidenceLow
	case f < 0.75:
		return MemoryConfidenceMedium
	default:
		return MemoryConfidenceHigh
	}
}

// HigherConfidence is the better-supported of a stored confidence and a bucketed one. They are
// compared as buckets, so a value finer than the anchors (0.8) is not rounded up to its own
// bucket's anchor (0.9). An empty bucket is unknown and changes nothing.
func HigherConfidence(stored float64, bucket MemoryConfidence) float64 {
	if bucket != "" && bucket.Float() > MemoryConfidenceFromFloat(stored).Float() {
		return bucket.Float()
	}
	return stored
}

// ClampConfidence bounds a confidence float to [0,1].
func ClampConfidence(f float64) float64 {
	if f < 0 {
		return 0
	}
	if f > 1 {
		return 1
	}
	return f
}

type MemoryChainMetadata struct {
	DuplicateCount          int         `json:"duplicate_count"`
	VerifiedTimestampsFirst []string    `json:"verified_timestamps_first,omitempty"`
	VerifiedTimestampsLast  []string    `json:"verified_timestamps_last,omitempty"`
	MergedFromMemoryIDs     []uuid.UUID `json:"merged_from_memory_ids,omitempty"`
}

type MemorySort string

const (
	MemorySortCreatedDesc MemorySort = "created_desc"
	MemorySortCreatedAsc  MemorySort = "created_asc"
	MemorySortUpdatedDesc MemorySort = "updated_desc"
)

type Memory struct {
	ID       uuid.UUID    `json:"id"`
	ChatID   uuid.UUID    `json:"chat_id,omitempty,omitzero"`
	ChatName string       `json:"chat_name,omitempty"`
	Content  string       `json:"content"`
	Level    MemoryLevel  `json:"level"`
	Type     MemoryType   `json:"type"`
	Status   MemoryStatus `json:"status"`
	// Confidence is a stored float in [0,1]. The extraction/merge LLM emits coarse buckets that
	// map to anchors (see MemoryConfidence.Float); other signals (e.g. the reconfirmation tally)
	// can refine it to finer values over time.
	Confidence float64 `json:"confidence"`
	Starred    bool    `json:"starred"`
	// Provenance is user (the default) or external: learned in a relay thread (Discord, Buzz or
	// Slack) from people outside the account, and unverified. SourceSpeaker is the display name it
	// came from, and SourcePlatform the relay service (RelayPlatforms), each when known.
	Provenance          MemoryProvenance     `json:"provenance"`
	SourceSpeaker       *string              `json:"source_speaker,omitempty"`
	SourcePlatform      *string              `json:"source_platform,omitempty"`
	Scope               string               `json:"-"`
	ChainMetadata       *MemoryChainMetadata `json:"chain_metadata,omitempty"`
	PinnedPersonalityID *uuid.UUID           `json:"pinned_personality_id,omitempty"`
	// ArchivedAt is set while an agent's archive_memory archive stands (ADR 0x036): the memory is then
	// inactive, and ArchivedByPersonalityID / ArchivedByChatID say where it was archived from.
	ArchivedAt              *time.Time `json:"archived_at,omitempty"`
	ArchivedByPersonalityID *uuid.UUID `json:"archived_by_personality_id,omitempty"`
	ArchivedByChatID        *uuid.UUID `json:"archived_by_chat_id,omitempty"`
	CreatedAt               time.Time  `json:"created_at"`
	UpdatedAt               time.Time  `json:"updated_at"`
	// Relevance is a transient, retrieval-time cosine similarity in [0,1] set by the vector search
	// (GetRelatedMemories). It is not persisted; it's nil for memories not loaded via a query.
	Relevance *float64 `json:"relevance,omitempty"`
}

// RelatedMemoryFilter narrows a similarity search over memories. It applies before the search's
// limit, so matches outside it don't use up the few places. The zero value narrows nothing.
type RelatedMemoryFilter struct {
	// MinDate and MaxDate bound when the memory was created, both included.
	MinDate *time.Time
	MaxDate *time.Time
	// OnlyChatID, when set, keeps only memories made in that chat.
	OnlyChatID uuid.UUID
}

// MemoryFilters defines filters for listing memories
type MemoryFilters struct {
	ChatID               *uuid.UUID    `json:"chat_id,omitempty"`
	Level                *MemoryLevel  `json:"level,omitempty"`
	Type                 *MemoryType   `json:"type,omitempty"`
	Starred              *bool         `json:"starred,omitempty"`
	PinnedPersonalityID  *uuid.UUID    `json:"pinned_personality_id,omitempty"`
	PinnedPersonalityIDs []uuid.UUID   `json:"pinned_personality_ids,omitempty"`
	GlobalOnly           *bool         `json:"global_only,omitempty"`
	Query                *string       `json:"query,omitempty"`
	Sort                 *MemorySort   `json:"sort,omitempty"`
	MinDate              *time.Time    `json:"min_date,omitempty"`
	MaxDate              *time.Time    `json:"max_date,omitempty"`
	Scope                *string       `json:"-"`
	Status               *MemoryStatus `json:"status,omitempty"`
	// Provenance, when set, lists only memories of that provenance (the manager's External filter).
	Provenance *MemoryProvenance `json:"provenance,omitempty"`
}

type CreateMemoryInput struct {
	Content             string           `json:"content"`
	Level               MemoryLevel      `json:"level"`
	ChatID              *uuid.UUID       `json:"chat_id,omitempty"`
	PinnedPersonalityID *uuid.UUID       `json:"pinned_personality_id,omitempty"`
	Type                MemoryType       `json:"type"`
	Starred             bool             `json:"starred"`
	Confidence          MemoryConfidence `json:"confidence,omitempty"`
}

type BatchCreateMemoryInput struct {
	Items     []CreateMemoryInput `json:"items"`
	AllOrNone bool                `json:"all_or_none"`
}

// MaxMemoryBatchIDs bounds one bulk memory operation to prevent pathological
// transaction/request fan-out. It matches the Memory Manager's 100-item page;
// keep it in sync with MemoryBatch{Delete,Patch}Request.ids.maxItems in
// openapi.yaml.
const MaxMemoryBatchIDs = 100

// BatchDeleteMemoryInput deletes multiple memories owned by the caller.
type BatchDeleteMemoryInput struct {
	IDs       []uuid.UUID `json:"ids"`
	AllOrNone bool        `json:"all_or_none"`
}

// BatchDeleteMemoryResult reports how many memories were deleted.
type BatchDeleteMemoryResult struct {
	DeletedCount int `json:"deleted_count"`
}

// BatchPatchMemoryInput applies the same patch to multiple memories.
type BatchPatchMemoryInput struct {
	IDs       []uuid.UUID `json:"ids"`
	Patch     MemoryPatch `json:"patch"`
	AllOrNone bool        `json:"all_or_none"`
}

// BatchPatchMemoryResult reports the patched memories.
type BatchPatchMemoryResult struct {
	Results      []*Memory `json:"results"`
	UpdatedCount int       `json:"updated_count"`
}

type MemoryPatch struct {
	Content                *string           `json:"content,omitempty"`
	Level                  *MemoryLevel      `json:"level,omitempty"`
	ChatID                 *uuid.UUID        `json:"chat_id,omitempty"`
	SetChatID              bool              `json:"-"`
	PinnedPersonalityID    *uuid.UUID        `json:"pinned_personality_id,omitempty"`
	SetPinnedPersonalityID bool              `json:"-"`
	Type                   *MemoryType       `json:"type,omitempty"`
	Starred                *bool             `json:"starred,omitempty"`
	Status                 *MemoryStatus     `json:"status,omitempty"`
	Confidence             *MemoryConfidence `json:"confidence,omitempty"`
	// Provenance lets the owner re-label a memory: user marks an external memory as verified.
	Provenance *MemoryProvenance `json:"provenance,omitempty"`
	// UnlessStarred refuses the patch (datastore.ErrMemoryStarred) when the memory is starred. Set
	// for an agent's correction; the user's own edits leave it unset.
	UnlessStarred bool `json:"-"`
}

// MemoryScopeMove moves one memory to another level (POST /memory/{id}/scope): a thread memory
// up to global or personality, or a global/personality memory back to a thread. The record
// itself moves; see datastore.MoveMemoryScope for the rules.
type MemoryScopeMove struct {
	Level MemoryLevel `json:"level"`
	// ChatID is the destination of a move to thread level, and is required there: the caller
	// always names the thread (the memory manager preselects the one the memory came from).
	ChatID *uuid.UUID `json:"chat_id,omitempty"`
	// PersonalityID is the personality a move to personality level pins to. For a thread memory
	// it defaults to, and must be, the thread's own personality.
	PersonalityID *uuid.UUID `json:"personality_id,omitempty"`
}

// MemoryEmbeddingCandidate identifies a memory that has no Embedding row and
// the content to embed for it. CreatedAt doubles as the keyset cursor when
// paging through backfill candidates.
type MemoryEmbeddingCandidate struct {
	MemoryID uuid.UUID
	// OwnerID is the memory's account: its embedding is made as that account,
	// with that account's provider key when keys belong to accounts.
	OwnerID   uuid.UUID
	Content   string
	CreatedAt time.Time
}

// MemoryRecord is a single memory in the export (used inside each section).
// The Chat edge must be preloaded (WithChat) for ChatID and ChatName to populate.
type MemoryRecord struct {
	ID        uuid.UUID  `json:"id"`
	Content   string     `json:"content"`
	ChatID    *uuid.UUID `json:"chat_id,omitempty"`
	ChatName  *string    `json:"chat_name,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	// Provenance, SourceSpeaker and SourcePlatform round-trip too; absent in old exports, which
	// import as user (and an external memory without a platform as one from an unknown platform).
	Provenance     MemoryProvenance `json:"provenance,omitempty"`
	SourceSpeaker  *string          `json:"source_speaker,omitempty"`
	SourcePlatform *string          `json:"source_platform,omitempty"`
	// Starred and Confidence are absent in old exports: not starred, and the default confidence.
	Starred    bool     `json:"starred,omitempty"`
	Confidence *float64 `json:"confidence,omitempty"`
}

// MemoryImportResult reports import execution stats for a ZIP upload.
type MemoryImportResult struct {
	ImportedCount             int                        `json:"imported_count"`
	DuplicateCount            int                        `json:"duplicate_count"`
	InvalidRecordCount        int                        `json:"invalid_record_count"`
	InvalidReasons            MemoryImportInvalidReasons `json:"invalid_reasons"`
	SkippedMissingChat        int                        `json:"skipped_missing_chat_count"`
	SkippedMissingPersonality int                        `json:"skipped_missing_personality_count"`
}

// MemoryImportInvalidReasons classifies records counted by MemoryImportResult.InvalidRecordCount.
// It deliberately omits memory content so import progress remains safe to display and audit.
type MemoryImportInvalidReasons struct {
	MalformedJSON    int `json:"malformed_json"`
	MissingID        int `json:"missing_id"`
	EmptyContent     int `json:"empty_content"`
	MissingCreatedAt int `json:"missing_created_at"`
	MissingChatID    int `json:"missing_chat_id"`
}
