import type { ChatMessage } from '../../../../core/models/message.model';
import { THREADS } from '../cast';
import { ago } from '../sample-route';
import { asked } from './message';
import { IMPORTED } from './threads.data';

/** An old chat: Robin and the other app take turns, a few minutes apart. */
function conversation(chat_id: string, daysAgo: number, turns: string[]): ChatMessage[] {
  return turns.map((text, i) => asked(chat_id, ago(daysAgo, 0, -4 * i), text, i % 2 ? { origin: 'Assistant' } : {}));
}

/** What an import brings along: the words, the dates and who said what. */
export const IMPORTED_MESSAGES: ChatMessage[] = [
  ...conversation(THREADS.sourdough, 432, [
    "My sourdough starter hasn't moved in three days. It smells like nail polish. Is it dead?",
    `Probably not. A smell like nail polish means it is hungry, not dead.

1. Pour away all but one tablespoon.
2. Feed it 50 g flour and 50 g lukewarm water.
3. Do that twice a day for three days.

Keep it somewhere warm, around 24 °C.`,
    'The kitchen here on Mill Lane is 17 on a good day. Would the top of the fridge work?',
    'Yes, the top of the fridge is a good spot. The inside of the oven with only the light on works too. Put a note on the door so that nobody switches it on.',
    'It doubled! And I did switch the oven on once, but I noticed in time.',
    'Great news! It is ready to bake with once it doubles within six hours of a feeding, two days in a row.',
  ]),
  ...conversation(IMPORTED.japanese, 467, [
    'Can I learn hiragana in two weeks if I work shifts?',
    'Yes. There are 46 basic characters, so four a day is enough, with two days left over. Ten minutes a day is better than an hour on Sunday.',
    'What do I start with?',
    'Start with the vowels: あ (a), い (i), う (u), え (e), お (o). Write each one ten times and say it out loud while you write.',
  ]),
  ...conversation(IMPORTED.nightShifts, 511, [
    'How do people sleep after a night shift? I lie there and listen to the bin lorry.',
    'Three things help most people: sunglasses on the way home, a dark and cool room, and the same bedtime after every night shift. Earplugs or a fan will help with the lorry.',
    'And how do I get back to normal days afterwards?',
    'Take a short sleep of 90 minutes in the morning, get up, go outside, and go to bed early that evening.',
  ]),
  ...conversation(IMPORTED.movingDay, 548, [
    'Give me a checklist for moving day. Small flat, no car, one cat.',
    `Here is a checklist for a small move:

- Pack one bag as if for a weekend away, and keep it with you
- Label boxes by room, not by content
- Shut the cat in the empty bathroom with water, a blanket and a note on the door
- Photograph the meters before you leave
- Take the kettle last and unpack it first`,
    'The kettle one is the best advice I have had all year.',
    'Good luck with the move!',
  ]),
];

/** The summary an import gets when it is restored. */
export const IMPORT_SUMMARIES: Record<string, string> = {
  [THREADS.sourdough]:
    "Robin's sourdough starter had stopped rising and smelled of nail polish. It was hungry, and the kitchen was too cold. After three days of feeding it twice a day on top of the fridge, it doubled.",
  [IMPORTED.japanese]:
    'Robin wanted to learn hiragana in two weeks, around shifts. The plan was four characters a day, ten minutes at a time, starting with the vowels.',
  [IMPORTED.nightShifts]:
    'Robin was sleeping badly after night shifts. What came out of it: sunglasses on the way home, a dark, cool room, a fan against the bin lorry, and a short sleep before going back to normal days.',
  [IMPORTED.movingDay]: 'A checklist for moving a small flat without a car, with a cat. The kettle goes last and comes out first.',
};
