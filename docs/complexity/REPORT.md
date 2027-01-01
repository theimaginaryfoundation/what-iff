# Complexity report

Generated 2027-01-01 from `d272ad3bf618`.
Regenerate with `make complexity`; record a new point with
`make complexity ARGS="--record"`.

## Now

| | Value | Since last point |
|---|---|---|
| Functions | 6,835 | +165 |
| Cyclomatic complexity, mean | 5.10 | −0.05 |
| Cognitive complexity, mean | 6.50 | −0.06 |
| Functions over cyclomatic 30 | 47 | −1 |
| Duplicated lines | 29.2% | −0.3 pt |
| Go source lines | 199,465 | +2,826 |

*Go source lines* counts every line of the measured files. The duplication
percentage is over a smaller set — the 81,710 lines longer than 20 characters
that are not `//` comments — because a Go tree is full of `}` and
`if err != nil {`, and counting those as duplicates would put the fraction
near 1.0 in any repository and measure nothing.

The two means are over different populations, so compare each to its own
history and never to the other. `gocyclo` scores every function with a floor
of 1, over all 6,835 of them.
`gocognit` gives a straight-line function 0 and omits it, so its mean is over
the 5,486 functions that branch at all.

## Worst functions

Two rankings, because the two measures disagree and the disagreement is the
useful part. **Both tables are ordered by their own score**; the ratio is an
annotation, not the sort key. It tells you what *kind* of work a function is,
not how urgent it is:

- **Ratio near 1.0** — wide flat dispatch. A long `switch` or a validation
  chain. Scores high on cyclomatic, usually fine to read, often fine to leave.
- **Ratio above ~1.8** — the same branches stacked inside each other. This is
  what people mean by a function that is hard to work in.

A **●** marks a function in both top 15. 11 functions are — neither measure forgives those.
The *Listed* column is how long a function has been in one of these tables,
which is a different question from how bad it is.

### By cognitive complexity

| Cognitive | Cyclomatic | Ratio | Listed | Function | Location |
|---|---|---|---|---|---|
| **113** | 57 | 1.98 | 1mo | `(*Datastore).UpdateChat` ● | `internal/datastore/chat.go:888:1` |
| **111** | 74 | 1.50 | 1mo | `(*agentJobUpdater).update` ● | `internal/agent/update_agent_job_tool.go:122:1` |
| **108** | 48 | 2.25 | 1mo | `(*Handler).runAccountImport` ● | `internal/handlers/accountexport/import.go:193:1` |
| **88** | 55 | 1.60 | 1mo | `(*Agent).generateImageTool` ● | `internal/agent/generate_image_tool.go:143:1` |
| **87** | 47 | 1.85 | 1mo | `(*Datastore).AdminUpdateModel` ● | `internal/datastore/model.go:784:1` |
| **87** | 57 | 1.53 | 1mo | `(*Handler).UpdateAgentJob` ● | `internal/handlers/agentjob/update.go:43:1` |
| **85** | 36 | 2.36 | 1mo | `(*Datastore).ExportChat` | `internal/datastore/chatexport.go:26:1` |
| **85** | 45 | 1.89 | 1mo | `readComments` ● | `internal/officecomments/docx/parts.go:84:1` |
| **80** | 47 | 1.70 | 1mo | `(*Datastore).CreateChat` ● | `internal/datastore/chat.go:126:1` |
| **79** | 68 | 1.16 | 1mo | `(*Handler).UpdateMCPServer` ● | `internal/handlers/mcpserver/handler.go:485:1` |
| **71** | 58 | 1.22 | 1mo | `(*Service).runInbound` ● | `internal/discordrelay/inbound.go:20:1` |
| **69** | 45 | 1.53 | 1mo | `(*Datastore).CreateChatMessage` ● | `internal/datastore/chatmessage.go:302:1` |
| **68** | 39 | 1.74 | 1mo | `main` | `cmd/buzz-rig/main.go:44:1` |
| **68** | 42 | 1.62 | 1mo | `New` | `internal/drawio/layout.go:63:1` |
| **67** | 35 | 1.91 | new | `(*Datastore).persistImportedConversation` | `internal/datastore/chat_import.go:151:1` |

### By cyclomatic complexity

| Cognitive | Cyclomatic | Ratio | Listed | Function | Location |
|---|---|---|---|---|---|
| 111 | **74** | 1.50 | 1mo | `(*agentJobUpdater).update` ● | `internal/agent/update_agent_job_tool.go:122:1` |
| 79 | **68** | 1.16 | 1mo | `(*Handler).UpdateMCPServer` ● | `internal/handlers/mcpserver/handler.go:485:1` |
| 71 | **58** | 1.22 | 1mo | `(*Service).runInbound` ● | `internal/discordrelay/inbound.go:20:1` |
| 113 | **57** | 1.98 | 1mo | `(*Datastore).UpdateChat` ● | `internal/datastore/chat.go:888:1` |
| 87 | **57** | 1.53 | 1mo | `(*Handler).UpdateAgentJob` ● | `internal/handlers/agentjob/update.go:43:1` |
| 88 | **55** | 1.60 | 1mo | `(*Agent).generateImageTool` ● | `internal/agent/generate_image_tool.go:143:1` |
| 57 | **48** | 1.19 | 1mo | `init` | `cmd/api-server/main.go:65:1` |
| 49 | **48** | 1.02 | 1mo | `(*Manager).executeAgentJobWithOptions` | `internal/agentjobs/scheduler/job.go:291:1` |
| 108 | **48** | 2.25 | 1mo | `(*Handler).runAccountImport` ● | `internal/handlers/accountexport/import.go:193:1` |
| 80 | **47** | 1.70 | 1mo | `(*Datastore).CreateChat` ● | `internal/datastore/chat.go:126:1` |
| 87 | **47** | 1.85 | 1mo | `(*Datastore).AdminUpdateModel` ● | `internal/datastore/model.go:784:1` |
| 69 | **45** | 1.53 | 1mo | `(*Datastore).CreateChatMessage` ● | `internal/datastore/chatmessage.go:302:1` |
| 54 | **45** | 1.20 | 1mo | `(*Datastore).updateMemoryTx` | `internal/datastore/memory.go:566:1` |
| 85 | **45** | 1.89 | 1mo | `readComments` ● | `internal/officecomments/docx/parts.go:84:1` |
| 54 | **43** | 1.26 | 1mo | `NewConfig` | `internal/server/config.go:226:1` |

## The series

| Date | Source | Functions | Cyclomatic mean | Cognitive mean | CC > 30 | Duplicated | Go source lines |
|---|---|---|---|---|---|---|---|
| 2025-09-30 | predecessor † | 178 | 6.65 | 8.56 | 0 | 51.6% | 8,857 |
| 2025-10-31 | predecessor † | 225 | 6.50 | 8.70 | 1 | 46.4% | 11,201 |
| 2025-11-30 | predecessor † | 286 | 5.84 | 7.88 | 1 | 42.2% | 13,453 |
| 2025-12-31 | predecessor † | 339 | 5.77 | 7.52 | 1 | 43.0% | 15,562 |
| 2026-01-31 | predecessor † | 420 | 5.74 | 7.48 | 1 | 40.1% | 18,931 |
| 2026-02-28 | predecessor † | 420 | 5.75 | 7.51 | 1 | 40.2% | 18,970 |
| 2026-03-31 | predecessor † | 775 | 5.91 | 7.87 | 8 | 38.9% | 33,075 |
| 2026-04-30 | predecessor † | 987 | 5.88 | 7.89 | 9 | 38.4% | 40,721 |
| 2026-05-31 | predecessor † | 1,311 | 6.22 | 8.47 | 18 | 37.4% | 54,417 |
| 2026-06-30 | predecessor † | 1,462 | 6.22 | 8.48 | 19 | 37.3% | 60,531 |
| 2026-07-31 | predecessor † | 1,661 | 6.01 | 8.15 | 18 | 37.6% | 64,805 |
| 2026-08-27 | predecessor † | 1,768 | 5.99 | 7.96 | 19 | 37.0% | 67,995 |
| 2026-08-31 | this repo | 1,528 | 5.99 | 7.97 | 17 | 37.6% | 58,214 |
| 2026-09-30 | this repo | 2,034 | 5.64 | 7.38 | 23 | 35.2% | 72,824 |
| 2026-10-31 | this repo | 3,425 | 5.18 | 6.67 | 28 | 33.6% | 108,535 |
| 2026-11-30 | this repo | 4,825 | 5.22 | 6.67 | 36 | 31.4% | 146,311 |
| 2026-12-29 | this repo | 6,670 | 5.14 | 6.56 | 48 | 29.6% | 196,639 |
| 2027-01-01 | this repo | 6,835 | 5.10 | 6.50 | 47 | 29.2% | 199,465 |

**† Not verifiable from this repository.** 12 early rows were measured from the
private predecessor codebase this project was extracted from, before the
open-source release. The method and the tool versions are identical and the
commit each row came from is recorded in `history.json` — but that history is
not public, so an outside reader cannot reproduce them and should not be
asked to take them on trust. Rows marked *this repo* are reproducible from a
bare clone with `make complexity-backfill`.

The predecessor rows are carried forward by backfill rather than re-measured,
since the source is not present. They are included because dropping the first
12 months would make the series look like it started where the public history
does, which is its own kind of misleading.

At the handover the function count steps down from
1,768 to 1,528 — 240 functions that stayed in the private
codebase rather than 240 functions deleted. Both means cross that boundary
almost unchanged (5.99 → 5.99 and 7.96 → 7.97), which is the
reason the two halves are shown on one axis at all.

## How to read this, and how not to

The method is in `scripts/complexity/measure.mjs` — the exclusion table there
is the whole definition, and every number above moves if it changes.

Two warnings, both of which apply the moment anyone starts caring about these
numbers:

**Nothing here is a gate.** The job that writes this report cannot fail a
build and does not threshold anything. That is deliberate. A complexity
number used as a pass/fail turns immediately into something to route around —
the function gets split in half at an arbitrary seam, both halves score fine,
and the code is worse. The report exists to point at places worth a human
look, and a human look is allowed to conclude "that one is fine".

**These numbers stop being evidence once they are a target.** The series above
was measured for months before anyone was optimising it, which is what makes
the trend worth anything. From the first refactor undertaken *because a
function appeared in a table above*, the table is a record of work done, not
an independent observation of how the code was going anyway. Both are worth
having. They are not the same claim, and the honest version of the second one
names the list.

A function leaving the ranking is also not proof it was fixed: deleting it,
or splitting it in two, moves the number the same way a genuine simplification
does. The *Listed* column and `history.json`'s watchlist say when something
left, not why.

The useful companion is a measure nobody is tuning — fix-commit density per
file, say, or defect arrival. If complexity falls and that stays flat, the
falling number was mostly about the measurement.
