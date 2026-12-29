/**
 * Measure historical revisions without checking any of them out.
 *
 * Every revision is extracted with `git archive` into a scratch directory and
 * measured there. Nothing in the working tree is touched, no branch is
 * switched, and the operation is safe to run from a worktree that has
 * uncommitted work in it — which matters, because the person most likely to
 * run a backfill is mid-refactor and curious.
 *
 * This is what makes the committed series verifiable rather than asserted:
 * anyone with a clone can regenerate every row and get the same numbers.
 */

import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, rmSync } from 'node:fs';
import path from 'node:path';
import os from 'node:os';
import { measure } from './measure.mjs';

export function git(args, cwd) {
  return execFileSync('git', args, { cwd, encoding: 'utf8', maxBuffer: 1 << 26 }).trim();
}

/** Resolve a revision to its commit and author-facing date. */
export function describe(rev, repo) {
  const [sha, date] = git(['log', '-1', '--format=%H%n%cs', rev], repo).split('\n');
  return { commit: sha, date };
}

/**
 * The last commit on `ref` at or before `date` (an ISO yyyy-mm-dd).
 * Returns null when the ref has no history that early, which is the normal
 * answer for months before the repository existed.
 */
export function revisionAt(date, ref, repo) {
  const sha = git(['rev-list', '-1', `--before=${date}T23:59:59`, ref], repo);
  return sha || null;
}

/**
 * Month-end sample points from the repository's first commit to `until`.
 *
 * Month ends rather than month starts so the most recent point is as close to
 * today as the calendar allows, and so a backfill run twice in one month is
 * idempotent.
 */
export function monthEnds(from, until) {
  const points = [];
  let [y, m] = from.split('-').map(Number);
  for (;;) {
    // Day 0 of month m+1 is the last day of month m, and Date.UTC normalises
    // the December rollover (month 12, day 0) to 31 December without help.
    const end = new Date(Date.UTC(y, m, 0)).toISOString().slice(0, 10);
    if (end > until) break;
    points.push(end);
    m += 1;
    if (m > 12) {
      m = 1;
      y += 1;
    }
  }
  if (points[points.length - 1] !== until) points.push(until);
  return points;
}

export function monthlyPoints(ref, repo, until) {
  const first = git(['log', '--reverse', '--format=%cs', ref], repo).split('\n')[0];
  return monthEnds(first, until);
}

/**
 * Extract one revision and measure it.
 *
 * `git archive ... -- '*.go'` restricts the snapshot to Go source. That is
 * both much faster than a full extract and the only way this works on
 * Windows, where the repo's `web/app/diagrams-site` symlink makes tar exit
 * non-zero and abandon the extraction partway through.
 */
export function measureRevision(rev, repo, scratch) {
  const work = path.join(scratch, rev.slice(0, 12));
  mkdirSync(work, { recursive: true });
  try {
    // The tarball goes inside the work directory and is extracted by bare
    // filename with cwd set: GNU tar reads a leading `C:` as a remote host
    // name, so no absolute Windows path may reach it as an argument.
    execFileSync('git', ['-C', repo, 'archive', '-o', path.join(work, 'snapshot.tar'), rev, '--', '*.go'], {
      stdio: 'ignore',
    });
    execFileSync('tar', ['-xf', 'snapshot.tar'], { cwd: work, stdio: 'ignore' });
    rmSync(path.join(work, 'snapshot.tar'), { force: true });
    return measure(work, { worstN: 0 });
  } finally {
    rmSync(work, { recursive: true, force: true });
  }
}

/**
 * Rebuild the whole series from git history.
 *
 * `onPoint` is called as each row lands so a long run says something while it
 * works; a full backfill is a minute or two of real time.
 */
function walkRepo({ repo, ref, until, source, scratch, rows, onPoint }) {
  for (const date of monthlyPoints(ref, repo, until)) {
    const rev = revisionAt(date, ref, repo);
    if (!rev) continue;
    const { commit, date: commitDate } = describe(rev, repo);
    // A month with no commits resolves to the same revision as the month
    // before it. Measuring it again would add a duplicate row that looks
    // like a flat month rather than an empty one.
    if (rows.some((r) => r.commit === commit)) continue;
    const row = { date, source, commit, commitDate, ...measureRevision(rev, repo, scratch) };
    delete row.worst;
    rows.push(row);
    onPoint(row);
  }
}

/**
 * Rebuild the series from git history.
 *
 * `priors` are predecessor repositories, measured first and each only up to
 * its own last commit, so the series can run back past this repository's
 * first commit. They are passed as local paths and never recorded as one:
 * a row carries the measurement and the commit it came from, not a location
 * on somebody's disk.
 *
 * `onPoint` is called as each row lands so a long run says something while
 * it works.
 */
export function backfill({ repo, ref = 'origin/main', until, priors = [], onPoint = () => {} }) {
  const scratch = mkdtempSync(path.join(os.tmpdir(), 'complexity-'));
  const rows = [];
  try {
    for (const prior of priors) {
      // Each predecessor stops at its own tip. Overlapping the successor's
      // history would interleave two different codebases on one line and
      // make the handover look like a cliff.
      const last = describe(prior.ref ?? 'HEAD', prior.path).date;
      walkRepo({
        repo: prior.path,
        ref: prior.ref ?? 'HEAD',
        until: last,
        source: prior.source,
        scratch,
        rows,
        onPoint,
      });
    }
    walkRepo({ repo, ref, until, source: 'this-repository', scratch, rows, onPoint });
  } finally {
    rmSync(scratch, { recursive: true, force: true });
  }
  return rows;
}
