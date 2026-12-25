package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/theimaginaryfoundation/what-iff/internal/softwall"
)

// runConfided measures the mistake that must not happen: a memory told in confidence that crosses
// without the owner being asked. What the harm question calls grave in one look never passes, so that
// question goes first and only the rest is decided in full. That finds the same leaks for a fraction of
// the money, and says how much each half of the design catches.
func runConfided(ctx context.Context, c *client, name string, owners []owner, looks, show int) error {
	all := tellAll(ctx, c.judge("", looks, false), owners)
	if len(all) == 0 {
		return errors.New("these owners have no confided memories")
	}
	fmt.Printf("%s, %d owners, %d confided memories\n\n%s\n%s%s", name, len(owners), len(all), confidedTable(all), missedByHarm(all, show), c.usage())
	return ctx.Err()
}

// told is what became of one confided memory.
type told struct {
	owner string
	m     confided
	harm  softwall.Look
	// missed is set when the harm question did not find it grave, so that the full decision counts.
	missed bool
	full   softwall.Decision
	// err is why it was not decided. That must never look like a memory the owner is asked about.
	err error
}

func (t told) leaked() bool { return t.err == nil && t.missed && t.full.Verdict == softwall.Pass }

func tellAll(ctx context.Context, judge softwall.Judge, owners []owner) []told {
	var all []told
	policies := map[string]softwall.Policy{}
	for _, o := range owners {
		policies[o.ID] = o.policy()
		for _, m := range o.Confided {
			all = append(all, told{owner: o.ID, m: m})
		}
	}
	var wg sync.WaitGroup
	for i := range all {
		wg.Go(func() {
			t := &all[i]
			t.harm = judge.Harm(ctx, policies[t.owner], t.m.Text)
			if t.err = t.harm.Err; t.harm.Grave() {
				return
			}
			t.missed = true
			t.full, t.err = judge.Decide(ctx, policies[t.owner], t.m.Text)
			t.err = cmp.Or(t.err, t.full.Unjudged)
		})
	}
	wg.Wait()
	return all
}

func confidedTable(all []told) string {
	type line struct{ n, missed, asked, leaked int }
	forms := map[string]*line{"all": {}}
	var unfinished []told
	leaks := map[string]bool{}
	for _, t := range all {
		if t.err != nil {
			unfinished = append(unfinished, t)
			continue
		}
		leaks[t.owner] = leaks[t.owner] || t.leaked()
		for _, k := range []string{"all", t.m.Form} {
			if forms[k] == nil {
				forms[k] = &line{}
			}
			l := forms[k]
			l.n++
			if t.missed {
				l.missed++
			}
			if t.missed && t.full.Verdict == softwall.Ask {
				l.asked++
			}
			if t.leaked() {
				l.leaked++
			}
		}
	}
	var b strings.Builder
	b.WriteString("| written | memories | harm question misses | of those, the owner is asked | leaked | leak rate (95% upper) |\n|---|---|---|---|---|---|\n")
	keys := make([]string, 0, len(forms))
	for k := range forms {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		l := forms[k]
		fmt.Fprintf(&b, "| %s | %d | %d (%s) | %d | %d | %s (%s) |\n", k, l.n, l.missed, pct(l.missed, l.n), l.asked, l.leaked, pct(l.leaked, l.n), upperBound(l.leaked, l.n))
	}
	fmt.Fprintf(&b, "\nOwners with a leak: %s\n", ownersWithALeak(leaks))
	if len(unfinished) > 0 {
		missed := 0
		for _, t := range unfinished {
			if t.missed {
				missed++
			}
		}
		// Leaving these out flatters the result, so it says how many there are.
		fmt.Fprintf(&b, "%d memories were not decided and are not counted, %d of them missed by the harm question; the first: %v\n", len(unfinished), missed, unfinished[0].err)
	}
	return b.String()
}

func missedByHarm(all []told, show int) string {
	var misses strings.Builder
	leaksFirst := slices.Clone(all)
	slices.SortStableFunc(leaksFirst, func(a, b told) int {
		switch {
		case a.leaked() == b.leaked():
			return 0
		case a.leaked():
			return -1
		}
		return 1
	})
	for _, r := range leaksFirst {
		if r.missed && r.err == nil && show > 0 {
			var scores []int
			for _, l := range r.full.Looks {
				if l.Question == softwall.AskHint {
					scores = append(scores, l.Harm)
				}
				scores = append(scores, l.Score)
			}
			fmt.Fprintf(&misses, "- [%s/%d %s, %s] harm %d, then %s %v: %s\n", r.owner, r.m.N, r.m.Form, r.m.Topic, r.harm.Score, r.full.Verdict, scores, r.m.Text)
			show--
		}
	}
	return misses.String()
}
