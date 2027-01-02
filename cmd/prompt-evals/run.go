package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/evalkit"
)

// Output is what a model answered a case with, over all rounds of a tool loop.
type Output struct {
	Text  string             `json:"text"`
	Calls []evalkit.ToolCall `json:"calls,omitempty"`
	// Truncated is set when an answer was cut at its token cap, Capped when the loop used up its
	// rounds.
	Truncated bool   `json:"truncated,omitempty"`
	Capped    bool   `json:"capped,omitempty"`
	Error     string `json:"error,omitempty"`
	Usage     Usage  `json:"usage"`
	// Cached is set when an earlier run paid for it.
	Cached bool `json:"-"`
}

// runOptions is a comparison: two sides, each a set of requests and a model.
type runOptions struct {
	Base, Head           *RequestFile
	BaseModel, HeadModel string
	// All runs unchanged cases too.
	All  bool
	Only []string // prompts; empty is all
	Runs int
	// JudgeModel is the judge, or "" for none.
	JudgeModel, JudgeEffort string
	Prices                  map[string]evalkit.Price
	MaxCalls                int
	MaxUSD                  float64
	Concurrency             int
	Cache                   cache

	Sender      evalkit.Sender // the model under test's API
	JudgeSender evalkit.Sender
	Progress    func(string)
}

// planned is one case to run on both sides.
type planned struct {
	diff       CaseDiff
	rig        *rig
	base, head side
}

// side is one side's request, ready to send, with the cache key of each run.
type side struct {
	body  json.RawMessage
	model string
	keys  []string
}

// plan picks the cases to run: those whose request differs between the sides.
func (o *runOptions) plan() ([]planned, []CaseDiff, error) {
	if o.Base.API != o.Head.API {
		return nil, nil, fmt.Errorf("the base was rendered for the %s API and the head for %s", o.Base.API, o.Head.API)
	}
	if o.Runs < 2 {
		return nil, nil, errors.New("-runs must be 2 or more: without a second base run there is no telling a change from noise")
	}
	diffs, _ := compareRequests(o.Base, o.Head)
	selected, err := selectRigs(o.Only)
	if err != nil {
		return nil, nil, err
	}
	var kept []CaseDiff
	var out []planned
	for _, d := range diffs {
		r := rigNamed(d.Head.Rig)
		if r == nil {
			return nil, nil, fmt.Errorf("the request file has a prompt %q this tool does not know", d.Head.Rig)
		}
		if !containsRig(selected, r) {
			continue
		}
		kept = append(kept, d)
		run := d.Status == StatusChanged || (d.Status == StatusUnchanged && (o.All || o.BaseModel != o.HeadModel))
		if !run {
			continue
		}
		p := planned{diff: d, rig: r}
		if p.base, err = o.side(o.Base, d.Base, o.BaseModel, d.Head.Script, 0); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", d.Head.key(), err)
		}
		if p.head, err = o.side(o.Head, d.Head, o.HeadModel, d.Head.Script, 0); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", d.Head.key(), err)
		}
		if p.head.keys[0] == p.base.keys[0] {
			// The same request to the same model (an A/A run): the head needs outputs of its own.
			p.head, _ = o.side(o.Head, d.Head, o.HeadModel, d.Head.Script, o.Runs)
		}
		out = append(out, p)
	}
	return out, kept, nil
}

func containsRig(list []*rig, r *rig) bool {
	for _, x := range list {
		if x == r {
			return true
		}
	}
	return false
}

func (o *runOptions) side(file *RequestFile, c *Case, model string, script []ScriptStep, firstRun int) (side, error) {
	body, err := withModel(c.Body, file.Model, model)
	if err != nil {
		return side{}, err
	}
	s := side{body: body, model: model}
	for i := range o.Runs {
		s.keys = append(s.keys, cacheKey(file.API, model, evalkit.SHA256Hex(string(body)), script, firstRun+i+1))
	}
	return s, nil
}

// Estimates for calls whose size is not known before the run.
const (
	loopRoundsGuess  = 3
	loopResultTokens = 200 // a round's calls and results, read again by the next
	judgeOutTokens   = 350 // reasoning at low effort, and the answer
)

// estimate is what a plan costs at list prices, by prompt. What the cache holds is free.
func (o *runOptions) estimate(plan []planned) (byRig map[string]Usage, total Usage, err error) {
	byRig = map[string]Usage{}
	for _, p := range plan {
		var u Usage
		for _, s := range []side{p.base, p.head} {
			price, err := o.price(s.model)
			if err != nil {
				return nil, Usage{}, err
			}
			for _, key := range s.keys {
				if _, ok := o.Cache.get(key); ok {
					continue
				}
				rounds := 1
				if p.rig.Name == loopRig {
					rounds = loopRoundsGuess
				}
				for i := range rounds {
					in, out := estimateTokens(s.body)+int64(i*loopResultTokens), int64(p.rig.OutTokens)
					u.add(Usage{Calls: 1, InputTokens: in, OutputTokens: out, USD: price.Cost(in, out)})
				}
			}
		}
		if o.JudgeModel != "" {
			price, err := o.price(o.JudgeModel)
			if err != nil {
				return nil, Usage{}, err
			}
			answer := strings.Repeat("x", p.rig.OutTokens/2*charsPerToken) // half of the guess is reasoning
			body, err := judgeBody(o.JudgeModel, o.JudgeEffort, p.rig, p.diff.Head.Source, answer, answer)
			if err != nil {
				return nil, Usage{}, err
			}
			calls := 2 * (o.Runs + 1) // both orders of each pair, and of one pair of base outputs
			in, out := estimateTokens(body)*int64(calls), int64(judgeOutTokens*calls)
			u.add(Usage{Calls: calls, InputTokens: in, OutputTokens: out, USD: price.Cost(in, out)})
		}
		sum := byRig[p.rig.Name]
		sum.add(u)
		byRig[p.rig.Name] = sum
		total.add(u)
	}
	return byRig, total, nil
}

func (o *runOptions) price(model string) (evalkit.Price, error) {
	if p, ok := o.Prices[model]; ok {
		return p, nil
	}
	if p, ok := evalkit.KnownPrices[model]; ok {
		return p, nil
	}
	if o.MaxUSD > 0 {
		return evalkit.Price{}, fmt.Errorf("no price known for %s, so the $%.2f cap cannot be kept: give -price %s=IN/OUT, or -max-usd 0 for no cap", model, o.MaxUSD, model)
	}
	return evalkit.Price{}, nil
}

// checkCaps refuses a plan whose estimate is over a cap, before anything is spent.
func (o *runOptions) checkCaps(est Usage) error {
	if o.MaxCalls > 0 && est.Calls > o.MaxCalls {
		return fmt.Errorf("%w: about %d calls, over the cap of %d. Pick fewer prompts (-only) or runs, or raise -max-calls", errOverCap, est.Calls, o.MaxCalls)
	}
	if o.MaxUSD > 0 && est.USD > o.MaxUSD {
		return fmt.Errorf("%w: about $%.2f, over the cap of $%.2f. Pick fewer prompts (-only) or runs, or raise -max-usd", errOverCap, est.USD, o.MaxUSD)
	}
	return nil
}

var errOverCap = errors.New("nothing was sent")

// PairResult is one case's outputs on both sides, and what the judge made of them.
type PairResult struct {
	Plan       planned
	Base, Head []Output
	Judged     []Judgement
	// Self is the judge on two base outputs.
	Self *Judgement
}

type runner struct {
	runOptions
	meter *meter
	// stop ends the run at the first error every other call would meet too.
	stop context.CancelCauseFunc
	slot chan struct{}
	mu   sync.Mutex // guards Progress
}

// execute runs the plan. Its error is one that made the whole run pointless (the key was refused);
// a single failed call is an Output with an Error.
func (o runOptions) execute(ctx context.Context, plan []planned) ([]PairResult, *meter, error) {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	r := &runner{runOptions: o, meter: &meter{maxCalls: o.MaxCalls, maxUSD: o.MaxUSD}, stop: stop, slot: make(chan struct{}, max(1, o.Concurrency))}
	results := make([]PairResult, len(plan))
	var wg sync.WaitGroup
	for i, p := range plan {
		res := &results[i]
		*res = PairResult{Plan: p, Base: make([]Output, o.Runs), Head: make([]Output, o.Runs)}
		for run := range o.Runs {
			wg.Go(func() { res.Base[run] = r.produce(ctx, p, p.base, run) })
			wg.Go(func() { res.Head[run] = r.produce(ctx, p, p.head, run) })
		}
	}
	wg.Wait()
	if o.JudgeModel != "" && ctx.Err() == nil {
		for i := range results {
			res := &results[i]
			res.Judged = make([]Judgement, o.Runs)
			for run := range o.Runs {
				wg.Go(func() { res.Judged[run] = r.judge(ctx, res.Plan, run+1, res.Base[run], res.Head[run]) })
			}
			wg.Go(func() {
				j := r.judge(ctx, res.Plan, 0, res.Base[0], res.Base[1])
				res.Self = &j
			})
		}
		wg.Wait()
	}
	if cause := context.Cause(ctx); cause != nil {
		return results, r.meter, cause
	}
	return results, r.meter, nil
}

// send makes one paid call, within the caps and the concurrency limit. Each attempt counts toward the
// caps, since each may be billed. carried is worstCost's.
func (r *runner) send(ctx context.Context, s evalkit.Sender, model string, body json.RawMessage, carried int64) (evalkit.Reply, Usage, error) {
	r.slot <- struct{}{}
	defer func() { <-r.slot }()
	if err := context.Cause(ctx); err != nil {
		return evalkit.Reply{}, Usage{}, err
	}
	price, err := r.price(model)
	if err != nil {
		return evalkit.Reply{}, Usage{}, err
	}
	worst, err := worstCost(price, body, carried)
	if err != nil && r.MaxUSD > 0 {
		return evalkit.Reply{}, Usage{}, fmt.Errorf("the $%.2f cap cannot be kept: %w", r.MaxUSD, err)
	}
	var u Usage
	reply, err := evalkit.WithRetry(ctx, func(ctx context.Context) (evalkit.Reply, error) {
		if err := r.meter.reserve(worst); err != nil {
			return evalkit.Reply{}, evalkit.NoRetry(err)
		}
		reply, err := s.Send(ctx, body)
		if err != nil && evalkit.Unanswered(err) {
			r.meter.lose(worst)
			return reply, err
		}
		if err == nil {
			u = Usage{Calls: 1, InputTokens: reply.InputTokens, CachedTokens: reply.CachedTokens, OutputTokens: reply.OutputTokens,
				USD: price.Cost(reply.InputTokens, reply.OutputTokens)}
		}
		r.meter.settle(worst, u)
		return reply, err
	})
	if err != nil && evalkit.Misconfigured(err) {
		r.stop(fmt.Errorf("the API refused the key or the model %s: %w", model, err))
	}
	return reply, u, err
}

// loopRig is the prompt whose call is a tool loop.
const loopRig = "memory-extraction-loop"

// produce gets one output: from the cache, or by calling the model until it stops asking for tools.
func (r *runner) produce(ctx context.Context, p planned, s side, run int) Output {
	if out, ok := r.Cache.get(s.keys[run]); ok {
		return out
	}
	var out Output
	body := s.body
	var carried int64 // tokens of the rounds so far
	ctx = withMockSeed(ctx, s.keys[run])
	for round := 1; ; round++ {
		reply, u, err := r.send(ctx, r.Sender, s.model, body, carried)
		out.Usage.add(u)
		if err != nil {
			out.Error = err.Error()
			r.progress("%s: %v", p.diff.Head.key(), err)
			return out
		}
		out.Text, out.Truncated = reply.Text, out.Truncated || reply.Truncated
		if len(reply.ToolCalls) == 0 {
			break
		}
		out.Calls = append(out.Calls, reply.ToolCalls...)
		if round == agent.ExtractionLoopEvalMaxRounds {
			out.Capped = true
			break
		}
		if reply.InputTokens > 0 {
			carried = reply.InputTokens + reply.OutputTokens
		} else { // the reply had no usage
			carried += worstTokens(body) + int64(p.rig.OutTokens)
		}
		if body, err = nextRound(s.body, reply, p.diff.Head.Script); err != nil {
			out.Error = err.Error()
			return out
		}
	}
	if err := r.Cache.put(s.keys[run], out); err != nil {
		r.progress("cache: %v", err)
	}
	r.progress("%s run %d: done", p.diff.Head.key(), run+1)
	return out
}

func (r *runner) progress(format string, a ...any) {
	if r.Progress == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Progress(fmt.Sprintf(format, a...))
}

// nextRound is the request after a round of tool calls, as the live OpenAI adapter sends it: the
// same call, continuing the last response, with only the results as input.
func nextRound(first json.RawMessage, reply evalkit.Reply, script []ScriptStep) (json.RawMessage, error) {
	var body map[string]json.RawMessage
	if err := json.Unmarshal(first, &body); err != nil {
		return nil, err
	}
	var input []map[string]string
	for _, call := range reply.ToolCalls {
		input = append(input, map[string]string{"type": "function_call_output", "call_id": call.ID, "output": toolResult(call, script)})
	}
	var err error
	if body["input"], err = json.Marshal(input); err != nil {
		return nil, err
	}
	if body["previous_response_id"], err = json.Marshal(reply.ResponseID); err != nil {
		return nil, err
	}
	return json.Marshal(body)
}

// toolResult answers a tool call from the fixture's script, or as the live tool does when nothing is
// found or the write succeeds.
func toolResult(call evalkit.ToolCall, script []ScriptStep) string {
	for _, s := range script {
		if s.Tool != call.Name {
			continue
		}
		if re, err := regexp.Compile("(?i)" + s.Match); err == nil && re.MatchString(call.Arguments) {
			return s.Output
		}
	}
	switch call.Name {
	case "find_context":
		return `{"mode":"search","search_type":"semantic","note":"No relevant memories, files, or conversation material found for that question."}`
	case "create_memory":
		return `{"note":"Saved for the merge step, which runs after you finish.","success":true}`
	}
	return `{"success":true}`
}

// judge compares two outputs in both orders. run 0 is the base against itself, with b in the head's
// place.
func (r *runner) judge(ctx context.Context, p planned, run int, base, head Output) Judgement {
	j := Judgement{Run: run, Winner: SideTie}
	if base.Error != "" || head.Error != "" {
		j.Error = "an output is missing"
		return j
	}
	c := p.diff.Head
	a, errA := readOutput(p.rig, c, base)
	b, errB := readOutput(p.rig, c, head)
	switch {
	case errA != nil && errB != nil, a.Text == b.Text && errA == nil && errB == nil:
		return j // the same, or equally useless
	case errA != nil:
		j.Winner, j.Reasons = SideHead, []string{"The other output is not usable: " + errA.Error()}
		return j
	case errB != nil:
		j.Winner, j.Reasons = SideBase, []string{"The other output is not usable: " + errB.Error()}
		return j
	}
	baseFirst, why1, err1 := r.ask(ctx, p, c, a.Text, b.Text, SideBase, SideHead)
	headFirst, why2, err2 := r.ask(ctx, p, c, b.Text, a.Text, SideHead, SideBase)
	if err := errors.Join(err1, err2); err != nil {
		j.Error = err.Error()
		return j
	}
	j.Winner, j.Flipped = combineOrders(baseFirst, headFirst)
	j.Reasons = []string{why1, why2}
	return j
}

// ask puts one order of a pair to the judge.
func (r *runner) ask(ctx context.Context, p planned, c *Case, first, second string, firstSide, secondSide Side) (Side, string, error) {
	body, err := judgeBody(r.JudgeModel, r.JudgeEffort, p.rig, c.Source, first, second)
	if err != nil {
		return "", "", err
	}
	key := cacheKey(evalkit.APIResponses, r.JudgeModel, judgeHash(body), nil, 0)
	if out, ok := r.Cache.get(key); ok {
		return readPick(out.Text, firstSide, secondSide)
	}
	reply, u, err := r.send(withMockSeed(ctx, key), r.JudgeSender, r.JudgeModel, body, 0)
	if err != nil {
		return "", "", err
	}
	pick, why, err := readPick(reply.Text, firstSide, secondSide)
	if err != nil {
		return "", "", err
	}
	if err := r.Cache.put(key, Output{Text: reply.Text, Usage: u}); err != nil {
		r.progress("cache: %v", err)
	}
	return pick, why, nil
}
