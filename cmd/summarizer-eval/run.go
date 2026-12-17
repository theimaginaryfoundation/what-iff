package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/openai/openai-go/v3"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
)

// Variant is one summary prompt under test.
type Variant struct {
	Name   string `json:"name"`
	Source string `json:"source"`
	Model  string `json:"model,omitempty"`
	// Instructions stays out of results.json (a prompt file may be private); its hash identifies
	// exactly which text an arm ran with.
	Instructions       string `json:"-"`
	InstructionsSHA256 string `json:"instructions_sha256"`
	// PriceIn/PriceOut are USD per million tokens for the arm's model (0 = unknown).
	PriceIn  float64 `json:"price_in,omitempty"`
	PriceOut float64 `json:"price_out,omitempty"`

	s summarizer
}

// parseVariant reads "name=path"; path "builtin" is the prompt the server ships.
func parseVariant(spec string) (Variant, error) {
	name, path, ok := strings.Cut(spec, "=")
	if !ok || strings.TrimSpace(name) == "" || strings.TrimSpace(path) == "" {
		return Variant{}, fmt.Errorf("variant %q: want name=path (path may be builtin)", spec)
	}
	v := Variant{Name: strings.TrimSpace(name), Source: strings.TrimSpace(path)}
	if v.Source == "builtin" {
		v.Instructions = agent.CheckpointSummaryInstructions()
		v.InstructionsSHA256 = sha256Hex(v.Instructions)
		return v, nil
	}
	b, err := os.ReadFile(v.Source)
	if err != nil {
		return Variant{}, err
	}
	v.Instructions = strings.TrimSpace(string(b))
	if v.Instructions == "" {
		return Variant{}, fmt.Errorf("variant %s: %s is empty", v.Name, v.Source)
	}
	v.InstructionsSHA256 = sha256Hex(v.Instructions)
	return v, nil
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// ChainResult is one rolling run of a fixture under one variant: a summary per checkpoint, each
// written from the previous one, exactly as a live chat's checkpoints chain.
type ChainResult struct {
	Fixture     string             `json:"fixture"`
	Variant     string             `json:"variant"`
	Run         int                `json:"run"`
	Checkpoints []CheckpointResult `json:"checkpoints"`
}

type CheckpointResult struct {
	N            int           `json:"n"`
	Summary      string        `json:"summary"`
	InputTokens  int64         `json:"input_tokens"`
	OutputTokens int64         `json:"output_tokens"`
	Millis       int64         `json:"millis"`
	Error        string        `json:"error,omitempty"`
	Checks       []CheckResult `json:"checks,omitempty"`
}

type CheckResult struct {
	ID        string `json:"id"`
	Dimension string `json:"dimension"`
	Kind      string `json:"kind"`
	Pass      bool   `json:"pass"`
	Match     string `json:"match,omitempty"`
}

// runChain rolls one fixture forward under one variant. A failed checkpoint stops the chain: the
// next one would have nothing real to roll forward from.
func runChain(ctx context.Context, s summarizer, f *Fixture, v Variant, run int) ChainResult {
	res := ChainResult{Fixture: f.Name, Variant: v.Name, Run: run}
	existing := ""
	total := len(f.Eras)
	for i := range f.Eras {
		cp := CheckpointResult{N: i + 1}
		req, err := agent.NewCheckpointSummaryEvalRequest(checkpointInput(f, i, v.Instructions, existing))
		if err == nil {
			start := time.Now()
			var r reply
			r, err = callWithRetry(ctx, s, req)
			cp.Millis = time.Since(start).Milliseconds()
			cp.Summary = strings.TrimSpace(r.Text)
			cp.InputTokens, cp.OutputTokens = r.InputTokens, r.OutputTokens
			if err == nil && cp.Summary == "" {
				err = fmt.Errorf("empty summary")
			}
		}
		if err != nil {
			cp.Error = err.Error()
			res.Checkpoints = append(res.Checkpoints, cp)
			return res
		}
		scoreCheckpoint(f, &cp, total)
		res.Checkpoints = append(res.Checkpoints, cp)
		existing = cp.Summary
	}
	return res
}

// scoreCheckpoint (re)evaluates f's checks on one checkpoint's summary.
func scoreCheckpoint(f *Fixture, cp *CheckpointResult, total int) {
	cp.Checks = nil
	if cp.Error != "" {
		return
	}
	for j := range f.Checks {
		c := &f.Checks[j]
		if !c.appliesAt(cp.N, total) {
			continue
		}
		found, match := c.present(cp.Summary)
		cp.Checks = append(cp.Checks, CheckResult{ID: c.ID, Dimension: c.Dimension, Kind: c.Kind, Pass: found == (c.Kind == "keep"), Match: match})
	}
}

// callWithRetry retries transient failures (network errors, timeouts, 408/409/429, 5xx) with
// backoff. An API error another attempt cannot fix (any other 4xx: bad key, bad request, unknown
// model) returns at once, so a misconfigured run fails fast instead of burning time and quota.
func callWithRetry(ctx context.Context, s summarizer, req provider.UtilityRequest) (reply, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return reply{}, ctx.Err()
			case <-time.After(time.Duration(attempt*attempt) * 5 * time.Second):
			}
		}
		cctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		r, err := s.Summarize(cctx, req)
		cancel()
		if err == nil {
			return r, nil
		}
		lastErr = err
		if !retryable(err) {
			break
		}
	}
	return reply{}, lastErr
}

// retryable reports whether another attempt could succeed. Both SDKs' API errors (openai.Error,
// anthropic.Error) carry the HTTP status; anything else is a network or timeout error.
func retryable(err error) bool {
	var code int
	var oe *openai.Error
	var ae *anthropic.Error
	switch {
	case errors.As(err, &oe):
		code = oe.StatusCode
	case errors.As(err, &ae):
		code = ae.StatusCode
	default:
		return true
	}
	switch {
	case code == http.StatusRequestTimeout, code == http.StatusConflict, code == http.StatusTooManyRequests:
		return true
	case code >= 400 && code < 500:
		return false
	}
	return true
}

// runAll runs every fixture × variant × run chain, concurrency at a time. Chains are independent;
// checkpoints inside a chain are sequential.
func runAll(ctx context.Context, fixtures []*Fixture, variants []Variant, runs, concurrency int, progress func(ChainResult)) []ChainResult {
	type job struct {
		f   *Fixture
		v   Variant
		run int
	}
	var jobs []job
	for _, f := range fixtures {
		for r := 1; r <= runs; r++ {
			for _, v := range variants {
				jobs = append(jobs, job{f, v, r})
			}
		}
	}
	results := make([]ChainResult, len(jobs))
	sem := make(chan struct{}, max(concurrency, 1))
	var wg sync.WaitGroup
	var mu sync.Mutex
	for i, j := range jobs {
		wg.Add(1)
		go func(i int, j job) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i] = runChain(ctx, j.v.s, j.f, j.v, j.run)
			if progress != nil {
				mu.Lock()
				progress(results[i])
				mu.Unlock()
			}
		}(i, j)
	}
	wg.Wait()
	return results
}

// estimate prints what a run would cost without calling a model. Input is measured on the real
// requests (~4 chars per token); later checkpoints also carry the previous summary, assumed here to
// be checkpointSummaryOutGuess tokens. Output is assumed to be the same guess per call.
func estimate(fixtures []*Fixture, variants []Variant, runs int, priceIn, priceOut float64) {
	const checkpointSummaryOutGuess = 500
	var calls, inTok int64
	for _, f := range fixtures {
		for _, v := range variants {
			for i := range f.Eras {
				req, err := agent.NewCheckpointSummaryEvalRequest(checkpointInput(f, i, v.Instructions, ""))
				if err != nil {
					fail(err)
				}
				chars := len(req.Instructions) + len(req.Input)
				for _, s := range req.Context.Segments {
					chars += len(s.Content)
				}
				inTok += int64(chars / 4)
				if i > 0 {
					inTok += 2 * checkpointSummaryOutGuess // the previous summary rides in context and input
				}
				calls++
			}
		}
	}
	calls *= int64(runs)
	inTok *= int64(runs)
	outTok := calls * checkpointSummaryOutGuess
	fmt.Printf("%d fixture(s) × %d variant(s) × %d run(s): %d calls, ~%d input tokens, ~%d output tokens (assumed)\n",
		len(fixtures), len(variants), runs, calls, inTok, outTok)
	if priceIn > 0 || priceOut > 0 {
		fmt.Printf("estimated cost: $%.2f\n", float64(inTok)/1e6*priceIn+float64(outTok)/1e6*priceOut)
	}
}
