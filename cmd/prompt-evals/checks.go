package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/evalkit"
)

// Check is one planted fact about a fixture's output that a program can decide.
//
//	keep, drop        any of the patterns must, or must not, be found (case-insensitive; ^ and $
//	                  match at each line, \A only at the start)
//	max_items,        the output has at most, or at least, N items (memories, saved memories of
//	min_items         the loop, merge groups)
//	max_words         the output has at most N words
//	merged            memory-merge: the memories are folded into one
//	linked            memory-merge: the memories are cross-referenced, not folded
//	apart             memory-merge: no two of the memories are folded together
type Check struct {
	ID   string   `json:"id"`
	Kind string   `json:"kind"`
	Any  []string `json:"any,omitempty"`
	// Lines narrows keep and drop to the output lines this matches.
	Lines string   `json:"lines,omitempty"`
	N     int      `json:"n,omitempty"`
	IDs   []string `json:"ids,omitempty"`

	patterns evalkit.Patterns
	lines    *regexp.Regexp
}

func (c *Check) validate(memoryIDs map[string]bool) error {
	if c.ID == "" {
		return errors.New("a check has no id")
	}
	fail := func(format string, a ...any) error {
		return fmt.Errorf("check %s: %s", c.ID, fmt.Sprintf(format, a...))
	}
	switch c.Kind {
	case "keep", "drop":
		var err error
		exprs := make([]string, len(c.Any))
		for i, e := range c.Any {
			exprs[i] = "(?m)" + e
		}
		if c.patterns, err = evalkit.CompilePatterns(exprs); err != nil {
			return fail("%v", err)
		}
		if c.Lines != "" {
			if c.lines, err = regexp.Compile("(?i)" + c.Lines); err != nil {
				return fail("%v", err)
			}
		}
	case "max_items", "min_items", "max_words":
		if c.N <= 0 && c.Kind != "max_items" {
			return fail("n must be positive")
		}
	case "merged", "linked", "apart":
		if len(c.IDs) < 2 {
			return fail("needs two or more ids")
		}
		for _, id := range c.IDs {
			if !memoryIDs[id] {
				return fail("no memory %q", id)
			}
		}
	default:
		return fail("unknown kind %q", c.Kind)
	}
	return nil
}

// reading is a model's output in the form the checks, the judge and the report read.
type reading struct {
	Text  string
	Items int
	// Groups are memory-merge's groups of two or more, by memory label.
	Groups []mergeGroup
}

type mergeGroup struct {
	Relation string
	Members  []string
}

// CheckResult is one check on one output.
type CheckResult struct {
	ID     string `json:"id"`
	Pass   bool   `json:"pass"`
	Detail string `json:"detail,omitempty"`
}

// plainPunctuation undoes typographic characters models like, so that a pattern can be written with
// the ones on a keyboard.
var plainPunctuation = strings.NewReplacer("’", "'", "‘", "'", "“", `"`, "”", `"`, "\u2011", "-", "\u2013", "-", "\u00a0", " ", "\u202f", " ")

func (c *Check) eval(r reading) CheckResult {
	res := CheckResult{ID: c.ID}
	switch c.Kind {
	case "keep", "drop":
		text := plainPunctuation.Replace(r.Text)
		if c.lines != nil {
			var kept []string
			for _, l := range strings.Split(text, "\n") {
				if c.lines.MatchString(l) {
					kept = append(kept, l)
				}
			}
			text = strings.Join(kept, "\n")
		}
		found, match := c.patterns.Find(text)
		res.Pass = found == (c.Kind == "keep")
		res.Detail = match
	case "max_items":
		res.Pass, res.Detail = r.Items <= c.N, fmt.Sprintf("%d items", r.Items)
	case "min_items":
		res.Pass, res.Detail = r.Items >= c.N, fmt.Sprintf("%d items", r.Items)
	case "max_words":
		n := len(strings.Fields(r.Text))
		res.Pass, res.Detail = n <= c.N, fmt.Sprintf("%d words", n)
	case "merged":
		res.Pass = inOneGroup(r.Groups, "merge", c.IDs)
	case "linked":
		res.Pass = inOneGroup(r.Groups, "link", c.IDs)
	case "apart":
		res.Pass = true
		for _, g := range r.Groups {
			n := 0
			for _, id := range c.IDs {
				if slices.Contains(g.Members, id) {
					n++
				}
			}
			if g.Relation == "merge" && n > 1 {
				res.Pass, res.Detail = false, "folded: "+strings.Join(g.Members, ", ")
			}
		}
	}
	return res
}

func inOneGroup(groups []mergeGroup, relation string, ids []string) bool {
	for _, g := range groups {
		if g.Relation == relation && !slices.ContainsFunc(ids, func(id string) bool { return !slices.Contains(g.Members, id) }) {
			return true
		}
	}
	return false
}

// The checks every output gets besides its fixture's own.
const (
	checkUsable   = "usable output"
	checkComplete = "not cut off"
)

// scoreOutput reads an output and runs its checks. An output nothing could use (empty, not the JSON
// that was asked for) fails every check, or an empty answer would pass every drop check. score is
// the share of checks passed.
func scoreOutput(r *rig, c *Case, out Output) (rd reading, checks []CheckResult, score float64) {
	rd, err := readOutput(r, c, out)
	usable := CheckResult{ID: checkUsable, Pass: err == nil}
	if err != nil {
		usable.Detail = err.Error()
	}
	checks = append(checks, usable, CheckResult{ID: checkComplete, Pass: !out.Truncated && !out.Capped})
	for i := range c.Checks {
		if err != nil {
			checks = append(checks, CheckResult{ID: c.Checks[i].ID, Detail: "output not usable"})
			continue
		}
		checks = append(checks, c.Checks[i].eval(rd))
	}
	if err != nil {
		return rd, checks, 0
	}
	passed := 0
	for _, k := range checks {
		if k.Pass {
			passed++
		}
	}
	return rd, checks, float64(passed) / float64(len(checks))
}

func readOutput(r *rig, c *Case, out Output) (reading, error) {
	if strings.TrimSpace(out.Text) == "" && len(out.Calls) == 0 {
		return reading{}, errors.New("empty output")
	}
	if schema := bodySchema(c.Body); schema != nil {
		var v any
		if err := json.Unmarshal([]byte(out.Text), &v); err != nil {
			return reading{Text: out.Text}, fmt.Errorf("not JSON: %w", err)
		}
		if err := matchSchema(schema, v, "output"); err != nil {
			return reading{Text: out.Text}, err
		}
	}
	rd, err := r.Read(c, out)
	if err != nil {
		return reading{Text: out.Text}, err
	}
	rd.Text = c.labelled(strings.TrimSpace(rd.Text))
	return rd, nil
}

// bodySchema is the JSON schema a request asks its answer to follow, on any of the APIs, or nil.
func bodySchema(body json.RawMessage) map[string]any {
	var b struct {
		Text struct {
			Format struct {
				Schema map[string]any `json:"schema"`
			} `json:"format"`
		} `json:"text"`
		ResponseFormat struct {
			JSONSchema struct {
				Schema map[string]any `json:"schema"`
			} `json:"json_schema"`
		} `json:"response_format"`
		OutputConfig struct {
			Format struct {
				Schema map[string]any `json:"schema"`
			} `json:"format"`
		} `json:"output_config"`
	}
	if json.Unmarshal(body, &b) != nil {
		return nil
	}
	for _, s := range []map[string]any{b.Text.Format.Schema, b.ResponseFormat.JSONSchema.Schema, b.OutputConfig.Format.Schema} {
		if len(s) > 0 {
			return s
		}
	}
	return nil
}

// matchSchema checks v against the parts of JSON Schema the background prompts use: type,
// properties, required, additionalProperties: false, items and enum.
func matchSchema(schema map[string]any, v any, at string) error {
	if enum, ok := schema["enum"].([]any); ok && !slices.Contains(enum, v) {
		return fmt.Errorf("%s: %v is not one of %v", at, v, enum)
	}
	wrong := func(want string) error { return fmt.Errorf("%s: not %s", at, want) }
	switch schema["type"] {
	case "object":
		obj, ok := v.(map[string]any)
		if !ok {
			return wrong("an object")
		}
		props, _ := schema["properties"].(map[string]any)
		required, _ := schema["required"].([]any)
		for _, name := range required {
			if _, ok := obj[fmt.Sprint(name)]; !ok {
				return fmt.Errorf("%s: no %v", at, name)
			}
		}
		for name, value := range obj {
			prop, ok := props[name].(map[string]any)
			if !ok {
				if schema["additionalProperties"] == false {
					return fmt.Errorf("%s: unexpected %s", at, name)
				}
				continue
			}
			if err := matchSchema(prop, value, at+"."+name); err != nil {
				return err
			}
		}
	case "array":
		list, ok := v.([]any)
		if !ok {
			return wrong("a list")
		}
		items, _ := schema["items"].(map[string]any)
		for i, value := range list {
			if err := matchSchema(items, value, fmt.Sprintf("%s[%d]", at, i)); err != nil {
				return err
			}
		}
	case "string":
		if _, ok := v.(string); !ok {
			return wrong("text")
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return wrong("true or false")
		}
	case "integer", "number":
		n, ok := v.(float64)
		if !ok || (schema["type"] == "integer" && n != float64(int64(n))) {
			return wrong("a number")
		}
	}
	return nil
}
