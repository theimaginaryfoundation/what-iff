#!/usr/bin/env node
/**
 * `make complexity` — where the hard-to-work-in functions are.
 *
 * Reads the working tree, prints a ranking, writes nothing. About two seconds
 * and no dependencies beyond the two Go tools, because a report you have to
 * schedule time for is a report nobody opens mid-refactor.
 *
 * `--record` is the other mode: the same measurement, appended to a committed
 * series and rendered into docs/complexity/REPORT.md. That is what the
 * monthly workflow runs, and the only mode that writes to the repository.
 */

import { mkdirSync, readFileSync, writeFileSync, existsSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { execFileSync } from 'node:child_process';
import { measure, TOOLS } from './measure.mjs';
import { backfill, describe } from './revisions.mjs';
import { renderRanking, renderReport, PRIOR_SOURCE, SCHEMA } from './report.mjs';
import { mergeWatchlist } from './watchlist.mjs';

const REPO = path.resolve(fileURLToPath(new URL('../..', import.meta.url)));
const HISTORY = path.join(REPO, 'docs', 'complexity', 'history.json');
const REPORT = path.join(REPO, 'docs', 'complexity', 'REPORT.md');

const USAGE = `
Complexity report — cyclomatic and cognitive complexity over the Go source.

  make complexity                      rank the worst functions, write nothing
  make complexity ARGS="--record"      also append a point and rewrite the report
  make complexity-backfill             rebuild the series from git history

Flags reach this tool through make's ARGS variable. 'make complexity --record'
asks make to build a target called '--record' and fails; the quoted ARGS form
above is the one that works.

Options
  --install-tools  go install the two pinned AST analysers, then stop.
  --record         Append today's measurement to the series and write the report.
  --backfill       Rebuild the series from scratch, one point per month, from
                   the first commit. Measures each revision via 'git archive'
                   into a scratch directory; never checks anything out.
  --prior PATH     A local clone of a predecessor repository to measure before
                   this one, extending the series back past the first commit
                   here. Repeatable. Backfill carries existing predecessor rows
                   forward when this is not given, rather than dropping them.
  --worst N        How many functions to rank, per ranking.          (default: 15)
  --summary PATH   Also write a short markdown digest to PATH (for a CI summary).
  --ref REF        Which ref to walk when backfilling.      (default: origin/main)
  --help           Show this.
`;

function parseArgs(argv) {
  const options = {
    record: false,
    backfill: false,
    installTools: false,
    worst: 15,
    summary: null,
    ref: 'origin/main',
    priors: [],
  };
  for (let i = 0; i < argv.length; i++) {
    // `--` is what fingers type after a make target's ARGS; make and npm each
    // eat at most one, so it routinely arrives here as a literal argument.
    if (argv[i] === '--') continue;
    const [flag, inline] =
      argv[i].startsWith('--') && argv[i].includes('=')
        ? [argv[i].slice(0, argv[i].indexOf('=')), argv[i].slice(argv[i].indexOf('=') + 1)]
        : [argv[i], null];
    const value = () => inline ?? argv[++i];
    switch (flag) {
      case '--install-tools': options.installTools = true; break;
      case '--record': options.record = true; break;
      case '--backfill': options.backfill = true; break;
      case '--prior': options.priors.push(value()); break;
      case '--worst': options.worst = Number(value()); break;
      case '--summary': options.summary = value(); break;
      case '--ref': options.ref = value(); break;
      case '--help': case '-h': console.log(USAGE); process.exit(0); break;
      default:
        console.error(`unknown option: ${flag}`);
        console.error(USAGE);
        process.exit(2);
    }
  }
  if (!Number.isInteger(options.worst) || options.worst < 1) {
    console.error('--worst takes a positive whole number');
    process.exit(2);
  }
  return options;
}

/**
 * `tolerateSchema` is for backfill, and only backfill.
 *
 * A schema mismatch tells every other mode to stop, because mixing two
 * measurement methods in one table is the failure this guards against. But
 * the remedy it points at is backfill — so if backfill also refuses, the
 * tool has bricked itself and the instruction in its own error message is
 * a dead end. Backfill rebuilds every row it can anyway; all it needs from
 * the old file is the rows it cannot.
 */
function readHistory({ tolerateSchema = false } = {}) {
  if (!existsSync(HISTORY)) return { schema: SCHEMA, points: [], watchlist: {} };
  let parsed;
  try {
    parsed = JSON.parse(readFileSync(HISTORY, 'utf8'));
  } catch (err) {
    // A raw SyntaxError here names a byte offset and nothing a reader can
    // act on. The realistic cause is a half-resolved merge conflict in a
    // generated file, and the fix is always the same.
    throw new Error(
      `docs/complexity/history.json is not valid JSON (${err.message}). ` +
        `It is generated — resolve it by rebuilding with 'make complexity-backfill' ` +
        `rather than by hand.`,
    );
  }
  if (parsed.schema !== SCHEMA) {
    // Refusing beats silently mixing two methods in one table. The exclusion
    // table defines every number in the file; a schema bump means it moved,
    // and the only correct response is a full rebuild.
    if (!tolerateSchema) {
      throw new Error(
        `history.json is schema ${parsed.schema}, this tool writes ${SCHEMA}. ` +
          `The measurement method changed — rebuild with 'make complexity-backfill'.`,
      );
    }
    console.warn(
      `complexity: history.json is schema ${parsed.schema}, this tool writes ${SCHEMA}. ` +
        `Rebuilding. Rows that cannot be re-measured here are dropped rather than carried ` +
        `forward on the old method — pass --prior <path to a clone> to rebuild those too.`,
    );
    return { schema: SCHEMA, points: [], watchlist: parsed.watchlist ?? {} };
  }
  return parsed;
}

function writeHistory(history) {
  mkdirSync(path.dirname(HISTORY), { recursive: true });
  writeFileSync(HISTORY, `${JSON.stringify(history, null, 2)}\n`);
}

function today() {
  return new Date().toISOString().slice(0, 10);
}

function main() {
  const options = parseArgs(process.argv.slice(2));

  if (options.installTools) {
    // Versions live in measure.mjs beside the method they belong to, so the
    // Makefile and the workflow both reach them through here rather than
    // keeping a second copy that drifts.
    for (const [name, { module, version }] of Object.entries(TOOLS)) {
      console.log(`go install ${module}@${version}`);
      execFileSync('go', ['install', `${module}@${version}`], { stdio: 'inherit' });
      console.log(`  installed ${name} ${version}`);
    }
    return;
  }

  if (options.backfill) {
    const existing = readHistory({ tolerateSchema: true });
    for (const dir of options.priors) {
      if (!existsSync(dir)) throw new Error(`--prior ${dir}: no such directory`);
    }

    console.log(`Rebuilding the series from ${options.ref} — one point per month.`);
    const measured = backfill({
      repo: REPO,
      ref: options.ref,
      until: today(),
      priors: options.priors.map((dir) => ({ path: path.resolve(dir), source: PRIOR_SOURCE })),
      onPoint: (p) =>
        console.log(
          `  ${p.date}  ${p.source === PRIOR_SOURCE ? '†' : ' '} ` +
            `${String(p.cyclomatic.count).padStart(6)} functions  ` +
            `cc ${p.cyclomatic.mean.toFixed(2)}  cognit ${p.cognitive.mean.toFixed(2)}`,
        ),
    });

    // Rows measured from a predecessor repository cannot be rebuilt without
    // a clone of it, and a backfill run without --prior must not quietly
    // delete them — that would turn "I reran the tool" into "the series now
    // starts later than it did", with no error anywhere.
    const rebuilt = new Set(measured.map((p) => p.commit));
    const carried = existing.points.filter(
      (p) => p.source === PRIOR_SOURCE && !rebuilt.has(p.commit),
    );
    const points = [...carried, ...measured].sort((a, b) => a.date.localeCompare(b.date));
    if (carried.length) {
      console.log(
        `\nCarried forward ${carried.length} point(s) measured from a predecessor repository ` +
          `(not present here). Pass --prior <path to a clone> to re-measure them.`,
      );
    }

    writeHistory({ schema: SCHEMA, points, watchlist: existing.watchlist ?? {} });
    console.log(`\nWrote ${points.length} points to ${path.relative(REPO, HISTORY)}.`);
    console.log(`Run 'make complexity ARGS="--record"' to render the report from it.`);
    return;
  }

  const result = measure(REPO, { worstN: options.worst });
  const commit = describe('HEAD', REPO);

  if (!options.record) {
    console.log('By cognitive complexity:\n');
    console.log(renderRanking(result.worst.byCognitive, { scoredBy: 'cognitive' }));
    console.log('\nBy cyclomatic complexity:\n');
    console.log(renderRanking(result.worst.byCyclomatic, { scoredBy: 'cyclomatic' }));
    console.log(
      `\n● in both rankings: ${result.worst.inBoth}`,
    );
    console.log(
      `\n${result.cyclomatic.count.toLocaleString('en-US')} functions · ` +
        `cyclomatic mean ${result.cyclomatic.mean.toFixed(2)} · ` +
        `cognitive mean ${result.cognitive.mean.toFixed(2)} (over ${result.cognitive.count.toLocaleString('en-US')} branching functions) · ` +
        `${result.cyclomatic.over30} functions over cyclomatic 30 · ` +
        `${(result.duplicated * 100).toFixed(1)}% duplicated (of ${result.comparedLines.toLocaleString("en-US")} compared lines)`,
    );
    console.log(`\nNothing written. Run 'make complexity ARGS="--record"' to append a point.`);
    return;
  }

  const history = readHistory();
  const date = today();
  const point = {
    date,
    source: 'this-repository',
    commit: commit.commit,
    commitDate: commit.date,
    cyclomatic: result.cyclomatic,
    cognitive: result.cognitive,
    sourceLines: result.sourceLines,
    comparedLines: result.comparedLines,
    duplicated: result.duplicated,
  };
  // Re-running on the same day replaces that day's point rather than adding a
  // second one, so a re-run of a failed job leaves one row, not two.
  const already = history.points.findIndex((p) => p.date === point.date);
  if (already >= 0) history.points[already] = point;
  else history.points.push(point);
  history.points.sort((a, b) => a.date.localeCompare(b.date));

  // Both rankings feed one watchlist: a function is being tracked if either
  // measure put it there, and it keeps one firstSeen either way.
  const { watchlist, arrived, left } = mergeWatchlist(
    history.watchlist,
    [...result.worst.byCognitive, ...result.worst.byCyclomatic],
    date,
  );
  history.watchlist = watchlist;
  writeHistory(history);

  mkdirSync(path.dirname(REPORT), { recursive: true });
  writeFileSync(
    REPORT,
    renderReport({
      history: history.points,
      worst: result.worst,
      watchlist,
      generatedAt: date,
      commit: point.commit,
    }),
  );
  console.log(
    `Wrote ${path.relative(REPO, HISTORY)} (${history.points.length} points) and ${path.relative(REPO, REPORT)}.`,
  );
  console.log(`Watchlist: ${arrived.length} new, ${left.length} no longer ranked.`);

  if (options.summary) {
    const prev = history.points.length > 1 ? history.points[history.points.length - 2] : null;
    const names = (rows) => rows.map((r) => `\`${r.func}\``).join(', ');
    writeFileSync(
      options.summary,
      `## Complexity\n\n` +
        `${result.cyclomatic.count.toLocaleString('en-US')} functions · ` +
        `cyclomatic mean ${result.cyclomatic.mean.toFixed(2)} · ` +
        `cognitive mean ${result.cognitive.mean.toFixed(2)} · ` +
        `${result.cyclomatic.over30} over cyclomatic 30 · ` +
        `${result.sourceLines.toLocaleString('en-US')} Go source lines\n\n` +
        // Spelled out because this digest becomes the pull request body, and
        // a bare "29.6% duplicated" next to a source-line total reads as a
        // percentage of that total. It is not: the denominator excludes
        // short lines and comments, and is well under half the size.
        `${(result.duplicated * 100).toFixed(1)}% duplicated, measured over the ` +
        `${result.comparedLines.toLocaleString('en-US')} lines longer than 20 characters that are not \`//\` comments ` +
        `(not over all ${result.sourceLines.toLocaleString('en-US')} source lines).\n` +
        (prev
          ? `\nPrevious point ${prev.date}: cyclomatic mean ${prev.cyclomatic.mean.toFixed(2)}, ${prev.cyclomatic.over30} over 30.\n`
          : '') +
        (arrived.length ? `\n**New to the ranking:** ${names(arrived)}\n` : '') +
        (left.length ? `\n**No longer ranked:** ${names(left)} (deleted, split or simplified — the tool cannot tell which)\n` : '') +
        `\n### By cognitive complexity\n\n${renderRanking(result.worst.byCognitive, { scoredBy: 'cognitive', asOf: date, watchlist })}\n` +
        `\n### By cyclomatic complexity\n\n${renderRanking(result.worst.byCyclomatic, { scoredBy: 'cyclomatic', asOf: date, watchlist })}\n`,
    );
  }
}

try {
  main();
} catch (err) {
  console.error(`complexity: ${err.message}`);
  process.exit(1);
}
