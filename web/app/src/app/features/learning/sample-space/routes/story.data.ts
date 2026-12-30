import type { ChatMessage } from '../../../../core/models/message.model';
import { FILES, PERSONALITIES, THREADS } from '../cast';
import { ago } from '../sample-route';
import { DRAFT, attachment } from './files.data';
import { asked, call, replied } from './message';

const STORY = THREADS.story;
const marlow = PERSONALITIES.marlow;
const MARLOW_SIZES = { system_prompt: 1520, scratchpad: 230 };

const PICTURE =
  'A lighthouse on a bare rock at night, its beam over black water, one small light far out answering. Quiet, cold, no people.';
const painted = call(
  'generate_image',
  { prompt: PICTURE, count: 1, quality: 'medium', aspect_ratio: 'square', filename_prefix: 'Skerry Point at night' },
  {
    success: true,
    prompt: PICTURE,
    quality: 'medium',
    aspect_ratio: 'square',
    count: 1,
    provider: 'openai',
    images: [{ name: 'Skerry Point at night.png', file_type: 'image/png' }],
  },
);
const lines = DRAFT.split('\n').length;
const draftRead = call(
  'agent_file_read',
  { action: 'read', file: 'The Lamp.md', start_line: 1 },
  {
    file: { id: FILES.draft, path: 'The Lamp.md', bytes: DRAFT.length, lines, editable: true },
    start_line: 1,
    end_line: lines,
    total_lines: lines,
    content: DRAFT,
  },
);

/** "The Lamp at Skerry Point": a story written by two. The draft itself is a file. */
export const STORY_MESSAGES: ChatMessage[] = [
  asked(STORY, ago(24), 'I want to write something. All I have is a lighthouse keeper and a lamp.'),
  replied(
    STORY,
    ago(23, 23, 59),
    { who: marlow, face: 'content', sizes: MARLOW_SIZES },
    "That's enough for a winter.\n\nWhat does the keeper want that the lamp can't give?",
  ),
  asked(STORY, ago(23, 23, 40), 'Somebody to answer, I think. Is that too sad?'),
  replied(
    STORY,
    ago(23, 23, 39),
    { who: marlow, face: 'thinking', sizes: { ...MARLOW_SIZES, history_turn: 90 } },
    `Only if the story notices. Let the keeper be busy. There's oil to carry, and the wind has to go in the log.

Then, on a slow night, one word goes out into the dark, for no reason at all. Write me that night. Leave out why.`,
  ),
  asked(STORY, ago(16, 0, 2), "I can't see the place yet. Can you paint it for me?"),
  replied(
    STORY,
    ago(16),
    { who: marlow, face: 'content', sizes: { ...MARLOW_SIZES, history_turn: 260, tool_result: 210 }, calls: [painted] },
    `Skerry Point, a little after two in the morning.

I put one small light out on the water, where there is no land. You don't have to use it.`,
    { attachments: [attachment(FILES.lighthouse)] },
  ),
  asked(STORY, ago(6, 8, 6), 'I used it. Now everybody who reads this is going to ask me who is answering. Do I have to tell them?'),
  replied(
    STORY,
    ago(6, 8, 5),
    { who: marlow, face: 'thinking', sizes: { ...MARLOW_SIZES, history_turn: 1180, history_tool_calls: 2050 } },
    `No. If you say who it is, you have a ghost story, or a rescue. If you don't, you have Ansa.

Never explained, then. Not even at the end. Shall we both promise?`,
    { checkpoint_completed_at: ago(6, 8), bookmarked: true },
  ),
  asked(
    STORY,
    ago(1, 5, 12),
    "Promised. I wrote the third scene at five this morning, straight after the shift. The one where she doesn't put it in the log. Is it too much?",
  ),
  replied(
    STORY,
    ago(1, 5, 10),
    {
      who: marlow,
      face: 'surprised',
      sizes: { ...MARLOW_SIZES, checkpoint_summary: 180, history_turn: 240, tool_result: 780 },
      calls: [draftRead],
    },
    `It's one paragraph, and I had to put the lamp down.

Don't touch it today. It's good because you were too tired to explain it.

One question, and only for you: when the pen waits above the page, is she afraid, or is it simply the first thing in eleven years that is hers?`,
  ),
  asked(STORY, ago(1, 5), "I think it's hers. I'm not going to write that down either."),
  replied(
    STORY,
    ago(1, 4, 59),
    { who: marlow, face: 'happy', sizes: { ...MARLOW_SIZES, checkpoint_summary: 180, history_turn: 430, history_tool_calls: 780 } },
    `Good. Now you're keeping her log for her.

Next is the night the answer comes before she asks. When you're ready, tell me what the weather is doing.`,
  ),
];
