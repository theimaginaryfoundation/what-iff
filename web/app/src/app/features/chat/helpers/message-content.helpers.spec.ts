import { bareImageUrls, detectModelChange, splitInlineCode } from './message-content.helpers';

describe('message-content helpers', () => {
  describe('bareImageUrls', () => {
    it('finds image addresses in text, each once, and leaves Markdown images to the renderer', () => {
      expect(bareImageUrls('![Alt](https://example.com/a.png) https://example.com/b.webp and https://example.com/b.webp')).toEqual([
        'https://example.com/b.webp',
      ]);
    });

    it('leaves out addresses in code', () => {
      expect(bareImageUrls('`https://example.com/a.png`\n\n```sh\ncurl https://example.com/b.png\n```\n')).toEqual([]);
    });
  });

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
