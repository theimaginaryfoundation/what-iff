import { lineDiff } from './prompt-diff';

describe('lineDiff', () => {
  it('marks one changed line between kept ones', () => {
    expect(lineDiff('You are Ada.\nYou are terse.\nBe kind.', 'You are Ada.\nYou are warm.\nBe kind.')).toEqual([
      { kind: 'same', text: 'You are Ada.' },
      { kind: 'removed', text: 'You are terse.' },
      { kind: 'added', text: 'You are warm.' },
      { kind: 'same', text: 'Be kind.' },
    ]);
  });

  it('handles added and removed lines in the middle', () => {
    expect(lineDiff('a\nb\nc\nd', 'a\nc\nx\nd')).toEqual([
      { kind: 'same', text: 'a' },
      { kind: 'removed', text: 'b' },
      { kind: 'same', text: 'c' },
      { kind: 'added', text: 'x' },
      { kind: 'same', text: 'd' },
    ]);
  });

  it('treats an empty text as no lines and normalises CRLF', () => {
    expect(lineDiff('', 'new')).toEqual([{ kind: 'added', text: 'new' }]);
    expect(lineDiff('old', '')).toEqual([{ kind: 'removed', text: 'old' }]);
    expect(lineDiff('a\r\nb', 'a\nb')).toEqual([
      { kind: 'same', text: 'a' },
      { kind: 'same', text: 'b' },
    ]);
  });

  it('falls back to remove-all/add-all when the changed middle is huge', () => {
    const before = Array.from({ length: 2100 }, (_, i) => `old ${i}`).join('\n');
    const after = Array.from({ length: 2100 }, (_, i) => `new ${i}`).join('\n');
    const diff = lineDiff(before, after);
    expect(diff).toHaveLength(4200);
    expect(diff[0]).toEqual({ kind: 'removed', text: 'old 0' });
    expect(diff[2100]).toEqual({ kind: 'added', text: 'new 0' });
  });
});
