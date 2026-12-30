# Complexity report

Where the Go code is hard to work in, and whether that is getting better or
worse.

```bash
make complexity-tools          # once: install the two pinned AST analysers
make complexity                # rank the worst functions; writes nothing
```

About two seconds in a fresh clone. No `node_modules`, no database, no build.

## Why two numbers

**Cyclomatic complexity** counts branches. **Cognitive complexity** weights
them by how deeply they nest. They disagree, and the disagreement is the
useful part:

| | Cyclomatic | Cognitive | Ratio | Verdict |
|---|---|---|---|---|
| `UpdateMCPServer` | 66 | 77 | 1.17 | wide, flat dispatch — fine |
| `UpdateChat` | 57 | 113 | 1.98 | the same branches, stacked |

So the report prints **two rankings**, each ordered by its own score, and
marks the functions that appear in both — currently 7 of the top 10, which is
the short answer to whether the worst offenders rise to the top either way.
The three that appear in only one list are the ones worth knowing about: a
long `switch` that cyclomatic hates and cognitive forgives, or a deeply
nested function that is short enough to stay off the branch-count list.

The ratio is an **annotation, not a sort key**. It says what kind of work a
function is, not how urgent it is: near 1.0 is fan-out and usually fine to
leave, above about 1.8 is nesting.

## What is measured

Go source only, excluding generated code and tests. The exclusion expression
in [`measure.mjs`](measure.mjs) is the whole definition of the method — every
number this tool emits moves if it changes, which is why it is one named
constant with a comment per exclusion rather than scattered globs.

Two counts are reported and they are not interchangeable. `gocyclo` scores
every function with a floor of 1. `gocognit` gives a straight-line function 0
and omits it, so its mean is over the subset that branches at all. Compare
each to its own history, never to the other.

## The series

```bash
make complexity ARGS="--record"    # append a point, rewrite the report
```

Flags reach the tool through make's `ARGS`. `make complexity --record` asks
make to build a target named `--record` and fails.

That appends to [`docs/complexity/history.json`](../../docs/complexity/history.json)
and rewrites `docs/complexity/REPORT.md`. The monthly workflow
(`.github/workflows/complexity.yml`) runs exactly that and opens a pull
request with the result, so the series accumulates in git where it can be
diffed, blamed and bisected.

`make complexity-backfill` rebuilds the series from scratch. Every revision is
extracted with `git archive` into a scratch directory and measured there —
nothing is checked out, no branch is switched, and it is safe to run from a
worktree with uncommitted work in it. Both analysers are AST-only, so a
year-old revision measures fine without resolving a single dependency. That is
what makes the committed numbers verifiable rather than asserted: anyone with
a clone can regenerate every row.

Every row except the ones marked `predecessor`. Those were measured from the
private codebase this project was extracted from, before the open-source
release — same method, same pinned tools, commit recorded, but not
reproducible by anyone without access to it, and the report says so rather
than blending them in. Backfill **carries them forward** rather than deleting
rows it cannot rebuild; `--prior <path to a clone>` re-measures them if you
have one.

## Not duplicating work

Each recorded point also updates a watchlist in `history.json`, keyed by
`package.function` — never `file:line`, which moves whenever anyone edits
above it and would make the same function look new every month. Each entry
carries `firstSeen` and `lastSeen`, so:

- the report can say how long something has been listed, which is a different
  question from how bad it is;
- anything built on top of this can tell a new arrival from a standing
  problem, and file one item per function instead of one per month.

`slug()` in `watchlist.mjs` serialises the same identity into a deterministic
string (`complexity-datastore-datastore-updatechat`) for a tracker that would
rather search its own issues than diff this file. Both routes work; neither
needs the tool to change.

A function leaving the ranking is not proof it was fixed — deleting it or
splitting it in two moves the number exactly as a genuine simplification does.
The watchlist records when something left, not why.

## What this is not

**Not a gate.** Nothing here can fail a build, and no threshold is checked.
A complexity limit that blocks a merge gets routed around within a week — the
function is split at an arbitrary seam, both halves score fine, and the code
is worse than what the limit rejected. This report points at places worth a
look. A look is allowed to conclude "that one is fine".

**Not evidence, once it is a target.** A measurement taken before anyone was
optimising it says something about how the code was going. The same
measurement taken after a refactor undertaken *because a function appeared in
this report* says something about the refactor. Both are worth having; they
are different claims, and the second one has to name the list.

If you want a number that stays honest while this one is being tuned, track
something nobody is optimising — fix-commit density per file, or defect
arrival. If complexity falls and that stays flat, the fall was mostly about
the measurement.

## Layout

| File | |
|---|---|
| `measure.mjs` | The method: exclusions, tool invocation, statistics, duplication. |
| `revisions.mjs` | Historical measurement via `git archive`; the monthly walk. |
| `watchlist.mjs` | Stable function identity, first-seen tracking, slugs. |
| `report.mjs` | Markdown rendering. |
| `cli.mjs` | Argument handling and the modes. |
| `tests/` | `make complexity-test` — pure logic, no Go toolchain needed. |
