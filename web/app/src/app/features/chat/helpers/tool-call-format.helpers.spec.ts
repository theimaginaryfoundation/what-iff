import { friendlyToolName, parseToolPayload, summarizeToolInput } from './tool-call-format.helpers';

describe('tool-call format helpers', () => {
  describe('parseToolPayload', () => {
    it('parses JSON objects and arrays', () => {
      expect(parseToolPayload('{"a":1}')).toEqual({ a: 1 });
      expect(parseToolPayload(' [1,2] ')).toEqual([1, 2]);
    });

    it('unwraps JSON that was encoded twice', () => {
      expect(parseToolPayload(JSON.stringify('{"a":1}'))).toEqual({ a: 1 });
    });

    it('returns undefined for plain text and malformed JSON', () => {
      expect(parseToolPayload('Retrieved 3 memories')).toBeUndefined();
      expect(parseToolPayload('{not json')).toBeUndefined();
      expect(parseToolPayload('')).toBeUndefined();
      expect(parseToolPayload(undefined)).toBeUndefined();
    });
  });

  describe('summarizeToolInput', () => {
    it('prefers a descriptive argument', () => {
      expect(summarizeToolInput('{"limit":5,"query":"red fox"}')).toBe('"red fox"');
      expect(summarizeToolInput('{"url":"https://example.com"}')).toBe('"https://example.com"');
    });

    it('falls back to the first scalar arguments', () => {
      expect(summarizeToolInput('{"limit":5,"tag":"work","nested":{"x":1},"extra":true}')).toBe('limit: 5, tag: work');
    });

    it('is empty for an argument-less call', () => {
      expect(summarizeToolInput('{}')).toBe('');
    });

    it('clips long values', () => {
      const summary = summarizeToolInput(JSON.stringify({ query: 'x'.repeat(300) }));
      expect(summary.length).toBeLessThanOrEqual(96);
      expect(summary.endsWith('…')).toBe(true);
    });

    it('uses plain-text input as-is', () => {
      expect(summarizeToolInput('look this up')).toBe('look this up');
    });
  });

  it('friendlyToolName title-cases snake and kebab names', () => {
    expect(friendlyToolName('recall_memories')).toBe('Recall Memories');
    expect(friendlyToolName('web-search')).toBe('Web Search');
  });
});
