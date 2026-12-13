package models

import (
	"encoding/json"
	"fmt"
)

// ContextDepth is how much a turn retrieves before it runs (ADR 0x056). Standard is the long-standing
// behaviour: memories, plus short entity hints for names the user's message mentions. Extended also
// retrieves other sources (entity pages, this personality's other conversations' summaries, pointers to
// agent files) under a token budget, and gives the conversation a roomier window.
type ContextDepth string

const (
	ContextDepthStandard ContextDepth = "standard"
	ContextDepthExtended ContextDepth = "extended"
)

// Valid reports whether d is a known depth.
func (d ContextDepth) Valid() bool {
	return d == ContextDepthStandard || d == ContextDepthExtended
}

// ParseContextDepthUpdate reads a context_depth sent on an update route: nil leaves the level alone
// (set false), "" clears it (value nil, set true), and a known depth sets it. ok is false for an
// unknown value.
func ParseContextDepthUpdate(v *string) (value *ContextDepth, set bool, ok bool) {
	if v == nil {
		return nil, false, true
	}
	if *v == "" {
		return nil, true, true
	}
	d := ContextDepth(*v)
	if !d.Valid() {
		return nil, false, false
	}
	return &d, true, true
}

// ValidateContextDepth rejects an unknown depth. nil and "" (not set) are allowed.
func ValidateContextDepth(d *ContextDepth) error {
	if d == nil || *d == "" || d.Valid() {
		return nil
	}
	return fmt.Errorf("invalid context_depth %q: must be standard or extended (or empty to clear)", *d)
}

// ContextDepthSent reports whether a JSON object body carries context_depth, so a replacing (PUT)
// route can keep a stored value a client that predates the setting did not send.
func ContextDepthSent(body []byte) bool {
	var keys map[string]json.RawMessage
	if json.Unmarshal(body, &keys) != nil {
		return false
	}
	_, ok := keys["context_depth"]
	return ok
}

// NormalizedContextDepth returns d, or nil for nil or an unknown stored value ("not set").
func NormalizedContextDepth(d *ContextDepth) *ContextDepth {
	if d == nil || !d.Valid() {
		return nil
	}
	v := *d
	return &v
}

// EffectiveContextDepth is the depth a turn in the chat runs at: the chat's own setting, else its
// personality's, else standard. A sandboxed chat takes only its own setting, as with the turn
// settings (ADR 0x026): its personality's defaults were chosen for the owner's own conversations.
func (c *Chat) EffectiveContextDepth() ContextDepth {
	if c == nil {
		return ContextDepthStandard
	}
	if d := NormalizedContextDepth(c.ContextDepth); d != nil {
		return *d
	}
	if c.IsSandboxed() {
		return ContextDepthStandard
	}
	if d := NormalizedContextDepth(c.PersonalityContextDepth); d != nil {
		return *d
	}
	return ContextDepthStandard
}
