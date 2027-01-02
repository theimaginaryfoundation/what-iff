package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/discordrelay"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Fixture is one made-up situation a background prompt is tried on. Each rig reads the fields its
// prompt needs (see README.md); fixtures/<rig>.json is a list of them.
type Fixture struct {
	Name string `json:"name"`
	// Description says what is hard about the case. The report shows it.
	Description string `json:"description"`
	// Now is when the call is made (UTC, timeLayout), which dates the memories' ages.
	Now string `json:"now,omitempty"`

	// The conversation a checkpoint call works from.
	Personality string `json:"personality,omitempty"`
	Summary     string `json:"summary,omitempty"`
	Scratchpad  string `json:"scratchpad,omitempty"`
	// StoredScratchpad is the saved scratchpad, when notes were added to it during the turn.
	StoredScratchpad string `json:"stored_scratchpad,omitempty"`
	// NewScratchpad is the rewrite memory extraction runs after.
	NewScratchpad string   `json:"new_scratchpad,omitempty"`
	CarryOver     []Turn   `json:"carry_over,omitempty"`
	Turns         []Turn   `json:"turns,omitempty"`
	Memories      []Memory `json:"memories,omitempty"`
	// Chained sends the call as the path that continues a stored OpenAI response does.
	Chained bool `json:"chained,omitempty"`
	// Relay is where a relay thread comes from ("Discord" or "Discord DM"), Channel its channel.
	Relay   string `json:"relay,omitempty"`
	Channel string `json:"channel,omitempty"`

	// Message is a single-message prompt's input, or the question of recall-distill.
	Message string `json:"message,omitempty"`
	// Material is what recall-distill answers from.
	Material string `json:"material,omitempty"`
	// Expressions are the portraits expression-pick chooses from.
	Expressions []Expression `json:"expressions,omitempty"`
	// Names are what the persona goes by, for listen.
	Names []string `json:"names,omitempty"`

	// Script answers the tools the extraction loop calls.
	Script []ScriptStep `json:"script,omitempty"`
	Checks []Check      `json:"checks"`
}

// Turn is one message of a fixture conversation.
type Turn struct {
	Role string `json:"role"` // user | assistant | tool
	// Speaker names who wrote a user turn of a relay thread.
	Speaker string `json:"speaker,omitempty"`
	Text    string `json:"text"`
	At      string `json:"at,omitempty"` // UTC, timeLayout
}

// Memory is a stored memory. ID is a label the checks and the report use; the model sees a UUID
// made from it.
type Memory struct {
	ID         string  `json:"id"`
	Content    string  `json:"content"`
	Scope      string  `json:"scope,omitempty"` // User (default) | Chat
	AgeDays    int     `json:"age_days,omitempty"`
	Confidence float64 `json:"confidence,omitempty"`
	// New marks a memory-merge candidate that was just extracted, so it has no stored id.
	New bool `json:"new,omitempty"`
}

type Expression struct {
	Key   string `json:"key"`
	Label string `json:"label,omitempty"`
}

// ScriptStep answers a tool call: the first step whose tool is the one called and whose Match (a
// case-insensitive regular expression; "" matches all) finds something in its arguments. Output names
// a stored memory as {{id:label}}.
type ScriptStep struct {
	Tool   string `json:"tool"`
	Match  string `json:"match,omitempty"`
	Output string `json:"output"`
}

const timeLayout = "2006-01-02 15:04"

// defaultNow is a fixture's now when it gives none. It is fixed, so a request is the same on any day.
const defaultNow = "2026-12-15 18:00"

func parseTime(s string) (time.Time, error) {
	return time.ParseInLocation(timeLayout, s, time.UTC)
}

func (f *Fixture) now() time.Time {
	s := f.Now
	if s == "" {
		s = defaultNow
	}
	t, _ := parseTime(s) // validated on load
	return t
}

// loadFixtures reads dir's <rig>.json, strictly unless lenient: a base revision reading a newer
// revision's fixtures skips the fields it does not know. A rig without a file has no fixtures.
func loadFixtures(dir string, rigs []*rig, lenient bool) (map[string][]*Fixture, error) {
	out := map[string][]*Fixture{}
	for _, r := range rigs {
		path := filepath.Join(dir, r.Name+".json")
		b, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		dec := json.NewDecoder(bytes.NewReader(b))
		if !lenient {
			dec.DisallowUnknownFields()
		}
		var list []*Fixture
		if err := dec.Decode(&list); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		seen := map[string]bool{}
		for _, f := range list {
			if err := f.validate(lenient); err != nil {
				return nil, fmt.Errorf("%s: %s: %w", path, f.Name, err)
			}
			if seen[f.Name] {
				return nil, fmt.Errorf("%s: two fixtures named %s", path, f.Name)
			}
			seen[f.Name] = true
		}
		out[r.Name] = list
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no fixtures in %s", dir)
	}
	return out, nil
}

func (f *Fixture) validate(lenient bool) error {
	if strings.TrimSpace(f.Name) == "" {
		return errors.New("a fixture has no name")
	}
	if f.Now != "" {
		if _, err := parseTime(f.Now); err != nil {
			return fmt.Errorf("now: %w", err)
		}
	}
	for _, t := range append(append([]Turn(nil), f.CarryOver...), f.Turns...) {
		switch t.Role {
		case "user", "assistant", "tool":
		default:
			return fmt.Errorf("turn role %q", t.Role)
		}
		if t.At != "" {
			if _, err := parseTime(t.At); err != nil {
				return fmt.Errorf("turn time: %w", err)
			}
		}
	}
	ids := map[string]bool{}
	for _, m := range f.Memories {
		if m.ID == "" || ids[m.ID] {
			return fmt.Errorf("memory id %q is empty or used twice", m.ID)
		}
		ids[m.ID] = true
	}
	for i := range f.Checks {
		// A newer revision may have kinds of check this one does not know; only head's are scored.
		if err := f.Checks[i].validate(ids); err != nil && !lenient {
			return err
		}
	}
	return nil
}

// evalMemoryNamespace makes the UUIDs of fixture memories.
var evalMemoryNamespace = uuid.NewSHA1(uuid.NameSpaceURL, []byte("what-iff/prompt-evals/memory"))

func (m Memory) uuid() uuid.UUID { return uuid.NewSHA1(evalMemoryNamespace, []byte(m.ID)) }

func (m Memory) scope() string {
	if m.Scope == "" {
		return "User"
	}
	return m.Scope
}

func (f *Fixture) memories() []*models.Memory {
	var out []*models.Memory
	for _, m := range f.Memories {
		confidence := m.Confidence
		if confidence == 0 {
			confidence = models.DefaultMemoryConfidence
		}
		out = append(out, &models.Memory{
			ID: m.uuid(), Content: m.Content, Scope: m.scope(), Confidence: confidence,
			Status: models.MemoryStatusActive, Type: models.MemoryTypeContext,
			CreatedAt: f.now().Add(-time.Duration(m.AgeDays) * 24 * time.Hour),
		})
	}
	return out
}

func (f *Fixture) turns(in []Turn) []agent.EvalTurn {
	out := make([]agent.EvalTurn, 0, len(in))
	for _, t := range in {
		et := agent.EvalTurn{Role: t.Role, Text: t.Text}
		if t.At != "" {
			et.SentAt, _ = parseTime(t.At)
		}
		if t.Speaker != "" {
			et.Text = f.relayed(t)
		}
		out = append(out, et)
	}
	return out
}

// relayed is a relay thread's message as the relay labels it.
func (f *Fixture) relayed(t Turn) string {
	return discordrelay.PromptText(f.inbound(t), "", f.Channel)
}

func (f *Fixture) inbound(t Turn) discordrelay.InboundMessage {
	return discordrelay.InboundMessage{AuthorName: t.Speaker, Content: t.Text, DirectMessage: f.Relay == models.RelayPlatformDiscordDM}
}

func (f *Fixture) conversation() agent.EvalConversation {
	return agent.EvalConversation{
		PersonalityPrompt: f.Personality,
		ExistingSummary:   f.Summary,
		Scratchpad:        f.Scratchpad,
		CarryOver:         f.turns(f.CarryOver),
		History:           f.turns(f.Turns),
		Memories:          f.memories(),
		Now:               f.now(),
		Chained:           f.Chained,
	}
}

func (f *Fixture) scratchpadInput() agent.ScratchpadEvalInput {
	return agent.ScratchpadEvalInput{EvalConversation: f.conversation(), Stored: f.StoredScratchpad}
}

func (f *Fixture) extractionInput() agent.ExtractionEvalInput {
	return agent.ExtractionEvalInput{ScratchpadEvalInput: f.scratchpadInput(), NewScratchpad: f.NewScratchpad, RelayPlatform: f.Relay}
}
