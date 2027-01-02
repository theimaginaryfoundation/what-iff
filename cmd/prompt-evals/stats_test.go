package main

import (
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSignTest(t *testing.T) {
	assert.InDelta(t, 1, signTestP(3, 3), 1e-9)
	assert.InDelta(t, 2.0/64, signTestP(6, 0), 1e-9)
	assert.InDelta(t, 2.0/64, signTestP(0, 6), 1e-9)
	assert.InDelta(t, 2*(1.0+8)/256, signTestP(7, 1), 1e-9)
}

func scored(n int, base, head []float64) []caseScores {
	out := make([]caseScores, n)
	for i := range out {
		out[i] = caseScores{Base: base, Head: head}
	}
	return out
}

func TestCompareScores(t *testing.T) {
	worse := compareScores(scored(8, []float64{1, 1, 0.9}, []float64{0.5, 0.6, 0.5}), alpha)
	assert.Equal(t, Direction(-1), worse.Direction)
	assert.Less(t, worse.P, 0.01)
	better := compareScores(scored(8, []float64{0.5, 0.6, 0.5}, []float64{1, 1, 0.9}), alpha)
	assert.Equal(t, Direction(1), better.Direction)

	same := compareScores(scored(8, []float64{1, 0.8, 1}, []float64{0.8, 1, 1}), alpha)
	assert.Equal(t, Direction(0), same.Direction)
	assert.True(t, same.Enough)

	one := compareScores(scored(1, []float64{1, 1, 1}, []float64{0, 0, 0}), alpha)
	assert.False(t, one.Enough, "one case with three runs can show nothing: 1 in 10 by chance")
	assert.Equal(t, Direction(0), one.Direction)

	assert.False(t, compareScores([]caseScores{{Base: []float64{1}}}, alpha).Enough, "no head outputs")
}

// A difference that is significant but no larger than the base's own spread is not called.
func TestCompareScores_MustBeatTheSpread(t *testing.T) {
	// The base's runs move together over all cases, by more than the head differs.
	cases := scored(12, []float64{0.7, 0.95, 0.95}, []float64{0.7, 0.7, 0.7})
	e := compareScores(cases, alpha)
	assert.Less(t, e.P, alpha)
	assert.InDelta(t, 0.25, e.Spread, 1e-9)
	assert.Equal(t, Direction(0), e.Direction)
}

func TestComparePairs(t *testing.T) {
	assert.Equal(t, Direction(1), comparePairs(Tally{Head: 12, Base: 2, Tie: 10}, Tally{Tie: 8}, 0.025).Direction)
	assert.Equal(t, Direction(-1), comparePairs(Tally{Head: 2, Base: 12, Tie: 10}, Tally{Tie: 8}, 0.025).Direction)
	assert.Equal(t, Direction(0), comparePairs(Tally{Head: 8, Base: 6, Tie: 10}, Tally{Tie: 8}, 0.025).Direction)
	assert.Equal(t, Direction(0), comparePairs(Tally{Head: 12, Base: 2, Tie: 10}, Tally{Head: 5, Tie: 3}, 0.025).Direction,
		"the judge leans as far between two outputs of the same prompt")
	few := comparePairs(Tally{Head: 6}, Tally{}, 0.025)
	assert.False(t, few.Enough)
	assert.Equal(t, Direction(0), few.Direction)
	assert.False(t, comparePairs(Tally{}, Tally{}, 0.025).Enough)
}

func TestConclude(t *testing.T) {
	yes := func(d Direction) Evidence { return Evidence{Enough: true, Direction: d} }
	up, down, flat, few := yes(1), yes(-1), yes(0), Evidence{}
	for name, c := range map[string]struct {
		checks  Evidence
		judged  *Evidence
		missing float64
		want    Verdict
	}{
		"checks alone":         {down, nil, 0, VerdictWorse},
		"judge alone":          {flat, &up, 0, VerdictBetter},
		"both":                 {up, &up, 0, VerdictBetter},
		"opposite":             {up, &down, 0, VerdictMixed},
		"neither":              {flat, &flat, 0, VerdictNone},
		"too few":              {few, &few, 0, VerdictTooLittle},
		"too few for one test": {flat, &few, 0, VerdictNone},
		"outputs missing":      {down, &down, 0.5, VerdictTooLittle},
	} {
		got, _ := conclude(c.checks, c.judged, c.missing)
		assert.Equal(t, c.want, got, name)
	}
}

// With no real difference, a verdict of better or worse is at most about as rare as alpha says.
func TestFalseAlarmRate(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	alarms := 0
	const trials = 150
	for range trials {
		var cases []caseScores
		var pairs, self Tally
		for range 8 {
			pass := 0.4 + 0.6*rng.Float64() // cases differ in how hard they are
			run := func() float64 {
				hits := 0
				for range 5 {
					if rng.Float64() < pass {
						hits++
					}
				}
				return float64(hits) / 5
			}
			cases = append(cases, caseScores{Base: []float64{run(), run(), run()}, Head: []float64{run(), run(), run()}})
			for range 3 {
				pairs.add(Judgement{Winner: []Side{SideBase, SideHead, SideTie}[rng.IntN(3)]})
			}
			self.add(Judgement{Winner: []Side{SideBase, SideHead, SideTie}[rng.IntN(3)]})
		}
		e := comparePairs(pairs, self, alpha/2)
		if v, _ := conclude(compareScores(cases, alpha/2), &e, 0); v != VerdictNone && v != VerdictTooLittle {
			alarms++
		}
	}
	assert.LessOrEqual(t, float64(alarms)/trials, 0.08)
}
