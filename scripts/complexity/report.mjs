/**
 * Render the committed report.
 *
 * The report is markdown in the repository rather than a dashboard somewhere
 * because the useful version of this number is the one you can diff. A
 * dashboard shows today; `git log -p docs/complexity/REPORT.md` shows the
 * month the tail doubled and which pull request was open at the time.
 */

import { monthsListed } from './watchlist.mjs';

export const SCHEMA = 4;

/** Rows measured from a predecessor repository carry this marker. */
export const PRIOR_SOURCE = 'predecessor';

const PCT = (x) => `${(x * 100).toFixed(1)}%`;

/** Signed delta, or an em dash when there is nothing to compare against. */
export function delta(now, before, digits = 2) {
  if (before == null || !Number.isFinite(before)) return '—';
  const d = now - before;
  if (Math.abs(d) < 10 ** -digits / 2) return '±0';
  const magnitude = digits === 0 ? Math.abs(d).toLocaleString('en-US') : Math.abs(d).toFixed(digits);
  return `${d > 0 ? '+' : '−'}${magnitude}`;
}

function table(headers, rows) {
  return [
    `| ${headers.join(' | ')} |`,
    `|${headers.map(() => '---').join('|')}|`,
    ...rows.map((r) => `| ${r.join(' | ')} |`),
  ].join('\n');
}

export function renderSeries(history) {
  const anyPrior = history.some((r) => r.source === PRIOR_SOURCE);
  return table(
    [
      'Date',
      ...(anyPrior ? ['Source'] : []),
      'Functions',
      'Cyclomatic mean',
      'Cognitive mean',
      'CC > 30',
      'Duplicated',
      'Go source lines',
    ],
    history.map((r) => [
      r.date,
      ...(anyPrior ? [r.source === PRIOR_SOURCE ? 'predecessor †' : 'this repo'] : []),
      r.cyclomatic.count.toLocaleString('en-US'),
      r.cyclomatic.mean.toFixed(2),
      r.cognitive.mean.toFixed(2),
      String(r.cyclomatic.over30),
      PCT(r.duplicated),
      r.sourceLines.toLocaleString('en-US'),
    ]),
  );
}

/**
 * One ranking table.
 *
 * `scoredBy` names the column the rows are sorted on, because the two
 * rankings are otherwise identical in shape and a reader landing on the
 * second one needs to know which number put it there.
 */
export function renderRanking(rows, { scoredBy, asOf, watchlist = {} } = {}) {
  const anySince = Boolean(asOf) && rows.some((r) => watchlist[r.id]?.firstSeen);
  return table(
    ['Cognitive', 'Cyclomatic', 'Ratio', ...(anySince ? ['Listed'] : []), 'Function', 'Location'],
    rows.map((r) => {
      const mark = r.inBoth ? ' ●' : '';
      const first = watchlist[r.id]?.firstSeen;
      const months = first ? monthsListed(first, asOf) : null;
      return [
        scoredBy === 'cognitive' ? `**${r.cognitive ?? '—'}**` : String(r.cognitive ?? '—'),
        scoredBy === 'cyclomatic' ? `**${r.cyclomatic ?? '—'}**` : String(r.cyclomatic ?? '—'),
        r.ratio == null ? '—' : r.ratio.toFixed(2),
        ...(anySince ? [months == null ? '—' : months === 0 ? 'new' : `${months}mo`] : []),
        `\`${r.func}\`${mark}`,
        `\`${r.pos}\``,
      ];
    }),
  );
}

/**
 * The step in the function count where one repository hands over to the
 * next.
 *
 * Worth spelling out, because the count drops across the split and a reader
 * scanning the table will otherwise read that as a month of deletion. It is
 * code that stayed behind, not code that went away — and the means barely
 * move across the same boundary, which is the actual evidence that the two
 * halves of the series are measuring comparable material.
 */
function handoverNote(history) {
  const i = history.findIndex((r) => r.source !== PRIOR_SOURCE);
  if (i < 1) return '';
  const before = history[i - 1];
  const after = history[i];
  const drop = before.cyclomatic.count - after.cyclomatic.count;
  if (drop <= 0) return '';
  return `
At the handover the function count steps down from
${before.cyclomatic.count.toLocaleString('en-US')} to ${after.cyclomatic.count.toLocaleString('en-US')} — ${drop.toLocaleString('en-US')} functions that stayed in the private
codebase rather than ${drop.toLocaleString('en-US')} functions deleted. Both means cross that boundary
almost unchanged (${before.cyclomatic.mean.toFixed(2)} → ${after.cyclomatic.mean.toFixed(2)} and ${before.cognitive.mean.toFixed(2)} → ${after.cognitive.mean.toFixed(2)}), which is the
reason the two halves are shown on one axis at all.
`;
}

export function renderReport({ history, worst, watchlist = {}, generatedAt, commit }) {
  const now = history[history.length - 1];
  const prev = history.length > 1 ? history[history.length - 2] : null;
  const priors = history.filter((r) => r.source === PRIOR_SOURCE);

  return `# Complexity report

Generated ${generatedAt} from \`${commit.slice(0, 12)}\`.
Regenerate with \`make complexity\`; record a new point with
\`make complexity ARGS="--record"\`.

## Now

| | Value | Since last point |
|---|---|---|
| Functions | ${now.cyclomatic.count.toLocaleString('en-US')} | ${delta(now.cyclomatic.count, prev?.cyclomatic.count, 0)} |
| Cyclomatic complexity, mean | ${now.cyclomatic.mean.toFixed(2)} | ${delta(now.cyclomatic.mean, prev?.cyclomatic.mean)} |
| Cognitive complexity, mean | ${now.cognitive.mean.toFixed(2)} | ${delta(now.cognitive.mean, prev?.cognitive.mean)} |
| Functions over cyclomatic 30 | ${now.cyclomatic.over30} | ${delta(now.cyclomatic.over30, prev?.cyclomatic.over30, 0)} |
| Duplicated lines | ${PCT(now.duplicated)} | ${delta(now.duplicated * 100, prev == null ? null : prev.duplicated * 100, 1)} pt |
| Go source lines | ${now.sourceLines.toLocaleString('en-US')} | ${delta(now.sourceLines, prev?.sourceLines, 0)} |

*Go source lines* counts every line of the measured files. The duplication
percentage is over a smaller set — the ${now.comparedLines.toLocaleString('en-US')} lines longer than 20 characters
that are not \`//\` comments — because a Go tree is full of \`}\` and
\`if err != nil {\`, and counting those as duplicates would put the fraction
near 1.0 in any repository and measure nothing.

The two means are over different populations, so compare each to its own
history and never to the other. \`gocyclo\` scores every function with a floor
of 1, over all ${now.cyclomatic.count.toLocaleString('en-US')} of them.
\`gocognit\` gives a straight-line function 0 and omits it, so its mean is over
the ${now.cognitive.count.toLocaleString('en-US')} functions that branch at all.

## Worst functions

Two rankings, because the two measures disagree and the disagreement is the
useful part. **Both tables are ordered by their own score**; the ratio is an
annotation, not the sort key. It tells you what *kind* of work a function is,
not how urgent it is:

- **Ratio near 1.0** — wide flat dispatch. A long \`switch\` or a validation
  chain. Scores high on cyclomatic, usually fine to read, often fine to leave.
- **Ratio above ~1.8** — the same branches stacked inside each other. This is
  what people mean by a function that is hard to work in.

A **●** marks a function in both top ${worst.byCognitive.length}. ${worst.inBoth === 0 ? 'Nothing is in both this time.' : `${worst.inBoth} ${worst.inBoth === 1 ? 'function is' : 'functions are'} — neither measure forgives those.`}
The *Listed* column is how long a function has been in one of these tables,
which is a different question from how bad it is.

### By cognitive complexity

${renderRanking(worst.byCognitive, { scoredBy: 'cognitive', asOf: generatedAt, watchlist })}

### By cyclomatic complexity

${renderRanking(worst.byCyclomatic, { scoredBy: 'cyclomatic', asOf: generatedAt, watchlist })}

## The series

${renderSeries(history)}
${
  priors.length
    ? `
**† Not verifiable from this repository.** ${priors.length} early ${priors.length === 1 ? 'row was' : 'rows were'} measured from the
private predecessor codebase this project was extracted from, before the
open-source release. The method and the tool versions are identical and the
commit each row came from is recorded in \`history.json\` — but that history is
not public, so an outside reader cannot reproduce ${priors.length === 1 ? 'it' : 'them'} and should not be
asked to take ${priors.length === 1 ? 'it' : 'them'} on trust. Rows marked *this repo* are reproducible from a
bare clone with \`make complexity-backfill\`.

The predecessor rows are carried forward by backfill rather than re-measured,
since the source is not present. They are included because dropping the first
${priors.length === 1 ? 'month' : `${priors.length} months`} would make the series look like it started where the public history
does, which is its own kind of misleading.
${handoverNote(history)}`
    : ''
}
## How to read this, and how not to

The method is in \`scripts/complexity/measure.mjs\` — the exclusion table there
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
does. The *Listed* column and \`history.json\`'s watchlist say when something
left, not why.

The useful companion is a measure nobody is tuning — fix-commit density per
file, say, or defect arrival. If complexity falls and that stays flat, the
falling number was mostly about the measurement.
`;
}
