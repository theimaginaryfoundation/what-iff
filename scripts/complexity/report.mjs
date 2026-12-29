/**
 * Render the committed report.
 *
 * The report is markdown in the repository rather than a dashboard somewhere
 * because the useful version of this number is the one you can diff. A
 * dashboard shows today; `git log -p docs/complexity/REPORT.md` shows the
 * month the tail doubled and which pull request was open at the time.
 */

export const SCHEMA = 1;

const PCT = (x) => `${(x * 100).toFixed(1)}%`;

/** Signed delta, or an em dash when there is nothing to compare against. */
export function delta(now, before, digits = 2) {
  if (before == null || !Number.isFinite(before)) return '—';
  const d = now - before;
  if (Math.abs(d) < 10 ** -digits / 2) return '±0';
  const magnitude =
    digits === 0
      ? Math.abs(d).toLocaleString('en-US')
      : Math.abs(d).toFixed(digits);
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
  return table(
    ['Date', 'Functions', 'Cyclomatic mean', 'Cognitive mean', 'CC > 30', 'Duplicated lines', 'Source lines'],
    history.map((r) => [
      r.date,
      r.cyclomatic.count.toLocaleString('en-US'),
      r.cyclomatic.mean.toFixed(2),
      r.cognitive.mean.toFixed(2),
      String(r.cyclomatic.over30),
      PCT(r.duplicated),
      r.sourceLines.toLocaleString('en-US'),
    ]),
  );
}

export function renderWorst(worst) {
  return table(
    ['Cognitive', 'Cyclomatic', 'Ratio', 'Function', 'Location'],
    worst.map((w) => [
      String(w.cognitive),
      w.cyclomatic == null ? '—' : String(w.cyclomatic),
      w.ratio == null ? '—' : w.ratio.toFixed(2),
      `\`${w.func}\``,
      `\`${w.pos}\``,
    ]),
  );
}

export function renderReport({ history, worst, generatedAt, commit }) {
  const now = history[history.length - 1];
  const prev = history.length > 1 ? history[history.length - 2] : null;

  return `# Complexity report

Generated ${generatedAt} from \`${commit.slice(0, 12)}\`.
Regenerate with \`make complexity\`; the whole series rebuilds with
\`make complexity-backfill\`.

## Now

| | Value | Since last point |
|---|---|---|
| Functions | ${now.cyclomatic.count.toLocaleString('en-US')} | ${delta(now.cyclomatic.count, prev?.cyclomatic.count, 0)} |
| Cyclomatic complexity, mean | ${now.cyclomatic.mean.toFixed(2)} | ${delta(now.cyclomatic.mean, prev?.cyclomatic.mean)} |
| Cognitive complexity, mean | ${now.cognitive.mean.toFixed(2)} | ${delta(now.cognitive.mean, prev?.cognitive.mean)} |
| Functions over cyclomatic 30 | ${now.cyclomatic.over30} | ${delta(now.cyclomatic.over30, prev?.cyclomatic.over30, 0)} |
| Duplicated source lines | ${PCT(now.duplicated)} | ${delta(now.duplicated * 100, prev == null ? null : prev.duplicated * 100, 1)} pt |
| Go source lines | ${now.sourceLines.toLocaleString('en-US')} | ${delta(now.sourceLines, prev?.sourceLines, 0)} |

The two means are over different populations, so compare each to its own
history and never to the other. \`gocyclo\` scores every function with a floor
of 1, over all ${now.cyclomatic.count.toLocaleString('en-US')} of them.
\`gocognit\` gives a straight-line function 0 and omits it, so its mean is over
the ${now.cognitive.count.toLocaleString('en-US')} functions that branch at
all.

## Worst functions by cognitive complexity

Ranked by cognitive rather than cyclomatic complexity, because cyclomatic
alone promotes wide flat dispatch — a long \`switch\` is not what anyone means
by a function that is hard to work in. The ratio is the tell: near 1.0 is flat
fan-out and usually fine to leave alone; above about 1.8 means the same number
of branches are stacked inside each other.

${renderWorst(worst)}

## The series

${renderSeries(history)}

Earlier history exists but is not here: this repository is the open-source
continuation of a private one, and the series above starts at the first public
commit. The measurement method is the same either side of that line.

## How to read this, and how not to

The method is in \`scripts/complexity/measure.mjs\` — the exclusion expression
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
`;
}
