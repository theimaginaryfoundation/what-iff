import { ToolCall } from '../../core/models/toolcall.model';

/**
 * Sample tool calls for the dev-only UI preview, in the shapes the server saves: one of each result
 * with a view of its own, plus a generic one, an MCP one and two failures.
 */

type SampleCall = Pick<ToolCall, 'tool_name' | 'tool_input' | 'tool_output' | 'tool_error'>;

const call = (tool_name: string, input: unknown, output: unknown, error = ''): SampleCall => ({
  tool_name,
  tool_input: typeof input === 'string' ? input : JSON.stringify(input),
  tool_output: typeof output === 'string' ? output : JSON.stringify(output),
  tool_error: error,
});

const LOAD_MEMORY = call(
  'Load Memory',
  '',
  [
    'Retrieved memories:',
    ' Note on recalled memories: prefer durable facts; be wary of older memories (see age_days), especially ones referencing transient state.',
    'Prefers trains to flights when the trip is under six hours. [stored_at=2026-11-02T08:14:00Z age_days=44 relevance=0.71]',
    'Is vegetarian, and eats fish now and then when travelling.\n\nAsked for this to be checked before booking any restaurant. [stored_at=2026-09-18T19:40:00Z age_days=89 confidence=0.90 reconfirmed=3x]',
    'Has a sister in Osaka who may join for a day. [stored_at=2026-12-10T11:05:00Z age_days=6]',
    'Also retrieved:',
    '- entity "Kyoto trip": Seven days in early April, staying near Gojo. [read: entity_get "Kyoto trip"]',
    '- your file travel/packing-list.md (changed 3 days ago) [read: agent_file_read "travel/packing-list.md"]',
  ].join('\n\n'),
);

const WEB_SEARCH = call(
  'web_search',
  { query: 'Kyoto cherry blossom forecast April', recency: 'month', max_results: 4 },
  {
    query: 'Kyoto cherry blossom forecast April',
    results: [
      {
        title: 'Cherry blossom forecast: first dates for western Japan',
        url: 'https://www.example.org/travel/japan/blossom-forecast',
        snippet: 'Kyoto is expected to open on 25 March and reach full bloom on 3 April, about two days earlier than an average year.',
        published: '2026-12-12',
      },
      {
        title: 'Where to see blossom in Kyoto without the crowds',
        url: 'https://blog.example.com/kyoto-quiet-blossom',
        snippet: 'The canal beside the Philosopher’s Path is busiest between 10 and 4. Keage Incline is quiet before 7.',
      },
      {
        title: 'Kyoto City: seasonal calendar',
        url: 'https://city.example.net/en/calendar?month=4',
        published: '2026-11-30',
      },
    ],
  },
);

const FETCH_PAGE = call(
  'fetch_page',
  { url: 'https://blog.example.com/kyoto-quiet-blossom', objective: 'quiet times and places' },
  {
    url: 'https://blog.example.com/kyoto-quiet-blossom',
    title: 'Where to see blossom in Kyoto without the crowds',
    content:
      '# Quiet blossom\n\nMost people arrive **after breakfast**. If you can be out by six, you have the city to yourself.\n\n![Keage Incline](https://blog.example.com/keage.jpg)\n\n## Three places to start\n\n- Keage Incline, a disused railway lined with trees\n- The [Kamo river](https://blog.example.com/kamo) north of Demachiyanagi\n- Ninna-ji, whose trees flower a week later than the rest\n\n## Getting around\n\nBuses fill up from nine. A bicycle covers all three in a morning, and most guesthouses near Gojo lend them out for the day. Leave it at a paid stand: bicycles left on the street are taken away.\n\n## If it rains\n\nPetals fall fast in rain, so go the same day rather than waiting. The covered market at Nishiki makes an easy lunch stop afterwards.',
    truncated: true,
  },
);

const FIND_CONTEXT = call(
  'find_context',
  { mode: 'investigate', query: 'What did we decide about where to stay in Kyoto?', time_scope: 'last 3 months' },
  {
    mode: 'investigate',
    search_type: 'semantic',
    answer:
      'You settled on **a guesthouse near Gojo**, because it is a short walk from the station and quieter than Gion.\n\nBreakfast was the open question.',
    memories: ['Wants to stay near Gojo in Kyoto, not Gion. [stored_at=2026-11-21T10:02:00Z age_days=25]'],
    chunks: [
      {
        source_type: 'conversation',
        name: 'Where to stay in Kyoto',
        index: 12,
        text: 'Gojo it is. Can you check whether any of them do an early breakfast?',
        conversation_id: '00000000-0000-4000-8000-0000000000aa',
      },
      {
        source_type: 'file',
        name: 'travel/guesthouses.md',
        attachment_id: '00000000-0000-4000-8000-0000000000ab',
        index: 0,
        text: 'Gojo shortlist: two guesthouses under 15,000 yen a night, both with bicycle hire.',
      },
    ],
    conversations: [
      {
        conversation_id: '00000000-0000-4000-8000-0000000000aa',
        conversation_name: 'Where to stay in Kyoto',
        messages: [{ origin: 'User', sent_at: '2026-11-21T10:01:00Z', text: 'Not Gion, it is too busy in the evening.' }],
      },
    ],
    has_more: false,
  },
);

const UPDATE_MEMORY = call(
  'update_memory',
  {
    memory_id: '00000000-0000-4000-8000-0000000000ac',
    content: 'Visiting Kyoto for seven days from 2 April, staying near Gojo.',
    reason: 'The dates are now fixed.',
  },
  {
    success: true,
    memory_id: '00000000-0000-4000-8000-0000000000ac',
    before: 'Visiting Kyoto for a week in early April, staying near Gojo.',
    content: 'Visiting Kyoto for seven days from 2 April, staying near Gojo.',
  },
);

const LIST = call(
  'list',
  { kind: 'jobs' },
  {
    kind: 'jobs',
    count: 2,
    items: [
      {
        id: '00000000-0000-4000-8000-0000000000ad',
        name: 'Morning briefing',
        status: 'active',
        next_runtime: '2026-12-17T07:00:00Z',
        schedule: 'every day at 7am',
      },
      { id: '00000000-0000-4000-8000-0000000000ae', name: 'Check blossom forecast', status: 'paused', schedule: 'every Monday' },
    ],
  },
);

const AGENT_FILE_READ = call(
  'agent_file_read',
  { action: 'read', file: 'travel/packing-list.md', start_line: 1 },
  {
    file: { id: '00000000-0000-4000-8000-0000000000af', path: 'travel/packing-list.md', bytes: 131, lines: 8, editable: true },
    start_line: 1,
    end_line: 8,
    total_lines: 8,
    content:
      '# Packing list\n\n- Rain jacket\n- Walking shoes, already worn in\n- Plug adapter (type A)\n\n## To buy\n- A small towel for temple visits',
  },
);

const SUBAGENT = call(
  'run_subagent',
  { message: 'Compare the train from Kansai airport to Kyoto with the airport bus. Keep it short.' },
  {
    success: true,
    model: 'gpt-4.0-mini',
    model_id: '00000000-0000-4000-8000-0000000000b0',
    output:
      '**Train:** about 75 minutes, no changes, reserved seats.\n\n**Bus:** about 90 minutes, cheaper, and it can be late in traffic.',
  },
);

const MCP = call(
  'mcp_7a1b2c3d_search_places',
  { near: 'Gojo, Kyoto', category: 'cafe', open_now: true },
  'Found 2 cafes near Gojo. Details: https://places.example.com/gojo\n\nStructured content:\n{"places":[{"id":"p1","name":"Corner Coffee","rating":4.6},{"id":"p2","name":"River Beans","rating":4.4}]}',
);

const GENERIC = call(
  'create_agent_job',
  {
    title: 'Check blossom forecast',
    schedule_input: 'every Monday at 8am',
    prompt: 'Look up the latest Kyoto blossom forecast and tell me if the full bloom date has moved.',
  },
  {
    success: true,
    job_id: '00000000-0000-4000-8000-0000000000b1',
    status: 'active',
    next_run_at: '2026-12-21T08:00:00Z',
    recurring: true,
    model_override: null,
    warnings: [],
  },
);

const FAILED = call(
  'fetch_page',
  { url: 'https://closed.example.com/tickets' },
  '',
  'fetch page failed: the site did not answer within 20 seconds',
);

const FAILED_MCP = call(
  'mcp_7a1b2c3d_book_table',
  { place_id: 'p1', people: 2 },
  '',
  '{"code":"conflict","message":"That table was taken a moment ago.","retry_after":30}',
);

/** The sample thread's turns: what the user asked, the reply, and the calls made for it. */
export const PREVIEW_TOOL_TURNS: readonly (readonly [user: string, assistant: string, calls: readonly SampleCall[]])[] = [
  ['When will the blossom be out?', 'Full bloom is forecast for **3 April**, so your dates work.', [LOAD_MEMORY, WEB_SEARCH, FETCH_PAGE]],
  ['Where did we say I would stay?', 'Near Gojo. I have noted the new dates too.', [FIND_CONTEXT, UPDATE_MEMORY]],
  ['What is still on my list?', 'Two jobs and a short packing list.', [LIST, AGENT_FILE_READ]],
  ['How do I get there from the airport?', 'Take the train.', [SUBAGENT]],
  ['Find a cafe and watch the forecast for me.', 'Done: two cafes, and a check every Monday.', [MCP, GENERIC]],
  ['Book it, and get temple tickets.', 'Neither worked just now. Shall I try again?', [FAILED, FAILED_MCP]],
];
