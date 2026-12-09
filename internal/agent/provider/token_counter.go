package provider

import (
	"strings"
	"unicode/utf8"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/tiktoken-go/tokenizer"
)

const SHORT_THRESHOLD = 16

type TokenCounter struct {
	enc tokenizer.Codec
}

func NewTokenCounter() *TokenCounter {
	enc, err := tokenizer.Get(tokenizer.Cl100kBase)
	if err != nil {
		// Tokenization is a best-effort feature; fall back to a heuristic counter rather than
		// failing initialization and risking panics downstream.
		return &TokenCounter{enc: nil}
	}
	return &TokenCounter{enc: enc}
}
func (c *TokenCounter) CountTokens(text string) (int, error) {
	if c == nil || c.enc == nil {
		return heuristicTokenCount(text), nil
	}
	return c.enc.Count(text)
}

// heuristicTokenCount provides a conservative-ish approximation when tokenizer init is unavailable.
// Rough heuristic: ~4 chars per token for English-ish text.
func heuristicTokenCount(text string) int {
	if text == "" {
		return 0
	}
	charCount := utf8.RuneCountInString(text)
	// ceil(charCount / 4)
	return (charCount + 3) / 4
}

// SelectCarryOverTurns is SelectCarryOverTurnsCapped without a per-turn cap: the long-standing
// selector the standard context budget uses.
func (c *TokenCounter) SelectCarryOverTurns(recent []*models.ChatMessage, maxTurns, maxTokens int) [][2]*models.ChatMessage {
	return c.SelectCarryOverTurnsCapped(recent, maxTurns, maxTokens, 0)
}

// carryOverMinCappedTurnTokens is the least budget an older turn is trimmed to when it is the one
// that no longer fits (capped selection only). Below it the selection stops rather than carry a
// stub of a turn.
const carryOverMinCappedTurnTokens = 120

// carryOverTrimMarker replaces the middle of a message that was trimmed to fit its turn's cap.
const carryOverTrimMarker = "\n[… trimmed …]\n"

// SelectCarryOverTurnsCapped expects messages ordered by descending SentAt (newest first).
// It returns up to maxTurns turns ordered oldest->newest; each turn is {user, assistant}.
//
// Token behavior:
//   - Total tokens across returned turns is <= maxTokens (a trimmed turn may overshoot by the two
//     sides' minimum allotment, as it always has).
//   - maxTurnTokens <= 0 is the standard behavior: the newest turn that does not fit is cut from the
//     end ("…") to what is left, and the selection stops there.
//   - maxTurnTokens > 0 keeps one long turn from starving the rest. Newest turns come first and a
//     turn over maxTurnTokens (or over what is left) is trimmed in the middle, keeping its start and
//     its end, so the older turns still get their share of the budget. The selection stops at the
//     first turn that cannot be carried whole or usefully trimmed, so it never skips over a turn.
//
// A trimmed message is a copy of the stored one with only its text changed, so its time, id and
// flags (ExcludeFromMemory, persisted context) still apply to the replayed turn.
func (c *TokenCounter) SelectCarryOverTurnsCapped(recent []*models.ChatMessage, maxTurns, maxTokens, maxTurnTokens int) [][2]*models.ChatMessage {
	if maxTurns <= 0 || maxTokens <= 0 {
		return nil
	}

	remainingTokens := maxTokens
	var turnsNewestFirst [][2]*models.ChatMessage

	for i := 0; i < len(recent) && len(turnsNewestFirst) < maxTurns; i++ {
		aMsg := recent[i]
		if aMsg == nil || aMsg.Origin != models.MessageOriginAssistant {
			continue
		}

		// Find preceding user message (older than assistant => later in the slice).
		var uMsg *models.ChatMessage
		for j := i + 1; j < len(recent); j++ {
			if recent[j] != nil && recent[j].Origin == models.MessageOriginUser {
				uMsg = recent[j]
				i = j // advance outer loop past the user we consumed
				break
			}
		}
		if uMsg == nil {
			break
		}

		uTokens, aTokens := 0, 0
		if n, err := c.CountTokens(uMsg.Message); err == nil {
			uTokens = n
		}
		if n, err := c.CountTokens(aMsg.Message); err == nil {
			aTokens = n
		}

		turnTokens := uTokens + aTokens

		limit := remainingTokens
		if maxTurnTokens > 0 && maxTurnTokens < limit {
			limit = maxTurnTokens
		}

		// If this turn won't fit, trim it (but only if we have budget for *some* content).
		if turnTokens > limit {
			if maxTurnTokens <= 0 {
				if remainingTokens < 20 {
					break
				}
				uTrim, aTrim := c.truncateTurnToTokenBudget(uMsg.Message, aMsg.Message, uTokens, aTokens, remainingTokens)
				turnsNewestFirst = append(turnsNewestFirst, [2]*models.ChatMessage{withMessageText(uMsg, uTrim), withMessageText(aMsg, aTrim)})
				break
			}
			// The newest turn is always carried, trimmed if need be; an older one only when a
			// useful part of it fits.
			if len(turnsNewestFirst) > 0 && limit < carryOverMinCappedTurnTokens {
				break
			}
			budgetBound := limit == remainingTokens // the budget, not the per-turn cap, bound it
			uTrim, aTrim := c.trimTurnMiddle(uMsg.Message, aMsg.Message, uTokens, aTokens, limit)
			turnsNewestFirst = append(turnsNewestFirst, [2]*models.ChatMessage{withMessageText(uMsg, uTrim), withMessageText(aMsg, aTrim)})
			remainingTokens -= c.countOrZero(uTrim) + c.countOrZero(aTrim)
			if budgetBound || remainingTokens <= 0 {
				break // nothing left to spend
			}
			continue
		}

		remainingTokens -= turnTokens
		turnsNewestFirst = append(turnsNewestFirst, [2]*models.ChatMessage{uMsg, aMsg})
		if remainingTokens <= 0 {
			break
		}
	}

	// Reverse to oldest->newest for prompt order.
	for l, r := 0, len(turnsNewestFirst)-1; l < r; l, r = l+1, r-1 {
		turnsNewestFirst[l], turnsNewestFirst[r] = turnsNewestFirst[r], turnsNewestFirst[l]
	}
	return turnsNewestFirst
}

// withMessageText is a copy of msg carrying text, so a trimmed turn keeps the stored message's
// time, id and flags.
func withMessageText(msg *models.ChatMessage, text string) *models.ChatMessage {
	cp := *msg
	cp.Message = text
	return &cp
}

func (c *TokenCounter) countOrZero(text string) int {
	n, err := c.CountTokens(text)
	if err != nil {
		return 0
	}
	return n
}

// trimTurnMiddle fits a turn to budget tokens by trimming the middle of its longer side. A side
// that fits in half the budget is kept whole, and its unused share goes to the other side.
func (c *TokenCounter) trimTurnMiddle(userText, assistantText string, userTokens, assistantTokens, budget int) (string, string) {
	if budget <= 0 {
		return "", ""
	}
	half := budget / 2
	uBudget, aBudget := half, budget-half
	switch {
	case userTokens <= half:
		aBudget = budget - userTokens
	case assistantTokens <= budget-half:
		uBudget = budget - assistantTokens
	}
	return c.trimMiddleToTokenBudget(userText, uBudget), c.trimMiddleToTokenBudget(assistantText, aBudget)
}

// trimMiddleToTokenBudget keeps the start (60%) and end (40%) of text and replaces what lies
// between with carryOverTrimMarker, so the result fits budget tokens. Text that already fits is
// returned as is. The counter is the size oracle, as in truncateToTokenBudget.
func (c *TokenCounter) trimMiddleToTokenBudget(text string, budget int) string {
	text = strings.TrimSpace(text)
	if budget <= 0 || text == "" {
		return ""
	}
	if n, err := c.CountTokens(text); err == nil && n <= budget {
		return text
	}
	runes := []rune(text)
	build := func(keep int) string {
		head := keep * 6 / 10
		tail := keep - head
		return strings.TrimSpace(string(runes[:head])) + carryOverTrimMarker + strings.TrimSpace(string(runes[len(runes)-tail:]))
	}
	lo, hi, best := 0, len(runes)-1, -1
	for lo <= hi {
		mid := (lo + hi) / 2
		if n, err := c.CountTokens(build(mid)); err == nil && n <= budget {
			best = mid
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if best <= 0 {
		// The budget cannot hold the marker plus anything: fall back to a plain cut.
		return c.truncateToTokenBudget(text, budget)
	}
	return build(best)
}

func (c *TokenCounter) truncateTurnToTokenBudget(userText, assistantText string, userTokens, assistantTokens, budget int) (string, string) {
	if budget <= 0 {
		return "", ""
	}

	// Allocate budget proportionally by original token sizes, but keep a minimum for each side.
	const minSideBudget = 25
	uBudget, aBudget := budget/2, budget-budget/2
	total := userTokens + assistantTokens
	if total > 0 {
		uBudget = (budget * userTokens) / total
		aBudget = budget - uBudget
	}
	if uBudget < minSideBudget {
		uBudget = minSideBudget
	}
	if aBudget < minSideBudget {
		aBudget = minSideBudget
	}
	if uBudget+aBudget > budget {
		// Reduce assistant first.
		over := (uBudget + aBudget) - budget
		if aBudget > over {
			aBudget -= over
		} else {
			aBudget = 1
		}
	}

	return c.truncateToTokenBudget(userText, uBudget), c.truncateToTokenBudget(assistantText, aBudget)
}

func (c *TokenCounter) truncateToTokenBudget(text string, budget int) string {
	text = strings.TrimSpace(text)
	if budget <= 0 || text == "" {
		return ""
	}
	if n, err := c.CountTokens(text); err == nil && n <= budget {
		return text
	}

	// Binary search the largest prefix that fits in the budget.
	// We avoid token-level slicing by using substring prefixes and the counter as an oracle.
	const suffix = "…"
	runes := []rune(text)
	lo, hi := 0, len(runes)
	best := 0
	for lo <= hi {
		mid := (lo + hi) / 2
		candidate := strings.TrimSpace(string(runes[:mid]))
		if candidate == "" {
			lo = mid + 1
			continue
		}
		if candidate != text {
			candidate = candidate + suffix
		}
		n, err := c.CountTokens(candidate)
		if err == nil && n <= budget {
			best = mid
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if best <= 0 {
		// If we can't fit anything meaningful, fall back to a short prefix.
		if len(runes) > SHORT_THRESHOLD {
			return strings.TrimSpace(string(runes[:SHORT_THRESHOLD])) + suffix
		}
		return text
	}
	candidate := strings.TrimSpace(string(runes[:best]))
	if candidate == "" {
		return ""
	}
	if best < len(runes) {
		candidate += suffix
	}
	return candidate
}
