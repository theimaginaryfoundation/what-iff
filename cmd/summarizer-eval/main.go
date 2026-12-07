// Command summarizer-eval compares checkpoint summary prompts. It rolls each fixture conversation
// forward through its checkpoints once per prompt variant, sending the request a live checkpoint
// sends (agent.NewCheckpointSummaryEvalRequest), and writes a Markdown report plus raw JSON:
// side-by-side summaries, deterministic check results (planted facts that must survive or must be
// gone), token counts and estimated cost. See README.md for the fixture format and rubric.
//
//	ANTHROPIC_API_KEY=... go run ./cmd/summarizer-eval -api anthropic -model claude-haiku-5-5 -out eval-out
//	go run ./cmd/summarizer-eval -api mock -out eval-out   # no network; exercises the harness
//
// Real history: -history path/to/conversations.json (a What Iff account export or a Claude export)
// replaces the fixtures with exported chats cut at the live checkpoint cadence. Keep -out outside
// the repository for real data.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

func main() {
	var variantSpecs, priceSpecs stringList
	fixturesDir := flag.String("fixtures", "cmd/summarizer-eval/fixtures", "directory of fixture JSON files")
	only := flag.String("only", "", "run only fixtures whose name contains this")
	historyPath := flag.String("history", "", "conversations.json to eval instead of the fixtures")
	histMin := flag.Int("history-min-assistant", 25, "with -history: skip chats with fewer assistant messages")
	histLimit := flag.Int("history-limit", 5, "with -history: at most this many chats (0 = all)")
	histMaxCP := flag.Int("history-max-checkpoints", 6, "with -history: at most this many checkpoints per chat (0 = all)")
	histOrder := flag.String("history-order", "longest", "with -history: which chats -history-limit keeps: longest, recent, or first (export order)")
	histSkipLongest := flag.Int("history-skip-longest", 0, "with -history: leave out the N longest chats (e.g. to pair a recent set with a disjoint longest set)")
	histMatch := flag.String("history-match", "", "with -history: only chats whose name or uuid contains this")
	firstEvery := flag.Int("first-every", 5, "with -history: first checkpoint after this many assistant messages")
	every := flag.Int("every", 20, "with -history: then a checkpoint every this many assistant messages")
	flag.Var(&variantSpecs, "variant", "name=path of a prompt file, or name=builtin (repeatable; default current=builtin and vix=cmd/summarizer-eval/prompts/vix-v1.txt)")
	api := flag.String("api", "anthropic", "anthropic | responses (OpenAI Responses) | chat (OpenAI-compatible Chat Completions) | mock")
	model := flag.String("model", "", "model id; a comma-separated list runs every prompt on every model")
	effort := flag.String("effort", "", "reasoning effort to send, as the memory role would (low, medium, high, off); empty sends none")
	envFile := flag.String("env-file", "", "KEY=VALUE file loaded into this process's environment only (for the API key); values are never printed")
	flag.Var(&priceSpecs, "price", "model=IN/OUT USD per million tokens for one model (repeatable; overrides -price-in/-price-out)")
	baseURL := flag.String("base-url", "", "API base URL (chat: the compatible endpoint)")
	keyEnv := flag.String("key-env", "", "environment variable holding the API key (default per -api)")
	runs := flag.Int("runs", 1, "rolling runs per fixture and variant (summaries vary run to run)")
	concurrency := flag.Int("concurrency", 4, "chains in flight at once")
	priceIn := flag.Float64("price-in", 0, "USD per million input tokens, for the cost column")
	priceOut := flag.Float64("price-out", 0, "USD per million output tokens, for the cost column")
	outDir := flag.String("out", "summarizer-eval-out", "output directory (report.md, results.json)")
	allCP := flag.Bool("all-checkpoints", true, "print every checkpoint's summary in the report, not only the last")
	rescore := flag.String("rescore", "", "results.json of an earlier run: re-run the checks with the current fixtures and rewrite the report, without calling a model")
	dryRun := flag.Bool("dry-run", false, "build every first-run request and print the call count and estimated input tokens/cost, without calling a model")
	flag.Parse()

	if len(variantSpecs) == 0 {
		variantSpecs = stringList{"current=builtin", "vix=cmd/summarizer-eval/prompts/vix-v1.txt"}
	}
	var variants []Variant
	for _, spec := range variantSpecs {
		v, err := parseVariant(spec)
		if err != nil {
			fail(err)
		}
		variants = append(variants, v)
	}

	var fixtures []*Fixture
	var err error
	if *historyPath != "" {
		fixtures, err = loadHistory(*historyPath, historyOptions{
			MinAssistant: *histMin, Limit: *histLimit, MaxCheckpoints: *histMaxCP, Match: *histMatch,
			FirstEvery: *firstEvery, Every: *every, Order: *histOrder, SkipLongest: *histSkipLongest,
		})
	} else {
		fixtures, err = loadFixtures(*fixturesDir)
	}
	if err != nil {
		fail(err)
	}
	if *only != "" {
		var kept []*Fixture
		for _, f := range fixtures {
			if strings.Contains(f.Name, *only) {
				kept = append(kept, f)
			}
		}
		fixtures = kept
	}
	if len(fixtures) == 0 {
		fail(fmt.Errorf("no fixtures selected"))
	}

	if *rescore != "" {
		rescoreRun(*rescore, fixtures, *outDir, *allCP)
		return
	}

	modelIDs := splitList(*model)
	if len(modelIDs) == 0 {
		modelIDs = []string{""}
	}
	prices, err := parsePrices(priceSpecs)
	if err != nil {
		fail(err)
	}

	if *dryRun {
		for _, m := range modelIDs {
			in, out := *priceIn, *priceOut
			if p, ok := prices[m]; ok {
				in, out = p[0], p[1]
			}
			if m != "" {
				fmt.Printf("%s: ", m)
			}
			estimate(fixtures, variants, *runs, in, out)
		}
		return
	}

	if *envFile != "" {
		if err := loadEnvFile(*envFile); err != nil {
			fail(err)
		}
	}
	// One arm per model × prompt. With several models the arm is named model/prompt.
	var arms []Variant
	var names []string
	for _, m := range modelIDs {
		s, err := newSummarizer(*api, m, *baseURL, *keyEnv, models.ReasoningEffort(*effort))
		if err != nil {
			fail(err)
		}
		names = append(names, s.Name())
		for _, v := range variants {
			arm := v
			arm.s, arm.Model = s, m
			arm.PriceIn, arm.PriceOut = *priceIn, *priceOut
			if p, ok := prices[m]; ok {
				arm.PriceIn, arm.PriceOut = p[0], p[1]
			}
			if len(modelIDs) > 1 {
				arm.Name = m + "/" + v.Name
			}
			arms = append(arms, arm)
		}
	}
	variants = arms
	modelNames := strings.Join(names, ", ")

	calls := 0
	for _, f := range fixtures {
		calls += len(f.Eras)
	}
	calls *= len(variants) * *runs
	fmt.Fprintf(os.Stderr, "%s: %d fixture(s), %d arm(s), %d run(s) = %d summary calls\n", modelNames, len(fixtures), len(variants), *runs, calls)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	results := runAll(ctx, fixtures, variants, *runs, *concurrency, func(r ChainResult) {
		status := "ok"
		if n := len(r.Checkpoints); n > 0 && r.Checkpoints[n-1].Error != "" {
			status = "error: " + r.Checkpoints[n-1].Error
		}
		fmt.Fprintf(os.Stderr, "  %s / %s / run %d: %s\n", r.Fixture, r.Variant, r.Run, status)
	})

	writeOutputs(*outDir, runFile{Model: modelNames, Variants: variants, Results: results}, reportMeta{
		Model: modelNames, When: time.Now().Format(time.RFC3339), Runs: *runs, Variants: variants, Fixtures: fixtures, ShowAllCP: *allCP,
	})
}

// runFile is results.json.
type runFile struct {
	Model    string        `json:"model"`
	Variants []Variant     `json:"variants"`
	Results  []ChainResult `json:"results"`
}

// rescoreRun re-evaluates an earlier run's summaries against the current fixtures' checks (to fix a
// check without paying for the summaries again) and rewrites report.md and results.json in outDir.
func rescoreRun(path string, fixtures []*Fixture, outDir string, allCP bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		fail(err)
	}
	var rf runFile
	if err := json.Unmarshal(b, &rf); err != nil {
		fail(err)
	}
	byName := map[string]*Fixture{}
	for _, f := range fixtures {
		byName[f.Name] = f
	}
	runs := 0
	var used []*Fixture
	seen := map[string]bool{}
	for i := range rf.Results {
		r := &rf.Results[i]
		runs = max(runs, r.Run)
		f := byName[r.Fixture]
		if f == nil {
			fmt.Fprintf(os.Stderr, "rescore: no fixture %q loaded; leaving its results out\n", r.Fixture)
			continue
		}
		if !seen[f.Name] {
			seen[f.Name] = true
			used = append(used, f)
		}
		for j := range r.Checkpoints {
			scoreCheckpoint(f, &r.Checkpoints[j], len(f.Eras))
		}
	}
	writeOutputs(outDir, rf, reportMeta{Model: rf.Model, When: "rescored " + time.Now().Format(time.RFC3339), Runs: runs, Variants: rf.Variants, Fixtures: used, ShowAllCP: allCP})
}

// writeOutputs writes results.json and report.md into outDir.
func writeOutputs(outDir string, rf runFile, meta reportMeta) {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		fail(err)
	}
	raw, _ := json.MarshalIndent(rf, "", "  ")
	if err := os.WriteFile(filepath.Join(outDir, "results.json"), raw, 0o644); err != nil {
		fail(err)
	}
	f, err := os.Create(filepath.Join(outDir, "report.md"))
	if err != nil {
		fail(err)
	}
	writeReport(f, meta, rf.Results)
	if err := f.Close(); err != nil {
		fail(err)
	}
	fmt.Fprintf(os.Stderr, "wrote %s\n", filepath.Join(outDir, "report.md"))
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// parsePrices reads "model=IN/OUT" specs (USD per million tokens).
func parsePrices(specs []string) (map[string][2]float64, error) {
	out := map[string][2]float64{}
	for _, spec := range specs {
		m, p, ok := strings.Cut(spec, "=")
		in, op, ok2 := strings.Cut(p, "/")
		a, err1 := strconv.ParseFloat(strings.TrimSpace(in), 64)
		b, err2 := strconv.ParseFloat(strings.TrimSpace(op), 64)
		if !ok || !ok2 || err1 != nil || err2 != nil {
			return nil, fmt.Errorf("-price %q: want model=IN/OUT", spec)
		}
		out[strings.TrimSpace(m)] = [2]float64{a, b}
	}
	return out, nil
}

// loadEnvFile sets KEY=VALUE lines from path in this process's environment, without overriding
// variables already set. It holds API keys: never log, print or wrap a value in an error here;
// diagnostics may name keys only.
func loadEnvFile(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "export "))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"'`)
		if _, set := os.LookupEnv(k); !set {
			if err := os.Setenv(k, v); err != nil {
				return fmt.Errorf("env file: cannot set %s", k)
			}
		}
	}
	return nil
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "summarizer-eval:", err)
	os.Exit(1)
}
