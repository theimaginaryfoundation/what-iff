package models

import (
	"time"

	"github.com/google/uuid"
)

// ForkChatParams describes a branch ("What if…") of an existing thread.
type ForkChatParams struct {
	ParentChatID uuid.UUID
	// MessageID is the branch point in the parent thread.
	MessageID uuid.UUID
	// IncludeMessage keeps the branch-point message in the branch (continue after it). When false
	// the branch ends just before it — used to re-ask a user turn differently ("what if I'd said…").
	IncludeMessage bool
	// Name overrides the generated "What if: <parent>" name when non-empty.
	Name string
}

// ForkContextSource says where a branch's context comes from (ADR 0x063).
type ForkContextSource string

const (
	// ForkContextFromCheckpoint: the branch starts from one of the parent's checkpoint summaries
	// and copies only the messages after that checkpoint, so older turns are summarized, not copied.
	ForkContextFromCheckpoint ForkContextSource = "checkpoint"
	// ForkContextFromThreadStart: the parent had too few checkpoints before the branch point, so the
	// branch copies every message from the start of the thread and has no summary.
	ForkContextFromThreadStart ForkContextSource = "thread_start"
	// ForkContextFullPrefix: the parent has no usable checkpoint log (an imported, rehydrated or
	// older thread), so the branch copies the whole prefix and either reuses the parent's summary or
	// is summarized afresh (NeedsRehydration).
	ForkContextFullPrefix ForkContextSource = "full_prefix"
)

// ForkChatResult is the new branch plus what the caller must do to make its context correct.
type ForkChatResult struct {
	Chat *Chat
	// CopiedMessages is how many parent messages the branch starts with.
	CopiedMessages int
	// CopiedMemories is how many of the parent's thread memories the branch got copies of: the live
	// ones from before the branch point.
	CopiedMemories int
	// ContextFrom says where the branch's context comes from; with ForkContextFromCheckpoint the
	// turns before CopiedFromMessageID are in the branch's summary only.
	ContextFrom ForkContextSource
	// CopiedFromMessageID is the parent message the copy starts at; nil when nothing was copied.
	CopiedFromMessageID *uuid.UUID
	// NeedsRehydration is true on the full-prefix path when the parent's summary covers turns
	// after the branch point (so it cannot be reused) or the parent is an unsummarized import. The
	// branch is created with rehydration_state=pending and the caller must enqueue summarization of
	// the copied prefix.
	NeedsRehydration bool
	// MessageIDMap maps the id of each parent message the branch copied to the id of its copy, so a
	// caller that keeps its own records against message ids can carry them over to the branch.
	MessageIDMap map[uuid.UUID]uuid.UUID
}

// ChatBranchSummary is a lightweight view of a branch for lineage UI.
type ChatBranchSummary struct {
	ID                  uuid.UUID  `json:"id"`
	Name                string     `json:"name"`
	ForkedFromMessageID *uuid.UUID `json:"forked_from_message_id,omitempty"`
	LastMessageTime     *time.Time `json:"last_message_time,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
}

// ChatLineageParent identifies the thread a branch diverged from.
type ChatLineageParent struct {
	ID        uuid.UUID  `json:"id"`
	MessageID *uuid.UUID `json:"message_id,omitempty"`
	// Name is empty and Deleted true when the parent thread no longer exists.
	Name    string `json:"name,omitempty"`
	Deleted bool   `json:"deleted"`
	// EarlierMessagesSummarized is true when the branch did not copy the parent's earliest
	// messages: they reach the branch's model only through its summary. False when the parent is
	// gone (it can no longer be checked).
	EarlierMessagesSummarized bool `json:"earlier_messages_summarized"`
}

// ChatLineage is a thread's place in its branch tree: where it came from and what branched off it.
type ChatLineage struct {
	Parent   *ChatLineageParent  `json:"parent"`
	Branches []ChatBranchSummary `json:"branches"`
}
