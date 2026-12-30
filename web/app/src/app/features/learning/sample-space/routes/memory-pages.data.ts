import type { AgentEntity } from '../../../../core/models/agent-entity.model';
import { PERSONALITIES, THREADS } from '../cast';
import { ago } from '../sample-route';

const page = (
  n: number,
  title: string,
  body: string,
  created_at: string,
  updated_at: string,
  extra: Partial<AgentEntity> = {},
): AgentEntity => ({
  id: `71c0ee0${n}-0000-4000-8000-0000000000ee`,
  user_id: 'sample-robin',
  key: title.toLowerCase(),
  title,
  body,
  last_personality_id: PERSONALITIES.juno,
  last_chat_id: THREADS.trip,
  created_at,
  updated_at,
  ...extra,
});

/** The pages the cast keeps about the people, places and projects in Robin's life. */
export const pages: AgentEntity[] = [
  page(
    1,
    'Elena',
    `Robin's mother, 69. Taught pottery for thirty-one years and still turns every cup over to look at the foot.

New knee last winter: she walks slowly, long stairs are out, and she likes a bench every half hour. Hates crowds. Loves gardens and anything made of clay. Black coffee, no discussion.

Going to Kyoto with Robin in April: [[Kyoto trip]]. Says she is "not fussy", then has notes. [[Miso]] sits on her and on nobody else.

- Wants a pottery class there. Two hours at most, and on chairs.`,
    ago(112),
    ago(1, 3),
  ),
  page(
    2,
    'Kyoto trip',
    `Robin and [[Elena]], 6 to 13 April.

- Flights booked, $860 each
- Inn by the river, ground-floor room, seven nights
- $2,400 for the two of them, flights apart
- One quiet thing each morning, one nice meal a day, nothing after four

There will be a pottery class, on chairs. [[Priya]] has the keys and looks after [[Miso]].`,
    ago(8, 1),
    ago(1, 4),
  ),
  page(
    3,
    'Miso',
    `Robin's cat. Grey, about six, in charge.

Afraid of the vacuum cleaner and of nothing else. Pushes pens off the desk one at a time, slowly, while looking at you. [[Priya]] feeds him when Robin is away, and he tells her he has never been fed before.

Home: [[Harbour Street]], mostly the windowsill.`,
    ago(115),
    ago(2, 5),
    { last_chat_id: THREADS.letter },
  ),
  page(
    4,
    'The Lamp at Skerry Point',
    `The story Robin is writing with Marlow. [[Ansa Rook]] keeps a lighthouse alone. One night, something answers the light.

Rule: the answers are never explained. The draft is The Lamp.md. Next: the night the answer comes before she asks.`,
    ago(24),
    ago(1, 5),
    { last_personality_id: PERSONALITIES.marlow, last_chat_id: THREADS.story },
  ),
  page(
    5,
    'Priya',
    `Lives across the landing on [[Harbour Street]]. Feeds [[Miso]] when Robin is away and sends a photo every evening as proof.

Takes cake, never money. Lemon, if there is a choice.`,
    ago(84),
    ago(1, 5),
    { last_chat_id: THREADS.packing },
  ),
  page(
    6,
    'Riverside Choir',
    `Robin's choir, Thursdays. Robin sings alto, next to Wen.

Spring concert in the old boathouse. The benches are hard and the echo is worth it.`,
    ago(90),
    ago(12, 2),
    { last_chat_id: THREADS.letter },
  ),
  page(
    7,
    'Ansa Rook',
    `Keeper at Skerry Point, in [[The Lamp at Skerry Point]]. Eleven years alone. Talks to the lamp, not about it.

Owns two cups and uses one. Do not explain the second cup.`,
    ago(16),
    ago(16),
    {
      pinned_personality_id: PERSONALITIES.marlow,
      pinned_personality_name: 'Marlow',
      last_personality_id: PERSONALITIES.marlow,
      last_chat_id: THREADS.story,
    },
  ),
  page(
    8,
    'Harbour Street',
    `Robin's flat since last autumn, with [[Miso]]. Tall windows, electric heating, and a tumble dryer that came with the place and is older than the lift.

[[Priya]] is across the landing. Before this: Mill Lane.`,
    ago(104),
    ago(27, 6),
    { last_personality_id: PERSONALITIES.atlas, last_chat_id: THREADS.energy },
  ),
  // Archived by Juno; restoring brings it back.
  page(
    9,
    'Rowing machine',
    'Robin tried one at the gym, compared three models, and has not mentioned it since. The space it would need is where [[Miso]] sleeps.',
    ago(71, 5),
    ago(20, 2),
    { last_chat_id: THREADS.letter, archived_at: ago(20, 2) },
  ),
];
