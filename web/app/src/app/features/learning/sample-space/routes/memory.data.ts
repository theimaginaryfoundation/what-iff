import type { Memory } from '../../../../core/models/memory.model';
import { PERSONALITIES, THREADS } from '../cast';
import { ago } from '../sample-route';
import { LETTER_CHANGED_AT } from './jobs.data';

/** The memories other data points at: the merge history, the compaction log and the entity pages. */
export const MEMORIES = {
  vacuumPresent: '71c0aa01-0000-4000-8000-0000000000aa',
  vacuumFear: '71c0aa02-0000-4000-8000-0000000000aa',
  elenaKnee: '71c0aa03-0000-4000-8000-0000000000aa',
  afterNights: '71c0aa04-0000-4000-8000-0000000000aa',
  genmaicha: '71c0aa05-0000-4000-8000-0000000000aa',
  trains: '71c0aa06-0000-4000-8000-0000000000aa',
  priya: '71c0aa07-0000-4000-8000-0000000000aa',
  tiredDrafts: '71c0aa08-0000-4000-8000-0000000000aa',
  elenaClay: '71c0aa09-0000-4000-8000-0000000000aa',
  choir: '71c0aa10-0000-4000-8000-0000000000aa',
  nights: '71c0aa11-0000-4000-8000-0000000000aa',
  harbourStreet: '71c0aa12-0000-4000-8000-0000000000aa',
  vegetarian: '71c0aa13-0000-4000-8000-0000000000aa',
  elenaCoffee: '71c0aa14-0000-4000-8000-0000000000aa',
  inn: '71c0bb01-0000-4000-8000-0000000000bb',
  potteryClass: '71c0bb02-0000-4000-8000-0000000000bb',
  flights: '71c0bb03-0000-4000-8000-0000000000bb',
  pace: '71c0bb04-0000-4000-8000-0000000000bb',
  budget: '71c0bb05-0000-4000-8000-0000000000bb',
  keeper: '71c0bb06-0000-4000-8000-0000000000bb',
  unexplained: '71c0bb07-0000-4000-8000-0000000000bb',
  oldKeeper: '71c0cc06-0000-4000-8000-0000000000cc',
  letterLength: '71c0bb08-0000-4000-8000-0000000000bb',
  millLane: '71c0cc01-0000-4000-8000-0000000000cc',
  noMeat: '71c0cc02-0000-4000-8000-0000000000cc',
  trainsAgain: '71c0cc03-0000-4000-8000-0000000000cc',
  queasyBuses: '71c0cc04-0000-4000-8000-0000000000cc',
} as const;

/** The three steps a personality can say how sure it is in. */
export const CONFIDENCE = { low: 0.3, medium: 0.6, high: 0.9 } as const;

const memory = (id: string, content: string, created_at: string, extra: Partial<Memory> = {}): Memory => ({
  id,
  content,
  level: 'global',
  type: 'Context',
  status: 'active',
  provenance: 'user',
  confidence: CONFIDENCE.high,
  starred: false,
  created_at,
  updated_at: created_at,
  ...extra,
});

const pinnedTo = (personality: string): Partial<Memory> => ({ level: 'personality', pinned_personality_id: personality });
const inThread = (chat_id: string): Partial<Memory> => ({ level: 'thread', chat_id });
const savedAgain = (times: number, ...mergedFrom: string[]): Partial<Memory> => ({
  chain_metadata: { duplicate_count: times, merged_from_memory_ids: mergedFrom },
});

/** What the cast remembers about Robin. Thread names are filled in when a memory is read. */
export const memories: Memory[] = [
  // Every personality. The newest one is a joke that was taken seriously: the lesson on pruning opens its menu.
  memory(MEMORIES.vacuumPresent, 'Robin wants to get Miso a vacuum cleaner for his birthday.', ago(0, 19), {
    chat_id: THREADS.letter,
    confidence: CONFIDENCE.low,
  }),
  memory(
    MEMORIES.vacuumFear,
    'Miso is afraid of the vacuum cleaner. He goes behind the washing machine and stays there until it is put away.',
    ago(1, 1),
    { chat_id: THREADS.letter },
  ),
  memory(MEMORIES.elenaKnee, 'Elena got a new knee last winter. She walks slowly, and long stairs are out.', ago(8, 1), {
    chat_id: THREADS.trip,
    starred: true,
    ...savedAgain(2),
  }),
  memory(MEMORIES.genmaicha, 'Robin drinks genmaicha and usually forgets the second cup.', ago(11, 6), {
    chat_id: THREADS.letter,
    confidence: CONFIDENCE.medium,
  }),
  memory(
    '71c0aa20-0000-4000-8000-0000000000aa',
    'The spring concert is on the 21st, in the old boathouse. Altos bring the benches.',
    ago(6, 3),
    { ...inThread(THREADS.choir), provenance: 'external', source_speaker: 'Wen', source_platform: 'Slack', confidence: CONFIDENCE.medium },
  ),
  memory(MEMORIES.trains, 'Robin would rather take a train than a bus, even when the bus is quicker.', ago(16, 4), {
    chat_id: THREADS.letter,
    starred: true,
    updated_at: ago(8, 1),
    ...savedAgain(3, MEMORIES.trainsAgain, MEMORIES.queasyBuses),
  }),
  memory(MEMORIES.priya, 'Priya across the landing feeds Miso when Robin is away. She takes cake, never money.', ago(12, 3), {
    chat_id: THREADS.letter,
  }),
  memory(MEMORIES.elenaClay, 'Elena taught pottery for thirty-one years. She turns every cup over to look at the foot.', ago(18, 2), {
    chat_id: THREADS.letter,
  }),
  memory(MEMORIES.choir, 'Choir is on Thursdays. Robin sings alto in the Riverside Choir.', ago(24, 5), {
    chat_id: THREADS.letter,
    ...savedAgain(2),
  }),
  memory('71c0aa21-0000-4000-8000-0000000000aa', 'Robin is learning a little Japanese. Mostly food so far.', ago(30, 3), {
    confidence: CONFIDENCE.medium,
  }),
  memory(MEMORIES.nights, 'Robin is a nurse and works nights every other week.', ago(41, 8), { starred: true, ...savedAgain(4) }),
  memory(MEMORIES.harbourStreet, 'Robin lives on Harbour Street, in a flat with tall windows and a very old tumble dryer.', ago(48, 1)),
  memory(
    '71c0aa22-0000-4000-8000-0000000000aa',
    '"Mum" is Elena. Robin only calls her Elena when something is serious, or being booked.',
    ago(56, 9),
  ),
  memory(MEMORIES.vegetarian, 'Robin is vegetarian: no meat, no fish.', ago(63, 2), {
    updated_at: ago(12, 3),
    ...savedAgain(2, MEMORIES.noMeat),
  }),
  memory(MEMORIES.elenaCoffee, 'Elena takes her coffee black and does not wish to discuss it.', ago(74, 6)),

  // One personality only
  memory(MEMORIES.afterNights, 'After a night shift Robin wants short answers and nothing that needs deciding.', ago(2, 4), {
    chat_id: THREADS.letter,
    ...pinnedTo(PERSONALITIES.juno),
  }),
  memory('71c0aa23-0000-4000-8000-0000000000aa', 'When Robin says "fine", ask once more. Only once.', ago(36, 2), {
    ...pinnedTo(PERSONALITIES.juno),
    confidence: CONFIDENCE.medium,
  }),
  memory(MEMORIES.tiredDrafts, 'The drafts Robin writes after a night shift are the good ones. Do not tidy them the same day.', ago(16), {
    chat_id: THREADS.story,
    ...pinnedTo(PERSONALITIES.marlow),
  }),
  memory('71c0aa24-0000-4000-8000-0000000000aa', 'Robin checks the sums. Show every step, with units.', ago(33, 4), {
    ...pinnedTo(PERSONALITIES.atlas),
  }),

  // One thread only
  memory(
    MEMORIES.inn,
    'The inn by the river is booked: a ground-floor room, seven nights, breakfast at eight.',
    ago(1, 3),
    inThread(THREADS.trip),
  ),
  memory(MEMORIES.potteryClass, 'Elena wants a pottery class. Two hours at most, and on chairs.', ago(1, 3), inThread(THREADS.trip)),
  memory('71c0bb09-0000-4000-8000-0000000000bb', 'The garden behind the pottery museum is nearly empty before ten.', ago(4, 2), {
    ...inThread(THREADS.family),
    provenance: 'external',
    source_speaker: 'Aunt Rosa',
    source_platform: 'Discord',
    confidence: CONFIDENCE.medium,
  }),
  memory(MEMORIES.flights, 'Flights are booked at $860 each: out on 6 April, back on 13 April.', ago(9, 5), inThread(THREADS.trip)),
  memory(MEMORIES.pace, 'One quiet thing each morning, one nice meal a day, nothing after four.', ago(8, 1), inThread(THREADS.trip)),
  memory(MEMORIES.budget, 'The budget is $2,400 for the two of them, flights apart.', ago(8, 1), inThread(THREADS.trip)),
  memory(
    MEMORIES.letterLength,
    'Sunday letters: 120 words at most, no lists, and one question at the end.',
    LETTER_CHANGED_AT,
    inThread(THREADS.letter),
  ),
  memory(MEMORIES.unexplained, 'The answers in the light are never explained, not even at the end.', ago(6, 8), inThread(THREADS.story)),
  memory(
    MEMORIES.keeper,
    'The keeper is Ansa Rook. Eleven years alone at Skerry Point, and proud of it.',
    ago(16),
    inThread(THREADS.story),
  ),
  memory(
    '71c0bb10-0000-4000-8000-0000000000bb',
    "One bag each. Elena's medicine goes in Robin's, so it cannot be left on a train twice.",
    ago(1, 4),
    inThread(THREADS.packing),
  ),
  memory(
    '71c0bb11-0000-4000-8000-0000000000bb',
    'Elena thinks the plan for June is a quiet lunch. It is not.',
    ago(5, 1),
    inThread(THREADS.surprise),
  ),

  // Archived: by Juno, by a merge, and by Robin
  memory(MEMORIES.millLane, 'Robin lives on Mill Lane.', ago(88, 3), {
    chat_id: THREADS.sourdough,
    status: 'inactive',
    archived_at: ago(2, 6),
    archived_by_personality_id: PERSONALITIES.juno,
    archived_by_chat_id: THREADS.letter,
    updated_at: ago(2, 6),
  }),
  memory(MEMORIES.noMeat, 'Robin does not eat meat.', ago(12, 6), { status: 'inactive', updated_at: ago(12, 3) }),
  memory(MEMORIES.trainsAgain, 'Robin prefers trains to buses.', ago(43, 2), { status: 'inactive', updated_at: ago(8, 1) }),
  memory(MEMORIES.queasyBuses, 'Robin gets queasy on buses.', ago(8, 1), {
    chat_id: THREADS.trip,
    status: 'inactive',
    updated_at: ago(8, 1),
  }),
  memory('71c0cc05-0000-4000-8000-0000000000cc', 'Robin is saving up for a rowing machine.', ago(71, 5), {
    status: 'inactive',
    confidence: CONFIDENCE.medium,
    updated_at: ago(20, 2),
  }),
  memory(MEMORIES.oldKeeper, 'The keeper is called Tobias.', ago(23, 23), {
    ...inThread(THREADS.story),
    status: 'inactive',
    archived_at: ago(16),
    archived_by_personality_id: PERSONALITIES.marlow,
    archived_by_chat_id: THREADS.story,
    updated_at: ago(16),
  }),
];
