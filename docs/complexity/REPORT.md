# Complexity report

Generated 2026-12-29 from `456cc46b7ccc`.
Regenerate with `make complexity`; the whole series rebuilds with
`make complexity-backfill`.

## Now

| | Value | Since last point |
|---|---|---|
| Functions | 6,670 | +1,845 |
| Cyclomatic complexity, mean | 5.14 | −0.08 |
| Cognitive complexity, mean | 6.56 | −0.11 |
| Functions over cyclomatic 30 | 48 | +12 |
| Duplicated source lines | 29.6% | −1.8 pt |
| Go source lines | 80,656 | +20,159 |

The two means are over different populations, so compare each to its own
history and never to the other. `gocyclo` scores every function with a floor
of 1, over all 6,670 of them.
`gocognit` gives a straight-line function 0 and omits it, so its mean is over
the 5,361 functions that branch at
all.

## Worst functions by cognitive complexity

Ranked by cognitive rather than cyclomatic complexity, because cyclomatic
alone promotes wide flat dispatch — a long `switch` is not what anyone means
by a function that is hard to work in. The ratio is the tell: near 1.0 is flat
fan-out and usually fine to leave alone; above about 1.8 means the same number
of branches are stacked inside each other.

| Cognitive | Cyclomatic | Ratio | Function | Location |
|---|---|---|---|---|
| 113 | 57 | 1.98 | `(*Datastore).UpdateChat` | `internal/datastore/chat.go:887:1` |
| 111 | 74 | 1.50 | `(*agentJobUpdater).update` | `internal/agent/update_agent_job_tool.go:122:1` |
| 108 | 48 | 2.25 | `(*Handler).runAccountImport` | `internal/handlers/accountexport/import.go:193:1` |
| 88 | 55 | 1.60 | `(*Agent).generateImageTool` | `internal/agent/generate_image_tool.go:143:1` |
| 87 | 47 | 1.85 | `(*Datastore).AdminUpdateModel` | `internal/datastore/model.go:782:1` |
| 87 | 57 | 1.53 | `(*Handler).UpdateAgentJob` | `internal/handlers/agentjob/update.go:43:1` |
| 85 | 36 | 2.36 | `(*Datastore).ExportChat` | `internal/datastore/chatexport.go:26:1` |
| 80 | 47 | 1.70 | `(*Datastore).CreateChat` | `internal/datastore/chat.go:125:1` |
| 78 | 43 | 1.81 | `readComments` | `internal/officecomments/docx/parts.go:81:1` |
| 77 | 66 | 1.17 | `(*Handler).UpdateMCPServer` | `internal/handlers/mcpserver/handler.go:471:1` |
| 71 | 58 | 1.22 | `(*Service).runInbound` | `internal/discordrelay/inbound.go:20:1` |
| 69 | 45 | 1.53 | `(*Datastore).CreateChatMessage` | `internal/datastore/chatmessage.go:302:1` |
| 69 | 40 | 1.73 | `(*Datastore).UpdateRitual` | `internal/datastore/ritual.go:461:1` |
| 68 | 39 | 1.74 | `main` | `cmd/buzz-rig/main.go:44:1` |
| 68 | 42 | 1.62 | `New` | `internal/drawio/layout.go:63:1` |

## The series

| Date | Functions | Cyclomatic mean | Cognitive mean | CC > 30 | Duplicated lines | Source lines |
|---|---|---|---|---|---|---|
| 2026-08-31 | 1,528 | 5.99 | 7.97 | 17 | 37.6% | 24,870 |
| 2026-09-30 | 2,034 | 5.64 | 7.38 | 23 | 35.2% | 31,031 |
| 2026-10-31 | 3,425 | 5.18 | 6.67 | 28 | 33.6% | 45,333 |
| 2026-11-30 | 4,825 | 5.22 | 6.67 | 36 | 31.4% | 60,497 |
| 2026-12-29 | 6,670 | 5.14 | 6.56 | 48 | 29.6% | 80,656 |

Earlier history exists but is not here: this repository is the open-source
continuation of a private one, and the series above starts at the first public
commit. The measurement method is the same either side of that line.

## How to read this, and how not to

The method is in `scripts/complexity/measure.mjs` — the exclusion expression
there is the whole definition, and every number above moves if it changes.

Two warnings, both of which apply the moment anyone starts caring about these
numbers:

**Nothing here is a gate.** The job that writes this report cannot fail a
build and does not threshold anything. That is deliberate. A complexity
number used as a pass/fail turns immediately into something to route around —
the function gets split in half at an arbitrary seam, both halves score fine,
and the code is worse. The report exists to point at places worth a human
look, and a human look is allowed to conclude "that one is fine".

**These numbers stop being evidence once they are a target.** The series above
was measured for fifteen months before anyone was optimising it, which is what
makes the trend worth anything. From the first refactor undertaken *because a
function appeared in the table above*, the table is a record of work done, not
an independent observation of how the code was going anyway. Both are worth
having. They are not the same claim, and the honest version of the second one
names the list.

The useful companion is a measure nobody is tuning — fix-commit density per
file, say, or defect arrival. If complexity falls and that stays flat, the
falling number was mostly about the measurement.
