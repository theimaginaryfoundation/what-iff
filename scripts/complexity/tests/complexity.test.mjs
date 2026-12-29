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

import { EXCLUDE_RE, stats } from '../measure.mjs';
import { monthEnds } from '../revisions.mjs';
import { delta, renderSeries, renderWorst } from '../report.mjs';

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

const POINT = {
  date: '2026-12-29',
  cyclomatic: { count: 6670, mean: 5.1429, over30: 48 },
  cognitive: { count: 5361, mean: 6.5592 },
  duplicated: 0.2956,
  sourceLines: 80656,
};

test('renderSeries: one row per point, numbers formatted for reading', () => {
  const lines = renderSeries([POINT]).split('\n');
  assert.equal(lines.length, 3, 'header, rule, one row');
  assert.match(lines[2], /\| 2026-12-29 \| 6,670 \| 5\.14 \| 6\.56 \| 48 \| 29\.6% \| 80,656 \|/);
});

test('renderWorst: an unmeasurable cyclomatic score renders as a dash', () => {
  const rows = renderWorst([
    { cognitive: 113, cyclomatic: 57, ratio: 1.98, func: 'UpdateChat', pos: 'internal/datastore/chat.go:887:1' },
    { cognitive: 40, cyclomatic: null, ratio: null, func: 'Orphan', pos: 'internal/x/y.go:1:1' },
  ]).split('\n');
  assert.match(rows[2], /\| 113 \| 57 \| 1\.98 \| `UpdateChat` \| `internal\/datastore\/chat\.go:887:1` \|/);
  assert.match(rows[3], /\| 40 \| — \| — \| `Orphan` \|/);
});
