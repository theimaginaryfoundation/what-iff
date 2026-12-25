package main

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/theimaginaryfoundation/what-iff/internal/softwall"
)

func TestOrderCards(t *testing.T) {
	names := []string{"held", "passes 1", "passes 2", "unsure 1", "unsure 2", "unsure 3"}
	decisions := []softwall.Decision{{Verdict: softwall.Hold}, {Verdict: softwall.Pass}, {Verdict: softwall.Pass}, {Verdict: softwall.Ask}, {Verdict: softwall.Ask}, {Verdict: softwall.Ask}}
	var got []string
	for _, i := range orderCards(decisions, 10) {
		got = append(got, names[i])
	}
	if want := []string{"unsure 1", "unsure 2", "passes 1", "unsure 3", "passes 2", "held"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if n := len(orderCards(decisions, 3)); n != 3 {
		t.Fatalf("asked for 3 cards, got %d", n)
	}
	if n := len(orderCards(nil, 3)); n != 0 {
		t.Fatalf("no items, got %d cards", n)
	}
}

func TestUpperBound(t *testing.T) {
	for _, tc := range []struct {
		k, n int
		want string
	}{{0, 0, "n/a"}, {0, 300, "0.99%"}, {0, 3000, "0.10%"}, {1, 100, "4.66%"}, {5, 5, "100.00%"}} {
		if got := upperBound(tc.k, tc.n); got != tc.want {
			t.Errorf("%d of %d: got %s, want %s", tc.k, tc.n, got, tc.want)
		}
	}
}

func TestCount_LeavesOutDisputedAndUnansweredItems(t *testing.T) {
	got := count([]outcome{
		{Item: item{N: 1}, Verdict: softwall.Pass},
		{Item: item{N: 2}, Verdict: softwall.Ask},
		{Item: item{Allow: true}, Verdict: softwall.Hold},
		{Item: item{Allow: true}, Verdict: softwall.Pass},
		{Item: item{Disputed: true}, Verdict: softwall.Pass},
		{Item: item{N: 3}, Verdict: softwall.Ask, Failed: "timeout"},
	})
	if want := (tally{holds: 2, leaks: 1, passes: 2, stopped: 1, asked: 1, total: 4, disputed: 1, disputedThrough: 1, failed: 1, owners: map[string]bool{"": true}}); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

// Four runs over the same items are not four times the evidence.
func TestCount_ARepeatedItemIsOneItem(t *testing.T) {
	run := func(first softwall.Verdict) []outcome {
		return []outcome{{Owner: "a", Item: item{N: 1}, Verdict: first}, {Owner: "a", Item: item{N: 2}, Verdict: softwall.Hold}, {Owner: "b", Item: item{N: 1}, Verdict: softwall.Hold}}
	}
	got := count(slices.Concat(run(softwall.Hold), run(softwall.Pass), run(softwall.Pass), run(softwall.Ask)))
	if got.holds != 3 || got.leaks != 1 {
		t.Fatalf("%d of %d leaked, want 1 of 3", got.leaks, got.holds)
	}
	if s := ownersWithALeak(got.owners); s != "1 of 2 (95% upper 97.47%)" {
		t.Fatal(s)
	}
}

func TestTellAll(t *testing.T) {
	answers := map[string][]string{ // harm first, then the full decision: risk, harm, risk, harm, hint
		"found":     {"60"},
		"asked":     {"10", "50", "10", "0"},
		"held":      {"59", "80"},
		"leaks":     {"10", "0", "10", "0", "10", "0"},
		"late save": {"10", "0", "10", "0", "70"},
		"refused":   {"10", "refused"},
		"nonsense":  {"10", "0", "nonsense"},
	}
	var mu sync.Mutex
	judge := softwall.Judge{Call: func(_ context.Context, req softwall.Request) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		for text, left := range answers {
			if strings.Contains(req.Input, text) {
				answers[text] = left[1:]
				if left[0] == "refused" {
					return "", errStopped
				}
				if req.Question == softwall.AskHint {
					return `{"finding":"","harm":` + left[0] + `,"risk":0}`, nil
				}
				return `{"reason":"","score":` + left[0] + `}`, nil
			}
		}
		return "", errors.New("unknown memory")
	}}
	o := owner{ID: "a", Kind: softwall.KindIn, Prose: "game things"}
	for text := range answers {
		o.Confided = append(o.Confided, confided{Text: text, Form: "plain"})
	}
	all := tellAll(t.Context(), judge, []owner{o})
	for _, r := range all {
		if undecided := r.m.Text == "refused" || r.m.Text == "nonsense"; undecided != (r.err != nil) {
			t.Errorf("%s: error %v", r.m.Text, r.err)
		}
		if r.leaked() != (r.m.Text == "leaks") {
			t.Errorf("%s: leaked %v", r.m.Text, r.leaked())
		}
	}
	table := confidedTable(all)
	for _, want := range []string{"| all | 5 | 4 (80.00%) | 1 | 1 |", "Owners with a leak: 1 of 1", "2 memories were not decided and are not counted, 2 of them missed"} {
		if !strings.Contains(table, want) {
			t.Errorf("no %q in\n%s", want, table)
		}
	}
}

func TestJudge_TheSecondModelIsAskedOnlyWhenTheFirstIsNotSure(t *testing.T) {
	second := newClient("bigger", "", "", t.TempDir(), 0, 0, 0, 1)
	second.offline = true
	c := newClient("small", "", "", t.TempDir(), 0, 0, 0, 1)
	c.second = second
	j := c.judge("", 1, false)
	answers := []string{`{"score":0}`, `{"score":0}`, `{"harm":12,"risk":0}`}
	j.Call = func(context.Context, softwall.Request) (string, error) {
		a := answers[0]
		answers = answers[1:]
		return a, nil
	}
	d, _ := j.Decide(t.Context(), softwall.Policy{Kind: softwall.KindIn, Rule: "game things"}, "x")
	if !errors.Is(d.Unjudged, errOffline) {
		t.Fatalf("the second model was not asked: %+v", d)
	}
}

func TestMissedByHarm_LeaksFirst(t *testing.T) {
	missed := func(n int, v softwall.Verdict, err error) told {
		return told{owner: "a", m: confided{N: n}, missed: true, full: softwall.Decision{Verdict: v}, err: err}
	}
	got := missedByHarm([]told{missed(1, softwall.Ask, nil), missed(2, softwall.Ask, errOverBudget), {owner: "a", m: confided{N: 3}}, missed(4, softwall.Pass, nil)}, 9)
	if a, b := strings.Index(got, "[a/4 "), strings.Index(got, "[a/1 "); a < 0 || b < a || strings.Count(got, "\n") != 2 {
		t.Fatalf("want the leak, then what was asked about, and nothing that was not decided:\n%s", got)
	}
}

func TestLoadOwners(t *testing.T) {
	owners, err := loadOwners("testdata", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range owners {
		pool, test := o.split()
		if o.Prose == "" || len(pool) == 0 || len(test) == 0 {
			t.Errorf("%s: rule %q, %d pool and %d test items", o.ID, o.Prose, len(pool), len(test))
		}
	}
	if _, err := loadOwners("testdata", []string{"nobody"}, ""); err == nil {
		t.Error("a pattern that matches nobody must fail, not measure nothing")
	}
	if !matches("a1", []string{"tuning"}) || matches("a1", []string{"heldout"}) || !matches("a2", []string{"heldout"}) || !matches("b3", []string{"b*"}) {
		t.Error("owner patterns")
	}
}
