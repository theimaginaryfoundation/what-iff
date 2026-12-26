import { ToolCallStatus } from '../../../core/models/toolcall.model';
import { summarizeToolCall } from './tool-summary.helpers';

const ID = '00000000-0000-4000-8000-000000000001';
const json = (value: unknown) => (typeof value === 'string' ? value : JSON.stringify(value));
const summary = (tool_name: string, input: unknown, output: unknown = '', status: ToolCallStatus = 'complete') =>
  summarizeToolCall({ tool_name, tool_input: json(input), tool_output: json(output), tool_error: '' }, status);
const failure = (tool_name: string, tool_error: string) =>
  summarizeToolCall({ tool_name, tool_input: '{"url":"https://a.example"}', tool_output: '', tool_error }, 'error');

describe('summarizeToolCall', () => {
  it('counts what a search found, ahead of the query so a narrow row keeps it', () => {
    expect(summary('web_search', { query: 'red fox' }, { results: [{ title: 'a' }, { title: 'b' }] })).toBe('2 results for “red fox”');
    expect(summary('web_search', { query: 'red fox' }, { results: [] })).toBe('No results for “red fox”');
    // Its note is an instruction to the agent.
    expect(summary('look_outside', { query: 'the date' }, { memories: [], note: "Don't speculate." })).toBe('No memories for “the date”');
    expect(summary('web_search', 'red fox', 'Queries: red fox\nSources:\n- Foxes (https://a.example/x)')).toBe('1 result for “red fox”');
    expect(summary('web_search', { query: 'red fox' }, '', 'running')).toBe('“red fox”');
  });

  it('counts the sources recalled for a question', () => {
    const query = { mode: 'search', query: 'Kyoto' };
    expect(summary('find_context', query, { memories: ['a', 'b'] })).toBe('2 memories for “Kyoto”');
    expect(summary('find_context', query, { memories: ['a'], chunks: [{ source_type: 'file', name: 'x', text: 'y' }] })).toBe(
      '2 sources for “Kyoto”',
    );
    expect(summary('find_context', query, { mode: 'search' })).toBe('Nothing found for “Kyoto”');
  });

  it('counts loaded memories instead of showing their heading', () => {
    const memory = (text: string) => `${text} [stored_at=2026-11-02T08:14:00Z age_days=4]`;
    const memories = `Retrieved memories:\n\n ${memory('One.')}\n\n${memory('Two.')}`;
    expect(summary('Load Memory', '', memories)).toBe('2 memories');
    expect(summary('Load Memory', '', `Retrieved memories:\n\n ${memory('One.')}`)).toBe('1 memory');
    expect(summary('Load Context', '', `${memories}\n\nAlso retrieved:\n\n- your file a.md`)).toBe('2 memories and 1 other item');
    expect(summary('Load Context', '', 'Retrieved context:\n\n - your file a.md')).toBe('1 item');
    expect(summary('Load Memory', '', `${memories.slice(0, -20)}…`)).toBe('');
  });

  it('shows the new wording of a memory, or why it changed, never its id', () => {
    expect(
      summary('update_memory', { memory_id: ID, content: 'Stays seven days.', reason: 'Fixed.' }, { success: true, memory_id: ID }),
    ).toBe('Stays seven days.');
    expect(summary('archive_memory', { memory_id: ID, reason: 'Out of date.' }, { success: true, memory_id: ID })).toBe('Out of date.');
  });

  it('shows an address as its site and a short path', () => {
    expect(summary('fetch_page', { url: 'https://www.example.org/travel/kyoto/?ref=1' }, { url: 'x', content: 'Hi' })).toBe(
      'example.org/travel/kyoto',
    );
    expect(summary('fetch_page', { url: `https://a.example/${'x'.repeat(80)}` })).toMatch(/^a\.example\/x{30}…$/);
  });

  it('says how many of what was listed', () => {
    expect(summary('list', { kind: 'jobs' }, { items: [{ name: 'a' }, { name: 'b' }] })).toBe('2 jobs');
    expect(summary('list', { kind: 'files' }, { items: [{ name: 'a' }], total_count: 57 })).toBe('1 of 57 files');
    expect(summary('list', { kind: 'mcp_servers' }, { items: [] })).toBe('No MCP servers');
    expect(summary('list', { kind: 'jobs' }, '', 'running')).toBe('Jobs');
  });

  it('names a file by its path, from the result when it was asked for by id', () => {
    const result = { file: { id: ID, path: 'a.md' }, content: 'x\ny' };
    expect(summary('agent_file_read', { action: 'read', file: 'a.md' }, result)).toBe('a.md · 2 lines');
    expect(summary('agent_file_read', { action: 'read', file: ID }, result)).toBe('a.md · 2 lines');
  });

  describe('any other tool', () => {
    it('shows its most telling text, then what came of it', () => {
      expect(summary('create_agent_job', { prompt: 'Look it up', title: 'Forecast' }, { status: 'active', warnings: [] })).toBe(
        'Forecast · active',
      );
      expect(
        summary('mcp_1_places', { category: 'cafe', near: 'Gojo, Kyoto', open: true }, 'Results:\n- Two at https://a.example/x.'),
      ).toBe('Gojo, Kyoto · Two at a.example/x.');
      expect(summary('mcp_1_x', { near: 'Gojo' }, 'Structured content:\n{"places":[{"name":"a"}]}')).toBe('Gojo · 1 place');
    });

    it('looks inside lists and objects when there is no text beside them', () => {
      expect(summary('ask_user', { questions: [{ question: 'Which day?' }] })).toBe('Which day?');
      expect(summary('load_tools', { names: ['diagram', 'list_modes'] })).toBe('diagram, list_modes');
    });

    it('says nothing rather than show ids, settings or a dump', () => {
      expect(summary('x', { chat_id: ID, ref: ID, action: 'read', limit: 5, since: '2026-12-01' }, { success: true, id: 'a' })).toBe('');
      expect(summary('x', '', '')).toBe('');
      expect(summary('x', '{}', 'Results:')).toBe('');
    });

    it('keeps the result in view after a long subject', () => {
      expect(summary('x', { title: 'word '.repeat(40) }, { status: 'saved' })).toMatch(/^.{40,48} · saved$/);
    });

    it('does not count a list a live preview cut off', () => {
      expect(summary('x', { title: 'A' }, '{"results":[{"id":1},{"id":…')).toBe('A');
      expect(summary('web_search', { query: 'fox' }, '{"results":[{"title":"a"},{"tit…')).toBe('“fox”');
    });
  });

  it('shows only the short message of an error', () => {
    expect(failure('fetch_page', 'fetch page failed: the site did not answer')).toBe('The site did not answer');
    expect(failure('mcp_1_x', '{"code":"conflict","message":"Taken.","id":"1"}')).toBe('Taken.');
    expect(failure('x', 'timeout\nstack line')).toBe('Timeout');
    expect(summary('list', { kind: 'jobs' }, { error: 'Try again.' })).toBe('Jobs · Try again.');
  });
});
