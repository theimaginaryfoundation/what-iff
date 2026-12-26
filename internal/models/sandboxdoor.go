package models

import (
	"strings"
	"time"

	"github.com/google/uuid"
)

// Limits of a sandbox door. A rule is a few sentences: a longer one costs every decision tokens and
// is read worse, not better.
const (
	MaxSandboxDoorRuleChars     = 2000
	MaxSandboxDoorAudienceChars = 300
	// MaxSandboxDoorWaiting bounds the memories waiting for the owner in one chat, so a room that
	// keeps asking cannot bury them. Past it, further ones are held.
	MaxSandboxDoorWaiting = 50
)

// SandboxDoor is the owner's rule for which of the account's memories may come into a sandboxed
// chat (ADR 0x067).
type SandboxDoor struct {
	Rule string `json:"rule"`
	// Audience is who else reads the chat, in the owner's words.
	Audience string `json:"audience"`
	// Open: a closed door keeps its rule and lets nothing in.
	Open bool `json:"open"`
}

// Usable reports whether anything can come in through the door. A door without a rule is a wall.
func (d *SandboxDoor) Usable() bool {
	return d != nil && d.Open && strings.TrimSpace(d.Rule) != ""
}

// SameRule reports whether next judges memories as d does. d may be nil.
func (d *SandboxDoor) SameRule(next SandboxDoor) bool {
	return d != nil && d.Rule == next.Rule && d.Audience == next.Audience
}

// KeepsLetIn reports whether a memory the owner let in through d may stay let in through next. The yes
// was for the people who were there, so another audience ends it. Another rule ends it only for a
// private memory: the owner should not have to answer everything again for mending a word.
func (d *SandboxDoor) KeepsLetIn(next SandboxDoor, private bool) bool {
	return d != nil && d.Audience == next.Audience && (d.Rule == next.Rule || !private)
}

// SandboxDoorStatus is where a memory at the door stands.
type SandboxDoorStatus string

const (
	SandboxDoorWaiting SandboxDoorStatus = "waiting"
	SandboxDoorLetIn   SandboxDoorStatus = "let_in"
	SandboxDoorKeptOut SandboxDoorStatus = "kept_out"
	// SandboxDoorHeld: the rule stopped it, or it was told in confidence. The owner was not asked.
	SandboxDoorHeld SandboxDoorStatus = "held"
)

// SandboxDoorLapsedReason is why a memory the owner let in waits for them again (KeepsLetIn).
const SandboxDoorLapsedReason = "You let this in before you changed the rule or who reads the thread."

// SandboxDoorRewordedReason is why a memory waits that changed while the owner was answering about it.
const SandboxDoorRewordedReason = "It was reworded since you were shown it, and nothing has checked it as it reads now."

// Ruled reports whether the owner decided.
func (s SandboxDoorStatus) Ruled() bool { return s == SandboxDoorLetIn || s == SandboxDoorKeptOut }

// Withheld reports whether the owner has not said yes to a memory they were asked about. That stands
// for a later wording of it too.
func (s SandboxDoorStatus) Withheld() bool { return s == SandboxDoorWaiting || s == SandboxDoorKeptOut }

// SandboxDoorItem is a memory that did not simply come in, with the owner's answer once they gave one.
type SandboxDoorItem struct {
	ID       uuid.UUID `json:"id"`
	MemoryID uuid.UUID `json:"memory_id"`
	// Content is the memory as it was judged.
	Content string `json:"content"`
	// Reason is why it did not come in. It can repeat the memory, so it is for the owner only.
	Reason string `json:"reason"`
	// Private: it looks like something told in confidence, whatever the rule says.
	Private   bool              `json:"private"`
	Status    SandboxDoorStatus `json:"status"`
	DecidedAt *time.Time        `json:"decided_at,omitempty"`
	CreatedAt time.Time         `json:"created_at"`
}

// SandboxDoorPreviewItem is what a rule that is not saved yet would do with one memory.
type SandboxDoorPreviewItem struct {
	MemoryID uuid.UUID `json:"memory_id"`
	Content  string    `json:"content"`
	// Verdict is pass (it would come in), ask (the owner would be asked), hold (it stays out) or
	// unchecked (the model gave no answer about it).
	Verdict string `json:"verdict"`
	Reason  string `json:"reason"`
	Private bool   `json:"private"`
	// Ruled: the owner already decided about this memory, and the rule does not change that.
	Ruled bool `json:"ruled"`
}

// SandboxDoorUnchecked is the preview verdict of a memory the model gave no answer about.
const SandboxDoorUnchecked = "unchecked"

// SandboxDoorPreview is what a rule would do with the account's latest memories.
type SandboxDoorPreview struct {
	Items []SandboxDoorPreviewItem `json:"items"`
	// UntestedModel names the model that judges when it is not one the thresholds were measured on.
	// Nothing comes in without the owner's yes then.
	UntestedModel string `json:"untested_model,omitempty"`
}

// SandboxDoorRuling is the owner's answer about one memory, given while setting the door up.
type SandboxDoorRuling struct {
	MemoryID uuid.UUID `json:"memory_id"`
	// Content is the text the owner saw. A ruling about an older text is refused.
	Content string `json:"content"`
	Allow   bool   `json:"allow"`
	// Private is what the preview said of it.
	Private bool `json:"private"`
}
