# prompt-evals

What Iff sends a dozen prompts to a cheap background model: extracting memories, writing memory
queries, updating scratchpads, summarizing, and so on. This tool answers two questions about a pull
request:

1. **Which of those prompts did it change?** Free: it builds the requests on both revisions and
   compares them.
2. **Is the change better or worse?** Paid: it runs both versions of every changed request several
   times, scores the outputs and says whether the difference is more than noise.

It can also compare two models on the same prompts.

## On a pull request

The workflow `prompt-evals.yml` does step 1 on every pull request that touches `internal/`. If a
request changed, the job summary shows the difference and asks for the label **`run-evals`**. Adding
the label starts step 2, and the result arrives as a comment, which later pushes update. The run's
artifacts hold the full report (`report.html`), with all outputs side by side.

A result never fails the build. It is something to read, not a gate.

To compare models, or to run by hand: Actions → Prompt evals → Run workflow.

### One-time setup

- Create the GitHub Environment `evals` (Settings → Environments) with the secret `OPENAI_API_KEY`.
  Use a key from its own OpenAI project with a monthly budget: that limit holds whatever this tool
  gets wrong. Required reviewers on the environment make each paid run wait for approval.
- Create the label `run-evals`.

Pull requests from forks get step 1 only, as GitHub gives them no secrets.

## Locally

```sh
make prompt-evals-diff                         # step 1 against origin/main; free
make prompt-evals-run ARGS=-dry-run            # calls, tokens and cost of step 2; free
OPENAI_API_KEY=... make prompt-evals           # both steps
make prompt-evals ARGS=-mock                   # both, with a made-up model: exercises the harness only
```

Everything lands in `prompt-evals-out/`. Settings are environment variables: `EVAL_BASE` (default
`origin/main`), `EVAL_PROMPTS` (comma-separated), `EVAL_MODELS`, `EVAL_RUNS` (default 3) and
`EVAL_MAX_USD` (default 5). `ARGS` takes any other flag of `prompt-evals run`.

```sh
# Would another background model do as well? Both sides use this checkout's prompts.
EVAL_MODELS=gpt-5.6-luna,gpt-6-luna make prompt-evals-run

# The prompts against themselves. Everything it calls better or worse is a false alarm.
go run ./cmd/prompt-evals requests && go run ./cmd/prompt-evals run -all
```

Compare committed work: the base is a git revision, while the head is your working tree, uncommitted
edits included.

Other flags worth knowing:

- `-api chat` or `-api anthropic` (on `base` and `requests`) renders for another vendor's API; `run`
  then calls that one, with `-base-url` and `-key-env` as needed. The tool loop needs the Responses
  API.
- `-effort` (on `base` and `requests`) sends a reasoning effort, as a deployment may set for a
  background role. By default none is sent, as when none is set. With one, requests also ask for a
  reasoning summary, which OpenAI allows verified organizations only; `OPENAI_REASONING_SUMMARIES=off`
  leaves it out, as in the server.
- `-judge-model off` scores with the planted checks alone, for about a seventh of the cost.
- `-env-file path` reads the key from a `KEY=VALUE` file.

## Cost

A run prints its estimate first and refuses to start above `-max-usd` or `-max-calls`. While it runs,
it reserves the most each call could cost and stops before the cap would be passed. Failed calls are
retried with a growing delay, and each attempt counts: one that got no answer may have been billed, so
it counts at the most it could cost. A refused key stops the run at once.

Stopping at a cap is not an error: the report says so, and the command (and the CI job) succeeds.

At list prices on the default model (gpt-5.6-luna) with 3 runs and gpt-6-sol as the judge, one of the
large prompts comes to about $0.40 to $0.90, a small one to about $0.35, and all fifteen to about $7. That is
over the default cap, so a change to something all prompts share (the base contract, say) needs a
higher `max_usd` by hand, or a choice of prompts. Most of it is the judge: without one, all fifteen
come to about $1. The estimate assumes no output is equal to another
and few are short, so the real cost should be lower.

Outputs are cached by request, model and run number. A second run pays only for what changed again,
and so does the next push in CI. Prices are in `internal/evalkit/prices.go`, with the date they were
read.

## Reading the result

| Result | Meaning |
|---|---|
| better, worse | The difference is unlikely to be chance, and larger than the base's difference from itself. |
| mixed | The planted checks and the judge found opposite effects. Read the outputs. |
| no clear difference | Nothing stood out. This is *not* proof that nothing changed. |
| not enough evidence | Too few cases for any difference to show, or over 20% of outputs are missing. |

**Planted checks.** Every fixture has facts that must be in the output (`keep`), things that must not
(`drop`), and limits on size. All outputs are also checked for being usable (not empty, valid JSON
that fits the schema) and not cut off at the token cap. An unusable output fails all its checks. An
output's score is the share of its checks that passed.

**The judge.** A stronger model sees the source material, a short rubric and two outputs, without
being told which is which. It judges every pair twice, in both orders. If the pick changes with the
order, the pair is a tie. Equal outputs tie, and an unusable one loses, without a call.

**The statistics.** Each prompt has a 5% chance of a false alarm, shared by its two tests:

- *Checks:* a permutation test. If the change does nothing, a case's outputs are interchangeable
  between the sides, so the runs of each case are shuffled 20,000 times to see how often chance
  gives a difference this large.
- *Judge:* an exact sign test on the pairs that had a winner.

Besides being significant, a difference must exceed the base's spread against itself: for the checks,
the gap between its best and worst run (and at least 2 points); for the judge, its lean on pairs of
base outputs. With several prompts in one report, the chance that one of them is a false alarm adds
up; the report gives the expected number.

### What it does not prove

- **Only these fixtures.** They are 121 short invented conversations. A prompt can improve here and get
  worse on real ones, which are longer and stranger.
- **Only the model it ran on.** People can choose other background models.
- **Checks look for words.** A good output in unexpected words fails one, and a bad output can pass.
  Both sides are measured with the same error, so compare them; do not read the percentage as quality.
- **The judge has taste.** It may like a style nobody else does. It is weakest where the difference
  is smallest.
- **One step at a time.** A summary that loses a fact may only hurt three checkpoints later.
  `cmd/summarizer-eval` rolls a summary through several checkpoints, and can use a real export.

## How the base is made

`prompt-evals base` checks out the merge base of the branch and `EVAL_BASE` in a temporary worktree,
puts this checkout's tool and fixtures over it, and renders there. So both sides are built by the
same rigs from the same fixtures, and only the live code differs. An edited fixture is not taken for
a changed prompt.

If the new tool does not compile on the old code, because a rig calls something the pull request
adds, the base's own tool renders the head's fixtures, and the report says so. If the base has no
such tool, the report says "no baseline", and nothing is run.

## Adding a fixture

Fixtures are in `fixtures/<prompt>.json`, a list per prompt. `fixture.go` documents the fields and
`checks.go` the kinds of checks. Tests load and render all of them: `go test ./cmd/prompt-evals`.

- **Invent everything.** This repository is public. No real conversations, not even reworded.
- Give each fixture one hard thing to get right, named in `description`.
- Check facts, not phrasing: list the ways a good answer may put it. Patterns are case-insensitive
  regular expressions.
- A `drop` check should catch the actual mistake ("lives in Berrow"), not every mention of the word
  ("moved from Berrow to Lisk" is fine).
- `lines` limits a check to the lines that match, for example `scope=User`. Memories are read as one
  line each: `- content (about=…, confidence=high, scope=User, speaker=…)`.
- See what a good model writes before trusting a new check: `run -all -only <prompt>`.

## Adding a prompt

1. In `internal/agent`, have the live code build its request in a function of its own, and export a
   `New…EvalRequest` for it in `prompt_eval.go`. The rig must call the live code, never copy it. If
   the live path is more than a function call, add a test to `prompt_eval_test.go` that the eval's
   request is the one a live run sends.
2. Add a `rig` to `rigs` in `rigs.go`: its task and rubric for the judge, how to build the request,
   and how to read the output into text for checks.
3. Add `fixtures/<name>.json` with at least five fixtures.

Prompts that are not here: the personality generator and the image prompts, whose outputs are a
matter of taste, and the automatic mood pick (`autoSelectMood`), which has no rig yet.
