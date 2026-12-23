import { speechChunks, toSpokenText } from './browser-speech.helpers';

describe('browser speech helpers', () => {
  it('drops markdown syntax and keeps link text', () => {
    expect(toSpokenText('## Plan\n\n- **Bold** and _soft_ [site](https://x.test)\n\n```ts\nconst a = 1;\n```\n1. Done')).toBe(
      'Plan Bold and soft site Done',
    );
  });

  it('splits into sentences', () => {
    expect(speechChunks('One. Two! Three?')).toEqual(['One.', 'Two!', 'Three?']);
  });

  it('breaks a long sentence at a space under the limit', () => {
    const chunks = speechChunks('word '.repeat(100).trim(), 50);
    expect(chunks.length).toBeGreaterThan(1);
    expect(chunks.every(chunk => chunk.length <= 50)).toBe(true);
    expect(chunks.join(' ')).toBe('word '.repeat(100).trim());
  });

  it('returns nothing for empty text', () => {
    expect(speechChunks('')).toEqual([]);
  });
});
