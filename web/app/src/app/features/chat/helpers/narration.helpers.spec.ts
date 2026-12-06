import { finalRoundIndex, splitNarration } from './narration.helpers';

const bytes = (s: string) => new TextEncoder().encode(s).length;

describe('narration helpers', () => {
  describe('finalRoundIndex', () => {
    it('turns the stored UTF-8 byte offset into a string index', () => {
      const narration = 'Let me check — your notes 🌱.\n\n';
      const text = `${narration}Your tomatoes go in the south bed.`;

      expect(finalRoundIndex(text, bytes(narration))).toBe(narration.length);
    });

    it('is null when there is nothing to split', () => {
      expect(finalRoundIndex('Just an answer.', undefined)).toBeNull();
      expect(finalRoundIndex('Just an answer.', null)).toBeNull();
      expect(finalRoundIndex('Just an answer.', 0)).toBeNull();
      expect(finalRoundIndex('Just an answer.', bytes('Just an answer.'))).toBeNull();
      expect(finalRoundIndex('Just an answer.', 999)).toBeNull();
      expect(finalRoundIndex('', 3)).toBeNull();
    });

    it('is null when either side is blank, so the whole reply stays the body', () => {
      expect(finalRoundIndex('\n\nThe answer.', 2)).toBeNull();
      expect(finalRoundIndex('Checking your notes.\n\n', bytes('Checking your notes.'))).toBeNull();
    });
  });

  describe('splitNarration', () => {
    const full = 'Checking your notes.\n\nThe answer.';
    const index = finalRoundIndex(full, bytes('Checking your notes.\n\n'));

    it('splits the shown text at the final round', () => {
      expect(splitNarration(full, full, index)).toEqual({ narration: 'Checking your notes.', body: 'The answer.' });
    });

    it('follows a saved reply typing in: notes first, then the body', () => {
      expect(splitNarration(full, 'Checking your', index)).toEqual({ narration: 'Checking your', body: '' });
      expect(splitNarration(full, 'Checking your notes.\n\nThe', index)).toEqual({ narration: 'Checking your notes.', body: 'The' });
    });

    it('keeps everything as body without an index or when the shown text is not the reply', () => {
      expect(splitNarration(full, full, null)).toEqual({ narration: '', body: full });
      expect(splitNarration(full, 'something else', index)).toEqual({ narration: '', body: 'something else' });
    });
  });
});
