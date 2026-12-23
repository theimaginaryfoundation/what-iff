import { buildMemoryImportTemplate, MEMORY_IMPORT_MAX_ROWS, MemoryImportPersonality, parseMemoryImportCsv } from './memory-import.helpers';
import { GLOBAL_SCOPE_LABEL } from './memory-vm.helpers';

const NOVA: MemoryImportPersonality = { id: '11111111-1111-4111-8111-111111111111', label: 'Nova' };
const ECHO: MemoryImportPersonality = { id: '22222222-2222-4222-8222-222222222222', label: 'Echo' };
const THREAD_ID = '33333333-3333-4333-8333-333333333333';

function parse(lines: string[], personalities: MemoryImportPersonality[] = [NOVA, ECHO]) {
  return parseMemoryImportCsv(lines.join('\n'), personalities);
}

describe('memory-import.helpers', () => {
  describe('buildMemoryImportTemplate', () => {
    it('writes the header and example rows that import cleanly, using a real personality name', () => {
      const template = buildMemoryImportTemplate([NOVA]);
      expect(template.startsWith('﻿content,level,personality,thread_id,confidence,starred\r\n')).toBe(true);

      const result = parseMemoryImportCsv(template, [NOVA]);
      expect(result.fileError).toBeNull();
      expect(result.rows.map(row => row.error)).toEqual([null, null]);
      expect(result.rows[1].input?.pinned_personality_id).toBe(NOVA.id);
    });

    it('uses a placeholder personality name when there are no personalities', () => {
      expect(buildMemoryImportTemplate([])).toContain('Your personality name');
    });
  });

  describe('parseMemoryImportCsv', () => {
    it('builds create inputs for user, personality and thread rows', () => {
      const result = parse([
        'content,level,personality,thread_id,confidence,starred',
        'Likes tea,user,,,high,true',
        'Is called Sam here,personality,nova,,,',
        `Planning a trip,thread,,${THREAD_ID},low,no`,
        'Global alias works,global,,,,',
      ]);

      expect(result.fileError).toBeNull();
      expect(result.rows.map(row => row.input)).toEqual([
        { content: 'Likes tea', level: 'global', type: 'Context', confidence: 'high', starred: true },
        { content: 'Is called Sam here', level: 'personality', type: 'Context', pinned_personality_id: NOVA.id },
        { content: 'Planning a trip', level: 'thread', type: 'Context', confidence: 'low', chat_id: THREAD_ID },
        { content: 'Global alias works', level: 'global', type: 'Context' },
      ]);
      expect(result.rows.map(row => row.targetLabel)).toEqual([
        GLOBAL_SCOPE_LABEL,
        'Personality: Nova',
        'Thread 33333333…',
        GLOBAL_SCOPE_LABEL,
      ]);
      expect(result.rows.map(row => row.rowNumber)).toEqual([2, 3, 4, 5]);
    });

    it('accepts columns in any order and case, ignores unknown ones, and needs only content', () => {
      const result = parse(['Notes,CONTENT', 'ignored,Just content']);
      expect(result.rows[0].input).toEqual({ content: 'Just content', level: 'global', type: 'Context' });
    });

    it('infers a blank level from the personality or thread_id column', () => {
      const result = parse(['content,personality,thread_id', `A,${ECHO.id},`, `B,,${THREAD_ID}`, 'C,,']);
      expect(result.rows.map(row => row.input?.level)).toEqual(['personality', 'thread', 'global']);
      expect(result.rows[0].input?.pinned_personality_id).toBe(ECHO.id);
    });

    it('skips blank rows but keeps spreadsheet row numbers', () => {
      const result = parse(['content', 'First', '', ' , ', 'Second']);
      expect(result.rows.map(row => [row.rowNumber, row.content])).toEqual([
        [2, 'First'],
        [5, 'Second'],
      ]);
    });

    it.each([
      ['content,level', ',user', 'Content is empty'],
      ['content,level', 'x,everyone', 'Unknown level "everyone" (use user, personality or thread)'],
      ['content,level', 'x,summary', 'Summaries are written by checkpoints and cannot be imported'],
      ['content,confidence', 'x,certain', 'Unknown confidence "certain" (use low, medium or high)'],
      ['content,starred', 'x,maybe', 'Unknown starred value "maybe" (use true or false)'],
      ['content,level,personality', 'x,user,Nova', 'A user memory has no personality; set level to personality or clear it'],
      ['content,level,thread_id', `x,user,${THREAD_ID}`, 'thread_id is only used with level thread'],
      ['content,level', 'x,personality', 'Level personality needs a personality name or ID'],
      ['content,level,personality', 'x,personality,Wren', 'No personality named "Wren"'],
      ['content,level', 'x,thread', 'Level thread needs a thread_id'],
      ['content,level,thread_id', 'x,thread,not-a-uuid', '"not-a-uuid" is not a thread ID'],
      ['content,level,personality,thread_id', `x,thread,Nova,${THREAD_ID}`, 'A thread memory has no personality; it uses the thread’s'],
    ])('rejects %s / %s: %s', (header, line, error) => {
      const [row] = parse([header, line]).rows;
      expect(row.input).toBeNull();
      expect(row.error).toBe(error);
    });

    it('asks for an ID when several personalities share the name', () => {
      const twin = { id: '44444444-4444-4444-8444-444444444444', label: 'nova' };
      const [row] = parse(['content,personality', 'x,Nova'], [NOVA, twin]).rows;
      expect(row.error).toBe('Several personalities are named "Nova"; use its ID instead');
    });

    it('flags content repeated within the file, pointing at the first row', () => {
      const result = parse(['content', 'Likes tea', 'Something else', 'likes TEA']);
      expect(result.rows.map(row => row.error)).toEqual([null, null, 'Same content as row 2']);
    });

    it('keeps content with commas, quotes and line breaks intact', () => {
      const result = parse(['content', '"Said ""hi"", then\nleft"']);
      expect(result.rows[0].input?.content).toBe('Said "hi", then\nleft');
    });

    it.each([
      [[] as string[], 'The file is empty.'],
      [
        ['level,personality', 'user,'],
        'The first row must name the columns, including "content" (expected: content, level, personality, thread_id, confidence, starred).',
      ],
      [['content', ''], 'The file has a header but no memories.'],
    ])('reports a file-level problem for %j', (lines, error) => {
      const result = parse(lines);
      expect(result.rows).toEqual([]);
      expect(result.fileError).toBe(error);
    });

    it('refuses files over the row limit', () => {
      const lines = ['content', ...Array.from({ length: MEMORY_IMPORT_MAX_ROWS + 1 }, (_, i) => `Memory ${i}`)];
      expect(parse(lines).fileError).toBe(
        `The file has ${MEMORY_IMPORT_MAX_ROWS + 1} memories; import at most ${MEMORY_IMPORT_MAX_ROWS} at a time.`,
      );
    });
  });
});
