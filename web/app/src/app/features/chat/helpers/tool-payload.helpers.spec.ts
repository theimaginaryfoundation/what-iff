import { humanizeKey, indentJson, parseCutJson, safeHttpUrl } from './tool-payload-values.helpers';
import { PayloadBlock, textLines, toolErrorBlocks, toolInputBlocks, toolOutputBlocks } from './tool-payload.helpers';

const ID = '00000000-0000-4000-8000-000000000001';

const output = (tool: string, value: unknown, asked = '') =>
  toolOutputBlocks(tool, typeof value === 'string' ? value : JSON.stringify(value), asked);
const input = (tool: string, value: unknown, failed = false) =>
  toolInputBlocks(tool, typeof value === 'string' ? value : JSON.stringify(value), failed);
const list = (blocks: PayloadBlock[], label?: string) => {
  const found = blocks.find(b => b.kind === 'list' && b.label === label);
  return found?.kind === 'list' ? found.items : [];
};
const rows = (blocks: PayloadBlock[]) =>
  Object.fromEntries(blocks.flatMap(b => (b.kind === 'rows' ? b.rows.map(r => [r.label, r.value]) : [])));

describe('tool payload helpers', () => {
  describe('any tool', () => {
    it('shows short values as rows with readable labels', () => {
      expect(rows(output('x', { next_start_line: 12, isOpen: true, status: 'active' }))).toEqual({
        'Next start line': '12',
        'Is open': 'Yes',
        Status: 'active',
      });
    });

    it('leaves out nulls, empty text, ids and success, but says when a list is empty', () => {
      const blocks = output('x', { success: true, id: 'a', job_id: ID, ref: ID, skill_ids: ['a'], gone: null, blank: ' ', warnings: [] });
      expect(rows(blocks)).toEqual({ Warnings: 'None' });
      expect(output('x', { success: true, id: 'a' })).toEqual([]);
    });

    it('puts an error first and a failed success after it', () => {
      const blocks = output('x', { success: false, error: 'No such job.' });
      expect(blocks[0]).toEqual({ kind: 'error', text: 'No such job.' });
      expect(rows(blocks)).toEqual({ Success: 'No' });
    });

    it('reads long text as text, and lists objects by name, details and description', () => {
      const long = 'word '.repeat(60).trim();
      const blocks = output('x', { content: long, jobs: [{ id: ID, name: 'Brief', status: 'active', runs: 3, description: 'Daily' }] });
      expect(blocks).toContainEqual({ kind: 'text', label: 'Content', text: long, prose: true });
      expect(list(blocks, 'Jobs')).toEqual([{ title: 'Brief', href: undefined, meta: ['active', 'Runs: 3'], text: 'Daily' }]);
    });

    it('keeps a longer detail of a listed object as text', () => {
      const written = 'Visiting Kyoto for seven days from 2 April, staying near Gojo, then Osaka.';
      expect(list(output('create_memory', { entities: [{ name: 'Kyoto trip', action: 'appended', written }] }), 'Entities')).toEqual([
        { title: 'Kyoto trip', href: undefined, meta: ['appended'], text: `Written: ${written}` },
      ]);
    });

    it('names nested values by their parent and folds what is nested deeper', () => {
      const blocks = output('x', { file: { path: 'a.md', by: { who: { name: { first: 'A' } } } } });
      expect(rows(blocks)).toEqual({ 'File path': 'a.md' });
      expect(blocks.at(-1)).toEqual({ kind: 'json', label: 'File by who', json: '{"name":{"first":"A"}}' });
    });

    it('shows a before and after pair as a change', () => {
      const [block] = output('x', { before: 'old', after: 'new' });
      expect(block.kind === 'change' && block.changes[0]).toMatchObject({ before: 'old', after: 'new', long: true });
    });

    it('keeps plain text as it is', () => {
      expect(output('x', ' done\nand dusted ')).toEqual([{ kind: 'text', text: 'done\nand dusted' }]);
    });
  });

  describe('web_search', () => {
    it('lists results with their site and date', () => {
      const blocks = output('web_search', {
        query: 'q',
        results: [{ title: 'A page', url: 'https://www.example.org/a', snippet: 'About.', published: '2026-12-12' }],
      });
      const [item] = list(blocks);
      expect(item).toMatchObject({ title: 'A page', href: 'https://www.example.org/a', text: 'About.' });
      expect(item.meta[0]).toBe('example.org');
      expect(item.meta[1]).toContain('2026');
    });

    it('never links an address that is not a web one', () => {
      const [item] = list(output('web_search', { results: [{ title: 'Bad', url: 'javascript:alert(1)' }] }));
      expect(item).toMatchObject({ title: 'Bad', href: undefined });
    });

    it('says when there were no results', () => {
      expect(output('web_search', { results: [] })).toEqual([{ kind: 'text', text: 'No results.', muted: true }]);
    });

    it("reads a model vendor's own search, saved as text, naming each source once", () => {
      const text =
        'Queries: foxes\nSources:\n- https://a.example/x\n\nResults:\n- Foxes (https://b.example/y)\n  Red ones.\n\nCitations:\n- Foxes (https://b.example/y)';
      expect(list(output('web_search', text))).toEqual([
        { title: 'a.example', href: 'https://a.example/x', meta: [] },
        { title: 'Foxes', href: 'https://b.example/y', meta: ['b.example'], text: 'Red ones.' },
      ]);
      expect(input('web_search', 'foxes')).toEqual([{ kind: 'text', text: 'Searched for “foxes”', muted: true }]);
    });

    it('names a source listed by address first and with its title and text later', () => {
      const cite = (n: number) => `\uE200cite\uE202turn1search${n}\uE201 [wordlim: 100]`;
      const text = [
        'Queries: eclipse',
        'Sources:',
        '- https://space.example/moon',
        '- https://space.example/sun_(star)',
        '- https://nasa.example/next',
        '',
        'Results:',
        `- The moon today (https://space.example/moon)  ${cite(0)} Published: yesterday; Crawled: today; Date: Tue Dec 22 09:21:44 2026 UTC ...`,
        'The moon is 13 days old. ...',
        '  * A list item from the page',
        `- The Sun (star) (https://space.example/sun_(star))  ${cite(1)} Crawled: today; Our star (https://other.example/)`,
        'More of the page.',
        '- Next eclipse (https://nasa.example/next)',
      ].join('\n');
      expect(list(output('web_search', text))).toEqual([
        { title: 'The moon today', href: 'https://space.example/moon', meta: ['space.example'], text: 'The moon is 13 days old.' },
        {
          title: 'The Sun (star)',
          href: 'https://space.example/sun_(star)',
          meta: ['space.example'],
          text: 'Our star (https://other.example/)',
        },
        { title: 'Next eclipse', href: 'https://nasa.example/next', meta: ['nasa.example'] },
      ]);
    });

    it('shortens a long text from a source', () => {
      const [item] = list(output('web_search', `Results:\n- Long (https://a.example/x)  ${'a'.repeat(500)}`));
      expect(item.text).toBe('a'.repeat(240) + '…');
    });

    it('says what was searched, then the other options', () => {
      const blocks = input('web_search', { query: 'foxes', recency: 'week' });
      expect(blocks[0]).toEqual({ kind: 'text', text: 'Searched for “foxes”', muted: true });
      expect(rows(blocks)).toEqual({ Recency: 'week' });
    });
  });

  it('shows a fetched page by title, then its text, and says when it was cut', () => {
    const blocks = output('fetch_page', { url: 'https://a.example/x', title: 'X', content: '# Hi', truncated: true });
    expect(list(blocks)[0]).toMatchObject({ title: 'X', href: 'https://a.example/x', meta: ['a.example'] });
    expect(blocks[1]).toEqual({ kind: 'text', text: '# Hi', prose: true });
    expect(blocks[2]).toMatchObject({ text: 'Only the first part of the page was read.' });
  });

  describe('find_context', () => {
    it('puts the answer first, then sources grouped by kind', () => {
      const blocks = output('find_context', {
        mode: 'investigate',
        answer: 'Gojo.',
        memories: ['memory:0d2466b8-abe5-4566-8cb9-cf614f52fb36 Likes Gojo. [stored_at=2026-11-21T10:02:00Z age_days=25]'],
        chunks: [
          { source_type: 'file', name: 'a.md', index: 0, text: 'From a file' },
          { source_type: 'conversation', name: 'Chat', index: 1, text: 'From a chat' },
        ],
        conversations: [{ conversation_id: ID, conversation_name: 'Other', messages: [{ origin: 'User', sent_at: '', text: 'Hi' }] }],
        has_more: false,
      });
      expect(blocks[0]).toEqual({ kind: 'text', text: 'Gojo.', prose: true });
      expect(blocks.slice(1).map(b => (b.kind === 'list' ? b.label : b.kind))).toEqual(['Memories', 'Files', 'Conversations']);
      expect(list(blocks, 'Memories')[0].text).toBe('Likes Gojo.');
      expect(list(blocks, 'Conversations').map(i => i.text)).toEqual(['From a chat', 'User: Hi']);
    });

    it('says when nothing was found, and shows an error once', () => {
      expect(output('find_context', { mode: 'search' })).toEqual([{ kind: 'text', text: 'Nothing found.', muted: true }]);
      expect(output('find_context', { mode: 'search', error: 'Bad target' })).toEqual([{ kind: 'error', text: 'Bad target' }]);
    });
  });

  describe('Load Memory', () => {
    it('lists memories without their notes, keeping blank lines inside one', () => {
      const text =
        'Retrieved memories:\n\n Note on recalled memories: prefer durable facts.\n\nOne.\n\nStill one. [stored_at=2026-11-02T08:14:00Z age_days=4]\n\nTwo. [stored_at=2026-11-03T08:14:00Z age_days=3 source=external(unverified; said by Sam on Slack, not by the user)]';
      const items = list(output('Load Memory', text));
      expect(items.map(i => i.text)).toEqual(['One.\n\nStill one.', 'Two.']);
      expect(items[0].meta[0]).toContain('2026');
      expect(items[1].meta[1]).toBe('from someone else, unverified');
    });

    it('lists what else was retrieved, with or without memories', () => {
      const extra =
        '- entity "Trip": Seven days. [read: entity_get "Trip"]\n\n- your file a.md (changed today) [read: agent_file_read "a.md"]';
      const both = output(
        'Load Context',
        `Retrieved memories:\n\n One. [stored_at=2026-11-02T08:14:00Z age_days=4]\n\nAlso retrieved:\n\n${extra}`,
      );
      expect(list(both).map(i => i.text)).toEqual(['One.']);
      expect(list(both, 'Also retrieved').map(i => i.text)).toEqual(['Entity "Trip": Seven days.', 'Your file a.md (changed today)']);
      expect(list(output('Load Context', `Retrieved context:\n\n ${extra}`))).toHaveLength(2);
    });

    it('shows a live preview cut off in the middle of a memory or its note', () => {
      const start = 'Retrieved memories:\n\n One. [stored_at=2026-11-02T08:14:00Z age_days=4]\n\nTwo';
      expect(list(output('Load Memory', `${start} is…`)).map(i => i.text)).toEqual(['One.', 'Two is…']);
      expect(list(output('Load Memory', `${start}. [stored_at=2026-11-0…`)).map(i => i.text)).toEqual(['One.', 'Two.']);
    });
  });

  it('shows an updated memory as a change, and what was tried when it failed', () => {
    const [change] = output('update_memory', { success: true, memory_id: ID, before: 'A week.', content: 'Seven days.' });
    expect(change.kind === 'change' && change.changes[0]).toMatchObject({ before: 'A week.', after: 'Seven days.' });
    const args = { memory_id: ID, content: 'Seven days.', reason: 'Fixed.' };
    expect(rows(input('update_memory', args))).toEqual({ Reason: 'Fixed.' });
    expect(rows(input('update_memory', args, true))).toEqual({ Content: 'Seven days.', Reason: 'Fixed.' });
  });

  it('lists items, or says there are none', () => {
    expect(list(output('list', { kind: 'jobs', count: 1, items: [{ id: ID, name: 'Brief', status: 'active' }] }))[0]).toMatchObject({
      title: 'Brief',
      meta: ['active'],
    });
    expect(output('list', { kind: 'jobs', count: 0, items: [] })).toEqual([{ kind: 'text', text: 'Nothing found.', muted: true }]);
    expect(input('list', { kind: 'mcp_servers' })[0]).toMatchObject({ text: 'Listed MCP servers' });
  });

  it("shows a subagent's reply, then its model", () => {
    const blocks = output('run_subagent', { success: true, model: 'm', model_id: ID, output: '**Hi**' });
    expect(blocks[0]).toEqual({ kind: 'text', text: '**Hi**', prose: true });
    expect(rows(blocks)).toEqual({ Model: 'm' });
  });

  it('numbers the lines of a file from where the read began', () => {
    const result = { file: { id: ID, path: 'a.md' }, start_line: 5, end_line: 6, total_lines: 9, content: 'x\ny' };
    expect(output('agent_file_read', result)).toEqual([
      { kind: 'text', text: 'a.md · Lines 5 to 6 of 9', muted: true },
      { kind: 'code', lines: ['x', 'y'], startLine: 5 },
    ]);
    expect(output('agent_file_read', result, '{"file":"a.md"}')[0]).toMatchObject({ text: 'Lines 5 to 6 of 9' });
    expect(input('agent_file_read', { action: 'read', file: 'a.md', start_line: 5 })[0]).toMatchObject({ text: 'Read a.md from line 5' });
  });

  describe('connector results', () => {
    it('puts the text first and folds the data appended to it', () => {
      expect(output('mcp_1_x', 'Two cafes.\n\nStructured content:\n{"a":1}')).toEqual([
        { kind: 'text', text: 'Two cafes.' },
        { kind: 'json', label: 'Structured data', json: '{"a":1}' },
      ]);
    });

    it('shows the data itself when there was no text', () => {
      expect(rows(output('mcp_1_x', 'Structured content:\n{"rating":4}'))).toEqual({ Rating: '4' });
    });
  });

  describe('errors', () => {
    it('shows the message first, then the rest', () => {
      const blocks = toolErrorBlocks('{"code":"conflict","message":"Taken."}');
      expect(blocks[0]).toEqual({ kind: 'error', text: 'Taken.' });
      expect(rows(blocks)).toEqual({ Code: 'conflict' });
      expect(toolErrorBlocks('timeout')).toEqual([{ kind: 'error', text: 'timeout' }]);
    });
  });

  describe('live previews', () => {
    it('reads the part of cut-off JSON that arrived', () => {
      expect(parseCutJson('{"results":[{"title":"A","url":"u"},{"title":"Lon…')).toEqual({
        results: [{ title: 'A', url: 'u' }, { title: 'Lon…' }],
      });
      expect(parseCutJson('{"a":1,"b…')).toEqual({ a: 1 });
      expect(parseCutJson('{"a":"x\\…')).toEqual({ a: 'x…' });
      expect(parseCutJson('{"a":1,"b":tr…')).toEqual({ a: 1 });
    });

    it('leaves alone text that only looks like it', () => {
      expect(parseCutJson('[Note] and so on…')).toBeUndefined();
      expect(parseCutJson('{"a":1')).toBeUndefined();
      expect(output('x', '[Note] and so on…')).toEqual([{ kind: 'text', text: '[Note] and so on…' }]);
    });
  });

  describe('indentJson', () => {
    it('changes only the space between tokens', () => {
      expect(indentJson('{"a":12345678901234567890,"a":[],"b":[true,{"c":"x: {y}, \\"z\\""}]}')).toBe(
        '{\n  "a": 12345678901234567890,\n  "a": [],\n  "b": [\n    true,\n    {\n      "c": "x: {y}, \\"z\\""\n    }\n  ]\n}',
      );
    });

    it('leaves plain text alone', () => {
      expect(indentJson(' a  b ')).toBe(' a  b ');
    });
  });

  describe('text', () => {
    it('links web addresses only, without the punctuation after them', () => {
      expect(textLines('See https://a.example/x(1). Or (https://b.example/y), or ftp://c.')[0].parts).toEqual([
        { text: 'See ' },
        { text: 'https://a.example/x(1)', href: 'https://a.example/x(1)' },
        { text: '.' },
        { text: ' Or (' },
        { text: 'https://b.example/y', href: 'https://b.example/y' },
        { text: '),' },
        { text: ' or ftp://c.' },
      ]);
    });

    it('reads headings, bullets, bold and links in prose, and leaves plain text as written', () => {
      expect(textLines('# Title\n- **Bold** [here](https://a.example/)', true)).toEqual([
        { heading: true, parts: [{ text: 'Title' }] },
        { bullet: true, parts: [{ text: 'Bold', strong: true }, { text: ' ' }, { text: 'here', href: 'https://a.example/' }] },
      ]);
      expect(textLines('# Title')).toEqual([{ parts: [{ text: '# Title' }] }]);
    });

    it('describes an image instead of linking or loading it, and drops unsafe links', () => {
      expect(textLines('![Cat](https://a.example/cat.png) [x](javascript:alert(1))', true)[0].parts).toEqual([
        { text: '[Image: Cat]' },
        { text: ' ' },
        { text: 'x' },
      ]);
    });

    it('stays quick on text made to be slow to read', () => {
      const started = performance.now();
      for (const nasty of ['['.repeat(50_000), 'https://a.example/' + ')'.repeat(50_000), '# ' + ' #'.repeat(25_000)])
        textLines(nasty, true);
      indentJson('[' + '{"a":[1]},'.repeat(10_000) + '1]');
      expect(performance.now() - started).toBeLessThan(1500);
    });
  });

  it('safeHttpUrl takes http and https only', () => {
    expect(safeHttpUrl('https://a.example/x')).toBe('https://a.example/x');
    for (const bad of ['javascript:alert(1)', 'data:text/html,x', '//a.example', '/x', 'https://', 5, null])
      expect(safeHttpUrl(bad)).toBeUndefined();
  });

  it('humanizeKey', () => {
    expect(humanizeKey('mcp_server_url')).toBe('MCP server URL');
  });
});
