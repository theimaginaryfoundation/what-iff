package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/exporter"
)

// Fixture is one eval conversation, split into eras. A checkpoint runs at the end of every era, so
// a fixture with four eras exercises four rolling summaries.
type Fixture struct {
	Name              string  `json:"name"`
	Description       string  `json:"description"`
	PersonalityPrompt string  `json:"personality_prompt,omitempty"`
	Scratchpad        string  `json:"scratchpad,omitempty"`
	Eras              []Era   `json:"eras"`
	Checks            []Check `json:"checks,omitempty"`
}

// Era is the conversation between two checkpoints.
type Era struct {
	Label string `json:"label,omitempty"`
	Turns []Turn `json:"turns"`
}

// Turn is one message. Role is user, assistant or tool (a carried-forward tool result).
type Turn struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

// Check is a deterministic test on a summary: a planted fact that must survive ("keep") or must be
// gone ("drop"). Any pattern matching (case-insensitive regexp) counts as present.
type Check struct {
	ID        string   `json:"id"`
	Dimension string   `json:"dimension"`
	Kind      string   `json:"kind"`
	Any       []string `json:"any"`
	// At lists the checkpoints (1-based) the check applies to; empty means the last one only.
	At   []int  `json:"at,omitempty"`
	Note string `json:"note,omitempty"`

	res []*regexp.Regexp
}

// Rubric dimensions. Deterministic checks are tagged with one; the qualitative read uses all.
var dimensions = []string{"retention", "working_set", "eviction", "contradiction", "voice", "length"}

func loadFixtures(dir string) ([]*Fixture, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	var out []*Fixture
	for _, p := range paths {
		f, err := loadFixture(p)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(p), err)
		}
		out = append(out, f)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no fixtures in %s", dir)
	}
	return out, nil
}

func loadFixture(path string) (*Fixture, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f Fixture
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, err
	}
	if f.Name == "" {
		f.Name = strings.TrimSuffix(filepath.Base(path), ".json")
	}
	return &f, f.validate()
}

func (f *Fixture) validate() error {
	if len(f.Eras) == 0 {
		return fmt.Errorf("no eras")
	}
	for i, e := range f.Eras {
		if len(e.Turns) == 0 {
			return fmt.Errorf("era %d has no turns", i+1)
		}
		for _, t := range e.Turns {
			switch t.Role {
			case "user", "assistant", "tool":
			default:
				return fmt.Errorf("era %d: unknown role %q", i+1, t.Role)
			}
		}
		if last := e.Turns[len(e.Turns)-1]; last.Role != "assistant" {
			return fmt.Errorf("era %d must end on an assistant turn (the reply that triggers the checkpoint)", i+1)
		}
	}
	ids := map[string]bool{}
	for i := range f.Checks {
		c := &f.Checks[i]
		if c.ID == "" || ids[c.ID] {
			return fmt.Errorf("check %d: missing or duplicate id %q", i, c.ID)
		}
		ids[c.ID] = true
		if c.Kind != "keep" && c.Kind != "drop" {
			return fmt.Errorf("check %s: kind must be keep or drop", c.ID)
		}
		if !contains(dimensions, c.Dimension) {
			return fmt.Errorf("check %s: unknown dimension %q", c.ID, c.Dimension)
		}
		if len(c.Any) == 0 {
			return fmt.Errorf("check %s: no patterns", c.ID)
		}
		for _, p := range c.Any {
			re, err := regexp.Compile("(?i)" + p)
			if err != nil {
				return fmt.Errorf("check %s: %w", c.ID, err)
			}
			c.res = append(c.res, re)
		}
		for _, at := range c.At {
			if at < 1 || at > len(f.Eras) {
				return fmt.Errorf("check %s: checkpoint %d out of range", c.ID, at)
			}
		}
	}
	return nil
}

// appliesAt reports whether c is evaluated on checkpoint n (1-based) of a fixture with total
// checkpoints.
func (c *Check) appliesAt(n, total int) bool {
	if len(c.At) == 0 {
		return n == total
	}
	return containsInt(c.At, n)
}

// present reports whether any of c's patterns match summary, and the first match.
func (c *Check) present(summary string) (bool, string) {
	for _, re := range c.res {
		if m := re.FindString(summary); m != "" {
			return true, m
		}
	}
	return false, ""
}

// --- conversations.json (a What Iff account export, or a Claude export) ---

type exportConversation struct {
	UUID         string `json:"uuid"`
	Name         string `json:"name"`
	ChatMessages []struct {
		Sender    string    `json:"sender"`
		Text      string    `json:"text"`
		CreatedAt time.Time `json:"created_at"`
	} `json:"chat_messages"`
}

// historyOptions selects which exported chats become fixtures and how they are cut into eras.
type historyOptions struct {
	MinAssistant   int    // skip chats with fewer assistant messages
	Limit          int    // at most this many chats (0 = all)
	MaxCheckpoints int    // at most this many checkpoints per chat (0 = all)
	Match          string // only chats whose name or uuid contains this (case-insensitive)
	FirstEvery     int    // first checkpoint after this many assistant messages
	Every          int    // then one every this many assistant messages
	Order          string // which chats Limit keeps: first (export order), longest, recent
	SkipLongest    int    // drop the chats that are the N longest (to make a set disjoint from a longest run)
}

// loadHistory turns exported conversations into fixtures, cut at the checkpoints a live chat would
// take: one after FirstEvery assistant messages, then one every Every (message.go's
// checkpointMaxAssistantMessagesSinceStart / SinceSummary). Token-triggered checkpoints are not
// simulated. Real-history fixtures carry no deterministic checks; they are read qualitatively.
//
// path is a conversations.json or an export zip holding one; a zip is read in place and both are
// decoded one conversation at a time, so a whole account's history is never extracted or held.
func loadHistory(path string, o historyOptions) ([]*Fixture, error) {
	switch o.Order {
	case "first", "longest", "recent":
	default:
		return nil, fmt.Errorf("history order %q: want first, longest or recent", o.Order)
	}
	if o.FirstEvery <= 0 || o.Every <= 0 {
		return nil, fmt.Errorf("checkpoint cadence must be positive (first-every %d, every %d)", o.FirstEvery, o.Every)
	}
	r, closeFn, err := openConversations(path)
	if err != nil {
		return nil, err
	}
	defer closeFn()
	dec := json.NewDecoder(r)
	if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
		return nil, fmt.Errorf("%s: want a JSON array of conversations", path)
	}
	match := strings.ToLower(strings.TrimSpace(o.Match))
	type candidate struct {
		f          *Fixture
		assistants int
		last       time.Time
	}
	var cands []candidate
	for dec.More() {
		var c exportConversation
		if err := dec.Decode(&c); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if match != "" && !strings.Contains(strings.ToLower(c.Name), match) && !strings.Contains(strings.ToLower(c.UUID), match) {
			continue
		}
		var turns []Turn
		assistants := 0
		var last time.Time
		for _, m := range c.ChatMessages {
			if m.CreatedAt.After(last) {
				last = m.CreatedAt
			}
			text := strings.TrimSpace(m.Text)
			if text == "" {
				continue
			}
			switch m.Sender {
			case "human":
				turns = append(turns, Turn{Role: "user", Text: text})
			case "assistant":
				turns = append(turns, Turn{Role: "assistant", Text: text})
				assistants++
			}
		}
		if assistants < o.MinAssistant {
			continue
		}
		eras := cutEras(turns, o.FirstEvery, o.Every)
		if o.MaxCheckpoints > 0 && len(eras) > o.MaxCheckpoints {
			eras = eras[:o.MaxCheckpoints]
		}
		if len(eras) == 0 {
			continue
		}
		name := c.Name
		if name == "" {
			name = c.UUID
		}
		cands = append(cands, candidate{&Fixture{Name: name, Description: "real history " + c.UUID, Eras: eras}, assistants, last})
		if o.Order == "first" && o.Limit > 0 && len(cands) >= o.Limit {
			break
		}
	}
	if o.SkipLongest > 0 {
		byLen := append([]candidate(nil), cands...)
		sort.SliceStable(byLen, func(i, j int) bool { return byLen[i].assistants > byLen[j].assistants })
		skip := map[*Fixture]bool{}
		for i := 0; i < o.SkipLongest && i < len(byLen); i++ {
			skip[byLen[i].f] = true
		}
		kept := cands[:0]
		for _, c := range cands {
			if !skip[c.f] {
				kept = append(kept, c)
			}
		}
		cands = kept
	}
	switch o.Order {
	case "longest":
		sort.SliceStable(cands, func(i, j int) bool { return cands[i].assistants > cands[j].assistants })
	case "recent":
		sort.SliceStable(cands, func(i, j int) bool { return cands[i].last.After(cands[j].last) })
	}
	if o.Limit > 0 && len(cands) > o.Limit {
		cands = cands[:o.Limit]
	}
	var out []*Fixture
	for _, c := range cands {
		out = append(out, c.f)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no conversations in %s matched", path)
	}
	return out, nil
}

// openConversations opens conversations.json directly, or the entry of that name inside a zip.
func openConversations(path string) (io.Reader, func(), error) {
	if !strings.EqualFold(filepath.Ext(path), ".zip") {
		f, err := os.Open(path)
		if err != nil {
			return nil, nil, err
		}
		return f, func() { f.Close() }, nil
	}
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, nil, err
	}
	for _, e := range zr.File {
		if strings.EqualFold(pathpkg.Base(e.Name), exporter.ConversationsFile) {
			rc, err := e.Open()
			if err != nil {
				zr.Close()
				return nil, nil, err
			}
			return rc, func() { rc.Close(); zr.Close() }, nil
		}
	}
	zr.Close()
	return nil, nil, fmt.Errorf("%s: no %s inside", path, exporter.ConversationsFile)
}

// cutEras splits turns at the checkpoint cadence. Trailing turns after the last checkpoint are
// dropped: no checkpoint would have summarised them yet.
func cutEras(turns []Turn, firstEvery, every int) []Era {
	var eras []Era
	var cur []Turn
	assistants, next := 0, firstEvery
	for _, t := range turns {
		cur = append(cur, t)
		if t.Role != "assistant" {
			continue
		}
		assistants++
		if assistants == next {
			eras = append(eras, Era{Turns: cur})
			cur = nil
			next += every
		}
	}
	return eras
}

// --- what one checkpoint sees ---

const (
	// The live context builder's defaults (message_context_builder.go).
	carryOverMaxTurns   = agent.SummaryEvalCarryOverMaxTurns
	carryOverMaxChars   = agent.SummaryEvalCarryOverMaxTokens * 4 // ~4 chars/token
	historyPageMessages = agent.SummaryEvalHistoryPageSize
)

// checkpointInput is the chat state at the end of era i: the history since the previous
// checkpoint (capped to the history page) and the carry-over turns from before it.
func checkpointInput(f *Fixture, i int, instructions, existing string) agent.SummaryEvalInput {
	history := toEvalTurns(f.Eras[i].Turns)
	if len(history) > historyPageMessages {
		history = history[len(history)-historyPageMessages:]
	}
	var carry []agent.SummaryEvalTurn
	if i > 0 {
		carry = carryOver(f.Eras[i-1].Turns)
	}
	return agent.SummaryEvalInput{
		Instructions:      instructions,
		PersonalityPrompt: f.PersonalityPrompt,
		ExistingSummary:   existing,
		Scratchpad:        f.Scratchpad,
		CarryOver:         carry,
		History:           history,
	}
}

// carryOver picks the last user/assistant pairs of the previous era, newest first until the turn
// or size budget runs out, returned oldest first (the shape SelectCarryOverTurns produces).
func carryOver(all []Turn) []agent.SummaryEvalTurn {
	// Tool results are not chat messages, so they never sit between a pair.
	var prev []Turn
	for _, t := range all {
		if t.Role != "tool" {
			prev = append(prev, t)
		}
	}
	var pairs [][2]Turn
	for i := len(prev) - 1; i > 0 && len(pairs) < carryOverMaxTurns; i-- {
		if prev[i].Role == "assistant" && prev[i-1].Role == "user" {
			pairs = append(pairs, [2]Turn{prev[i-1], prev[i]})
			i--
		}
	}
	var out []agent.SummaryEvalTurn
	size := 0
	for _, p := range pairs {
		n := len(p[0].Text) + len(p[1].Text)
		if size+n > carryOverMaxChars {
			break
		}
		size += n
		out = append([]agent.SummaryEvalTurn{{Role: "user", Text: p[0].Text}, {Role: "assistant", Text: p[1].Text}}, out...)
	}
	return out
}

func toEvalTurns(ts []Turn) []agent.SummaryEvalTurn {
	out := make([]agent.SummaryEvalTurn, len(ts))
	for i, t := range ts {
		out[i] = agent.SummaryEvalTurn{Role: t.Role, Text: t.Text}
	}
	return out
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func containsInt(xs []int, n int) bool {
	for _, x := range xs {
		if x == n {
			return true
		}
	}
	return false
}
