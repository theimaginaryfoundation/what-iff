package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Status is how a case's request compares with the base's.
type Status string

const (
	StatusUnchanged Status = "unchanged"
	StatusChanged   Status = "changed"
	// StatusNew has no request on the base to compare with.
	StatusNew Status = "no baseline"
	// StatusBroken could not be rendered on the head, though it could on the base or never was there.
	StatusBroken Status = "error"
)

// CaseDiff is one head case and its base request.
type CaseDiff struct {
	Head   *Case
	Base   *Case // nil without a baseline
	Status Status
}

// compareRequests pairs head's cases with base's by prompt and name. removed are the base's cases
// head no longer has.
func compareRequests(base, head *RequestFile) (diffs []CaseDiff, removed []string) {
	byKey := map[string]*Case{}
	for i := range base.Cases {
		byKey[base.Cases[i].key()] = &base.Cases[i]
	}
	for i := range head.Cases {
		h := &head.Cases[i]
		b := byKey[h.key()]
		delete(byKey, h.key())
		d := CaseDiff{Head: h, Base: b, Status: StatusChanged}
		switch {
		case h.Error != "":
			d.Status = StatusBroken
		case b == nil || b.Error != "":
			d.Status, d.Base = StatusNew, nil
		case b.Hash == h.Hash:
			d.Status = StatusUnchanged
		}
		diffs = append(diffs, d)
	}
	for i := range base.Cases {
		if _, left := byKey[base.Cases[i].key()]; left {
			removed = append(removed, base.Cases[i].key())
		}
	}
	return diffs, removed
}

// promptDiff is one prompt's cases.
type promptDiff struct {
	Rig   string
	Cases []CaseDiff
}

func (p promptDiff) count(s Status) int {
	n := 0
	for _, c := range p.Cases {
		if c.Status == s {
			n++
		}
	}
	return n
}

func byPrompt(diffs []CaseDiff) []promptDiff {
	var out []promptDiff
	for _, d := range diffs {
		if n := len(out); n == 0 || out[n-1].Rig != d.Head.Rig {
			out = append(out, promptDiff{Rig: d.Head.Rig})
		}
		out[len(out)-1].Cases = append(out[len(out)-1].Cases, d)
	}
	return out
}

// changedPrompts names the prompts with a changed request.
func changedPrompts(diffs []CaseDiff) []string {
	var out []string
	for _, p := range byPrompt(diffs) {
		if p.count(StatusChanged) > 0 {
			out = append(out, p.Rig)
		}
	}
	return out
}

// maxDiffLines bounds the lines of one prompt's diff in a Markdown report.
const maxDiffLines = 120

// diffMarkdown is the report of `diff`: which prompts changed, and how.
func diffMarkdown(base, head *RequestFile) string {
	var sb strings.Builder
	sb.WriteString("### Background prompts\n\n")
	if base.Missing != "" {
		fmt.Fprintf(&sb, "No baseline: %s. Nothing to compare, so no prompt is reported as changed.\n", base.Missing)
		return sb.String()
	}
	diffs, removed := compareRequests(base, head)
	changed := changedPrompts(diffs)
	if len(changed) == 0 {
		sb.WriteString("No background prompt's request changed.\n")
	} else {
		fmt.Fprintf(&sb, "**This changes %d background %s: %s.**\n\nAdd the label `run-evals` to compare the outputs with the base branch's (it calls a paid API).\n",
			len(changed), plural(len(changed), "prompt", "prompts"), "`"+strings.Join(changed, "`, `")+"`")
	}
	if base.DefaultModel != head.DefaultModel {
		fmt.Fprintf(&sb, "\nThe default background model changes from `%s` to `%s`. That is no prompt change; compare the two with `-models %s,%s`.\n",
			base.DefaultModel, head.DefaultModel, base.DefaultModel, head.DefaultModel)
	}
	if head.Note != "" || base.Note != "" {
		fmt.Fprintf(&sb, "\n%s\n", strings.TrimSpace(base.Note+" "+head.Note))
	}
	for _, p := range byPrompt(diffs) {
		if n := p.count(StatusBroken); n > 0 {
			fmt.Fprintf(&sb, "\n`%s`: %d of %d requests cannot be built any more.\n", p.Rig, n, len(p.Cases))
			for _, c := range p.Cases {
				if c.Status == StatusBroken {
					fmt.Fprintf(&sb, "- %s: %s\n", c.Head.Name, c.Head.Error)
				}
			}
		}
		if n := p.count(StatusNew); n > 0 {
			fmt.Fprintf(&sb, "\n`%s`: %d of %d fixtures have no baseline.\n", p.Rig, n, len(p.Cases))
		}
	}
	if len(removed) > 0 {
		fmt.Fprintf(&sb, "\nNo longer rendered: %s.\n", strings.Join(removed, ", "))
	}
	for _, p := range byPrompt(diffs) {
		if n := p.count(StatusChanged); n > 0 {
			for _, c := range p.Cases {
				if c.Status == StatusChanged {
					lines := diffLines(bodyLines(c.Base.Body), bodyLines(c.Head.Body), 2)
					if len(lines) > maxDiffLines {
						lines = append(lines[:maxDiffLines], fmt.Sprintf(" … %d more lines", len(lines)-maxDiffLines))
					}
					fmt.Fprintf(&sb, "\n<details><summary><code>%s</code>: %d of %d requests differ, for example %s</summary>\n\n%s\n</details>\n",
						p.Rig, n, len(p.Cases), c.Head.Name, fenced("diff", strings.Join(lines, "\n")))
					break
				}
			}
		}
	}
	return sb.String()
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// fenced puts text in a code block no text inside can close.
func fenced(lang, text string) string {
	fence := "```"
	for strings.Contains(text, fence) {
		fence += "`"
	}
	return fence + lang + "\n" + text + "\n" + fence + "\n"
}

// bodyLines is a request body as readable lines: each value under its path, texts line by line.
func bodyLines(body json.RawMessage) []string {
	var v any
	if json.Unmarshal(body, &v) != nil {
		return strings.Split(string(body), "\n")
	}
	var lines []string
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch v := v.(type) {
		case map[string]any:
			for _, k := range sortedKeys(v) {
				walk(strings.TrimPrefix(path+"."+k, "."), v[k])
			}
		case []any:
			for i, x := range v {
				walk(fmt.Sprintf("%s[%d]", path, i), x)
			}
		case string:
			if !strings.Contains(v, "\n") {
				lines = append(lines, path+": "+v)
				return
			}
			lines = append(lines, path+":")
			for _, l := range strings.Split(v, "\n") {
				lines = append(lines, "  "+l)
			}
		default:
			lines = append(lines, fmt.Sprintf("%s: %v", path, v))
		}
	}
	walk("", v)
	return lines
}

// diffLines is a line diff of a and b (a longest common subsequence), keeping context unchanged
// lines around each change.
func diffLines(a, b []string, context int) []string {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	post := 0
	for post < len(a)-pre && post < len(b)-pre && a[len(a)-1-post] == b[len(b)-1-post] {
		post++
	}
	am, bm := a[pre:len(a)-post], b[pre:len(b)-post]
	// lcs[i][j] is the length of the longest common subsequence of am[i:] and bm[j:].
	lcs := make([][]int, len(am)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(bm)+1)
	}
	for i := len(am) - 1; i >= 0; i-- {
		for j := len(bm) - 1; j >= 0; j-- {
			if am[i] == bm[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var all []string
	for _, l := range a[:pre] {
		all = append(all, " "+l)
	}
	i, j := 0, 0
	for i < len(am) || j < len(bm) {
		switch {
		case i < len(am) && j < len(bm) && am[i] == bm[j]:
			all = append(all, " "+am[i])
			i, j = i+1, j+1
		case j == len(bm) || (i < len(am) && lcs[i+1][j] >= lcs[i][j+1]):
			all = append(all, "-"+am[i])
			i++
		default:
			all = append(all, "+"+bm[j])
			j++
		}
	}
	for _, l := range a[len(a)-post:] {
		all = append(all, " "+l)
	}

	keep := make([]bool, len(all))
	for i, l := range all {
		if l[0] != ' ' {
			for k := max(0, i-context); k <= min(len(all)-1, i+context); k++ {
				keep[k] = true
			}
		}
	}
	var out []string
	for i, l := range all {
		if keep[i] {
			if i > 0 && !keep[i-1] && len(out) > 0 {
				out = append(out, "@@")
			}
			out = append(out, l)
		}
	}
	return out
}
