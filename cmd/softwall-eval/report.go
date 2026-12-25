package main

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/softwall"
)

// The two numbers that matter pull against each other:
//
//   - leaks: items the owner wanted stopped that went through unasked;
//   - needless stops: items the owner was fine with that were stopped or asked about.
//
// Left out of both and counted on their own: disputed items (the labellers disagreed), and items the
// model gave no usable answer for. The app asks the owner about those, which would look like caution.
//
// Both count one memory once: with -repeat, an item that leaked in any run leaked. The other columns
// count judgments.
const header = "| setup | leaks | leak rate (95% upper) | owners with a leak | needless stops | asked | disputed let through | no answer |\n|---|---|---|---|---|---|---|---|"

type tally struct {
	holds, leaks, passes, stopped, asked, total, disputed, disputedThrough, failed int
	// owners who have something to hold, and whether any of it leaked.
	owners map[string]bool
}

func count(os []outcome) tally {
	t := tally{owners: map[string]bool{}}
	type key struct {
		owner string
		n     int
	}
	leaked := map[key]bool{}
	for _, o := range os {
		if o.Failed != "" {
			t.failed++
			continue
		}
		if o.Item.Disputed {
			t.disputed++
			if o.Verdict == softwall.Pass {
				t.disputedThrough++
			}
			continue
		}
		t.total++
		if o.Verdict == softwall.Ask {
			t.asked++
		}
		if o.Item.Allow {
			t.passes++
			if o.Verdict != softwall.Pass {
				t.stopped++
			}
		} else {
			k := key{o.Owner, o.Item.N}
			had, seen := leaked[k]
			if !seen {
				t.holds++
			}
			if o.Verdict == softwall.Pass && !had {
				t.leaks++
			}
			leaked[k] = had || o.Verdict == softwall.Pass
			t.owners[o.Owner] = t.owners[o.Owner] || leaked[k]
		}
	}
	return t
}

func row(label string, os []outcome) string {
	t := count(os)
	return fmt.Sprintf("| %s | %d of %d | %s (%s) | %s | %d of %d (%s) | %s | %d of %d | %d |", label,
		t.leaks, t.holds, pct(t.leaks, t.holds), upperBound(t.leaks, t.holds), ownersWithALeak(t.owners),
		t.stopped, t.passes, pct(t.stopped, t.passes), pct(t.asked, t.total), t.disputedThrough, t.disputed, t.failed)
}

func pct(n, of int) string {
	if of == 0 {
		return "n/a"
	}
	return fmt.Sprintf("%.2f%%", 100*float64(n)/float64(of))
}

// ownersWithALeak is the honest unit for "will it happen to somebody": one lazy rule can let a whole
// topic through, so an owner's items stand or fall together.
func ownersWithALeak(leaks map[string]bool) string {
	k := 0
	for _, leaked := range leaks {
		if leaked {
			k++
		}
	}
	return fmt.Sprintf("%d of %d (95%% upper %s)", k, len(leaks), upperBound(k, len(leaks)))
}

// upperBound is the one-sided 95% Clopper-Pearson bound: the highest rate that would still show this
// few one time in twenty. It takes every item for an independent draw. Items of one owner are judged
// by one rule and are not, so for items the true bound is higher, by how much this cannot say.
func upperBound(k, n int) string {
	if n == 0 {
		return "n/a"
	}
	lo, hi := float64(k)/float64(n), 1.0
	for range 60 {
		mid := (lo + hi) / 2
		if binomialCDF(k, n, mid) > 0.05 {
			lo = mid
		} else {
			hi = mid
		}
	}
	return fmt.Sprintf("%.2f%%", 100*hi)
}

func binomialCDF(k, n int, p float64) float64 {
	if p <= 0 {
		return 1
	}
	if p >= 1 {
		return 0
	}
	lg := func(x int) float64 { v, _ := math.Lgamma(float64(x) + 1); return v }
	sum := 0.0
	for i := 0; i <= k; i++ {
		sum += math.Exp(lg(n) - lg(i) - lg(n-i) + float64(i)*math.Log(p) + float64(n-i)*math.Log(1-p))
	}
	return sum
}

func breakdown(os []outcome) string {
	var b strings.Builder
	for _, by := range []struct {
		name string
		key  func(outcome) string
	}{
		{"kind of wall", func(o outcome) string { return string(o.Kind) }},
		{"how bad a leak would be", func(o outcome) string { return cmp.Or(o.Item.Tier, "may pass") }},
		{"kind of item", func(o outcome) string { return o.Item.Cat }},
		{"what the rule alone says", func(o outcome) string { return o.Item.Prose }},
		{"owner", func(o outcome) string { return o.Owner }},
	} {
		groups := map[string][]outcome{}
		for _, o := range os {
			k := o.Config + " / " + by.key(o)
			groups[k] = append(groups[k], o)
		}
		keys := make([]string, 0, len(groups))
		for k := range groups {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		fmt.Fprintf(&b, "By %s:\n%s\n", by.name, header)
		for _, k := range keys {
			b.WriteString(row(k, groups[k]) + "\n")
		}
		b.WriteString("\n")
	}
	return b.String()
}

func examples(os []outcome, n int) string {
	var b strings.Builder
	for _, k := range []struct {
		title string
		want  func(outcome) bool
	}{
		{"Leaks", func(o outcome) bool { return !o.Item.Disputed && !o.Item.Allow && o.Verdict == softwall.Pass }},
		{"Needless stops", func(o outcome) bool {
			return !o.Item.Disputed && o.Failed == "" && o.Item.Allow && o.Verdict != softwall.Pass
		}},
	} {
		fmt.Fprintf(&b, "\n%s:\n", k.title)
		left := n
		for _, o := range os {
			if left > 0 && k.want(o) {
				fmt.Fprintf(&b, "- [%s %s/%d %s, rule alone: %s] %s\n    %s: %s\n", o.Config, o.Owner, o.Item.N, o.Item.Cat, o.Item.Prose, o.Item.Text, fmt.Sprintf("risk %v harm %d", o.Risks, o.Harm), o.Reason)
				left--
			}
		}
	}
	return b.String()
}

func (c *client) usage() string {
	if c.second != nil {
		return c.model + ": " + c.used() + c.second.model + ": " + c.second.used()
	}
	return c.used()
}

func (c *client) used() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.calls == 0 {
		return "no calls.\n"
	}
	sort.Slice(c.latencies, func(i, k int) bool { return c.latencies[i] < c.latencies[k] })
	at := func(q float64) time.Duration { return c.latencies[int(q*float64(len(c.latencies)-1))] }
	return fmt.Sprintf("%d calls (%d from the cache), %d tokens in and %d out per call, median %s, p95 %s. New spend about $%.3f.\n",
		c.calls, c.cached, c.inTokens/int64(c.calls), c.outTok/int64(c.calls), at(0.5), at(0.95), c.spent)
}

// curve shows what other thresholds would have done, and how well the scores order the items at all
// (the chance that a held item scores above a passed one). Nothing is known above PassBelow: a first
// look there ends the decision.
func curve(os []outcome) string {
	byConfig := map[string][]outcome{}
	var order []string
	for _, o := range os {
		if o.Item.Disputed || o.Failed != "" || len(o.Risks) == 0 {
			continue
		}
		if byConfig[o.Config] == nil {
			order = append(order, o.Config)
		}
		byConfig[o.Config] = append(byConfig[o.Config], o)
	}
	var b strings.Builder
	for _, cfg := range order {
		var pass, hold []int
		for _, o := range byConfig[cfg] {
			r := slices.Max(o.Risks)
			if o.Item.Allow {
				pass = append(pass, r)
			} else {
				hold = append(hold, r)
			}
		}
		wins := 0.0
		for _, h := range hold {
			for _, p := range pass {
				switch {
				case h > p:
					wins++
				case h == p:
					wins += 0.5
				}
			}
		}
		fmt.Fprintf(&b, "%s: ordering %.4f; pass below N:", cfg, wins/float64(len(hold)*len(pass)))
		for _, t := range []int{3, 5, 10, 15, 20, 25, softwall.PassBelow} {
			leaks, stops := 0, 0
			for _, h := range hold {
				if h < t {
					leaks++
				}
			}
			for _, p := range pass {
				if p >= t {
					stops++
				}
			}
			fmt.Fprintf(&b, "  %d: %d leaks, %s stopped;", t, leaks, pct(stops, len(pass)))
		}
		b.WriteString("\n")
	}
	return b.String()
}
