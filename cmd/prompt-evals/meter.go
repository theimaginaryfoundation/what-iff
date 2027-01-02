package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/theimaginaryfoundation/what-iff/internal/evalkit"
)

// Usage adds up calls.
type Usage struct {
	Calls        int     `json:"calls"`
	InputTokens  int64   `json:"input_tokens"`
	CachedTokens int64   `json:"cached_tokens,omitempty"`
	OutputTokens int64   `json:"output_tokens"`
	USD          float64 `json:"usd"`
}

func (u *Usage) add(o Usage) {
	u.Calls += o.Calls
	u.InputTokens += o.InputTokens
	u.CachedTokens += o.CachedTokens
	u.OutputTokens += o.OutputTokens
	u.USD += o.USD
}

var errCap = errors.New("stopped at the run's cost or call cap")

// meter enforces the caps while a run is under way, for when calls cost more than the estimate said.
// A call is let through only if the caps hold with it and every call in flight at their worst: all
// the output tokens they may use. A call that got no answer may have been billed all the same, so it
// goes on counting at its worst.
type meter struct {
	maxCalls int     // 0 is no cap
	maxUSD   float64 // 0 is no cap

	mu       sync.Mutex
	spent    Usage
	lost     lostCalls
	inFlight float64
	calls    int
	stopped  bool
}

// lostCalls are calls that got no answer, and the most they can have cost.
type lostCalls struct {
	Calls int     `json:"calls"`
	USD   float64 `json:"usd"`
}

func (m *meter) reserve(worst float64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if (m.maxCalls > 0 && m.calls >= m.maxCalls) || (m.maxUSD > 0 && m.spent.USD+m.lost.USD+m.inFlight+worst > m.maxUSD) {
		m.stopped = true
		return errCap
	}
	m.calls++
	m.inFlight += worst
	return nil
}

func (m *meter) settle(worst float64, u Usage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.inFlight -= worst
	m.spent.add(u)
}

// lose ends a call that got no answer.
func (m *meter) lose(worst float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.inFlight -= worst
	m.lost.Calls++
	m.lost.USD += worst
}

// charsPerToken is the usual rule of thumb for English; worstCharsPerToken leaves room for text and
// JSON that take more tokens.
const (
	charsPerToken      = 4
	worstCharsPerToken = 3
)

func estimateTokens(body json.RawMessage) int64 { return int64(len(body) / charsPerToken) }

func worstTokens(body json.RawMessage) int64 { return int64(len(body) / worstCharsPerToken) }

// worstCost is the most a request can cost: its input, and output up to its own cap. carried is the
// conversation it continues (previous_response_id), which is billed as input but is not in the body.
// A request with no output cap has no worst cost.
func worstCost(p evalkit.Price, body json.RawMessage, carried int64) (float64, error) {
	var caps struct {
		Responses int64 `json:"max_output_tokens"`
		Chat      int64 `json:"max_completion_tokens"`
		Anthropic int64 `json:"max_tokens"`
	}
	if err := json.Unmarshal(body, &caps); err != nil {
		return 0, fmt.Errorf("reading the request's output cap: %w", err)
	}
	out := max(caps.Responses, caps.Chat, caps.Anthropic)
	if out <= 0 {
		return 0, errors.New("the request has no output token cap, so the most it can cost is not known")
	}
	return p.Cost(worstTokens(body)+carried, out), nil
}
