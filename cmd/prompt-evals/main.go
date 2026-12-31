// Command prompt-evals compares what the background prompts (memory extraction, memory queries,
// scratchpads, summaries and the rest; `prompt-evals list` names them) send and produce on two
// revisions of the code, or on two models. README.md says how to use it and how to read a result.
//
//	prompt-evals base -ref origin/main -out out/base.json   # render the base revision's requests
//	prompt-evals requests -out out/head.json                # render this checkout's
//	prompt-evals diff -base out/base.json -head out/head.json
//	prompt-evals run -base out/base.json -head out/head.json -out out   # calls a paid API
//
// Only `run` calls a model, and only for requests that differ.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/evalkit"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

const defaultFixtures = "cmd/prompt-evals/fixtures"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	commands := map[string]func(context.Context, []string) error{
		"list": listCommand, "requests": requestsCommand, "base": baseCommand, "diff": diffCommand, "run": runCommand,
	}
	if len(os.Args) < 2 || commands[os.Args[1]] == nil {
		fmt.Fprintln(os.Stderr, "usage: prompt-evals list|requests|base|diff|run [flags] (-h lists a command's flags)")
		os.Exit(2)
	}
	if err := commands[os.Args[1]](ctx, os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "prompt-evals:", err)
		os.Exit(1)
	}
}

func listCommand(context.Context, []string) error {
	fixtures, err := loadFixtures(defaultFixtures, rigs, false)
	if err != nil {
		return err
	}
	for _, r := range rigs {
		fmt.Printf("%-24s %2d fixtures  %s\n", r.Name, len(fixtures[r.Name]), r.Task)
	}
	return nil
}

// renderFlags are the flags that decide how requests are rendered, which both sides must share.
type renderFlags struct{ api, model, effort, only string }

func (r *renderFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&r.api, "api", string(evalkit.APIResponses), "the API to render for: responses, chat or anthropic")
	fs.StringVar(&r.model, "model", models.UtilityModelName, "the model the requests name")
	fs.StringVar(&r.effort, "effort", "", "reasoning effort, as a deployment may set for a background role (low, medium, high, off); empty sends none")
	fs.StringVar(&r.only, "only", "", "comma-separated prompts to render (default all)")
}

func (r *renderFlags) args() []string {
	return []string{"-api", r.api, "-model", r.model, "-effort", r.effort, "-only", r.only}
}

func requestsCommand(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("requests", flag.ExitOnError)
	var rf renderFlags
	rf.register(fs)
	fixturesDir := fs.String("fixtures", defaultFixtures, "directory of fixtures")
	out := fs.String("out", "prompt-evals-out/head.json", "file to write")
	lenient := fs.Bool("lenient", false, "ignore fixture fields, checks and prompts this revision does not know (used for a base revision)")
	revision := fs.String("revision", "", "name of the revision, for the report (default: git's)")
	note := fs.String("note", "", "a note for the report")
	_ = fs.Parse(args)

	api, err := evalkit.ParseAPI(rf.api)
	if err != nil {
		return err
	}
	var selected []*rig
	for _, name := range evalkit.SplitList(rf.only) {
		if r := rigNamed(name); r != nil {
			selected = append(selected, r)
		} else if !*lenient {
			return fmt.Errorf("no prompt named %q; there are: %s", name, strings.Join(rigNames(), ", "))
		}
	}
	if rf.only == "" {
		selected = rigs
	}
	fixtures, err := loadFixtures(*fixturesDir, selected, *lenient)
	if err != nil {
		return err
	}
	file := renderRequests(selected, fixtures, api, rf.model, models.ReasoningEffort(rf.effort))
	if file.Revision = *revision; file.Revision == "" {
		if sha, err := command(ctx, ".", "git", "rev-parse", "--short=12", "HEAD"); err == nil {
			file.Revision = strings.TrimSpace(sha)
		}
	}
	file.Note = *note
	broken := 0
	for i := range file.Cases {
		if file.Cases[i].Error != "" {
			broken++
		}
		if *lenient {
			file.Cases[i].Checks = nil // the head's score both sides
		}
	}
	fmt.Fprintf(os.Stderr, "%s: %d requests, %d could not be built\n", file.Revision, len(file.Cases), broken)
	return writeJSON(*out, file)
}

func baseCommand(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("base", flag.ExitOnError)
	var rf renderFlags
	rf.register(fs)
	ref := fs.String("ref", "origin/main", "the branch to compare with; its merge base with HEAD is rendered")
	fixturesDir := fs.String("fixtures", defaultFixtures, "directory of fixtures (the head's)")
	out := fs.String("out", "prompt-evals-out/base.json", "file to write")
	_ = fs.Parse(args)

	repo, err := command(ctx, ".", "git", "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	o := baseOptions{Repo: strings.TrimSpace(repo), Ref: *ref, Args: rf.args()}
	// The rendering runs in the base's checkout.
	if o.Fixtures, err = filepath.Abs(*fixturesDir); err != nil {
		return err
	}
	if o.Out, err = filepath.Abs(*out); err != nil {
		return err
	}
	return renderBase(ctx, o)
}

func diffCommand(_ context.Context, args []string) error {
	fs := flag.NewFlagSet("diff", flag.ExitOnError)
	basePath := fs.String("base", "prompt-evals-out/base.json", "the base's requests")
	headPath := fs.String("head", "prompt-evals-out/head.json", "the head's requests")
	out := fs.String("out", "prompt-evals-out/diff.md", "file to write the Markdown report to")
	_ = fs.Parse(args)

	base, err := readRequests(*basePath)
	if err != nil {
		return err
	}
	head, err := readRequests(*headPath)
	if err != nil {
		return err
	}
	report := diffMarkdown(base, head)
	fmt.Print(report)
	if err := writeFile(*out, []byte(report)); err != nil {
		return err
	}
	// In a GitHub Actions step, the workflow reads from the step's outputs whether there was a base to
	// compare with, and what changed.
	outputs := os.Getenv("GITHUB_OUTPUT")
	if outputs == "" {
		return nil
	}
	var changed []string
	if base.Missing == "" {
		diffs, _ := compareRequests(base, head)
		changed = changedPrompts(diffs)
	}
	f, err := os.OpenFile(outputs, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(f, "baseline=%t\nchanged=%t\nprompts=%s\n", base.Missing == "", len(changed) > 0, strings.Join(changed, ","))
	return errors.Join(err, f.Close())
}

func runCommand(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	basePath := fs.String("base", "", "the base's requests (default: the head's own, for comparing models or, with -all, a prompt with itself)")
	headPath := fs.String("head", "prompt-evals-out/head.json", "the head's requests")
	outDir := fs.String("out", "prompt-evals-out", "directory for summary.md, report.html and results.json")
	modelList := fs.String("models", "", "the model to run (default: the one the requests name), or two to compare: old,new")
	only := fs.String("only", "", "comma-separated prompts to run (default: all that differ)")
	all := fs.Bool("all", false, "run cases whose request did not change too")
	runs := fs.Int("runs", 3, "runs of each case on each side, 2 or more")
	judgeModel := fs.String("judge-model", "gpt-6-sol", "the OpenAI model that judges pairs of outputs; off for planted checks only")
	judgeEffort := fs.String("judge-effort", "low", "the judge's reasoning effort")
	dryRun := fs.Bool("dry-run", false, "print the calls and cost to expect, and stop")
	maxCalls := fs.Int("max-calls", 2500, "do not start, or stop, at this many calls (0: no cap)")
	maxUSD := fs.Float64("max-usd", 5, "do not start, or stop, at this estimated cost (0: no cap)")
	concurrency := fs.Int("concurrency", 8, "calls in flight at once")
	cacheDir := fs.String("cache", "prompt-evals-out/cache", "directory of outputs already paid for; empty for none")
	mock := fs.Bool("mock", false, "use a made-up model: no network, no cost, no meaning")
	baseURL := fs.String("base-url", "", "the API's base URL (default: the vendor's)")
	keyEnv := fs.String("key-env", "", "environment variable with the API key (default OPENAI_API_KEY, or ANTHROPIC_API_KEY)")
	envFile := fs.String("env-file", "", "KEY=VALUE file with the API key; values are never printed")
	var priceSpecs evalkit.StringList
	fs.Var(&priceSpecs, "price", "model=IN/OUT in USD per million tokens (repeatable), for a model without a known price")
	_ = fs.Parse(args)

	if math.IsNaN(*maxUSD) || math.IsInf(*maxUSD, 0) || *maxUSD < 0 {
		return errors.New("-max-usd must be a number, 0 or more")
	}
	head, err := readRequests(*headPath)
	if err != nil {
		return err
	}
	base := head
	if *basePath != "" {
		if base, err = readRequests(*basePath); err != nil {
			return err
		}
	}
	o := runOptions{Base: base, Head: head, All: *all, Only: evalkit.SplitList(*only), Runs: *runs, JudgeModel: *judgeModel, JudgeEffort: *judgeEffort,
		MaxCalls: *maxCalls, MaxUSD: *maxUSD, Concurrency: *concurrency, Cache: cache{dir: *cacheDir},
		Progress: func(s string) { fmt.Fprintln(os.Stderr, s) }}
	if o.JudgeModel == "off" {
		o.JudgeModel = ""
	}
	res := Results{When: time.Now().UTC().Format("2006-01-02 15:04 UTC"), Mock: *mock, BaseRevision: base.Revision, HeadRevision: head.Revision,
		BaseName: "main", HeadName: "this branch", JudgeModel: o.JudgeModel, Runs: *runs}
	switch list := evalkit.SplitList(*modelList); len(list) {
	case 0:
		o.BaseModel, o.HeadModel = head.Model, head.Model
	case 1:
		o.BaseModel, o.HeadModel = list[0], list[0]
	case 2:
		// The same requests on two models: a changed prompt would be mixed up with the model.
		o.BaseModel, o.HeadModel, o.Base = list[0], list[1], head
		res.BaseName, res.HeadName, res.BaseRevision = list[0], list[1], head.Revision
	default:
		return errors.New("-models takes one model or two")
	}
	res.Models = []string{o.BaseModel}
	if o.HeadModel != o.BaseModel {
		res.Models = append(res.Models, o.HeadModel)
	}
	if o.Base == head && o.BaseModel == o.HeadModel {
		if !o.All {
			return errors.New("nothing to compare: give -base, two -models, or -all to compare the prompts with themselves")
		}
		res.BaseName, res.HeadName = "one half of the runs", "the other half"
		res.Notes = append(res.Notes, "**A/A run:** both sides are the same prompt on the same model, so every difference called here is a false alarm.")
	}
	if o.Prices, err = evalkit.ParsePrices(priceSpecs); err != nil {
		return err
	}

	if o.Base.Missing != "" {
		res.Notes = append(res.Notes, "No baseline: "+o.Base.Missing+". Nothing was run.")
		return writeResults(*outDir, res)
	}
	if o.Base.Note != "" {
		res.Notes = append(res.Notes, o.Base.Note)
	}
	if len(res.Models) == 1 && o.Base.DefaultModel != head.DefaultModel {
		res.Notes = append(res.Notes, fmt.Sprintf("The default background model changes from `%s` to `%s`. Both sides ran on `%s`, so this shows the prompts' effect only; compare the models with `-models`.",
			o.Base.DefaultModel, head.DefaultModel, o.HeadModel))
	}
	if *mock {
		m := &mockModel{}
		o.Sender, o.JudgeSender = m, m
		o.Prices = map[string]evalkit.Price{o.BaseModel: {}, o.HeadModel: {}, o.JudgeModel: {}}
		// Made-up outputs must never stand in for paid ones.
		if o.Cache.dir != "" {
			o.Cache.dir = filepath.Join(o.Cache.dir, "mock")
		}
	}

	plan, kept, err := o.plan()
	if err != nil {
		return err
	}
	byRig, total, err := o.estimate(plan)
	if err != nil {
		return err
	}
	res.Estimated = total
	printEstimate(byRig, total)
	if *dryRun {
		return nil
	}
	if err := o.checkCaps(total); err != nil {
		// Not a failure, as reaching a cap halfway is not: the report says why there is no result.
		res.Aborted = err.Error()
		return writeResults(*outDir, res)
	}
	if len(plan) > 0 && !*mock {
		if *envFile != "" {
			if err := evalkit.LoadEnvFile(*envFile); err != nil {
				return err
			}
		}
		if o.Sender, err = evalkit.NewSender(head.API, *baseURL, *keyEnv); err != nil {
			return err
		}
		if o.JudgeSender = o.Sender; o.JudgeModel != "" && (head.API != evalkit.APIResponses || *baseURL != "") {
			if o.JudgeSender, err = evalkit.NewSender(evalkit.APIResponses, "", ""); err != nil {
				return fmt.Errorf("the judge: %w (or -judge-model off)", err)
			}
		}
	}
	pairs, m, runErr := o.execute(ctx, plan)
	res.Spent, res.Lost = m.spent, m.lost
	res.Prompts = analyse(kept, pairs, o.JudgeModel != "")
	switch {
	case runErr != nil:
		res.Aborted = runErr.Error()
	case m.stopped:
		res.Aborted = errCap.Error() + "; what is missing is not counted"
	}
	return errors.Join(runErr, writeResults(*outDir, res))
}

func printEstimate(byRig map[string]Usage, total Usage) {
	for _, r := range rigs {
		if u, ok := byRig[r.Name]; ok {
			fmt.Printf("%-24s ~%4d calls  ~%7d input  ~%6d output tokens  ~$%.3f\n", r.Name, u.Calls, u.InputTokens, u.OutputTokens, u.USD)
		}
	}
	fmt.Printf("%-24s ~%4d calls  ~%7d input  ~%6d output tokens  ~$%.2f\n", "total", total.Calls, total.InputTokens, total.OutputTokens, total.USD)
}

func writeResults(dir string, res Results) error {
	summary := summaryMarkdown(res)
	fmt.Print("\n" + summary)
	html, err := reportHTML(res)
	if err != nil {
		return err
	}
	return errors.Join(
		writeFile(filepath.Join(dir, "summary.md"), []byte(summary)),
		writeFile(filepath.Join(dir, "report.html"), []byte(html)),
		writeJSON(filepath.Join(dir, "results.json"), res),
	)
}
