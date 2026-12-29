/**
 * Measure Go complexity over a source tree.
 *
 * Two numbers, because they disagree in a useful way. Cyclomatic complexity
 * counts branches; cognitive complexity weights them by nesting depth. A
 * function that dispatches on twenty flat cases scores high on the first and
 * low on the second, and is usually fine to read. A function that scores high
 * on both is the one nobody wants to open. The ratio between them is the
 * discriminator, which is why both are collected rather than just the cheaper
 * one.
 *
 * Both tools are AST-only: they parse source and never build it. That is what
 * makes a historical revision measurable without resolving its dependencies,
 * and it is why `backfill` can reconstruct the whole series from git alone.
 */

import { execFileSync } from 'node:child_process';
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';
import os from 'node:os';

/** Pinned so a tool release cannot silently move the series under us. */
export const TOOLS = {
  gocyclo: { module: 'github.com/fzipp/gocyclo/cmd/gocyclo', version: 'v0.6.0' },
  gocognit: { module: 'github.com/uudashr/gocognit/cmd/gocognit', version: 'v1.3.0' },
};

/**
 * What is excluded from every measurement.
 *
 * This table IS the method. Change it and every number the tool reports
 * moves, silently breaking comparability with every row already committed to
 * history.json — so if it must change, bump SCHEMA and re-run `backfill`
 * rather than letting old and new rows sit in one table.
 *
 * Excluded, and why:
 *   ent/           Ent ORM output. Not checked in (see .gitignore), generated
 *                  from ent/schema. This also excludes the hand-written
 *                  schema files, which slightly understates authored code —
 *                  kept that way because the published series was measured
 *                  this way and consistency beats a marginally better rule.
 *   openapi/       Generated API client/server stubs.
 *   mocks/         Generated test doubles.
 *   generated/     Any directory explicitly named for its contents.
 *   node_modules/  Never ours.
 *   *_test.go      Test code. Measured separately by its own ratio; mixing it
 *                  in lets a big table-driven test look like a complex
 *                  function.
 *   *_gen.go, *.pb.go, zz_generated*.go
 *                  The three generated-file naming conventions in use here.
 *
 * Note what is NOT excluded: a *file* whose name merely contains "generated",
 * such as internal/agent/generated_file_save.go, which is hand-written code
 * about saving generated files. An earlier substring match dropped it, and
 * moved three functions.
 */
export const EXCLUDED_DIRS = ['ent', 'openapi', 'mocks', 'generated', 'node_modules'];
export const EXCLUDED_SUFFIXES = ['_test.go', '.pb.go', '_gen.go'];
export const EXCLUDED_PREFIXES = ['zz_generated'];

const SEP = '[\\\\/]';
const escape = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

/**
 * The same table as a Go regexp, for the two analysers' `-ignore` flag.
 *
 * Derived rather than written out so the walk below and the tools cannot
 * drift apart — a divergence would mean the duplication fraction and the
 * complexity scores were computed over different sets of files, which is
 * exactly the sort of difference that produces a plausible wrong number
 * instead of an error.
 *
 * The separator class is `[\\/]`, both slashes, because the tools report
 * host-native paths and a Windows run yields `internal\foo\bar.go`. Go's
 * regexp reads `[\/]` as a class containing only the forward slash, so the
 * obvious-looking version matches nothing on Windows and quietly lets
 * generated code into the sample.
 */
export const EXCLUDE_RE = [
  `(^|${SEP})(${EXCLUDED_DIRS.join('|')})${SEP}`,
  ...EXCLUDED_PREFIXES.map((p) => `(^|${SEP})${escape(p)}[^\\\\/]*\\.go$`),
  ...EXCLUDED_SUFFIXES.map((s) => `${escape(s)}$`),
].join('|');

/** The same table, as predicates for our own file walk. */
export const isExcludedDir = (name) => EXCLUDED_DIRS.includes(name);
export const isExcludedFile = (basename) =>
  EXCLUDED_SUFFIXES.some((s) => basename.endsWith(s)) ||
  EXCLUDED_PREFIXES.some((p) => basename.startsWith(p) && basename.endsWith('.go'));

/**
 * Resolve a tool binary: PATH first, then GOPATH/bin, which is where
 * `go install` puts it and which is not always on PATH in a shell that was
 * open before Go was set up.
 */
export function resolveTool(name) {
  const exe = process.platform === 'win32' ? `${name}.exe` : name;
  try {
    execFileSync(exe, ['-h'], { stdio: 'ignore' });
    return exe;
  } catch {
    // -h exits non-zero on both tools; a missing binary throws ENOENT, which
    // is the case we actually care about. Anything else means it ran.
  }
  let gobin = process.env.GOBIN;
  if (!gobin) {
    const gopath =
      process.env.GOPATH ||
      (() => {
        try {
          return execFileSync('go', ['env', 'GOPATH'], { encoding: 'utf8' }).trim();
        } catch {
          return path.join(os.homedir(), 'go');
        }
      })();
    gobin = path.join(gopath, 'bin');
  }
  const candidate = path.join(gobin, exe);
  if (existsSync(candidate)) return candidate;

  const { module, version } = TOOLS[name];
  throw new Error(
    `${name} not found on PATH or in ${gobin}.\n` +
      `Install the pinned version:\n  go install ${module}@${version}\n` +
      `(\`make complexity-tools\` installs both.)`,
  );
}

/**
 * Top-level directories to hand the tools.
 *
 * Scanning "." instead would be simpler and wrong: nested git worktrees live
 * under .claude/worktrees/ and are present on disk but not part of this tree,
 * so a bare "." counts some functions several times over. Listing real
 * top-level directories skips every dot-directory by construction.
 */
export function goRoots(dir) {
  return readdirSync(dir, { withFileTypes: true })
    .filter((e) => e.isDirectory() && !e.name.startsWith('.') && e.name !== 'node_modules')
    .map((e) => e.name)
    .filter((name) => hasGoFile(path.join(dir, name)))
    .sort();
}

function hasGoFile(dir) {
  for (const e of readdirSync(dir, { withFileTypes: true })) {
    if (e.isDirectory()) {
      if (!e.name.startsWith('.') && hasGoFile(path.join(dir, e.name))) return true;
    } else if (e.name.endsWith('.go')) return true;
  }
  return false;
}

/**
 * Run one tool and return its per-function rows.
 *
 * Output format is the same for both: `<score> <package> <function> <pos>`.
 * Both exit non-zero when a threshold flag matches, and gocognit writes an
 * advisory note about unresolved recursion to stderr on most runs — neither
 * is a failure, so stdout is read in both cases and stderr is discarded.
 */
export function runTool(bin, roots, cwd) {
  let out = '';
  try {
    out = execFileSync(bin, ['-ignore', EXCLUDE_RE, ...roots], {
      cwd,
      encoding: 'utf8',
      maxBuffer: 1 << 28,
      stdio: ['ignore', 'pipe', 'ignore'],
    });
  } catch (err) {
    if (err.code === 'ENOENT') throw err;
    out = err.stdout || '';
  }
  const rows = [];
  for (const line of out.split('\n')) {
    const m = /^(\d+)\s+(\S+)\s+(\S+)\s+(\S+)$/.exec(line.trim());
    if (!m) continue;
    rows.push({
      score: Number(m[1]),
      pkg: m[2],
      func: m[3],
      pos: m[4].replace(/\\/g, '/'),
    });
  }
  return rows;
}

/**
 * Scores in, distribution out.
 *
 * Percentiles are nearest-rank and the index is computed in integers. The
 * obvious `floor(n * (1 - q))` is wrong in a way that does not announce
 * itself: `1 - 0.9` is 0.09999999999999998, so the 90th percentile of a
 * hundred values silently returns the 91st-largest instead of the 90th.
 */
export function stats(scores) {
  if (!scores.length) return null;
  const v = [...scores].sort((a, b) => b - a);
  const sum = v.reduce((a, b) => a + b, 0);
  const at = (pct) => v[Math.min(v.length - 1, v.length - Math.ceil((v.length * pct) / 100))];
  return {
    count: v.length,
    mean: Number((sum / v.length).toFixed(4)),
    p90: at(90),
    p99: at(99),
    max: v[0],
    over15: v.filter((x) => x > 15).length,
    over30: v.filter((x) => x > 30).length,
  };
}

/**
 * Fraction of source lines that appear more than once in the tree.
 *
 * Deliberately crude — exact-match on trimmed lines over 20 characters,
 * comments skipped — because the point is not to find clones but to have a
 * second signal that moves for different reasons than complexity does. A
 * codebase that is getting simpler by splitting one mess into fifty
 * copy-pasted near-duplicates will show that here and nowhere else.
 */
export function dupFraction(dir) {
  const seen = new Map();
  let sourceLines = 0;
  let comparedLines = 0;
  for (const file of walkGo(dir)) {
    const lines = readFileSync(file, 'utf8').split('\n');
    // A newline-terminated file splits into a trailing empty element that is
    // not a line. Nearly every Go file ends in a newline, so counting it
    // added one phantom line per file — 896 of them here, which rode into
    // the committed series as a source-line total nobody could reproduce
    // with `wc -l`. Popping only an empty last element leaves a file without
    // a final newline correctly counted.
    if (lines.length && lines[lines.length - 1] === '') lines.pop();
    for (const raw of lines) {
      sourceLines++;
      const line = raw.trim();
      // Short lines and comments are skipped for the comparison: a tree is
      // full of `}` and `if err != nil {`, and counting those as duplicates
      // would put the fraction near 1.0 in any Go codebase and measure
      // nothing. They are still source lines, which is why the two counts
      // are reported separately — `comparedLines` is the denominator of
      // `duplicated` and nothing else, and labelling it "source lines"
      // understates the codebase by well over half.
      if (line.length <= 20 || line.startsWith('//')) continue;
      comparedLines++;
      seen.set(line, (seen.get(line) || 0) + 1);
    }
  }
  let dup = 0;
  for (const c of seen.values()) if (c > 1) dup += c;
  return {
    sourceLines,
    comparedLines,
    duplicated: comparedLines ? Number((dup / comparedLines).toFixed(4)) : 0,
  };
}

/** The same exclusions as EXCLUDE_RE, applied to our own file walk. */
export function walkGo(dir, out = []) {
  for (const e of readdirSync(dir, { withFileTypes: true })) {
    if (e.isDirectory()) {
      if (!e.name.startsWith('.') && !isExcludedDir(e.name)) walkGo(path.join(dir, e.name), out);
    } else if (e.name.endsWith('.go') && !isExcludedFile(e.name)) {
      out.push(path.join(dir, e.name));
    }
  }
  return out;
}

/**
 * Measure one tree.
 *
 * The two function counts differ and both are reported, because the
 * difference is not an error and hiding it invites a wrong comparison:
 * gocyclo scores every function with a floor of 1, while gocognit emits only
 * functions scoring 1 or more and a straight-line function scores 0. So
 * `cyclomatic.count` is every function in the tree and `cognitive.count` is
 * every function with any branching at all. Their means are over different
 * populations and must never be compared to each other — only each to its own
 * history.
 */
export function measure(dir, { worstN = 15 } = {}) {
  const roots = goRoots(dir);
  if (!roots.length) throw new Error(`no Go source found under ${dir}`);

  const cyclo = runTool(resolveTool('gocyclo'), roots, dir);
  const cognit = runTool(resolveTool('gocognit'), roots, dir);
  if (!cyclo.length) throw new Error(`no functions measured under ${dir}`);

  // The two tools are joined on source position. If a future release of
  // either changes how it prints one, the join silently yields nothing and
  // the ratio column becomes a column of dashes rather than an error. Check
  // the join rate and say so, because a quietly useless column is worse than
  // a loud failure.
  const cycloBy = new Map(cyclo.map((r) => [r.pos, r.score]));
  const joined = cognit.filter((r) => cycloBy.has(r.pos)).length;
  if (cognit.length && joined / cognit.length < 0.9) {
    console.warn(
      `complexity: only ${joined} of ${cognit.length} functions matched between gocyclo and gocognit ` +
        `(expected nearly all). The ratio column is unreliable — the tools' position formats may have diverged.`,
    );
  }

  const cognitBy = new Map(cognit.map((r) => [r.pos, r.score]));

  const decorate = (r) => {
    const cc = cycloBy.get(r.pos) ?? null;
    const cg = r.kind === 'cognitive' ? r.score : cognitBy.get(r.pos) ?? null;
    return {
      // Identity for anything that tracks a function across months. Package
      // and name, never file:line — a line number moves every time someone
      // edits above it, so keying on position makes the same function look
      // new every month. Go forbids two package-scope functions of one name,
      // and a method prints with its receiver, so this is unique.
      id: `${r.pkg}.${r.func}`,
      func: r.func,
      pkg: r.pkg,
      pos: r.pos,
      cognitive: cg,
      cyclomatic: r.kind === 'cyclomatic' ? r.score : cc,
      ratio: cc && cg ? Number((cg / cc).toFixed(2)) : null,
    };
  };
  const top = (rows, kind) =>
    [...rows]
      .sort((a, b) => b.score - a.score || a.pos.localeCompare(b.pos))
      .slice(0, worstN)
      .map((r) => decorate({ ...r, kind }));

  const byCognitive = top(cognit, 'cognitive');
  const byCyclomatic = top(cyclo, 'cyclomatic');

  // A function in both lists is one neither measure forgives. That
  // intersection is the answer to "do the worst offenders rise to the top",
  // and it is cheaper to mark than to ask a reader to diff two tables.
  const inBoth = new Set(
    byCognitive.map((r) => r.pos).filter((pos) => byCyclomatic.some((r) => r.pos === pos)),
  );
  for (const r of [...byCognitive, ...byCyclomatic]) r.inBoth = inBoth.has(r.pos);

  return {
    cyclomatic: stats(cyclo.map((r) => r.score)),
    cognitive: stats(cognit.map((r) => r.score)),
    ...dupFraction(dir),
    worst: { byCognitive, byCyclomatic, inBoth: inBoth.size },
  };
}
