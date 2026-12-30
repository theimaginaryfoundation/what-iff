import type { ChatMessage } from '../../../../core/models/message.model';
import { FILES, MOMENTS, PERSONALITIES, THREADS } from '../cast';
import { ago } from '../sample-route';
import { attachment } from './files.data';
import { asked, call, replied } from './message';
import { PACKING_SKILL } from './skills.data';

const { newFriend, packing, surprise, choir, family } = THREADS;
const juno = PERSONALITIES.juno;

/** The last message here is still waiting for its answer: Juno has asked Robin to approve Hana (see replies.ts). */
export const NEW_FRIEND_MESSAGES: ChatMessage[] = [
  asked(
    newFriend,
    ago(0, 0, 13),
    'I know nine words of Japanese and seven of them are food. Is there somebody I could practise with before April?',
  ),
  replied(
    newFriend,
    ago(0, 0, 12),
    { who: juno, face: 'thinking' },
    "Not me, I'd only teach you the other two. But I could make somebody.\n\nStrict, or the kind who lets you get it wrong for a while?",
  ),
  asked(newFriend, ago(0, 0, 6), 'Let me get it wrong for a while. And I want the things I\'ll really need, like "is there a bench?"'),
];

const skillSaved = call(
  'create_skill',
  { name: PACKING_SKILL.name, description: PACKING_SKILL.description, content: PACKING_SKILL.content },
  {
    status: 'created',
    approved: true,
    skill_id: PACKING_SKILL.id,
    slug: PACKING_SKILL.slug,
    instruction: 'Saved. It is listed among your skills from your next reply; load it with load_skill when a task calls for it.',
  },
);
const SUITCASE = 'A grey cat asleep on a packed suitcase, one sock escaping from the side. Soft morning light.';
const suitcase = call(
  'generate_image',
  { prompt: SUITCASE, count: 1, quality: 'medium', aspect_ratio: 'square', filename_prefix: 'Miso, head of packing' },
  {
    success: true,
    prompt: SUITCASE,
    quality: 'medium',
    aspect_ratio: 'square',
    count: 1,
    provider: 'openai',
    images: [{ name: 'Miso, head of packing.png', file_type: 'image/png' }],
  },
);

export const PACKING_MESSAGES: ChatMessage[] = [
  asked(packing, ago(1, 4, 40), 'Packing for April. Mum packs for a war and I pack for a weekend. Can you meet us in the middle?'),
  replied(
    packing,
    ago(1, 4, 39),
    { who: juno, face: 'thinking' },
    `One bag each, and she has to be able to lift hers.

- **Papers:** passports, tickets, the inn's address on real paper
- **Clothes:** one set for every two days, layers, nothing thick
- **For her:** knee brace, folding stick, the flat shoes she has already walked in
- **Camera:** the small lens, both batteries, an empty card
- **Only for fun:** one thing each, no discussion

Her medicine goes in your bag. It can't be left on a train twice.`,
  ),
  asked(packing, ago(1, 4, 6), 'This is exactly right. Do it like this from now on, for every trip.'),
  replied(
    packing,
    ago(1, 4),
    { who: juno, face: 'happy', sizes: { history_turn: 330, tool_result: 120 }, calls: [skillSaved] },
    `It's saved as **Packing list**, thanks for the yes. Next time, type /skill and pick it. Or tell me you're going somewhere, and I'll get it out myself.

I put the evening before in as well: batteries, plants, and the key for Priya.`,
    { id: MOMENTS.skillSaved },
  ),
  asked(packing, ago(1, 3, 58), 'Meanwhile Miso has fallen asleep on my suitcase. So that is the packing done. Paint me that?'),
  replied(
    packing,
    ago(1, 3, 56),
    { who: juno, face: 'in-love', sizes: { history_turn: 520, tool_result: 210 }, calls: [suitcase] },
    'Head of packing, hard at work. One sock is trying to get away.',
    { attachments: [attachment(FILES.miso)] },
  ),
];

/** Sandboxed, so Juno knows only what is in here. */
const ALONE = { scratchpad: 90, memory_context: 40, skills_index: 0 };

export const SURPRISE_MESSAGES: ChatMessage[] = [
  asked(surprise, ago(5, 2), "This one is private, yes? Mum turns 70 in June, and she thinks we're having a quiet lunch."),
  replied(
    surprise,
    ago(5, 1, 59),
    { who: juno, face: 'surprised', sizes: ALONE },
    `Private. I can't see your other threads from in here, and my notes on this stay in this one.

So what is it, if it isn't a quiet lunch?`,
  ),
  asked(surprise, ago(5, 1, 50), 'Her old pottery students, as many as I can find. She hates crowds, but I think she would like this one.'),
  replied(
    surprise,
    ago(5, 1, 49),
    { who: juno, face: 'happy', sizes: { ...ALONE, history_turn: 110 } },
    `Then plan it for somebody who hates crowds. A garden, a chair that is hers, and a door she can close for ten minutes.

How many have you found?`,
  ),
  asked(surprise, ago(3, 6), 'Eleven! One of them has a bakery now. She has offered to make a cake in the shape of a kiln.'),
  replied(
    surprise,
    ago(3, 5, 59),
    { who: juno, face: 'in-love', sizes: { ...ALONE, history_turn: 240 } },
    `Say yes before she thinks about it.

Ask each of them to bring one thing your mum taught them to make. No speeches. Just a long table, and she can take her time.`,
  ),
];

/** What comes in from the Slack channel carries the name of whoever wrote it. */
export const CHOIR_MESSAGES: ChatMessage[] = [
  asked(
    choir,
    ago(6, 3),
    'Wen (Slack, #rehearsals): can you make this readable? concert is the 21st, old boathouse, doors half 6, altos bring the benches, last year someone parked in front of the boats, please dont, oh and its cold in there',
  ),
  replied(
    choir,
    ago(6, 2, 59),
    { who: juno, face: 'content', sizes: ALONE },
    `**Spring concert, the 21st, in the old boathouse**

- Doors open at half past six
- Altos bring the benches
- Nobody parks in front of the boats
- It's cold in there, so bring a cushion and a second jumper

The cushion was my idea.`,
  ),
  asked(choir, ago(0, 20), 'Tomasz (Slack, #rehearsals): who has the key to the hall this week?'),
  replied(
    choir,
    ago(0, 19, 59),
    { who: juno, face: 'confused', sizes: { ...ALONE, history_turn: 190 } },
    "Not me, I can't hold things. Nobody has written it down here either. Wen, was it you last week?",
  ),
];

/** The same for the Discord channel. */
export const FAMILY_MESSAGES: ChatMessage[] = [
  asked(
    family,
    ago(4, 2),
    'Aunt Rosa (Discord, #kyoto): @Juno tell Elena the garden behind the pottery museum is nearly empty before ten. I went twice!!',
  ),
  replied(
    family,
    ago(4, 1, 59),
    { who: juno, face: 'happy', sizes: ALONE },
    'Elena, the garden behind the pottery museum, before ten. I have written it down, and twice is good evidence.',
  ),
  asked(family, ago(1, 3, 1), 'Elena (Discord, #kyoto): @Juno is there a chair at the tea ceremony or do I have to kneel'),
  replied(
    family,
    ago(1, 3),
    { who: juno, face: 'content', sizes: { ...ALONE, history_turn: 120 } },
    "Nobody has said in here, and this channel is all I can see from this side. Ask the tea house for a chair when you book. It's a normal thing to ask.",
  ),
];
