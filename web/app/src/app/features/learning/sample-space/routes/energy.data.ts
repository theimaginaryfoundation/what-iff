import type { AgentRun, AgentRunEvent, ChatMessage } from '../../../../core/models/message.model';
import { FILES, PERSONALITIES, THREADS } from '../cast';
import { ago } from '../sample-route';
import { STRONG_MODEL } from './account';
import { attachment } from './files.data';
import { asked, call, replied } from './message';

const ENERGY = THREADS.energy;
const atlas = PERSONALITIES.atlas;

/** The rows of the file Robin attached. */
function readings(): string {
  const weeks =
    '61,2,days 87,6,nights 59,2,days 90,6,nights 63,3,days 92,7,nights 60,2,days 89,6,nights 64,3,days 94,7,nights 62,2,days 91,6,nights';
  let meter = 18_204;
  const rows = weeks.split(' ').map((week, i) => {
    meter += parseInt(week, 10);
    return `${ago((12 - i) * 7).slice(0, 10)},${meter},${week}`;
  });
  return ['week_ending,meter_kwh,used_kwh,dryer_loads,shift', ...rows].join('\n');
}

const CALLS = [
  call(
    'agent_file_read',
    { action: 'read', file: 'meter-readings.csv', start_line: 1 },
    {
      file: { id: FILES.energy, path: 'meter-readings.csv', bytes: 372, lines: 13, editable: false },
      start_line: 1,
      end_line: 13,
      total_lines: 13,
      content: readings(),
    },
    1,
  ),
  call(
    'find_context',
    { mode: 'investigate', query: 'What runs on electricity in the flat, and since when?' },
    {
      mode: 'investigate',
      search_type: 'semantic',
      answer:
        'The flat on Harbour Street has **electric heating** and a **very old tumble dryer** that came with it. Robin moved in last autumn and works nights every other week.',
      memories: [
        'Robin lives on [[Harbour Street]], in a flat with tall windows and a very old tumble dryer.',
        'Robin is a nurse and works nights every other week.',
      ],
      chunks: [],
      conversations: [],
      has_more: false,
    },
    2,
  ),
  call(
    'web_search',
    { query: 'old vented tumble dryer kWh per full load', max_results: 3 },
    {
      query: 'old vented tumble dryer kWh per full load',
      results: [
        {
          title: 'What a dryer load really uses',
          url: 'https://home-energy-notes.example/dryers',
          snippet: 'Older vented models take 4 to 5 kWh for a full load. A heat pump dryer takes 1.5 to 2.',
        },
        {
          title: 'Measured: twelve dryers, one basket of towels',
          url: 'https://plugmeter.example/dryer-test',
          snippet: 'The two oldest machines used 4.4 and 4.6 kWh. A clogged filter added another 0.4.',
        },
      ],
    },
    3,
  ),
];

/** The notes of a run in the order they came. `call: n` stands for the nth of the calls above. */
const STEPS: ({ thought: string } | { said: string } | { call: number })[][] = [
  [
    { thought: 'Twelve weeks of readings, one row a week, with dryer loads and shifts. Read the file first, before I have an opinion.' },
    { call: 0 },
    { said: 'Every second week is high. The high ones are the weeks on nights.' },
  ],
  [
    {
      thought:
        'Days: 369 kWh over 6 weeks, 61.5 on average. Nights: 543 over 6, 90.5 on average. The difference is 29 kWh a week. Loads go from 2.3 to 6.3, so 4 more. What else in the flat runs on electricity?',
    },
    { call: 1 },
  ],
  [
    { thought: 'An old dryer is the obvious suspect. I need a figure for one load, and not from memory.' },
    { call: 2 },
    { said: 'Two sources agree on about 4.5 kWh for an old vented dryer.' },
  ],
  [
    {
      thought:
        '4 loads at 4.5 kWh is 18 kWh. That is not 29. 11 kWh are missing. Robin sleeps at home during the day in those weeks, and the heating is electric. It fits, but nothing in the file measures it, so I have to call it a guess.',
    },
  ],
];

const PLAN = [
  'Read the meter readings',
  'Compare weeks on days with weeks on nights',
  'Look up what an old dryer uses per load',
  'Check that the parts add up, and say what is a guess',
];

const EXTRA = `It's mostly the tumble dryer, in the weeks you work nights.

| Average week | Used | Dryer loads |
| --- | ---: | ---: |
| On days | 61.5 kWh | 2.3 |
| On nights | 90.5 kWh | 6.3 |
| **Difference** | **29 kWh** | **4** |

- Dryer: 4 more loads × 4.5 kWh = 18 kWh. The 4.5 is what an old vented model takes. I looked it up.
- What is left: 29 − 18 = 11 kWh. I think that's the heating, which runs while you sleep at home during the day. **This part is a guess.** Nothing in your file measures it.

At $0.30 per kWh that is 29 × 0.30 = $8.70 for every week on nights, about $19 a month.

The cheapest fix is to wash your work clothes twice in those weeks instead of after every shift. Two loads fewer is 2 × 4.5 = 9 kWh, or $2.70 a week.

I assumed the $0.30. What does your bill say?`;

const answered = replied(
  ENERGY,
  ago(4, 2, 57),
  {
    who: atlas,
    face: 'thinking',
    model: STRONG_MODEL,
    calls: CALLS,
    sizes: {
      system_prompt: 1410,
      scratchpad: 190,
      attachment_context: 260,
      history_tool_calls: 2140,
      tool_result: 890,
      developer_context: 910,
    },
  },
  EXTRA,
);

function event(note: (typeof STEPS)[number][number]): AgentRunEvent {
  if ('call' in note) return { kind: 'tool_call', tool_call_id: answered.tool_calls?.[note.call].id };
  return 'said' in note ? { kind: 'text', text: note.said } : { kind: 'reasoning', text: note.thought };
}
const run: AgentRun = {
  version: 1,
  steps: STEPS.map((notes, i) => ({ step: i + 1, events: notes.map(event) })),
  plan: PLAN.map(content => ({ content, status: 'completed' })),
  end_reason: 'done',
};
answered.agent_run = run;
Object.assign(answered.context_breakdown ?? {}, { agent_loop: 'advanced', checkpoint_input_tokens: 12_090, run_budget_tokens: 120_000 });

/** "Why is the power bill up?": one question that Atlas worked through in steps, and a short one after it. */
export const ENERGY_MESSAGES: ChatMessage[] = [
  asked(
    ENERGY,
    ago(4, 3),
    "The power bill is up again and I haven't bought anything new. I've been writing down the meter every Sunday, because you told me to. What is it?",
    { attachments: [attachment(FILES.energy)] },
  ),
  answered,
  asked(ENERGY, ago(2, 3, 12), '31 cents. And the dryer came with the flat, I think it is older than the lift.'),
  replied(
    ENERGY,
    ago(2, 3, 11),
    {
      who: atlas,
      face: 'content',
      model: STRONG_MODEL,
      sizes: { system_prompt: 1410, scratchpad: 190, history_turn: 610, history_tool_calls: 3030 },
    },
    `Then it is 29 kWh × $0.31 = $8.99 for every week on nights, or about $19 a month. The answer doesn't change.

To check my guess about the heating: turn it down before you go to bed for one week on nights, and write down the meter as usual. If I'm right, that week comes in about 11 kWh lower. If I'm wrong, I would like to know.`,
  ),
];
