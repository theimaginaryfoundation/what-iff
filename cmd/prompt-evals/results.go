package main

// Results is results.json, and what both reports are written from.
type Results struct {
	When string `json:"when,omitempty"`
	// Aborted says why the run did not happen or did not finish.
	Aborted      string `json:"aborted,omitempty"`
	Mock         bool   `json:"mock,omitempty"`
	BaseRevision string `json:"base_revision,omitempty"`
	HeadRevision string `json:"head_revision,omitempty"`
	// BaseName and HeadName are the sides as the report calls them: main and this PR, or two models.
	BaseName   string   `json:"base_name"`
	HeadName   string   `json:"head_name"`
	Models     []string `json:"models"`
	JudgeModel string   `json:"judge_model,omitempty"`
	Runs       int      `json:"runs"`
	// Spent is what this run paid for; Estimated is what it was expected to pay.
	Spent     Usage          `json:"spent"`
	Lost      lostCalls      `json:"lost,omitzero"`
	Estimated Usage          `json:"estimated"`
	Notes     []string       `json:"notes,omitempty"`
	Prompts   []PromptResult `json:"prompts"`
}

// PromptResult is one prompt's part of the report.
type PromptResult struct {
	Rig string `json:"prompt"`
	// Verdict is empty when no case was run.
	Verdict Verdict `json:"verdict,omitempty"`
	Why     string  `json:"why,omitempty"`
	// The number of cases by status.
	Unchanged int `json:"unchanged,omitempty"`
	New       int `json:"no_baseline,omitempty"`
	Broken    int `json:"broken,omitempty"`

	BaseScore float64      `json:"base_score,omitempty"`
	HeadScore float64      `json:"head_score,omitempty"`
	Checks    Evidence     `json:"checks"`
	Judge     *Evidence    `json:"judge,omitempty"`
	Pairs     Tally        `json:"pairs"`
	Self      Tally        `json:"self"`
	Rows      []CheckRow   `json:"rows,omitempty"`
	Spent     Usage        `json:"spent"`
	Missing   float64      `json:"missing,omitempty"`
	Cases     []CaseResult `json:"cases,omitempty"`
}

// CheckRow is one planted check, over all runs of its case.
type CheckRow struct {
	Case  string `json:"case"`
	Check string `json:"check"`
	Base  int    `json:"base"`
	Head  int    `json:"head"`
	// BaseOf and HeadOf are how many outputs were checked.
	BaseOf int `json:"base_of"`
	HeadOf int `json:"head_of"`
}

// CaseResult is one case's outputs, for the full report.
type CaseResult struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Source      string         `json:"source"`
	Base        []OutputResult `json:"base"`
	Head        []OutputResult `json:"head"`
	Judged      []Judgement    `json:"judged,omitempty"`
	Self        *Judgement     `json:"self,omitempty"`
}

// OutputResult is one output as it was read and scored.
type OutputResult struct {
	Text   string        `json:"text"`
	Checks []CheckResult `json:"checks,omitempty"`
	Score  float64       `json:"score"`
	Error  string        `json:"error,omitempty"`
	Usage  Usage         `json:"usage"`
	Cached bool          `json:"cached,omitempty"`
}

// analyse scores the outputs and reaches a verdict for each prompt.
func analyse(kept []CaseDiff, pairs []PairResult, judged bool) []PromptResult {
	ran := map[string]*PairResult{}
	for i := range pairs {
		ran[pairs[i].Plan.diff.Head.key()] = &pairs[i]
	}
	var out []PromptResult
	for _, p := range byPrompt(kept) {
		r := rigNamed(p.Rig)
		res := PromptResult{Rig: p.Rig, New: p.count(StatusNew), Broken: p.count(StatusBroken)}
		var scores []caseScores
		outputs, missing := 0, 0
		for _, d := range p.Cases {
			pr := ran[d.Head.key()]
			if pr == nil {
				if d.Status == StatusUnchanged {
					res.Unchanged++
				}
				continue
			}
			c := CaseResult{Name: d.Head.Name, Description: d.Head.Description, Source: d.Head.Source, Judged: pr.Judged, Self: pr.Self}
			var s caseScores
			c.Base, s.Base = scoreSide(r, d.Head, pr.Base)
			c.Head, s.Head = scoreSide(r, d.Head, pr.Head)
			scores = append(scores, s)
			for _, o := range append(append([]OutputResult(nil), c.Base...), c.Head...) {
				outputs++
				if o.Error != "" {
					missing++
				}
				if !o.Cached {
					res.Spent.add(o.Usage)
				}
			}
			for _, j := range pr.Judged {
				res.Pairs.add(j)
			}
			if pr.Self != nil {
				res.Self.add(*pr.Self)
			}
			res.Rows = append(res.Rows, checkRows(c)...)
			res.Cases = append(res.Cases, c)
		}
		if len(res.Cases) > 0 {
			level := alpha
			if judged {
				level = alpha / 2
			}
			res.Checks = compareScores(scores, level)
			res.BaseScore, res.HeadScore = sideMeans(scores)
			if judged {
				e := comparePairs(res.Pairs, res.Self, level)
				res.Judge = &e
			}
			res.Missing = float64(missing) / float64(outputs)
			res.Verdict, res.Why = conclude(res.Checks, res.Judge, res.Missing)
		}
		out = append(out, res)
	}
	return out
}

// scoreSide reads and scores one side's outputs. scores leaves out the ones that never came.
func scoreSide(r *rig, c *Case, outs []Output) (results []OutputResult, scores []float64) {
	for _, o := range outs {
		res := OutputResult{Error: o.Error, Usage: o.Usage, Cached: o.Cached}
		if o.Error == "" {
			var rd reading
			rd, res.Checks, res.Score = scoreOutput(r, c, o)
			res.Text = rd.Text
			scores = append(scores, res.Score)
		}
		results = append(results, res)
	}
	return results, scores
}

func sideMeans(cases []caseScores) (base, head float64) {
	var b, h []float64
	for _, c := range cases {
		if len(c.Base) > 0 && len(c.Head) > 0 {
			b, h = append(b, mean(c.Base)), append(h, mean(c.Head))
		}
	}
	return mean(b), mean(h)
}

func checkRows(c CaseResult) []CheckRow {
	var rows []CheckRow
	at := map[string]int{}
	count := func(outs []OutputResult, passed, of func(*CheckRow) *int) {
		for _, o := range outs {
			for _, k := range o.Checks {
				i, ok := at[k.ID]
				if !ok {
					i = len(rows)
					at[k.ID] = i
					rows = append(rows, CheckRow{Case: c.Name, Check: k.ID})
				}
				*of(&rows[i])++
				if k.Pass {
					*passed(&rows[i])++
				}
			}
		}
	}
	count(c.Base, func(r *CheckRow) *int { return &r.Base }, func(r *CheckRow) *int { return &r.BaseOf })
	count(c.Head, func(r *CheckRow) *int { return &r.Head }, func(r *CheckRow) *int { return &r.HeadOf })
	return rows
}
