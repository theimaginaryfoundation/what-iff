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
import { renderReport, renderWorst, SCHEMA } from './report.mjs';

const REPO = path.resolve(fileURLToPath(new URL('../..', import.meta.url)));
const HISTORY = path.join(REPO, 'docs', 'complexity', 'history.json');
const REPORT = path.join(REPO, 'docs', 'complexity', 'REPORT.md');

const USAGE = `
Complexity report — cyclomatic and cognitive complexity over the Go source.

  make complexity                 rank the worst functions, write nothing
  make complexity -- --record     also append a point and rewrite the report
  make complexity-backfill        rebuild the whole series from git history

Options
  --install-tools  go install the two pinned AST analysers, then stop.
  --record         Append today's measurement to the series and write the report.
  --backfill       Rebuild the series from scratch, one point per month, from
                   the first commit. Measures each revision via 'git archive'
                   into a scratch directory; never checks anything out.
  --worst N        How many functions to rank.                      (default: 15)
  --summary PATH   Also write a short markdown digest to PATH (for a CI summary).
  --ref REF        Which ref to walk when backfilling.      (default: origin/main)
  --help           Show this.
`;

function parseArgs(argv) {
  const options = { record: false, backfill: false, installTools: false, worst: 15, summary: null, ref: 'origin/main' };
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

function readHistory() {
  if (!existsSync(HISTORY)) return { schema: SCHEMA, points: [] };
  const parsed = JSON.parse(readFileSync(HISTORY, 'utf8'));
  if (parsed.schema !== SCHEMA) {
    // Refusing beats silently mixing two methods in one table. The exclusion
    // expression defines every number in the file; a schema bump means it
    // moved, and the only correct response is a full rebuild.
    throw new Error(
      `history.json is schema ${parsed.schema}, this tool writes ${SCHEMA}. ` +
        `The measurement method changed — rebuild with 'make complexity-backfill'.`,
    );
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
    console.log(`Rebuilding the series from ${options.ref} — one point per month.`);
    const points = backfill({
      repo: REPO,
      ref: options.ref,
      until: today(),
      onPoint: (p) =>
        console.log(
          `  ${p.date}  ${String(p.cyclomatic.count).padStart(6)} functions  ` +
            `cc ${p.cyclomatic.mean.toFixed(2)}  cognit ${p.cognitive.mean.toFixed(2)}`,
        ),
    });
    writeHistory({ schema: SCHEMA, points });
    console.log(`\nWrote ${points.length} points to ${path.relative(REPO, HISTORY)}.`);
    console.log(`Run 'make complexity -- --record' to render the report from it.`);
    return;
  }

  const result = measure(REPO, { worstN: options.worst });
  const commit = describe('HEAD', REPO);

  if (!options.record) {
    console.log(renderWorst(result.worst));
    console.log(
      `\n${result.cyclomatic.count.toLocaleString('en-US')} functions · ` +
        `cyclomatic mean ${result.cyclomatic.mean.toFixed(2)} · ` +
        `cognitive mean ${result.cognitive.mean.toFixed(2)} (over ${result.cognitive.count.toLocaleString('en-US')} branching functions) · ` +
        `${result.cyclomatic.over30} functions over cyclomatic 30 · ` +
        `${(result.duplicated * 100).toFixed(1)}% duplicated lines`,
    );
    console.log(`\nNothing written. Add --record to append a point to the series.`);
    return;
  }

  const history = readHistory();
  const point = {
    date: today(),
    commit: commit.commit,
    commitDate: commit.date,
    cyclomatic: result.cyclomatic,
    cognitive: result.cognitive,
    sourceLines: result.sourceLines,
    duplicated: result.duplicated,
  };
  // Re-running on the same day replaces that day's point rather than adding a
  // second one, so a re-run of a failed job leaves one row, not two.
  const existing = history.points.findIndex((p) => p.date === point.date);
  if (existing >= 0) history.points[existing] = point;
  else history.points.push(point);
  history.points.sort((a, b) => a.date.localeCompare(b.date));
  writeHistory(history);

  mkdirSync(path.dirname(REPORT), { recursive: true });
  writeFileSync(
    REPORT,
    renderReport({
      history: history.points,
      worst: result.worst,
      generatedAt: point.date,
      commit: point.commit,
    }),
  );
  console.log(`Wrote ${path.relative(REPO, HISTORY)} (${history.points.length} points) and ${path.relative(REPO, REPORT)}.`);

  if (options.summary) {
    const prev = history.points.length > 1 ? history.points[history.points.length - 2] : null;
    writeFileSync(
      options.summary,
      `## Complexity\n\n` +
        `${result.cyclomatic.count.toLocaleString('en-US')} functions · ` +
        `cyclomatic mean ${result.cyclomatic.mean.toFixed(2)} · ` +
        `cognitive mean ${result.cognitive.mean.toFixed(2)} · ` +
        `${result.cyclomatic.over30} over cyclomatic 30 · ` +
        `${(result.duplicated * 100).toFixed(1)}% duplicated` +
        (prev ? `\n\nPrevious point ${prev.date}: cyclomatic mean ${prev.cyclomatic.mean.toFixed(2)}, ${prev.cyclomatic.over30} over 30.\n` : '\n') +
        `\n### Worst functions\n\n${renderWorst(result.worst)}\n`,
    );
  }
}

try {
  main();
} catch (err) {
  console.error(`complexity: ${err.message}`);
  process.exit(1);
}
