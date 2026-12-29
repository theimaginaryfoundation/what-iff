/**
 * node --test — no dependencies, no Go toolchain, no repository state.
 *
 * Everything here is pure: the exclusion expression, the statistics, the date
 * walk and the rendering. The measurement itself is a shell-out to two
 * third-party binaries and is verified by running it (`make complexity`),
 * not by mocking it.
 */

import test from 'node:test';
import assert from 'node:assert/strict';

import { EXCLUDE_RE, isExcludedDir, isExcludedFile, stats } from '../measure.mjs';
import { monthEnds } from '../revisions.mjs';
import { delta, renderRanking, renderSeries, PRIOR_SOURCE } from '../report.mjs';
import { mergeWatchlist, monthsListed, slug } from '../watchlist.mjs';

const excluded = (p) => new RegExp(EXCLUDE_RE).test(p);

test('exclusion: generated and test code is dropped', () => {
  for (const p of [
    'ent/client.go',
    'ent/schema/user.go',
    'internal/openapi/client.go',
    'internal/mocks/provider.go',
    'internal/foo/generated/thing.go',
    'web/node_modules/x/y.go',
    'internal/foo/zz_generated_deepcopy.go',
    'internal/foo/bar_gen.go',
    'internal/foo/bar.pb.go',
    'internal/foo/bar_test.go',
  ]) {
    assert.equal(excluded(p), true, `should be excluded: ${p}`);
  }
});

test('exclusion: hand-written code is kept', () => {
  for (const p of [
    'cmd/api-server/main.go',
    'internal/datastore/chat.go',
    // The one that caught us: a hand-written file whose *name* contains
    // "generated". A substring match on "generated" silently dropped it and
    // shifted every published figure by three functions.
    'internal/agent/generated_file_save.go',
    // "ent" as a substring of a longer segment must not trigger the
    // directory rule.
    'internal/agent/tool.go',
    'internal/payment/stripe.go',
  ]) {
    assert.equal(excluded(p), false, `should be kept: ${p}`);
  }
});

test('exclusion: matches Windows separators too', () => {
  // gocyclo and gocognit report host-native paths. Go's regexp reads `[\/]`
  // as "forward slash only", so a class written without the doubled
  // backslash matches nothing on Windows and lets generated code into the
  // sample without any error.
  assert.equal(excluded('ent\\schema\\user.go'), true);
  assert.equal(excluded('internal\\mocks\\provider.go'), true);
  assert.equal(excluded('internal\\datastore\\chat.go'), false);
});

test('stats: distribution over an unsorted input', () => {
  const s = stats([1, 40, 3, 2, 16, 31, 1, 1, 1, 1]);
  assert.equal(s.count, 10);
  assert.equal(s.mean, 9.7);
  assert.equal(s.max, 40);
  assert.equal(s.over15, 3, 'strictly greater than 15: 16, 31, 40');
  assert.equal(s.over30, 2, 'strictly greater than 30: 31, 40');
});

test('stats: percentiles are nearest-rank, not off-by-one', () => {
  // 1..100, so the answers are readable: nearest-rank P90 is 90, P99 is 99.
  // Computing the index as floor(n * (1 - q)) returns 91 and 100 here,
  // because 1 - 0.9 is 0.09999999999999998 in binary floating point.
  const s = stats(Array.from({ length: 100 }, (_, i) => i + 1));
  assert.equal(s.p90, 90);
  assert.equal(s.p99, 99);
});

test('dupFraction: a newline-terminated file has no phantom last line', async () => {
  const { mkdtempSync, writeFileSync, rmSync } = await import('node:fs');
  const os = await import('node:os');
  const path = await import('node:path');
  const { dupFraction } = await import('../measure.mjs');

  const dir = mkdtempSync(path.join(os.tmpdir(), 'cx-test-'));
  try {
    // Two lines plus a trailing newline. `split('\n')` yields three elements,
    // the last of them empty — which is a terminator, not a line.
    writeFileSync(path.join(dir, 'a.go'), 'package a\nvar x = 1\n');
    assert.equal(dupFraction(dir).sourceLines, 2);

    // A file with no final newline keeps all of its lines.
    writeFileSync(path.join(dir, 'b.go'), 'package b\nvar y = 2');
    assert.equal(dupFraction(dir).sourceLines, 4);

    // A genuinely blank last line before the terminator still counts.
    writeFileSync(path.join(dir, 'c.go'), 'package c\n\n');
    assert.equal(dupFraction(dir).sourceLines, 6);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test('stats: percentiles stay in range for a tiny sample', () => {
  const s = stats([7]);
  assert.equal(s.p90, 7);
  assert.equal(s.p99, 7);
  assert.equal(s.max, 7);
});

test('stats: an empty tree has no statistics rather than a zero', () => {
  assert.equal(stats([]), null);
});

test('delta: sign, precision and thousands separators', () => {
  assert.equal(delta(5.14, 5.22), '−0.08');
  assert.equal(delta(6670, 4825, 0), '+1,845');
  assert.equal(delta(5.14, 5.14), '±0');
  assert.equal(delta(5.14, null), '—', 'the first point has nothing to compare to');
});

test('monthEnds: walks month ends and appends the final day', () => {
  assert.deepEqual(monthEnds('2026-08-25', '2026-12-29'), [
    '2026-08-31',
    '2026-09-30',
    '2026-10-31',
    '2026-11-30',
    '2026-12-29',
  ]);
});

test('monthEnds: rolls over the year end', () => {
  assert.deepEqual(monthEnds('2026-11-02', '2027-01-31'), [
    '2026-11-30',
    '2026-12-31',
    '2027-01-31',
  ]);
});

test('monthEnds: does not duplicate a final day that is already a month end', () => {
  const points = monthEnds('2026-10-01', '2026-11-30');
  assert.deepEqual(points, ['2026-10-31', '2026-11-30']);
});

test('monthEnds: a repository younger than one month still yields a point', () => {
  assert.deepEqual(monthEnds('2026-12-20', '2026-12-29'), ['2026-12-29']);
});

test('the regexp and the file walk exclude exactly the same paths', () => {
  // These are two spellings of one table, used by two different consumers
  // (the Go analysers and our own duplication walk). If they ever disagree,
  // the two halves of a single report are computed over different files and
  // nothing errors.
  for (const p of [
    'ent/schema/user.go',
    'internal/mocks/provider.go',
    'internal/foo/zz_generated_deepcopy.go',
    'internal/foo/bar_gen.go',
    'internal/foo/bar.pb.go',
    'internal/foo/bar_test.go',
    'internal/datastore/chat.go',
    'internal/agent/generated_file_save.go',
  ]) {
    const segments = p.split('/');
    const base = segments.pop();
    const byWalk = segments.some(isExcludedDir) || isExcludedFile(base);
    assert.equal(excluded(p), byWalk, `regexp and walk disagree about ${p}`);
  }
});

const POINT = {
  date: '2026-12-29',
  source: 'this-repository',
  cyclomatic: { count: 6670, mean: 5.1429, over30: 48 },
  cognitive: { count: 5361, mean: 6.5592 },
  duplicated: 0.2956,
  sourceLines: 197535,
  comparedLines: 80656,
};

test('renderSeries: one row per point, numbers formatted for reading', () => {
  const lines = renderSeries([POINT]).split('\n');
  assert.equal(lines.length, 3, 'header, rule, one row');
  assert.match(lines[2], /\| 2026-12-29 \| 6,670 \| 5\.14 \| 6\.56 \| 48 \| 29\.6% \| 197,535 \|/);
});

test('renderSeries: the line column is source lines, not the duplication denominator', () => {
  // These differ by more than 2x: `comparedLines` skips short lines and
  // comments because `}` and `if err != nil {` would otherwise dominate the
  // duplication fraction. Reporting it as "source lines" understated the
  // codebase by 117,000 lines.
  const row = renderSeries([POINT]).split('\n')[2];
  assert.ok(row.includes('197,535'), 'shows real source lines');
  assert.ok(!row.includes('80,656'), 'does not show the duplication denominator');
});

test('renderSeries: a provenance column appears only when a row needs one', () => {
  // Matched on the header row, not the whole table: "Source lines" is a
  // column in every version of it.
  assert.match(renderSeries([POINT]).split('\n')[0], /^\| Date \| Functions \|/);
  const mixed = renderSeries([{ ...POINT, date: '2026-01-31', source: PRIOR_SOURCE }, POINT]);
  assert.match(mixed, /\| Date \| Source \|/);
  assert.match(mixed, /\| 2026-01-31 \| predecessor † \|/);
  assert.match(mixed, /\| 2026-12-29 \| this repo \|/);
});

const ROW = {
  id: 'datastore.(*Datastore).UpdateChat',
  cognitive: 113,
  cyclomatic: 57,
  ratio: 1.98,
  func: '(*Datastore).UpdateChat',
  pkg: 'datastore',
  pos: 'internal/datastore/chat.go:887:1',
};

test('renderRanking: the sorted-on column is the emphasised one', () => {
  assert.match(renderRanking([ROW], { scoredBy: 'cognitive' }).split('\n')[2], /\| \*\*113\*\* \| 57 \|/);
  assert.match(renderRanking([ROW], { scoredBy: 'cyclomatic' }).split('\n')[2], /\| 113 \| \*\*57\*\* \|/);
});

test('renderRanking: an unmeasurable cyclomatic score renders as a dash', () => {
  const rows = renderRanking(
    [ROW, { id: 'x.Orphan', cognitive: 40, cyclomatic: null, ratio: null, func: 'Orphan', pkg: 'x', pos: 'internal/x/y.go:1:1' }],
    { scoredBy: 'cognitive' },
  ).split('\n');
  assert.match(rows[3], /\| \*\*40\*\* \| — \| — \| `Orphan` \|/);
});

test('renderRanking: the both-rankings marker rides on the function name', () => {
  assert.match(renderRanking([{ ...ROW, inBoth: true }], { scoredBy: 'cognitive' }), /`\(\*Datastore\)\.UpdateChat` ●/);
  assert.ok(!renderRanking([ROW], { scoredBy: 'cognitive' }).includes('●'));
});

test('watchlist: a function already listed keeps its first-seen date', () => {
  const first = mergeWatchlist({}, [ROW], '2026-10-01');
  assert.equal(first.arrived.length, 1);
  assert.equal(first.watchlist[ROW.id].firstSeen, '2026-10-01');

  // Same function, a month later, moved down the file and scoring worse.
  const moved = { ...ROW, pos: 'internal/datastore/chat.go:941:1', cognitive: 120 };
  const second = mergeWatchlist(first.watchlist, [moved], '2026-11-01');
  assert.equal(second.arrived.length, 0, 'not a new arrival — this is the dedupe key');
  assert.equal(second.watchlist[ROW.id].firstSeen, '2026-10-01');
  assert.equal(second.watchlist[ROW.id].lastSeen, '2026-11-01');
  assert.equal(second.watchlist[ROW.id].cognitive, 120, 'scores and position still update');
});

test('watchlist: a function that drops off is kept, not deleted', () => {
  const first = mergeWatchlist({}, [ROW], '2026-10-01');
  const second = mergeWatchlist(first.watchlist, [], '2026-11-01');
  assert.deepEqual(second.left.map((e) => e.id), [ROW.id]);
  assert.equal(second.watchlist[ROW.id].lastSeen, '2026-10-01', 'keeps when it was last seen');

  // And coming back is recognised as a return rather than a new arrival.
  const third = mergeWatchlist(second.watchlist, [ROW], '2026-12-01');
  assert.equal(third.arrived.length, 0);
  assert.equal(third.watchlist[ROW.id].firstSeen, '2026-10-01');
});

test('watchlist: one entry per function when both rankings list it', () => {
  const merged = mergeWatchlist({}, [ROW, { ...ROW }], '2026-12-01');
  assert.equal(Object.keys(merged.watchlist).length, 1);
  assert.equal(merged.arrived.length, 1);
});

test('watchlist: slugs are deterministic and tracker-safe', () => {
  // Repetitive but exact: the package and the receiver type are both in the
  // identity, and collapsing that is how two functions come to share a key.
  assert.equal(slug(ROW.id), 'complexity-datastore-datastore-updatechat');
  assert.equal(slug(ROW.id), slug(ROW.id));
  assert.match(slug('agent.(*agentJobUpdater).update'), /^[a-z0-9-]+$/);
  assert.notEqual(slug('datastore.(*Datastore).UpdateChat'), slug('chat.(*Datastore).UpdateChat'));
});

test('monthsListed: whole months, inclusive of a year boundary', () => {
  assert.equal(monthsListed('2026-12-01', '2026-12-29'), 0);
  assert.equal(monthsListed('2026-10-31', '2026-12-01'), 2);
  assert.equal(monthsListed('2025-11-30', '2026-01-01'), 2);
});
