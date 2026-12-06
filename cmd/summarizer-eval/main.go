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
	"strings"
	"time"
)

type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

func main() {
	var variantSpecs stringList
	fixturesDir := flag.String("fixtures", "cmd/summarizer-eval/fixtures", "directory of fixture JSON files")
	only := flag.String("only", "", "run only fixtures whose name contains this")
	historyPath := flag.String("history", "", "conversations.json to eval instead of the fixtures")
	histMin := flag.Int("history-min-assistant", 25, "with -history: skip chats with fewer assistant messages")
	histLimit := flag.Int("history-limit", 5, "with -history: at most this many chats (0 = all)")
	histMaxCP := flag.Int("history-max-checkpoints", 6, "with -history: at most this many checkpoints per chat (0 = all)")
	histMatch := flag.String("history-match", "", "with -history: only chats whose name or uuid contains this")
	firstEvery := flag.Int("first-every", 5, "with -history: first checkpoint after this many assistant messages")
	every := flag.Int("every", 20, "with -history: then a checkpoint every this many assistant messages")
	flag.Var(&variantSpecs, "variant", "name=path of a prompt file, or name=builtin (repeatable; default current=builtin and vix=cmd/summarizer-eval/prompts/vix-v1.txt)")
	api := flag.String("api", "anthropic", "anthropic | responses (OpenAI Responses) | chat (OpenAI-compatible Chat Completions) | mock")
	model := flag.String("model", "", "model id")
	baseURL := flag.String("base-url", "", "API base URL (chat: the compatible endpoint)")
	keyEnv := flag.String("key-env", "", "environment variable holding the API key (default per -api)")
	runs := flag.Int("runs", 1, "rolling runs per fixture and variant (summaries vary run to run)")
	concurrency := flag.Int("concurrency", 4, "chains in flight at once")
	priceIn := flag.Float64("price-in", 0, "USD per million input tokens, for the cost column")
	priceOut := flag.Float64("price-out", 0, "USD per million output tokens, for the cost column")
	outDir := flag.String("out", "summarizer-eval-out", "output directory (report.md, results.json)")
	allCP := flag.Bool("all-checkpoints", true, "print every checkpoint's summary in the report, not only the last")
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
			FirstEvery: *firstEvery, Every: *every,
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

	if *dryRun {
		estimate(fixtures, variants, *runs, *priceIn, *priceOut)
		return
	}

	s, err := newSummarizer(*api, *model, *baseURL, *keyEnv)
	if err != nil {
		fail(err)
	}

	calls := 0
	for _, f := range fixtures {
		calls += len(f.Eras)
	}
	calls *= len(variants) * *runs
	fmt.Fprintf(os.Stderr, "%s: %d fixture(s), %d variant(s), %d run(s) = %d summary calls\n", s.Name(), len(fixtures), len(variants), *runs, calls)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	results := runAll(ctx, s, fixtures, variants, *runs, *concurrency, func(r ChainResult) {
		status := "ok"
		if n := len(r.Checkpoints); n > 0 && r.Checkpoints[n-1].Error != "" {
			status = "error: " + r.Checkpoints[n-1].Error
		}
		fmt.Fprintf(os.Stderr, "  %s / %s / run %d: %s\n", r.Fixture, r.Variant, r.Run, status)
	})

	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fail(err)
	}
	raw, _ := json.MarshalIndent(struct {
		Model    string        `json:"model"`
		Variants []Variant     `json:"variants"`
		Results  []ChainResult `json:"results"`
	}{s.Name(), variants, results}, "", "  ")
	if err := os.WriteFile(filepath.Join(*outDir, "results.json"), raw, 0o644); err != nil {
		fail(err)
	}
	f, err := os.Create(filepath.Join(*outDir, "report.md"))
	if err != nil {
		fail(err)
	}
	writeReport(f, reportMeta{
		Model: s.Name(), When: time.Now().Format(time.RFC3339), Runs: *runs,
		PriceIn: *priceIn, PriceOut: *priceOut, Variants: variants, Fixtures: fixtures, ShowAllCP: *allCP,
	}, results)
	if err := f.Close(); err != nil {
		fail(err)
	}
	fmt.Fprintf(os.Stderr, "wrote %s\n", filepath.Join(*outDir, "report.md"))
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "summarizer-eval:", err)
	os.Exit(1)
}
