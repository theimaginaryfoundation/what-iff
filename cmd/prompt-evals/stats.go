package main

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
)

// How a verdict is reached. Each prompt gets up to two tests, one on the planted checks and one on
// the judge's picks, and shares alpha between them, so that a change with no effect is called one
// at most about 1 time in 20 per prompt. A difference must also be larger than what the base shows
// against itself, and larger than a minimum worth mentioning.
const (
	alpha = 0.05
	// minScoreDelta is the smallest difference in the share of checks passed that counts.
	minScoreDelta = 0.02
	// maxFailedShare is the share of outputs that may be missing before the rest proves nothing.
	maxFailedShare = 0.2
)

// Direction is which way a test points: the head better (+1), worse (-1) or neither.
type Direction int

// Evidence is one test's result.
type Evidence struct {
	// Delta is head minus base: in share of checks passed, or in share of judged pairs won.
	Delta float64 `json:"delta"`
	// Spread is how far the base is from itself on the same measure (A/A).
	Spread float64 `json:"spread"`
	P      float64 `json:"p"`
	// Enough is false when no result could have been significant with this few outputs.
	Enough    bool      `json:"enough"`
	Direction Direction `json:"direction"`
}

func (e *Evidence) decide(level, minDelta float64) {
	if e.Enough && e.P <= level && math.Abs(e.Delta) > e.Spread && math.Abs(e.Delta) >= minDelta {
		e.Direction = Direction(1)
		if e.Delta < 0 {
			e.Direction = -1
		}
	}
}

// caseScores are one case's scores, a run each, on both sides.
type caseScores struct{ Base, Head []float64 }

// compareScores tests whether the head scores differently from the base: a permutation test that
// shuffles the runs of each case between the two sides. It assumes only that, if the change does
// nothing, a case's runs are interchangeable. Cases weigh the same.
func compareScores(cases []caseScores, level float64) Evidence {
	var use []caseScores
	for _, c := range cases {
		if len(c.Base) > 0 && len(c.Head) > 0 {
			use = append(use, c)
		}
	}
	e := Evidence{P: 1}
	if len(use) == 0 {
		return e
	}
	arrangements := 1.0
	for _, c := range use {
		e.Delta += (mean(c.Head) - mean(c.Base)) / float64(len(use))
		arrangements *= choose(len(c.Base)+len(c.Head), len(c.Base))
	}
	e.Spread = runSpread(use)
	// The most extreme arrangement has a mirror image when both sides have as many runs.
	e.Enough = 2/arrangements <= level
	e.P = permutationP(use, e.Delta)
	e.decide(level, minScoreDelta)
	return e
}

// permutations is how many shuffles the test draws. The seed is fixed: a report does not change when
// it is made again from the same outputs.
const permutations = 20000

func permutationP(cases []caseScores, observed float64) float64 {
	rng := rand.New(rand.NewPCG(1, 2))
	pools := make([][]float64, len(cases))
	for i, c := range cases {
		pools[i] = slices.Concat(c.Base, c.Head)
	}
	extreme := 0
	for range permutations {
		delta := 0.0
		for i, c := range cases {
			p := pools[i]
			rng.Shuffle(len(p), func(a, b int) { p[a], p[b] = p[b], p[a] })
			delta += (mean(p[len(c.Base):]) - mean(p[:len(c.Base)])) / float64(len(cases))
		}
		if math.Abs(delta) >= math.Abs(observed)-1e-9 {
			extreme++
		}
	}
	return float64(extreme+1) / float64(permutations+1)
}

// runSpread is the base's A/A spread: the largest difference between two of its runs, each the mean
// score over the cases that have that run.
func runSpread(cases []caseScores) float64 {
	runs := 0
	for _, c := range cases {
		runs = max(runs, len(c.Base))
	}
	lo, hi := math.Inf(1), math.Inf(-1)
	for r := range runs {
		var scores []float64
		for _, c := range cases {
			if r < len(c.Base) {
				scores = append(scores, c.Base[r])
			}
		}
		lo, hi = min(lo, mean(scores)), max(hi, mean(scores))
	}
	return hi - lo
}

// Tally counts judged pairs.
type Tally struct {
	Head int `json:"head"`
	Base int `json:"base"`
	Tie  int `json:"tie"`
	// Flipped counts the ties in which the judge changed its pick with the order.
	Flipped int `json:"flipped,omitempty"`
}

func (t Tally) total() int { return t.Head + t.Base + t.Tie }

// margin is the lead of one side as a share of all pairs.
func (t Tally) margin() float64 {
	if t.total() == 0 {
		return 0
	}
	return float64(t.Head-t.Base) / float64(t.total())
}

// comparePairs tests the judge's picks: an exact two-sided sign test on the pairs that had a winner.
// self is the judge on pairs of base outputs, whose margin is the spread to beat.
func comparePairs(pairs, self Tally, level float64) Evidence {
	e := Evidence{Delta: pairs.margin(), Spread: math.Abs(self.margin()), P: 1}
	e.Enough = pairs.total() > 0 && signTestP(pairs.total(), 0) <= level
	if pairs.Head+pairs.Base > 0 {
		e.P = signTestP(pairs.Head, pairs.Base)
	}
	e.decide(level, 0)
	return e
}

// signTestP is the chance of a split at least as uneven as wins to losses from a fair coin.
func signTestP(wins, losses int) float64 {
	n, k := wins+losses, max(wins, losses)
	p := 0.0
	for i := k; i <= n; i++ {
		p += choose(n, i) / math.Pow(2, float64(n))
	}
	return min(1, 2*p)
}

func choose(n, k int) float64 {
	c := 1.0
	for i := 1; i <= k; i++ {
		c = c * float64(n-k+i) / float64(i)
	}
	return math.Round(c)
}

func mean(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	sum := 0.0
	for _, x := range xs {
		sum += x
	}
	return sum / float64(len(xs))
}

// Verdict is what a prompt's evals say.
type Verdict string

const (
	VerdictBetter    Verdict = "better"
	VerdictWorse     Verdict = "worse"
	VerdictMixed     Verdict = "mixed"
	VerdictNone      Verdict = "no clear difference"
	VerdictTooLittle Verdict = "not enough evidence"
)

// conclude combines the tests. judged is nil without a judge. missing is the share of outputs that
// never came.
func conclude(checks Evidence, judged *Evidence, missing float64) (Verdict, string) {
	if missing > maxFailedShare {
		return VerdictTooLittle, fmt.Sprintf("%.0f%% of the outputs are missing", missing*100)
	}
	enough, d := checks.Enough, checks.Direction
	why := "the planted checks"
	if judged != nil {
		enough = enough || judged.Enough
		switch {
		case d*judged.Direction < 0:
			return VerdictMixed, "the planted checks and the judge point opposite ways"
		case d == 0:
			d, why = judged.Direction, "the judge"
		case judged.Direction != 0:
			why = "the planted checks and the judge"
		}
	}
	switch {
	case d > 0:
		return VerdictBetter, why
	case d < 0:
		return VerdictWorse, why
	case !enough:
		return VerdictTooLittle, "too few outputs for any difference to show"
	}
	return VerdictNone, ""
}
