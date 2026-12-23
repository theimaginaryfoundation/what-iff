import { Chat } from '../../core/models/chat.model';
import { ChatMessage } from '../../core/models/message.model';
import { Model } from '../../core/models/model.model';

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

/** UUIDs, because the layout only offers the side panel on a UUID thread path. */
const threadId = (n: number) => `00000000-0000-4000-8000-00000000000${n}`;
/** Expression names an assistant reply can carry, as the app shows them with the avatar. */
const EXPRESSIONS = ['curious', 'thoughtful', 'warm', 'focused', 'playful'];

export const FIRST_THREAD_ID = threadId(1);

export function createPreviewThreads(): PreviewThread[] {
  return [
    buildThread(
      threadId(1),
      'Planning a week in Kyoto',
      14,
      { is_favorite: true, tags: ['travel'] },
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
  ];
}

/** A drawn face, so one sample reply shows a real portrait; the others show the initial. */
const PORTRAIT =
  'data:image/svg+xml,' +
  encodeURIComponent(
    '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 110 146"><rect width="110" height="146" fill="#7c9cc4"/><circle cx="55" cy="62" r="34" fill="#f4d9c0"/><circle cx="43" cy="58" r="4"/><circle cx="67" cy="58" r="4"/><path d="M44 78q11 6 22 0" fill="none" stroke="#000" stroke-width="3"/><path d="M10 146q45-70 90 0z" fill="#38506e"/></svg>',
  );

/**
 * Why each sample reply got its expression, by reply number: with a label, long, without a reason, and short.
 * Kept apart from the thread text above.
 */
const EXPRESSION_REASONS: readonly { label?: string; reason?: string }[] = [
  { label: 'interested, asking or exploring', reason: 'The reply opens a new plan and invites the user to explore the city area by area.' },
  {
    label: 'weighing options carefully',
    reason:
      'The user says they hate crowds, and the reply takes that seriously: it looks for the quietest hours, weighs an early start against a late one, and settles on a specific time. The tone is calm and considered instead of excited, and there is no joke or worry in it, so neither playful nor concerned fits as well. It also carries on from the curious expression before it, moving from open questions to a considered answer that the user can act on tomorrow.',
  },
  {},
  { reason: 'The reply is a tight, practical list.' },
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
