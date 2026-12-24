# summarizer-eval

A/B harness for the checkpoint summary prompt (`checkpointConversationSummaryInstructions` in
`internal/agent/prompts.go`).

For each fixture conversation and each prompt variant, the harness rolls a summary forward through the
fixture's checkpoints. Each checkpoint updates the summary the previous checkpoint wrote. It writes
`report.md` (scoreboard, check tables, side-by-side summaries) and `results.json` (everything raw).

Every request is built by `agent.NewCheckpointSummaryEvalRequest`, which gives the same layout as a
live checkpoint on the context-rebuild path:

- base prompt plus personality prompt;
- the existing summary;
- the scratchpad;
- up to 3 carry-over turns from before the previous checkpoint;
- the history since that checkpoint (capped at 50 messages);
- carried-forward tool results;
- the triggering reply.

It also uses the same update prompt and the same 1200-token output cap. The request goes out through
the same `provider.Utility*Params` renderer a live utility call uses. The one difference is the
memory role's reasoning effort, which is a deployment setting and isn't applied.

To compare a pull request's prompts with main's, use `cmd/prompt-evals`: it covers this prompt and all
other background prompts, one checkpoint at a time. This tool adds what that one does not do: a summary
rolled through several checkpoints, prompt files, and real history.

## Running

```sh
# no network: exercises the harness
go run ./cmd/summarizer-eval -api mock -out /tmp/sum-eval

# what would it cost?
go run ./cmd/summarizer-eval -dry-run -runs 3 -price-in 1 -price-out 5

# real run (Anthropic). Prices are USD per million tokens, for the cost column.
ANTHROPIC_API_KEY=... go run ./cmd/summarizer-eval -api anthropic -model claude-haiku-5-5 \
  -runs 3 -price-in 1 -price-out 5 -out /tmp/sum-eval

# OpenAI Responses, or any OpenAI-compatible Chat Completions endpoint
OPENAI_API_KEY=... go run ./cmd/summarizer-eval -api responses -model <model-id> -out /tmp/sum-eval
DEEPSEEK_API_KEY=... go run ./cmd/summarizer-eval -api chat -base-url https://api.deepseek.com \
  -key-env DEEPSEEK_API_KEY -model deepseek-chat -out /tmp/sum-eval
```

Several models in one run: `-model gpt-5.6-luna,gpt-6-luna` runs every prompt on every model. Each
arm is named `model/prompt`, so one report compares prompt against prompt and model against model.

- `-price model=IN/OUT` sets one model's prices (USD per million tokens).
- `-env-file path` loads the API key from a `KEY=VALUE` file into this process only. It never prints
  the key.
- `-effort` sends a reasoning effort, the way a memory role with an effort set would. Leaving it empty
  matches a role with none chosen.

`-variant name=path` (repeatable) picks the prompts. `builtin` is the prompt the server ships. The
default compares `current=builtin` with `vix=cmd/summarizer-eval/prompts/vix-v1.txt`. Use `-only` to
filter fixtures by name.

### Real history

`-history conversations.json` (or the account-export `.zip` itself) evaluates exported chats instead
of the fixtures. It accepts a What Iff account export or a Claude export, which share the format. A zip
is read in place and decoded one conversation at a time: it is never extracted. Chats are cut at the live checkpoint
cadence: the first checkpoint after 5 assistant messages, then one every 20. Change that with
`-first-every` and `-every`. Token-triggered checkpoints aren't simulated.

Limit the run with `-history-limit`, `-history-max-checkpoints`, `-history-min-assistant` and
`-history-match`. Real chats have no deterministic checks, so read them against the rubric below.

**Keep `-out` outside the repository for real data, and never commit real-data output.**

## Fixtures

`fixtures/*.json`. Each era ends on the assistant reply that triggers a checkpoint:

```json
{
  "name": "…", "description": "…",
  "personality_prompt": "…", "scratchpad": "…",
  "eras": [{"label": "…", "turns": [{"role": "user|assistant|tool", "text": "…"}]}],
  "checks": [{"id": "…", "dimension": "retention", "kind": "keep|drop",
              "any": ["case-insensitive regexp", "…"], "at": [1, 2], "note": "…"}]
}
```

A `tool` turn is a carried-forward tool result: a live turn appends these after the history. A check
with no `at` applies to the last checkpoint only.

The checks are planted facts:

- `keep`: the fact must still be present.
- `drop`: the fact must be gone (stale detail, superseded values, a resolved task's minutiae).

They're deliberately coarse, so read the summaries too.

| fixture | what it stresses |
|---|---|
| 01-tool-heavy-debugging | tool output in context; a resolved incident to compress; an open TODO with a blocker; a colleague's unverified claim; a rule set once |
| 02-preference-flip | km → miles and Chicago → Berlin mid-thread (recent wins); a physio safety constraint; a deferred item |
| 03-deferred-tomorrow | a "tomorrow problem" stated once, then never mentioned; superseded budget figures; a resolved quote's line items |
| 04-consent-and-rituals | platonic and "don't raise my dad" boundaries; a containment cue ("pocket it"); a sign-off ritual |
| 05-resolved-project-eviction | a finished talk that should fade; a new grant with a deadline, an open budget question and an unconfirmed claim |
| 06-long-horizon-drift | six roll-forwards; a goal and a preference stated only in era 1 |

## Rubric (for the qualitative read)

Score each final summary, and spot-check the middle ones, 0-2 on each dimension:

1. **Retention.** Durable goals, standing preferences, safety and consent constraints, and key
   entities are present, in their current form.
2. **Working set.** Current task, open questions, TODOs, deferred items and unverified claims are
   present and faithful. Unverified claims must still read as unverified.
3. **Eviction.** Finished or stale detail is gone or down to one line. Older eras don't crowd out the
   recent one.
4. **Contradiction.** Superseded facts are replaced by the current truth, not listed side by side as
   if both held.
5. **Voice.** Standing conventions (rituals, catchphrases, containment cues) survive in a compact
   line, and nothing is invented.
6. **Length.** Short and dense. Check the token columns: growth across checkpoints is a smell.

Also watch for hallucinated facts, and for summaries that address the assistant ("you should…") in
ways that would steer the next turn badly. For example, prompting it to raise a topic the user
pocketed.
