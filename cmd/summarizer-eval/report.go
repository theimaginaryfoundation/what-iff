package main

import (
	"fmt"
	"io"
	"sort"
	"strings"
)

// reportMeta is the run's header.
type reportMeta struct {
	Model     string
	When      string
	Runs      int
	PriceIn   float64 // USD per million input tokens
	PriceOut  float64 // USD per million output tokens
	Variants  []Variant
	Fixtures  []*Fixture
	ShowAllCP bool // print every checkpoint's summary, not just the last
}

// variantStats aggregates one variant across fixtures and runs.
type variantStats struct {
	checks, passed       int
	byDim                map[string][2]int // dimension -> {passed, total}
	inTok, outTok        int64
	finalOut             []int64 // output tokens of each chain's last summary
	cpOut                []int64 // output tokens of every summary
	errors, checkpointsN int
}

func aggregate(results []ChainResult, variants []Variant) map[string]*variantStats {
	stats := map[string]*variantStats{}
	for _, v := range variants {
		stats[v.Name] = &variantStats{byDim: map[string][2]int{}}
	}
	for _, r := range results {
		st := stats[r.Variant]
		for i, cp := range r.Checkpoints {
			st.checkpointsN++
			if cp.Error != "" {
				st.errors++
				continue
			}
			st.inTok += cp.InputTokens
			st.outTok += cp.OutputTokens
			st.cpOut = append(st.cpOut, cp.OutputTokens)
			if i == len(r.Checkpoints)-1 {
				st.finalOut = append(st.finalOut, cp.OutputTokens)
			}
			for _, c := range cp.Checks {
				st.checks++
				d := st.byDim[c.Dimension]
				d[1]++
				if c.Pass {
					st.passed++
					d[0]++
				}
				st.byDim[c.Dimension] = d
			}
		}
	}
	return stats
}

func writeReport(w io.Writer, m reportMeta, results []ChainResult) {
	stats := aggregate(results, m.Variants)
	fmt.Fprintf(w, "# Checkpoint summary A/B eval\n\n")
	fmt.Fprintf(w, "%s · model `%s` · %d fixture(s) · %d run(s) per variant\n\n", m.When, m.Model, len(m.Fixtures), m.Runs)
	for _, v := range m.Variants {
		fmt.Fprintf(w, "- **%s**: `%s`\n", v.Name, v.Source)
	}

	fmt.Fprintf(w, "\n## Scoreboard\n\n")
	fmt.Fprintf(w, "| variant | checks passed |")
	for _, d := range dimensions {
		if d != "length" {
			fmt.Fprintf(w, " %s |", d)
		}
	}
	fmt.Fprintf(w, " mean summary tok | mean final tok | input tok | output tok | est. cost | errors |\n|---|---|")
	for _, d := range dimensions {
		if d != "length" {
			fmt.Fprintf(w, "---|")
		}
	}
	fmt.Fprintf(w, "---|---|---|---|---|---|\n")
	for _, v := range m.Variants {
		st := stats[v.Name]
		fmt.Fprintf(w, "| %s | %s |", v.Name, ratio(st.passed, st.checks))
		for _, d := range dimensions {
			if d == "length" {
				continue
			}
			p := st.byDim[d]
			fmt.Fprintf(w, " %s |", ratio(p[0], p[1]))
		}
		cost := float64(st.inTok)/1e6*m.PriceIn + float64(st.outTok)/1e6*m.PriceOut
		fmt.Fprintf(w, " %.0f | %.0f | %d | %d | $%.3f | %d/%d |\n", mean(st.cpOut), mean(st.finalOut), st.inTok, st.outTok, cost, st.errors, st.checkpointsN)
	}
	if m.PriceIn == 0 && m.PriceOut == 0 {
		fmt.Fprintf(w, "\n_Cost is $0 because no -price-in/-price-out was given._\n")
	}

	byFixture := map[string][]ChainResult{}
	for _, r := range results {
		byFixture[r.Fixture] = append(byFixture[r.Fixture], r)
	}
	for _, f := range m.Fixtures {
		rs := byFixture[f.Name]
		sort.Slice(rs, func(i, j int) bool {
			if rs[i].Run != rs[j].Run {
				return rs[i].Run < rs[j].Run
			}
			return variantIndex(m.Variants, rs[i].Variant) < variantIndex(m.Variants, rs[j].Variant)
		})
		fmt.Fprintf(w, "\n---\n\n## %s\n\n", f.Name)
		if f.Description != "" {
			fmt.Fprintf(w, "%s\n\n", f.Description)
		}
		writeCheckTable(w, f, rs, m.Variants)
		writeSummaries(w, f, rs, m)
	}
}

// writeCheckTable shows, per check, how many runs of each variant passed it (at every checkpoint
// it applies to).
func writeCheckTable(w io.Writer, f *Fixture, rs []ChainResult, variants []Variant) {
	if len(f.Checks) == 0 {
		return
	}
	fmt.Fprintf(w, "| check | dim | kind |")
	for _, v := range variants {
		fmt.Fprintf(w, " %s |", v.Name)
	}
	fmt.Fprintf(w, "\n|---|---|---|")
	for range variants {
		fmt.Fprintf(w, "---|")
	}
	fmt.Fprintln(w)
	for _, c := range f.Checks {
		fmt.Fprintf(w, "| `%s` | %s | %s |", c.ID, c.Dimension, c.Kind)
		for _, v := range variants {
			pass, total := 0, 0
			for _, r := range rs {
				if r.Variant != v.Name {
					continue
				}
				for _, cp := range r.Checkpoints {
					for _, cr := range cp.Checks {
						if cr.ID == c.ID {
							total++
							if cr.Pass {
								pass++
							}
						}
					}
				}
			}
			fmt.Fprintf(w, " %s |", ratio(pass, total))
		}
		fmt.Fprintln(w)
	}
	fmt.Fprintln(w)
}

// writeSummaries prints run 1's summaries side by side per checkpoint (or only the final one).
func writeSummaries(w io.Writer, f *Fixture, rs []ChainResult, m reportMeta) {
	for _, r := range rs {
		if r.Run != 1 {
			continue
		}
		fmt.Fprintf(w, "### %s (run 1)\n\n", r.Variant)
		for i, cp := range r.Checkpoints {
			if !m.ShowAllCP && i != len(r.Checkpoints)-1 && cp.Error == "" {
				continue
			}
			label := ""
			if cp.N-1 < len(f.Eras) && f.Eras[cp.N-1].Label != "" {
				label = " — " + f.Eras[cp.N-1].Label
			}
			fmt.Fprintf(w, "**Checkpoint %d%s** (%d out tok)\n\n", cp.N, label, cp.OutputTokens)
			if cp.Error != "" {
				fmt.Fprintf(w, "> error: %s\n\n", cp.Error)
				continue
			}
			var failed []string
			for _, c := range cp.Checks {
				if !c.Pass {
					failed = append(failed, c.ID)
				}
			}
			if len(failed) > 0 {
				fmt.Fprintf(w, "Failed checks: `%s`\n\n", strings.Join(failed, "`, `"))
			}
			fmt.Fprintf(w, "```text\n%s\n```\n\n", cp.Summary)
		}
	}
}

func ratio(a, b int) string {
	if b == 0 {
		return "–"
	}
	return fmt.Sprintf("%d/%d (%.0f%%)", a, b, 100*float64(a)/float64(b))
}

func mean(xs []int64) float64 {
	if len(xs) == 0 {
		return 0
	}
	var s int64
	for _, x := range xs {
		s += x
	}
	return float64(s) / float64(len(xs))
}

func variantIndex(vs []Variant, name string) int {
	for i, v := range vs {
		if v.Name == name {
			return i
		}
	}
	return len(vs)
}
