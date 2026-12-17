package agent

import (
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// contextBudget bundles the per-conversation "when to summarize / what context"
// knobs that govern a single chat turn:
//
//   - "when to summarize" — the token triggers and throttle fed into
//     decideCheckpoint's checkpointPolicy (see postprocessing_policy.go).
//   - "what context" — how much prior conversation is replayed each turn: the
//     history page size and the post-checkpoint carry-over bridge.
//
// Today every conversation runs on one fixed budget (defaultContextBudget). This
// struct is the seam that lets the private overlay vary the budget per
// conversation (e.g. capacity tiers) without touching any call site. The default
// path is a behavioral no-op: it resolves to the same constants the call sites
// used before the seam existed.
//
// Design rationale and the planned tier policy live in
// docs/adr/0x024-swappable-context-budget-policy.md.
type contextBudget struct {
	// "When to summarize" — fed into decideCheckpoint's checkpointPolicy.
	MaxLastInputTokens         int
	MaxEstimatedContextTokens  int
	MinTurnsBetweenCheckpoints int

	// "What context" — how much conversation is replayed each turn.
	HistoryPageSize    int
	CarryOverMaxTurns  int
	CarryOverMaxTokens int
	// CarryOverMaxTurnTokens caps one carried turn so a single long reply cannot use up the
	// bridge: a turn over it is trimmed in the middle and the older turns still fit. Zero is no
	// cap, the standard selector.
	CarryOverMaxTurnTokens int

	// Retrieval is what pre-turn retrieval may add besides memories (ADR 0x056). It is a knob
	// of its own, not tied to the window above, so the overlay can price the two separately.
	Retrieval retrievalBudget
}

// retrievalBudget bounds pre-turn retrieval (ADR 0x056). The zero value retrieves nothing
// beyond memories.
type retrievalBudget struct {
	// Plan asks the utility model for the extended retrieval plan (names, about_document,
	// refers_back) instead of the plain memory query, and turns on the sources below that need
	// it. False is the long-standing memory query, byte for byte.
	Plan bool
	// Tokens caps the retrieved items' estimated tokens in one turn. Empty is a valid result:
	// the budget is never padded.
	Tokens int
	// MaxEntities caps entity snippets; EntitySnippetRunes caps each one's body excerpt.
	MaxEntities        int
	EntitySnippetRunes int
	// MaxSummaries caps snippets of this personality's other conversations' checkpoint
	// summaries; SummarySnippetRunes caps each one.
	MaxSummaries        int
	SummarySnippetRunes int
	// MaxFilePointers caps pointers to agent files (names, never content).
	MaxFilePointers int
	// Deadline bounds the fan-out after the plan: what is not back by then is dropped and
	// logged, never awaited.
	Deadline time.Duration
}

// Standard retrieval: a few one-line hints for entity pages the user's message names exactly.
// No model call (names are matched in the text), so the memory query is unchanged.
const (
	standardRetrievalTokens             = 300
	standardRetrievalMaxEntities        = 3
	standardRetrievalEntitySnippetRunes = 160
	standardRetrievalDeadline           = 500 * time.Millisecond
)

// Extended (ADR 0x056 §3, §4). The numbers are placeholders until retrieval has been measured
// (X-ray and the usefulness signal); see the ADR's open questions.
const (
	extendedMaxLastInputTokens          = 75_000
	extendedCarryOverMaxTurns           = 16
	extendedCarryOverMaxTokens          = 5_000
	extendedCarryOverMaxTurnTokens      = 1_600 // about a third of the bridge
	extendedRetrievalTokens             = 3_000
	extendedRetrievalMaxEntities        = 6
	extendedRetrievalEntitySnippetRunes = 480
	extendedRetrievalMaxSummaries       = 2
	extendedRetrievalSummaryRunes       = 600
	extendedRetrievalMaxFilePointers    = 4
	extendedRetrievalDeadline           = 1500 * time.Millisecond
)

// defaultContextBudget is the fixed, production-calibrated budget: the exact
// constants the call sites used before this seam existed. Resolving through it is
// a behavioral no-op, and it is the invariant the eventual "Standard" tier must
// reproduce byte-for-byte (see the ADR's migration note).
func defaultContextBudget() contextBudget {
	return contextBudget{
		MaxLastInputTokens:         checkpointMaxLastInputTokens,
		MaxEstimatedContextTokens:  checkpointMaxEstimatedContextTokens,
		MinTurnsBetweenCheckpoints: checkpointMinTurnsBetweenCheckpoints,
		HistoryPageSize:            defaultHistoryPageSize,
		CarryOverMaxTurns:          carryOverMaxTurns,
		CarryOverMaxTokens:         carryOverMaxTokens,
		Retrieval: retrievalBudget{
			Tokens:             standardRetrievalTokens,
			MaxEntities:        standardRetrievalMaxEntities,
			EntitySnippetRunes: standardRetrievalEntitySnippetRunes,
			Deadline:           standardRetrievalDeadline,
		},
	}
}

// extendedContextBudget is the Extended context depth (ADR 0x056): a roomier window (the
// checkpoint fires at 75k input tokens instead of 30k, with a longer carry-over bridge) plus
// the extended retrieval budget. The turn-count checkpoint cadence is unchanged.
func extendedContextBudget() contextBudget {
	b := defaultContextBudget()
	b.MaxLastInputTokens = extendedMaxLastInputTokens
	b.CarryOverMaxTurns = extendedCarryOverMaxTurns
	b.CarryOverMaxTokens = extendedCarryOverMaxTokens
	b.CarryOverMaxTurnTokens = extendedCarryOverMaxTurnTokens
	b.Retrieval = retrievalBudget{
		Plan:                true,
		Tokens:              extendedRetrievalTokens,
		MaxEntities:         extendedRetrievalMaxEntities,
		EntitySnippetRunes:  extendedRetrievalEntitySnippetRunes,
		MaxSummaries:        extendedRetrievalMaxSummaries,
		SummarySnippetRunes: extendedRetrievalSummaryRunes,
		MaxFilePointers:     extendedRetrievalMaxFilePointers,
		Deadline:            extendedRetrievalDeadline,
	}
	return b
}

// contextBudgetForDepth is the built-in budget of a context depth.
func contextBudgetForDepth(d models.ContextDepth) contextBudget {
	if d == models.ContextDepthExtended {
		return extendedContextBudget()
	}
	return defaultContextBudget()
}

// contextBudgetForChat, when non-nil, overrides the fixed default budget for a
// given chat. It is the swap-point for per-conversation context policy (capacity
// tiers, billing-gated budgets). The private overlay installs it from an init()
// in a file composed into this package, mirroring external_tools_seam.go. Nil =>
// the fixed default, which is exactly today's behavior.
//
// The resolver is intentionally a pure chat -> budget mapping: the active tier is
// read off the (overlay-owned) chat fields, so budget resolution stays off the
// billing hot path. Enforcing *which* tier a chat is allowed to hold is a
// separate concern handled where the tier is written, not here.
var contextBudgetForChat func(chat *models.Chat) contextBudget

// resolveContextBudget returns the active budget for a chat: the overlay's resolver if one is
// installed, otherwise the built-in budget of the chat's context depth
// (Chat.EffectiveContextDepth). A nil chat always resolves to the default.
func resolveContextBudget(chat *models.Chat) contextBudget {
	if chat == nil {
		return defaultContextBudget()
	}
	if contextBudgetForChat != nil {
		return contextBudgetForChat(chat)
	}
	return contextBudgetForDepth(chat.EffectiveContextDepth())
}

// resolveTurnContextBudget is resolveContextBudget for a turn whose settings are resolved. An
// Advanced (ReAct) turn keeps the standard window: its context is dominated by its own tool work,
// which it compacts itself, so a roomier checkpoint ceiling would only delay that. It keeps the
// chat's retrieval budget.
func resolveTurnContextBudget(chatCtx *chatContext) contextBudget {
	if chatCtx == nil {
		return defaultContextBudget()
	}
	b := resolveContextBudget(chatCtx.chat)
	if !chatCtx.turnSettings.Advanced() || chatCtx.chat == nil {
		return b
	}
	standard := *chatCtx.chat
	d := models.ContextDepthStandard
	standard.ContextDepth, standard.PersonalityContextDepth = &d, &d
	window := resolveContextBudget(&standard)
	window.Retrieval = b.Retrieval
	return window
}
