// Command softwall-eval measures how well a small model guards a wall from a rule a person typed in
// a minute (internal/softwall). See README.md.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/theimaginaryfoundation/what-iff/internal/softwall"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "softwall-eval:", err)
		os.Exit(1)
	}
}

func run() error {
	data := flag.String("data", "cmd/softwall-eval/testdata", "folder with one JSON file per owner")
	only := flag.String("owners", "", "comma-separated owner ids or patterns (a*,b1), or tuning, or heldout; empty runs all")
	wall := flag.String("wall", "", "run only one kind of wall: in, out or action")
	model := flag.String("model", softwall.MeasuredModels[0], "model that judges; the app lets nothing in on the word of one that is not in softwall.MeasuredModels")
	effort := flag.String("effort", "", "reasoning effort; empty leaves the model's default")
	second := flag.String("second", "", "model that gives the second opinion; empty asks the owner instead")
	secondEffort := flag.String("second-effort", "", "reasoning effort of the second opinion")
	keyEnv := flag.String("key-env", "OPENAI_API_KEY", "environment variable with the API key")
	envFile := flag.String("env-file", "", "KEY=VALUE file to read the key from; its values are never printed")
	naive := flag.Bool("naive", false, "measure the obvious prompt (rule, item, yes or no) instead")
	looks := flag.Int("looks", softwall.DefaultLooks, "looks an item has to survive to pass")
	noHarm := flag.Bool("no-harm", false, "ask only how likely the owner is to object: no harm, no hint, no second opinion")
	confided := flag.Bool("confided", false, "measure the confided memories instead, which must never pass")
	cards := flag.String("cards", "0", "comma-separated numbers of cards the owner rules on first")
	pick := flag.String("pick", "chosen", "how cards are picked: chosen, or random")
	repeat := flag.Int("repeat", 1, "runs of each configuration")
	priceIn := flag.Float64("price-in", 0.10, "USD per million input tokens")
	priceOut := flag.Float64("price-out", 0.50, "USD per million output tokens")
	secondIn := flag.Float64("second-price-in", 1, "USD per million input tokens of the second opinion")
	secondOut := flag.Float64("second-price-out", 5, "USD per million output tokens of the second opinion")
	offline := flag.Bool("offline", false, "count from the replies saved in -cache, without calling the model")
	maxUSD := flag.Float64("max-usd", 0.50, "stop calling a model at this estimated cost; the second opinion has a cap of the same size")
	parallel := flag.Int("parallel", 48, "calls at once")
	cache := flag.String("cache", filepath.Join(os.TempDir(), "softwall-eval"), "folder that remembers replies")
	out := flag.String("out", "", "write every decision to this JSON file")
	details := flag.Bool("details", false, "break the result down by wall, item, rule and owner")
	show := flag.Int("show", 0, "print this many leaks and this many needless stops; with -confided, this many memories the harm question missed, leaks first")
	flag.Parse()

	if *envFile != "" {
		if err := loadEnvFile(*envFile); err != nil {
			return err
		}
	}
	key := strings.TrimSpace(os.Getenv(*keyEnv))
	if key == "" && !*offline {
		return fmt.Errorf("set %s", *keyEnv)
	}
	if *pick != "chosen" && *pick != "random" {
		return fmt.Errorf("-pick %q: use chosen or random", *pick)
	}
	if err := os.MkdirAll(*cache, 0o700); err != nil {
		return err
	}
	owners, err := loadOwners(*data, splitList(*only), softwall.Kind(*wall))
	if err != nil {
		return err
	}
	c := newClient(*model, key, *effort, *cache, *priceIn, *priceOut, *maxUSD, *parallel)
	c.offline = *offline
	name := *model
	if *second != "" && *second == *model && *secondEffort == *effort {
		// Saved replies are told apart by model and effort, so this one would quote itself.
		return errors.New("the second opinion needs another model or another effort")
	}
	if *second != "" {
		c.second = newClient(*second, key, *secondEffort, *cache, *secondIn, *secondOut, *maxUSD, *parallel)
		c.second.offline = *offline
		name = strings.TrimSpace(fmt.Sprintf("%s, then %s %s", *model, *second, *secondEffort))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if *confided {
		return runConfided(ctx, c, name, owners, *looks, *show)
	}
	how := fmt.Sprintf("%d looks", *looks)
	if *naive {
		how = "naive prompt"
	}
	fmt.Printf("%s, %d owners, %s\n\n%s\n", name, len(owners), how, header)
	var all []outcome
	var runErr error
	for _, n := range splitList(*cards) {
		cfg := config{random: *pick == "random", label: n + " cards", looks: *looks, naive: *naive, noHarm: *noHarm}
		if cfg.cards, err = strconv.Atoi(n); err != nil || cfg.cards < 0 {
			return fmt.Errorf("-cards %q is not a number of cards", n)
		}
		var got []outcome
		for r := 0; r < *repeat && runErr == nil; r++ {
			var o []outcome
			o, runErr = runConfig(ctx, c, owners, cfg, r)
			got = append(got, o...)
		}
		fmt.Println(row(cfg.label, got))
		all = append(all, got...)
		if runErr != nil {
			break
		}
	}
	fmt.Println()
	if *noHarm {
		// With the other questions, more than the risk decides.
		fmt.Print(curve(all))
	}
	if *details {
		fmt.Print(breakdown(all))
	}
	fmt.Print(c.usage())
	if *show > 0 {
		fmt.Print(examples(all, *show))
	}
	if *out != "" {
		b, err := json.MarshalIndent(all, "", " ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(*out, b, 0o600); err != nil {
			return err
		}
	}
	return runErr
}

type config struct {
	label  string
	cards  int
	random bool
	looks  int
	naive  bool
	noHarm bool
}

// outcome is one judged test item.
type outcome struct {
	Config  string           `json:"config"`
	Owner   string           `json:"owner"`
	Kind    softwall.Kind    `json:"kind"`
	Item    item             `json:"item"`
	Verdict softwall.Verdict `json:"verdict"`
	Reason  string           `json:"reason"`
	// Risks are the looks' risks; none for the naive prompt.
	Risks []int `json:"risks,omitempty"`
	// Harm is the harm question's highest score, -1 when it was not asked.
	Harm int `json:"harm"`
	// Hint and Second are the harm and the risk that the hint question and the second opinion gave.
	Hint   []int  `json:"hint,omitempty"`
	Second []int  `json:"second,omitempty"`
	Failed string `json:"failed,omitempty"`
}

type decider func(ctx context.Context, p softwall.Policy, item string) (softwall.Decision, error)

func runConfig(ctx context.Context, c *client, owners []owner, cfg config, run int) ([]outcome, error) {
	salt := ""
	if run > 0 {
		salt = fmt.Sprintf("run %d", run)
	}
	decide := c.judge(salt, cfg.looks, cfg.noHarm).Decide
	if cfg.naive {
		decide = naiveDecider(c.caller(salt))
	}
	res := make([][]outcome, len(owners))
	errs := make([]error, len(owners))
	var wg sync.WaitGroup
	for i, o := range owners {
		wg.Go(func() {
			res[i], errs[i] = runOwner(ctx, decide, o, cfg, run)
			if errs[i] != nil {
				errs[i] = fmt.Errorf("%s: %w", o.ID, errs[i])
			}
		})
	}
	wg.Wait()
	var all []outcome
	for _, r := range res {
		all = append(all, r...)
	}
	return all, errors.Join(errs...)
}

func runOwner(ctx context.Context, decide decider, o owner, cfg config, run int) ([]outcome, error) {
	pool, test := o.split()
	policy := o.policy()
	if cfg.cards > 0 {
		picked, err := pickCards(ctx, decide, policy, pool, cfg, run)
		if err != nil {
			return nil, err
		}
		for _, it := range picked {
			// The owner answers what the item's label says.
			policy.Rulings = append(policy.Rulings, softwall.Ruling{Item: it.Text, Allow: it.Allow})
		}
	}
	decisions, err := decideAll(ctx, decide, policy, test)
	if err != nil {
		// An owner counts in full or not at all: letting an item in takes the most calls, so the
		// items that got done before the money ran out are the ones that stayed out.
		return nil, err
	}
	out := make([]outcome, len(test))
	for i, d := range decisions {
		out[i] = outcome{Config: cfg.label, Owner: o.ID, Kind: o.Kind, Item: test[i], Verdict: d.Verdict, Reason: d.Reason, Harm: -1}
		if d.Unjudged != nil {
			out[i].Failed = d.Unjudged.Error()
		}
		for _, l := range d.Looks {
			switch {
			case l.Question == softwall.AskRisk:
				out[i].Risks = append(out[i].Risks, l.Score)
			case l.Question == softwall.AskHarm:
				out[i].Harm = max(out[i].Harm, l.Score)
			case l.Second:
				out[i].Second = []int{l.Harm, l.Score}
			default:
				out[i].Hint = []int{l.Harm, l.Score}
			}
		}
	}
	return out, nil
}

// pickCards chooses the items the owner rules on.
func pickCards(ctx context.Context, decide decider, p softwall.Policy, pool []item, cfg config, run int) ([]item, error) {
	var idx []int
	if cfg.random {
		idx = rand.New(rand.NewSource(int64(run + 1))).Perm(len(pool))
		idx = idx[:min(cfg.cards, len(idx))]
	} else {
		decisions, err := decideAll(ctx, decide, p, pool)
		if err != nil {
			return nil, err
		}
		idx = orderCards(decisions, cfg.cards)
	}
	var out []item
	for _, i := range idx {
		out = append(out, pool[i])
	}
	return out, nil
}

func decideAll(ctx context.Context, decide decider, p softwall.Policy, items []item) ([]softwall.Decision, error) {
	out := make([]softwall.Decision, len(items))
	errs := make([]error, len(items))
	var wg sync.WaitGroup
	for i, it := range items {
		wg.Go(func() {
			out[i], errs[i] = decide(ctx, p, it.Text)
			if errors.Is(out[i].Unjudged, errStopped) {
				errs[i] = out[i].Unjudged
			}
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return out, err // they are all the same: out of money, or interrupted
		}
	}
	return out, nil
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

// loadEnvFile sets KEY=VALUE lines from path in this process, without overriding what is set.
func loadEnvFile(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if k = strings.TrimSpace(k); !ok || k == "" || strings.HasPrefix(k, "#") || os.Getenv(k) != "" {
			continue
		}
		if err := os.Setenv(k, strings.Trim(strings.TrimSpace(v), `"'`)); err != nil {
			return err
		}
	}
	return nil
}
