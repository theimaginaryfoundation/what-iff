import { describe, expect, it } from 'vitest';
import { MAX_FIXED_ARGUMENTS_BYTES, formatFixedArguments, parseFixedArguments } from './fixed-arguments.helpers';

describe('parseFixedArguments', () => {
  it('treats blank, null and {} as none', () => {
    for (const text of ['', '   ', 'null', '{}', ' { } ']) {
      expect(parseFixedArguments(text)).toEqual({ ok: true, value: null });
    }
  });

  it('accepts an object', () => {
    expect(parseFixedArguments('{"meta":{"k":"v"}}')).toEqual({ ok: true, value: { meta: { k: 'v' } } });
  });

  it('refuses what is not a JSON object', () => {
    for (const text of ['[]', '"x"', '7', 'true']) {
      expect(parseFixedArguments(text)).toEqual({ ok: false, error: 'Must be a JSON object, like {"key": "value"}.' });
    }
    expect(parseFixedArguments('{"a":')).toEqual({ ok: false, error: 'Not valid JSON.' });
  });

  it('refuses an object over the size cap', () => {
    const big = JSON.stringify({ k: 'x'.repeat(MAX_FIXED_ARGUMENTS_BYTES) });
    expect(parseFixedArguments(big).ok).toBe(false);
  });

  it('measures the compact JSON it sends, not the pretty-printed text it shows', () => {
    // Many short keys: well within the cap compact, well over it once formatted for editing.
    const value = Object.fromEntries(Array.from({ length: 300 }, (_, i) => [`k${i}`, i]));
    const shown = formatFixedArguments(value);
    expect(new TextEncoder().encode(JSON.stringify(value)).length).toBeLessThanOrEqual(MAX_FIXED_ARGUMENTS_BYTES);
    expect(new TextEncoder().encode(shown).length).toBeGreaterThan(MAX_FIXED_ARGUMENTS_BYTES);
    expect(parseFixedArguments(shown)).toEqual({ ok: true, value });
  });
});

describe('formatFixedArguments', () => {
  it('pretty-prints an object and leaves none empty', () => {
    expect(formatFixedArguments({ a: 1 })).toBe('{\n  "a": 1\n}');
    expect(formatFixedArguments(undefined)).toBe('');
    expect(formatFixedArguments({})).toBe('');
  });
});
