import { ChatGroup } from '../../core/models/chat-group.model';
import { Chat } from '../../core/models/chat.model';
import { ChatMessage } from '../../core/models/message.model';
import { CompactionEvent } from '../../core/models/memory.model';
import { Model } from '../../core/models/model.model';
import { PREVIEW_TOOL_TURNS } from './preview-tool-calls';

/** Sample data for the dev-only UI preview. Nothing here is sent to or read from the API. */

export const PREVIEW_MODELS: Model[] = [
  {
    id: 'preview-model',
    name: 'gpt-4.0-mini',
    display_name: 'GPT-4.0 mini',
    description: 'Sample model for the preview',
    provider: 'openai',
    tool_support: true,
    subscription_tier: 'low',
  },
];

export interface PreviewThread {
  chat: Chat;
  messages: ChatMessage[];
}

function buildThread(
  id: string,
  name: string,
  day: number,
  extra: Partial<Chat>,
  turns: readonly (readonly [user: string, assistant: string])[],
  bookmarked: readonly number[] = [],
): PreviewThread {
  const at = (minute: number) => new Date(2026, 11, day, 9, minute).toISOString();
  const messages = turns.flatMap(([user, assistant], turn): ChatMessage[] =>
    [user, assistant].map((text, side) => {
      const messageId = `${id}-${turn * 2 + side + 1}`;
      return {
        id: messageId,
        chat_id: id,
        message: text,
        origin: side === 0 ? 'User' : 'Assistant',
        sent_at: at(turn * 3 + side),
        bookmarked: bookmarked.includes(turn * 2 + side + 1),
        generation_model: side === 0 ? undefined : 'gpt-4.0-mini',
        generation_mood_name: side === 0 ? undefined : 'Standard',
        generation_expression_key: side === 0 ? undefined : EXPRESSIONS[turn % EXPRESSIONS.length],
        context_breakdown:
          side === 0
            ? undefined
            : {
                segments: [{ kind: 'history_turn', segments: turn + 1, tokens: 120 * (turn + 1), cacheable: false }],
                total_tokens: 120 * (turn + 1),
                budget_tokens: 30000,
                captured_at: at(turn * 3 + side),
              },
      };
    }),
  );
  addExpressionReasons(messages);
  markCheckpoints(messages);
  return {
    chat: {
      id,
      user_id: 'preview-user',
      name,
      created_at: at(0),
      updated_at: at(turns.length * 3),
      ...extra,
    },
    messages,
  };
}

/** A thread whose replies carry sample tool calls, for looking at the tool-call panels. */
function buildToolThread(id: string, name: string, day: number, extra: Partial<Chat>): PreviewThread {
  const thread = buildThread(
    id,
    name,
    day,
    extra,
    PREVIEW_TOOL_TURNS.map(([user, assistant]) => [user, assistant]),
  );
  PREVIEW_TOOL_TURNS.forEach(([, , calls], turn) => {
    const reply = thread.messages[turn * 2 + 1];
    reply.tool_calls = calls.map((call, i) => ({
      ...call,
      id: `${reply.id}-call-${i + 1}`,
      chat_message_id: reply.id,
      created_at: reply.sent_at,
      updated_at: reply.sent_at,
    }));
  });
  return thread;
}

/** UUIDs, because the layout only offers the side panel on a UUID thread path. */
const threadId = (n: number) => `00000000-0000-4000-8000-00000000000${n}`;
/** Expression names an assistant reply can carry, as the app shows them with the avatar. */
const EXPRESSIONS = ['curious', 'thoughtful', 'warm', 'focused', 'playful'];

export const FIRST_THREAD_ID = threadId(1);

const groupId = (n: number) => `00000000-0000-4000-8000-00000000010${n}`;
const TRIPS = groupId(1);
const HARBOR_MYSTERY = groupId(2);

/** A folder with threads, a shared sandbox (ADR 0x069), and an empty folder. The preview backend counts their threads. */
export function createPreviewGroups(): Omit<ChatGroup, 'thread_count' | 'archived_count'>[] {
  const at = '2026-12-10T09:00:00.000Z';
  const group = (id: string, name: string, context_scope: ChatGroup['context_scope']) => ({
    id,
    name,
    context_scope,
    hidden: false,
    created_at: at,
    updated_at: at,
  });
  return [group(TRIPS, 'Trips', 'account'), group(HARBOR_MYSTERY, 'Harbor mystery', 'sandbox'), group(groupId(3), 'Recipes', 'account')];
}

export function createPreviewThreads(): PreviewThread[] {
  return [
    buildThread(
      threadId(1),
      'Planning a week in Kyoto',
      14,
      { is_favorite: true, tags: ['travel'], group_id: TRIPS },
      [
        [
          'I have seven days in Kyoto in early April. Where do I start?',
          'Group your days by area so you are not crossing the city twice:\n\n1. **Higashiyama** for temples and old streets\n2. **Arashiyama** for the bamboo grove and river\n3. **Fushimi** for the shrine gates',
        ],
        [
          'I hate crowds. Any way around them?',
          'Go early. Fushimi Inari is open all night, so a **6am** start gets you the lower gates almost to yourself.',
        ],
        [
          'Is a day trip to Nara worth it?',
          'Yes, if you can spare one day. It is under an hour by train, and the park and Todai-ji fit comfortably before mid-afternoon.',
        ],
        [
          'Great, draft day one for me.',
          '**Day one, Higashiyama**\n\n- 7:00 Kiyomizu-dera\n- 9:30 Sannenzaka and Ninenzaka\n- 12:00 Lunch near Yasaka Shrine\n- 15:00 Philosopher’s Path',
        ],
      ],
      [2, 8],
    ),
    buildThread(
      threadId(2),
      'Debugging a slow SQL query',
      15,
      { tags: ['work', 'sql'], unread_count: 1 },
      [
        [
          'This query takes 8 seconds on 2M rows. What should I check first?',
          'Run it with `EXPLAIN (ANALYZE, BUFFERS)` and look for a sequential scan on the large table.',
        ],
        [
          'It is scanning `orders` sequentially. I filter on customer_id and created_at.',
          'Add a composite index, equality column first:\n\n```sql\nCREATE INDEX CONCURRENTLY idx_orders_customer_created\n  ON orders (customer_id, created_at);\n```',
        ],
        [
          'Down to 40ms. Why does column order matter?',
          'The index is sorted by `customer_id`, then `created_at`. An equality match narrows to one contiguous block, and the date range is read in order inside it.',
        ],
      ],
      [4],
    ),
    buildThread(threadId(3), 'Short story: the lighthouse keeper', 16, { tags: ['writing'] }, [
      [
        'Give me an opening line about a lighthouse keeper who never sees the sea.',
        '*Every night for thirty-one years, Maren lit the lamp for ships she had only ever heard.*',
      ],
      [
        'Why has she never seen it?',
        'Perhaps the fog has not lifted since the day she arrived. It gives the story a clear ending: the morning it does.',
      ],
      [
        'I love that. What does she do when it lifts?',
        'She looks for a long while, then turns the lamp on in broad daylight, so the ships know she can finally see them too.',
      ],
      ['Suggest a title.', 'Three options:\n\n- **Clear Weather**\n- **The Lamp in Daylight**\n- **Thirty-One Years of Fog**'],
      ['The second one.', '**The Lamp in Daylight** it is. Want me to outline the middle section next?'],
    ]),
    buildToolThread(threadId(4), 'Tool calls: trip research', 13, { tags: ['travel'], group_id: TRIPS }),
    buildThread(threadId(5), 'Session 2: the ferry log', 12, { context_scope: 'sandbox', group_id: HARBOR_MYSTERY }, [
      [
        'I ask the harbor master for the ferry log.',
        'Odell hands it over without looking at you. The page for Tuesday has been cut out, very neatly.',
      ],
      ['Is there anything on the next page?', 'Dents from a heavy pen. You can make out a time, **4:40**, and half a name: *Mar*.'],
    ]),
    buildThread(threadId(6), 'Session 1: the missing ferry', 11, { context_scope: 'sandbox', group_id: HARBOR_MYSTERY }, [
      [
        'Let’s play a mystery. I’m a retired postwoman in a small harbor town.',
        'The bell on the pier has not rung this morning, Inge. The ferry is an hour late, and nobody at the harbor will say so out loud.',
      ],
    ]),
  ];
}

/** A drawn face, so one sample reply shows a real portrait; the others show the initial. */
const PORTRAIT =
  'data:image/svg+xml,' +
  encodeURIComponent(
    '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 110 146"><rect width="110" height="146" fill="#7c9cc4"/><circle cx="55" cy="62" r="34" fill="#f4d9c0"/><circle cx="43" cy="58" r="4"/><circle cx="67" cy="58" r="4"/><path d="M44 78q11 6 22 0" fill="none" stroke="#000" stroke-width="3"/><path d="M10 146q45-70 90 0z" fill="#38506e"/></svg>',
  );

/**
 * Why each sample reply got its expression, by reply number: with a label, long and in the third
 * person as older reasons are, without a reason, and short.
 * Kept apart from the thread text above.
 */
const EXPRESSION_REASONS: readonly { label?: string; reason?: string }[] = [
  {
    label: 'interested, asking or exploring',
    reason: 'You have a whole week and no plan yet, and I want to know which part of the city pulls you first.',
  },
  {
    label: 'weighing options carefully',
    reason:
      'The user says they hate crowds, and the reply takes that seriously: it looks for the quietest hours, weighs an early start against a late one, and settles on a specific time. The tone is calm and considered instead of excited, and there is no joke or worry in it, so neither playful nor concerned fits as well. It also carries on from the curious expression before it, moving from open questions to a considered answer that the user can act on tomorrow.',
  },
  {},
  { reason: 'You asked for a plan, so I got straight down to it.' },
];

function addExpressionReasons(messages: ChatMessage[]): void {
  messages
    .filter(m => m.origin === 'Assistant')
    .forEach((m, i) => {
      const sample = EXPRESSION_REASONS[i % EXPRESSION_REASONS.length];
      m.generation_personality = 'Atlas';
      if (i === 1) m.generation_expression_image_url = PORTRAIT;
      m.generation_expression_label = sample.label ?? null;
      m.generation_expression_reasoning = sample.reason ?? null;
    });
}

/**
 * Sample checkpoints, one per state of the chat's checkpoint marker: a full one, one that stopped part
 * way, and (in CHECKPOINT_MESSAGES only) one with no record. The last is of a thread in the shared
 * sandbox, whose scratchpad its other threads use too.
 */
const CHECKPOINT_MESSAGES = [`${threadId(1)}-6`, `${threadId(2)}-4`, `${threadId(3)}-4`, `${threadId(5)}-4`];

function markCheckpoints(messages: ChatMessage[]): void {
  for (const m of messages) if (CHECKPOINT_MESSAGES.includes(m.id)) m.checkpoint_completed_at = m.sent_at;
}

export function previewCheckpoints(): CompactionEvent[] {
  const at = '2026-12-14T14:08:00.000Z';
  const snapshot = (id: string, kind: 'summary' | 'scratchpad', content: string) => ({ id, kind, content, created_at: at });
  const sandboxNotes = (id: string, content: string) => ({ ...snapshot(id, 'scratchpad', content), chat_id: threadId(5) });
  const memory = (n: number, content: string) => ({ memory_id: `preview-memory-${n}`, content, scope: 'User' });
  return [
    {
      id: 'preview-checkpoint-1',
      chat_id: threadId(1),
      chat_name: 'Planning a week in Kyoto',
      personality_id: 'atlas',
      assistant_message_id: CHECKPOINT_MESSAGES[0],
      reason: 'assistant_messages_since_checkpoint (5) >= 5',
      old_summary: snapshot('s1', 'summary', ''),
      new_summary: snapshot(
        's2',
        'summary',
        'The user is planning seven days in Kyoto in early April and wants to avoid crowds.\n\nAgreed so far: group days by area, visit Fushimi Inari at 6am, and take one day trip to Nara. Next: a plan for day one.',
      ),
      old_scratchpad: snapshot(
        'p1',
        'scratchpad',
        'Likes short answers.\nTravels with a film camera.\nVegetarian.\nWorks in UTC-5.\nTrip idea: somewhere in Japan, dates open.',
      ),
      new_scratchpad: snapshot(
        'p2',
        'scratchpad',
        'Likes short answers.\nTravels with a film camera.\nVegetarian.\nWorks in UTC-5.\nTrip idea: Kyoto in Japan, seven days in early April.\nDislikes crowds; happy to start at 6am.',
      ),
      created_memories: [
        memory(1, 'The user is spending seven days in Kyoto in early April.'),
        memory(2, 'The user dislikes crowds and will get up early to avoid them.'),
        memory(3, 'The user wants a day trip to Nara.'),
        memory(4, 'The user prefers temples and old streets to museums.'),
        memory(5, 'The user would like each day grouped by area.'),
      ],
      merge_events: [
        {
          id: 'preview-merge-1',
          survivor_memory_id: 'preview-memory-9',
          merge_type: 'fold_live',
          content: 'The user is vegetarian and eats eggs and dairy.',
          duplicates_folded: 1,
          created_at: at,
          updated_at: at,
        },
      ],
      extraction_log: {
        mode: 'loop',
        status: 'done',
        model: 'gpt-4.0-mini',
        rounds: 2,
        max_rounds: 10,
        outcome: 'Saved the trip facts and joined two notes about food.',
        entries: [
          { round: 1, kind: 'tool', tool: 'find_context', summary: 'food, diet, vegetarian' },
          {
            round: 2,
            kind: 'tool',
            tool: 'create_memory',
            summary: 'Seven days in Kyoto in early April',
            memory_ids: ['preview-memory-1'],
          },
          { round: 2, kind: 'skip', summary: 'The 6am start: a plan for one day, not a lasting fact.' },
        ],
        started_at: at,
        finished_at: at,
      },
      created_at: at,
      updated_at: at,
    },
    {
      id: 'preview-checkpoint-2',
      chat_id: threadId(2),
      personality_id: 'atlas',
      assistant_message_id: CHECKPOINT_MESSAGES[1],
      old_summary: snapshot('s3', 'summary', 'The user is speeding up a slow query.'),
      old_scratchpad: snapshot('p2', 'scratchpad', 'Works with SQL.'),
      new_scratchpad: snapshot('p2', 'scratchpad', 'Works with SQL.'),
      extraction_log: {
        mode: 'loop',
        status: 'failed',
        rounds: 1,
        max_rounds: 10,
        error: 'The model stopped responding.',
        entries: [],
        started_at: at,
      },
      created_at: at,
      updated_at: at,
    },
    {
      id: 'preview-checkpoint-3',
      chat_id: threadId(5),
      chat_name: 'Session 2: the ferry log',
      personality_id: 'atlas',
      assistant_message_id: CHECKPOINT_MESSAGES[3],
      reason: 'assistant_messages_since_checkpoint (5) >= 5',
      new_summary: snapshot('s4', 'summary', 'Inge got the ferry log from Odell. The page for Tuesday is cut out.'),
      old_scratchpad: sandboxNotes('p3', 'Inge is a retired postwoman.\nThe ferry never arrived on Tuesday.'),
      new_scratchpad: sandboxNotes(
        'p4',
        'Inge is a retired postwoman.\nThe ferry never arrived on Tuesday.\nThe log for that day is cut out: 4:40, "Mar...".',
      ),
      created_at: at,
      updated_at: at,
    },
  ];
}
