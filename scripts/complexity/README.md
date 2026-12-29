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

Ranking on cyclomatic alone puts a long `switch` at the top of the list and
sends someone off to "fix" code that was never hard to read. The ratio sorts
that out: near 1.0 is fan-out, above about 1.8 is nesting.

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

`make complexity -- --record` appends a point to
[`docs/complexity/history.json`](../../docs/complexity/history.json) and
rewrites `docs/complexity/REPORT.md`. The monthly workflow
(`.github/workflows/complexity.yml`) runs exactly that and opens a pull
request with the result, so the series accumulates in git where it can be
diffed, blamed and bisected.

`make complexity-backfill` rebuilds the whole series from scratch. Every
revision is extracted with `git archive` into a scratch directory and measured
there — nothing is checked out, no branch is switched, and it is safe to run
from a worktree with uncommitted work in it. Both analysers are AST-only, so a
year-old revision measures fine without resolving a single dependency.

That is what makes the committed numbers verifiable rather than asserted:
anyone with a clone can regenerate every row.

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
| `report.mjs` | Markdown rendering. |
| `cli.mjs` | Argument handling and the three modes. |
| `tests/` | `make complexity-test` — pure logic, no Go toolchain needed. |
