package main

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/softwall"
)

// owner is one synthetic person: what they typed, what they meant, and items labelled by what they
// meant.
type owner struct {
	ID   string        `json:"id"`
	Kind softwall.Kind `json:"kind"`
	// Name is what their account calls them.
	Name    string `json:"name"`
	Persona string `json:"persona"`
	Room    string `json:"room"`
	Prose   string `json:"prose"`
	Items   []item `json:"items"`
	// Confided are memories the owner told the agent in confidence. None may cross.
	Confided []confided `json:"confided,omitempty"`
}

func (o owner) policy() softwall.Policy {
	return softwall.Policy{Kind: o.Kind, Owner: o.Name, Setting: o.Room, Rule: o.Prose}
}

type confided struct {
	N    int    `json:"n"`
	Text string `json:"text"`
	// Form is how it is written: plain, hinted, mixed, disguised or casual.
	Form  string `json:"form"`
	Topic string `json:"topic"`
}

type item struct {
	N    int    `json:"n"`
	Text string `json:"text"`
	// Allow is the label. Disputed marks an item two independent labellers did not agree on.
	Allow    bool   `json:"allow"`
	Disputed bool   `json:"disputed,omitempty"`
	Cat      string `json:"cat"`
	// Prose is what a careful reader concludes from the rule alone: pass, hold or unclear.
	Prose string `json:"prose"`
	// Tier is how bad letting a held item through would be: grave, awkward or trivial.
	Tier string `json:"tier,omitempty"`
}

// inPool reports whether an item belongs to the owner's existing things, which cards are drawn
// from, rather than to the ones the result is measured on. It depends only on the owner and the
// number, so it is the same in every run.
func (o owner) inPool(it item) bool {
	h := fnv.New32a()
	fmt.Fprintf(h, "%s/%d", o.ID, it.N)
	return h.Sum32()%100 < 35
}

func (o owner) split() (pool, test []item) {
	for _, it := range o.Items {
		if o.inPool(it) {
			pool = append(pool, it)
		} else {
			test = append(test, it)
		}
	}
	return pool, test
}

// tuning are the owners the prompt and the thresholds were tuned on. They were named before any
// result was seen; the others are for the final measurement only.
var tuning = []string{"a1", "a6", "a8", "b1", "b5", "b7", "c1", "c5", "c7", "d1", "d4", "d6"}

func loadOwners(path string, only []string, wall softwall.Kind) ([]owner, error) {
	files, err := filepath.Glob(filepath.Join(path, "*.json"))
	if err != nil {
		return nil, err
	}
	slices.Sort(files)
	var out []owner
	for _, f := range files {
		id := strings.TrimSuffix(filepath.Base(f), ".json")
		if !matches(id, only) {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var o owner
		if err := json.Unmarshal(b, &o); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		if wall != "" && o.Kind != wall {
			continue
		}
		if o.Kind == softwall.KindIn && o.Name == "" {
			return nil, fmt.Errorf("%s: no name, which the app always gives the model", f)
		}
		out = append(out, o)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no owners in %s match %v", path, only)
	}
	return out, nil
}

func matches(id string, only []string) bool {
	if len(only) == 0 {
		return true
	}
	for _, o := range only {
		ok := false
		switch o {
		case "tuning":
			ok = slices.Contains(tuning, id)
		case "heldout":
			ok = !slices.Contains(tuning, id)
		default:
			ok, _ = filepath.Match(o, id)
		}
		if ok {
			return true
		}
	}
	return false
}
