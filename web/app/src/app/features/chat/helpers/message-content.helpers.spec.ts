import { detectModelChange, splitInlineCode } from './message-content.helpers';

describe('message-content helpers', () => {
  describe('splitInlineCode', () => {
    it('splits text around inline code runs', () => {
      expect(splitInlineCode('Use `npm test` now')).toEqual([
        { kind: 'text', value: 'Use ' },
        { kind: 'code', value: 'npm test' },
        { kind: 'text', value: ' now' },
      ]);
    });

    it('returns an empty list for empty input', () => {
      expect(splitInlineCode('')).toEqual([]);
    });
  });

  describe('detectModelChange', () => {
    it('detects changes only when both models are present and different', () => {
      expect(detectModelChange('a', 'b')).toBe(true);
      expect(detectModelChange('a', 'a')).toBe(false);
      expect(detectModelChange(undefined, 'a')).toBe(false);
      expect(detectModelChange('a', '')).toBe(false);
    });
  });
});
