import { DiffLine, foldUnchanged, lineDiff, markChangedWords } from './prompt-diff';

describe('foldUnchanged', () => {
  const text = Array.from({ length: 20 }, (_, i) => `line ${i}`);
  const edited = (changes: Record<number, string>) => text.map((line, i) => changes[i] ?? line).join('\n');

  it('keeps two lines around a change and folds the rest', () => {
    const rows = foldUnchanged(lineDiff(text.join('\n'), edited({ 10: 'changed' })));
    expect(rows.map(r => (r.kind === 'fold' ? r.lines.length : r.line.kind[0]))).toEqual([8, 's', 's', 'r', 'a', 's', 's', 7]);
  });

  it('never folds just a line or two, and loses no line', () => {
    const diff = lineDiff(text.join('\n'), edited({ 4: 'x', 10: 'y' }));
    const rows = foldUnchanged(diff);
    expect(rows.flatMap(r => (r.kind === 'fold' ? r.lines : [r.line]))).toEqual(diff);
    expect(rows.filter(r => r.kind === 'fold')).toHaveLength(1);
  });

  it('leaves a diff with no change whole', () => {
    expect(foldUnchanged(lineDiff('a\nb\nc\nd', 'a\nb\nc\nd'))).toHaveLength(4);
  });
});

describe('markChangedWords', () => {
  const changed = (line: DiffLine) => line.parts?.filter(p => p.changed).map(p => p.text);

  it('marks only the words that changed in a reworded line', () => {
    const [before, after] = markChangedWords(lineDiff('You are a terse, careful helper.', 'You are a warm, careful helper.'));
    expect(changed(before)).toEqual(['terse,']);
    expect(changed(after)).toEqual(['warm,']);
    expect(after.parts!.map(p => p.text).join('')).toBe(after.text);
  });

  it('leaves unrelated lines as a plain replacement', () => {
    expect(markChangedWords(lineDiff('Speak in rhyme always.', 'Never discuss work.')).every(l => !l.parts)).toBe(true);
  });
});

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
