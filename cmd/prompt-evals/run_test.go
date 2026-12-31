package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/openai/openai-go/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/evalkit"
)

func runTest(t *testing.T, o runOptions) ([]PromptResult, *meter, error) {
	t.Helper()
	plan, kept, err := o.plan()
	require.NoError(t, err)
	pairs, m, err := o.execute(context.Background(), plan)
	return analyse(kept, pairs, o.JudgeModel != ""), m, err
}

func TestRun_OnlyChangedCasesAreSent(t *testing.T) {
	o := testOptions(t, 2, "old", "new")
	same := testCase(t, "same", "p")
	o.Base.Cases = append(o.Base.Cases, same)
	o.Head.Cases = append(o.Head.Cases, same, testCase(t, "added", "p"))
	model := says("A name")
	o.Sender = model
	res, _, err := runTest(t, o)
	require.NoError(t, err)
	assert.Equal(t, 2*2*3, model.count(), "two cases, two sides, three runs")
	for _, b := range model.bodies {
		assert.NotContains(t, b, `"same"`)
		assert.NotContains(t, b, `"added"`)
	}
	require.Len(t, res, 1)
	assert.Equal(t, 1, res[0].Unchanged)
	assert.Equal(t, 1, res[0].New)
	assert.Len(t, res[0].Cases, 2)
}

func TestRun_FlagsAWorsePrompt(t *testing.T) {
	o := testOptions(t, 8, "good", "bad", Check{ID: "tea", Kind: "keep", Any: []string{"tea"}}, Check{ID: "milk", Kind: "keep", Any: []string{"milk"}})
	o.Sender = &senderFunc{reply: func(_ context.Context, body string) (evalkit.Reply, error) {
		if strings.Contains(body, "bad") {
			return evalkit.Reply{Text: "Coffee"}, nil
		}
		return evalkit.Reply{Text: "Tea with milk"}, nil
	}}
	res, _, err := runTest(t, o)
	require.NoError(t, err)
	assert.Equal(t, VerdictWorse, res[0].Verdict)
	assert.Equal(t, 1.0, res[0].BaseScore)
	moved := movedChecks(res[0].Rows)
	assert.Len(t, moved, 16)
	assert.Equal(t, CheckRow{Case: "case-0", Check: "tea", Base: 3, BaseOf: 3, HeadOf: 3}, moved[0])

	md := summaryMarkdown(Results{BaseName: "main", HeadName: "this branch", Models: []string{"m"}, Runs: 3, Prompts: res})
	assert.Contains(t, md, "| `chat-name` | 🔴 **worse** (the planted checks) | 100% → 50% | off | 8 |")
	html, err := reportHTML(Results{BaseName: "main", HeadName: "this branch", Prompts: res})
	require.NoError(t, err)
	assert.Contains(t, html, "Tea with milk")
	assert.Contains(t, html, "✗ tea")
}

// judgeOf answers a judge request from the two outputs it shows.
func judgeOf(pick func(a, b string) string) *senderFunc {
	return &senderFunc{reply: func(_ context.Context, body string) (evalkit.Reply, error) {
		var req struct {
			Input string `json:"input"`
		}
		if err := json.Unmarshal([]byte(body), &req); err != nil {
			return evalkit.Reply{}, err
		}
		_, rest, _ := strings.Cut(req.Input, "# Output A\n")
		a, b, _ := strings.Cut(rest, "\n\n# Output B\n")
		out, _ := json.Marshal(map[string]string{"reason": "because", "winner": pick(a, b)})
		return evalkit.Reply{Text: string(out)}, nil
	}}
}

func judgedOptions(t *testing.T) runOptions {
	o := testOptions(t, 4, "old", "new")
	o.JudgeModel = "judge"
	o.Sender = &senderFunc{reply: func(ctx context.Context, body string) (evalkit.Reply, error) {
		seed, _ := ctx.Value(mockSeedKey{}).(string)
		if strings.Contains(body, `"new"`) {
			return evalkit.Reply{Text: "HEAD " + seed}, nil
		}
		return evalkit.Reply{Text: "BASE " + seed}, nil
	}}
	return o
}

func TestJudge_BothOrders(t *testing.T) {
	o := judgedOptions(t)
	judge := judgeOf(func(a, b string) string {
		switch {
		case strings.HasPrefix(a, "HEAD"):
			return "A"
		case strings.HasPrefix(b, "HEAD"):
			return "B"
		}
		return "tie"
	})
	o.JudgeSender = judge
	res, _, err := runTest(t, o)
	require.NoError(t, err)
	assert.Equal(t, Tally{Head: 12}, res[0].Pairs)
	assert.Equal(t, Tally{Tie: 4}, res[0].Self)
	assert.Equal(t, VerdictBetter, res[0].Verdict)
	assert.Equal(t, "the judge", res[0].Why)
	assert.Equal(t, 2*(12+4), judge.count())
	for _, b := range judge.bodies {
		assert.NotContains(t, b, "this branch", "the judge is not told which is which")
		assert.NotContains(t, b, `\"instructions\"`)
	}
}

// A judge that always likes what it reads first has no opinion.
func TestJudge_OrderBiasIsATie(t *testing.T) {
	o := judgedOptions(t)
	o.JudgeSender = judgeOf(func(string, string) string { return "A" })
	res, _, err := runTest(t, o)
	require.NoError(t, err)
	assert.Equal(t, Tally{Tie: 12, Flipped: 12}, res[0].Pairs)
	assert.Equal(t, VerdictNone, res[0].Verdict)
}

func TestJudge_NoCallsForEqualOrUselessOutputs(t *testing.T) {
	o := testOptions(t, 4, "old", "new")
	o.JudgeModel = "judge"
	judge := judgeOf(func(string, string) string { return "A" })
	o.JudgeSender = judge
	o.Sender = says("the same")
	res, _, err := runTest(t, o)
	require.NoError(t, err)
	assert.Zero(t, judge.count())
	assert.Equal(t, 12, res[0].Pairs.Tie)

	o.Cache = cache{}
	o.Sender = &senderFunc{reply: func(_ context.Context, body string) (evalkit.Reply, error) {
		if strings.Contains(body, `"new"`) {
			return evalkit.Reply{}, nil // empty
		}
		return evalkit.Reply{Text: "a name"}, nil
	}}
	res, _, err = runTest(t, o)
	require.NoError(t, err)
	assert.Zero(t, judge.count())
	assert.Equal(t, 12, res[0].Pairs.Base, "a useless output loses without asking")
	assert.Equal(t, VerdictWorse, res[0].Verdict)
}

func TestJudge_BrokenAnswerIsNotCounted(t *testing.T) {
	o := judgedOptions(t)
	o.JudgeSender = says("I like A")
	res, _, err := runTest(t, o)
	require.NoError(t, err)
	assert.Zero(t, res[0].Pairs.total())
	assert.Contains(t, res[0].Cases[0].Judged[0].Error, "not JSON")
}

func TestCache_SecondRunIsFree(t *testing.T) {
	o := judgedOptions(t)
	o.JudgeSender = judgeOf(func(a, _ string) string {
		if strings.HasPrefix(a, "HEAD") {
			return "A"
		}
		return "B"
	})
	first, _, err := runTest(t, o)
	require.NoError(t, err)

	fail := &senderFunc{reply: func(context.Context, string) (evalkit.Reply, error) {
		return evalkit.Reply{}, errors.New("must not be called")
	}}
	o.Sender, o.JudgeSender = fail, fail
	plan, _, err := o.plan()
	require.NoError(t, err)
	_, est, err := o.estimate(plan)
	require.NoError(t, err)
	assert.Equal(t, 4*2*(o.Runs+1), est.Calls, "only the judge's calls, whose requests are not known yet")
	second, m, err := runTest(t, o)
	require.NoError(t, err)
	assert.Zero(t, fail.count())
	assert.Zero(t, m.spent.Calls)
	assert.Equal(t, first[0].Pairs, second[0].Pairs)
	assert.Zero(t, second[0].Spent.USD)

	// A push that edits one case pays for that case's head side only.
	o.Head.Cases[0] = testCase(t, "case-0", "newer")
	o.JudgeModel = ""
	model := says("x")
	o.Sender = model
	_, _, err = runTest(t, o)
	require.NoError(t, err)
	assert.Equal(t, o.Runs, model.count())
}

func TestCache_KeyParts(t *testing.T) {
	key := cacheKey(evalkit.APIResponses, "m", "h", nil, 1)
	for _, other := range []string{
		cacheKey(evalkit.APIChat, "m", "h", nil, 1), cacheKey(evalkit.APIResponses, "n", "h", nil, 1), cacheKey(evalkit.APIResponses, "m", "i", nil, 1),
		cacheKey(evalkit.APIResponses, "m", "h", []ScriptStep{{Tool: "t"}}, 1), cacheKey(evalkit.APIResponses, "m", "h", nil, 2),
	} {
		assert.NotEqual(t, key, other)
	}
	c := cache{dir: t.TempDir()}
	require.NoError(t, c.put(key, Output{Text: "x"}))
	out, ok := c.get(key)
	assert.True(t, ok)
	assert.True(t, out.Cached)
	require.NoError(t, os.WriteFile(c.path(key), []byte(`{"te`), 0o644))
	_, ok = c.get(key)
	assert.False(t, ok, "a damaged entry is paid for again")
	files, err := filepath.Glob(filepath.Join(c.dir, "*", "*.tmp"))
	require.NoError(t, err)
	assert.Empty(t, files)
}

func TestFailedCallsAreNotCachedOrScored(t *testing.T) {
	o := testOptions(t, 4, "old", "new")
	o.Sender = &senderFunc{reply: func(_ context.Context, body string) (evalkit.Reply, error) {
		if strings.Contains(body, `"new"`) {
			return evalkit.Reply{}, &openai.Error{StatusCode: 400}
		}
		return evalkit.Reply{Text: "a name"}, nil
	}}
	res, _, err := runTest(t, o)
	require.NoError(t, err)
	assert.Equal(t, 0.5, res[0].Missing)
	assert.Equal(t, VerdictTooLittle, res[0].Verdict)

	model := says("a name")
	o.Sender = model
	_, _, err = runTest(t, o)
	require.NoError(t, err)
	assert.Equal(t, 12, model.count(), "the failed half is asked for again")
}

func TestARefusedKeyStopsTheRun(t *testing.T) {
	o := testOptions(t, 10, "old", "new")
	o.Concurrency = 1
	model := &senderFunc{reply: func(context.Context, string) (evalkit.Reply, error) {
		return evalkit.Reply{}, &openai.Error{StatusCode: 401}
	}}
	o.Sender = model
	_, _, err := runTest(t, o)
	assert.ErrorContains(t, err, "refused the key")
	assert.Equal(t, 1, model.count())
}

func TestCaps_CheckedBeforeSpending(t *testing.T) {
	o := testOptions(t, 4, "old", "new")
	plan, _, err := o.plan()
	require.NoError(t, err)
	_, est, err := o.estimate(plan)
	require.NoError(t, err)
	assert.Equal(t, 24, est.Calls)
	assert.Positive(t, est.USD)

	assert.NoError(t, o.checkCaps(est))
	o.MaxCalls = 23
	assert.ErrorIs(t, o.checkCaps(est), errOverCap)
	o.MaxCalls, o.MaxUSD = 24, est.USD/2
	assert.ErrorIs(t, o.checkCaps(est), errOverCap)
	o.MaxUSD = est.USD
	assert.NoError(t, o.checkCaps(est))

	o.Prices = nil
	_, _, err = o.estimate(plan)
	assert.ErrorContains(t, err, "no price known for m", "a cap in dollars needs a price")
	o.MaxUSD = 0
	_, _, err = o.estimate(plan)
	assert.NoError(t, err)
}

// Calls that cost more than estimated cannot take the run over its cap.
func TestCaps_HoldWhileRunning(t *testing.T) {
	o := testOptions(t, 20, "old", "new")
	o.Concurrency = 8
	o.MaxUSD = 0.002
	o.Sender = &senderFunc{reply: func(_ context.Context, body string) (evalkit.Reply, error) {
		return evalkit.Reply{Text: "x", InputTokens: int64(len(body) / worstCharsPerToken), OutputTokens: 50}, nil // the most it can cost
	}}
	res, m, err := runTest(t, o)
	require.NoError(t, err)
	assert.True(t, m.stopped)
	assert.LessOrEqual(t, m.spent.USD, o.MaxUSD)
	assert.Positive(t, m.spent.Calls)
	assert.Equal(t, VerdictTooLittle, res[0].Verdict)

	o = testOptions(t, 20, "old", "new")
	o.MaxCalls = 7
	model := says("x")
	o.Sender = model
	_, _, err = runTest(t, o)
	require.NoError(t, err)
	assert.Equal(t, 7, model.count())
}

func TestPlan(t *testing.T) {
	o := testOptions(t, 2, "p", "p")
	plan, _, err := o.plan()
	require.NoError(t, err)
	assert.Empty(t, plan, "nothing changed")

	// An A/A run needs outputs of its own for the second side.
	o.All = true
	plan, _, err = o.plan()
	require.NoError(t, err)
	require.Len(t, plan, 2)
	seen := map[string]bool{}
	for _, k := range append(append([]string(nil), plan[0].base.keys...), plan[0].head.keys...) {
		assert.False(t, seen[k])
		seen[k] = true
	}

	// Two models: every case, the same request but for the model.
	o.All, o.HeadModel = false, "m2"
	plan, _, err = o.plan()
	require.NoError(t, err)
	require.Len(t, plan, 2)
	assert.Contains(t, string(plan[0].base.body), `"model":"m"`)
	assert.Contains(t, string(plan[0].head.body), `"model":"m2"`)

	o.Only = []string{"listen"}
	plan, kept, err := o.plan()
	require.NoError(t, err)
	assert.Empty(t, plan)
	assert.Empty(t, kept)
	o.Only = []string{"lisen"}
	_, _, err = o.plan()
	assert.ErrorContains(t, err, `no prompt named "lisen"`)
	o.Only, o.Runs = nil, 1
	_, _, err = o.plan()
	assert.ErrorContains(t, err, "-runs")
}

// The tool loop is driven with scripted results until the model stops, as the live adapter drives it.
func TestProduce_ToolLoop(t *testing.T) {
	_, c := renderedCase(t, "memory-extraction-loop/already-stored")
	file := testFile("h", *c)
	o := runOptions{Base: file, Head: file, BaseModel: "m", HeadModel: "m", All: true, Runs: 2, Concurrency: 1, Prices: map[string]evalkit.Price{"m": {}}}
	model := &senderFunc{reply: func(_ context.Context, body string) (evalkit.Reply, error) {
		if !strings.Contains(body, "previous_response_id") {
			return evalkit.Reply{ResponseID: "r1", OutputTokens: 5, ToolCalls: []evalkit.ToolCall{
				{ID: "c1", Name: "find_context", Arguments: `{"mode":"search","query":"tea"}`},
				{ID: "c2", Name: "create_memory", Arguments: `{"content":"The user is digging a pond for frogs.","scope":"User","confidence":"high"}`}}}, nil
		}
		return evalkit.Reply{ResponseID: "r2", OutputTokens: 5, Text: "Saved the pond."}, nil
	}}
	o.Sender = model
	res, _, err := runTest(t, o)
	require.NoError(t, err)
	assert.Equal(t, 1.0, res[0].HeadScore, "%+v", res[0].Rows)
	assert.Equal(t, 8, model.count(), "two rounds, two runs, two sides")

	var second struct {
		Previous string `json:"previous_response_id"`
		Input    []struct {
			Type, Output string
			CallID       string `json:"call_id"`
		} `json:"input"`
		Tools []any `json:"tools"`
	}
	for _, b := range model.bodies {
		if strings.Contains(b, "previous_response_id") {
			require.NoError(t, json.Unmarshal([]byte(b), &second))
		}
	}
	assert.Equal(t, "r1", second.Previous)
	assert.Len(t, second.Tools, 5)
	require.Len(t, second.Input, 2)
	assert.Equal(t, "c1", second.Input[0].CallID)
	assert.Contains(t, second.Input[0].Output, "drinks tea")
	assert.Contains(t, second.Input[0].Output, Memory{ID: "tea"}.uuid().String())
	assert.Contains(t, second.Input[1].Output, "success")
}

func TestProduce_LoopThatNeverStopsIsCapped(t *testing.T) {
	_, c := renderedCase(t, "memory-extraction-loop/nothing-to-do")
	file := testFile("h", *c)
	o := runOptions{Base: file, Head: file, BaseModel: "m", HeadModel: "m", All: true, Runs: 2, Concurrency: 4, Prices: map[string]evalkit.Price{"m": {}}}
	model := &senderFunc{reply: func(context.Context, string) (evalkit.Reply, error) {
		return evalkit.Reply{ToolCalls: []evalkit.ToolCall{{ID: "c", Name: "find_context", Arguments: `{}`}}}, nil
	}}
	o.Sender = model
	res, _, err := runTest(t, o)
	require.NoError(t, err)
	assert.Equal(t, 4*10, model.count())
	assert.Less(t, res[0].HeadScore, 1.0)
}

// The mock has to give every prompt answers that can be read, or a mock run proves little.
func TestMock_AnswersEveryPrompt(t *testing.T) {
	fixtures, err := loadFixtures("fixtures", rigs, false)
	require.NoError(t, err)
	file := renderRequests(rigs, fixtures, evalkit.APIResponses, "m", "")
	m := &mockModel{}
	res, _, err := runTest(t, runOptions{Base: &file, Head: &file, BaseModel: "m", HeadModel: "m", All: true, Runs: 2, Concurrency: 4,
		JudgeModel: "judge", Prices: map[string]evalkit.Price{"m": {}, "judge": {}}, Sender: m, JudgeSender: m})
	require.NoError(t, err)
	require.Len(t, res, len(rigs))
	for _, p := range res {
		assert.Greater(t, p.BaseScore, 0.3, p.Rig)
		assert.Zero(t, p.Missing, p.Rig)
	}
}

func TestSummaryFitsAComment(t *testing.T) {
	res := Results{Models: []string{"m"}, Runs: 3}
	for _, name := range rigNames() {
		p := PromptResult{Rig: name, Verdict: VerdictNone, Cases: []CaseResult{{}}}
		for range 40 {
			p.Rows = append(p.Rows, CheckRow{Case: strings.Repeat("c", 400), Check: strings.Repeat("k", 400), Base: 1, BaseOf: 1, HeadOf: 1})
		}
		res.Prompts = append(res.Prompts, p)
	}
	md := summaryMarkdown(res)
	assert.LessOrEqual(t, len(md), maxCommentBytes+100)
	assert.Equal(t, strings.Count(md, "<details>"), strings.Count(md, "</details>"))
	assert.Contains(t, md, "did not fit")
}

// An attempt that got no answer may have been billed, so it counts toward the caps like any other.
func TestCaps_CountEveryAttempt(t *testing.T) {
	m := &meter{maxUSD: 1}
	require.NoError(t, m.reserve(0.6))
	m.lose(0.6)
	assert.ErrorIs(t, m.reserve(0.6), errCap)
	require.NoError(t, m.reserve(0.4))
	m.settle(0.4, Usage{Calls: 1, USD: 0.1})
	assert.Equal(t, lostCalls{Calls: 1, USD: 0.6}, m.lost)
	assert.InDelta(t, 0.1, m.spent.USD, 1e-9)

	o := testOptions(t, 1, "old", "new")
	o.Concurrency, o.MaxCalls = 1, 1
	model := &senderFunc{reply: func(context.Context, string) (evalkit.Reply, error) {
		return evalkit.Reply{}, context.DeadlineExceeded
	}}
	r := &runner{runOptions: o, meter: &meter{maxCalls: 1}, slot: make(chan struct{}, 1), stop: func(error) {}}
	synctest.Test(t, func(t *testing.T) {
		_, _, err := r.send(t.Context(), model, "m", o.Base.Cases[0].Body, 0)
		assert.ErrorIs(t, err, errCap, "the retry is a second call")
	})
	assert.Equal(t, 1, model.count())
	assert.Equal(t, 1, r.meter.lost.Calls)
	assert.Zero(t, r.meter.inFlight)
}

// A later round of the tool loop is billed for the whole conversation, which its body does not hold.
func TestCaps_CountTheCarriedContext(t *testing.T) {
	_, c := renderedCase(t, "memory-extraction-loop/nothing-to-do")
	file := testFile("h", *c)
	o := runOptions{Base: file, Head: file, BaseModel: "m", HeadModel: "m", All: true, Runs: 2, Concurrency: 1,
		Prices: map[string]evalkit.Price{"m": {In: 1}}, MaxUSD: 0.1}
	// Each response is named after the tokens of the conversation up to and including it.
	model := &senderFunc{reply: func(_ context.Context, body string) (evalkit.Reply, error) {
		var req struct {
			Previous string `json:"previous_response_id"`
		}
		if err := json.Unmarshal([]byte(body), &req); err != nil {
			return evalkit.Reply{}, err
		}
		before, _ := strconv.ParseInt(req.Previous, 10, 64)
		in := before + worstTokens(json.RawMessage(body))
		return evalkit.Reply{ResponseID: strconv.FormatInt(in+500, 10), InputTokens: in, OutputTokens: 500,
			ToolCalls: []evalkit.ToolCall{{ID: "c", Name: "find_context", Arguments: `{}`}}}, nil
	}}
	o.Sender = model
	_, m, err := runTest(t, o)
	require.NoError(t, err)
	assert.True(t, m.stopped)
	assert.LessOrEqual(t, m.spent.USD, o.MaxUSD)
}

// A cap is an expected end: the command succeeds and its report says why there is no result.
func TestRunCommand_OverACapIsNotAFailure(t *testing.T) {
	o := testOptions(t, 4, "old", "new")
	dir := t.TempDir()
	basePath, headPath := filepath.Join(dir, "base.json"), filepath.Join(dir, "head.json")
	require.NoError(t, writeJSON(basePath, o.Base))
	require.NoError(t, writeJSON(headPath, o.Head))
	args := []string{"-mock", "-base", basePath, "-head", headPath, "-out", dir, "-cache", ""}
	require.NoError(t, runCommand(t.Context(), append(args, "-max-calls", "3")))
	summary, err := os.ReadFile(filepath.Join(dir, "summary.md"))
	require.NoError(t, err)
	assert.Contains(t, string(summary), "over the cap of 3")

	for _, bad := range []string{"NaN", "Inf", "-1"} {
		assert.ErrorContains(t, runCommand(t.Context(), append(args, "-max-usd", bad)), "-max-usd", bad)
	}
}

// The workflow's comment tells "no baseline" from "nothing changed" by these.
func TestDiffCommand_Outputs(t *testing.T) {
	o := testOptions(t, 1, "old", "new")
	for want, base := range map[string]*RequestFile{
		"baseline=true\nchanged=true\nprompts=chat-name\n": o.Base,
		"baseline=true\nchanged=false\nprompts=\n":         o.Head,
		"baseline=false\nchanged=false\nprompts=\n":        {Revision: "b", Missing: "too old"},
	} {
		dir := t.TempDir()
		basePath, headPath, outputs := filepath.Join(dir, "base.json"), filepath.Join(dir, "head.json"), filepath.Join(dir, "outputs")
		require.NoError(t, writeJSON(basePath, base))
		require.NoError(t, writeJSON(headPath, o.Head))
		t.Setenv("GITHUB_OUTPUT", outputs)
		require.NoError(t, diffCommand(t.Context(), []string{"-base", basePath, "-head", headPath, "-out", filepath.Join(dir, "diff.md")}))
		got, err := os.ReadFile(outputs)
		require.NoError(t, err)
		assert.Equal(t, want, string(got))
	}
}

// Without an output cap in the request there is no worst cost to hold against the run's own cap.
func TestCaps_NeedAnOutputCap(t *testing.T) {
	o := testOptions(t, 1, "old", "new")
	model := says("x")
	for body, ok := range map[string]bool{`{"max_output_tokens":5}`: true, `{"max_completion_tokens":5}`: true, `{"max_tokens":5}`: true, `{}`: false, `{"max_output_tokens":"5"}`: false} {
		o.MaxUSD = 1
		r := &runner{runOptions: o, meter: &meter{maxUSD: 1}, slot: make(chan struct{}, 1)}
		_, _, err := r.send(t.Context(), model, "m", json.RawMessage(body), 0)
		assert.Equal(t, ok, err == nil, "%s: %v", body, err)
		r.MaxUSD, r.meter.maxUSD = 0, 0
		_, _, err = r.send(t.Context(), model, "m", json.RawMessage(body), 0)
		assert.NoError(t, err, "no cap to keep: %s", body)
	}
}
