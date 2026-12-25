import type {
  CheckpointSnapshot,
  CompactionEvent,
  CompactionLoadedMemory,
  Memory,
  MemoryMergeEvent,
  MemoryMergeSourceMember,
} from '../../../../core/models/memory.model';
import type { PersonalityPromptChange } from '../../../../core/models/personality.model';
import { PERSONALITIES, THREADS } from '../cast';
import { ago, find } from '../sample-route';
import { EVERYDAY_MODEL } from './account';
import { CONFIDENCE, MEMORIES, memories } from './memory.data';
import { personalities } from './personalities.data';
import { JUNO_NOTES, JUNO_NOTES_BEFORE, SCRATCHPADS } from './scratchpads';
import { SUMMARIES, TRIP_SUMMARY_BEFORE } from './summaries';

const remembered = (id: string): Memory => find(memories, id, 'Memory');

/** When each tidy-up ran. */
const AT = {
  trip: ago(1, 3),
  letter: ago(2, 4),
  story: ago(6, 8),
  tripFirst: ago(8, 1),
  letterFirst: ago(12, 3),
};
const EVENTS = {
  trip: '71c0dd01-0000-4000-8000-0000000000dd',
  letter: '71c0dd02-0000-4000-8000-0000000000dd',
  story: '71c0dd03-0000-4000-8000-0000000000dd',
  tripFirst: '71c0dd04-0000-4000-8000-0000000000dd',
  letterFirst: '71c0dd05-0000-4000-8000-0000000000dd',
};

// What happened to memories

const source = (memory_id: string, content = remembered(memory_id).content, is_new = false): MemoryMergeSourceMember => ({
  content,
  scope: remembered(memory_id).level === 'thread' ? 'chat' : 'user',
  confidence: remembered(memory_id).confidence === CONFIDENCE.high ? 'high' : 'medium',
  memory_id,
  is_new,
});

type Merge = Pick<MemoryMergeEvent, 'survivor_memory_id' | 'merge_type' | 'created_at' | 'source_members'> & Partial<MemoryMergeEvent>;
const merge = (n: number, event: Merge): MemoryMergeEvent => ({
  id: `71c0ff0${n}-0000-4000-8000-0000000000ff`,
  content: remembered(event.survivor_memory_id).content,
  duplicates_folded: event.merge_type === 'fold_live' ? (event.source_members?.length ?? 1) - 1 : 0,
  updated_at: event.created_at,
  ...event,
});

const CLAY_LINK = '71c0ab01-0000-4000-8000-0000000000ab';
remembered(MEMORIES.elenaClay).link_group_id = CLAY_LINK;
remembered(MEMORIES.potteryClass).link_group_id = CLAY_LINK;

const clayLink = merge(1, {
  survivor_memory_id: MEMORIES.potteryClass,
  merge_type: 'link',
  content: 'The pottery class in Kyoto and the thirty-one years Elena spent teaching it belong together.',
  link_group_id: CLAY_LINK,
  compaction_event_id: EVENTS.trip,
  source_members: [source(MEMORIES.potteryClass, undefined, true), source(MEMORIES.elenaClay)],
  created_at: AT.trip,
});
const trainsMerged = merge(3, {
  survivor_memory_id: MEMORIES.trains,
  merge_type: 'fold_live',
  compaction_event_id: EVENTS.tripFirst,
  source_members: [
    source(MEMORIES.trains, 'Robin would rather take a train than a bus.'),
    source(MEMORIES.trainsAgain),
    source(MEMORIES.queasyBuses, undefined, true),
  ],
  created_at: AT.tripFirst,
});
const vegetarianMerged = merge(5, {
  survivor_memory_id: MEMORIES.vegetarian,
  merge_type: 'fold_live',
  compaction_event_id: EVENTS.letterFirst,
  source_members: [source(MEMORIES.vegetarian, 'Robin is vegetarian.'), source(MEMORIES.noMeat, undefined, true)],
  created_at: AT.letterFirst,
});

/** Newest first. Each `source_members` keeps the text a memory had before, which is what undoing puts back. */
export const mergeEvents: MemoryMergeEvent[] = [
  clayLink,
  merge(2, {
    survivor_memory_id: MEMORIES.millLane,
    merge_type: 'archive',
    archival: {
      personality_id: PERSONALITIES.juno,
      chat_id: THREADS.letter,
      reason: 'Out of date. Robin moved to Harbour Street last autumn; this came in with an old chat.',
    },
    source_members: [source(MEMORIES.millLane)],
    created_at: ago(2, 6),
  }),
  trainsMerged,
  // A merge that got it wrong, and Robin undid.
  merge(4, {
    survivor_memory_id: MEMORIES.genmaicha,
    merge_type: 'fold_live',
    content: 'Robin and Elena drink genmaicha.',
    source_members: [source(MEMORIES.genmaicha), source(MEMORIES.elenaCoffee)],
    created_at: ago(10, 2),
    reverted_at: ago(9, 22),
    updated_at: ago(9, 22),
  }),
  vegetarianMerged,
  merge(6, {
    survivor_memory_id: MEMORIES.oldKeeper,
    merge_type: 'archive',
    archival: {
      personality_id: PERSONALITIES.marlow,
      chat_id: THREADS.story,
      reason: 'Robin changed the keeper. It is Ansa now, and always was, apparently.',
    },
    source_members: [source(MEMORIES.oldKeeper)],
    created_at: ago(16),
  }),
];

// What each tidy-up changed

const snapshot = (
  n: number,
  created_at: string,
  content: string,
  owner: { chat_id: string } | { personality_id: string },
): CheckpointSnapshot => ({
  id: `71c0ac${String(n).padStart(2, '0')}-0000-4000-8000-0000000000ac`,
  kind: 'chat_id' in owner ? 'summary' : 'scratchpad',
  content,
  created_at,
  ...owner,
});
const summary = (n: number, at: string, chat_id: string, content: string) => snapshot(n, at, content, { chat_id });
const notes = (n: number, at: string, personality_id: string, content: string) => snapshot(n, at, content, { personality_id });

/** Juno's notes as they grew: first without the trip, then with it, then with how Robin likes to be asked things. */
const JUNO_NOTES_FIRST_TRIP = JUNO_NOTES_BEFORE.replace('- One question at a time. Robin will say so if I forget.\n', '');
const JUNO_NOTES_NO_TRIP = JUNO_NOTES_FIRST_TRIP.split('\n\n## Kyoto')[0];
const MARLOW_NOTES = SCRATCHPADS[PERSONALITIES.marlow];
const MARLOW_NOTES_BEFORE = MARLOW_NOTES.replace('- Rule we agreed on: the answers in the light are never explained.\n', '');

const LETTER_SUMMARY_FIRST = `Every Sunday at six Juno writes Robin a letter about the week: work, choir, the flat, whatever Miso broke.

Robin reads them on Monday, usually on the train.`;
const LETTER_SUMMARY = SUMMARIES[THREADS.letter];
const STORY_SUMMARY_BEFORE = `Robin and Marlow are writing "The Lamp at Skerry Point". Ansa Rook has kept the light alone for eleven years. On a slow night she sends the word "Hello" with the shutter.

Open: whether anything answers, and if so, what.`;

const loaded = (...ids: string[]): CompactionLoadedMemory[] =>
  ids.map(id => {
    const { content, level, confidence } = remembered(id);
    return { memory_id: id, content, scope: level === 'thread' ? 'chat' : 'user', confidence };
  });

type Checkpoint = Pick<CompactionEvent, 'chat_id' | 'personality_id' | 'created_at'> & Partial<CompactionEvent>;
const checkpoint = (id: string, event: Checkpoint): CompactionEvent => ({
  id,
  provider: EVERYDAY_MODEL.provider,
  reason: 'assistant_messages_since_checkpoint(5) >= 5',
  updated_at: event.created_at,
  ...event,
});

/** Newest first. The first one of the trip is the one the lesson on undoing looks at. */
export const compactionEvents: CompactionEvent[] = [
  checkpoint(EVENTS.trip, {
    chat_id: THREADS.trip,
    personality_id: PERSONALITIES.juno,
    created_at: AT.trip,
    reason: 'last_input_tokens(30412) >= 30000',
    old_summary: summary(1, AT.tripFirst, THREADS.trip, TRIP_SUMMARY_BEFORE),
    new_summary: summary(2, AT.trip, THREADS.trip, SUMMARIES[THREADS.trip]),
    old_scratchpad: notes(3, AT.letter, PERSONALITIES.juno, JUNO_NOTES_BEFORE),
    new_scratchpad: notes(4, AT.trip, PERSONALITIES.juno, JUNO_NOTES),
    loaded_memories: loaded(MEMORIES.elenaKnee, MEMORIES.budget, MEMORIES.pace, MEMORIES.trains),
    loaded_context: [
      {
        type: 'entity',
        ref: 'entity:elena',
        name: 'Elena',
        via: 'retrieved',
        content: "Robin's mother, 69. Taught pottery for thirty-one years.",
      },
      {
        type: 'file',
        ref: 'file:kyoto-plan',
        name: 'Kyoto plan.md',
        via: 'agent_file_read',
        content: 'Day by day, with the money at the end.',
      },
    ],
    created_memories: loaded(MEMORIES.inn, MEMORIES.potteryClass),
    merge_events: [clayLink],
    extraction_log: {
      mode: 'single',
      status: 'done',
      rounds: 0,
      started_at: AT.trip,
      finished_at: AT.trip,
      entries: [
        {
          round: 0,
          kind: 'page',
          page: 'Kyoto trip',
          page_action: 'appended',
          summary: remembered(MEMORIES.inn).content,
          memory_ids: [MEMORIES.inn],
        },
        {
          round: 0,
          kind: 'page',
          page: 'Elena',
          page_action: 'appended',
          summary: remembered(MEMORIES.potteryClass).content,
          memory_ids: [MEMORIES.potteryClass],
        },
      ],
    },
  }),
  checkpoint(EVENTS.letter, {
    chat_id: THREADS.letter,
    personality_id: PERSONALITIES.juno,
    created_at: AT.letter,
    old_summary: summary(5, AT.letterFirst, THREADS.letter, LETTER_SUMMARY_FIRST),
    new_summary: summary(6, AT.letter, THREADS.letter, LETTER_SUMMARY),
    old_scratchpad: notes(7, AT.tripFirst, PERSONALITIES.juno, JUNO_NOTES_FIRST_TRIP),
    new_scratchpad: notes(3, AT.letter, PERSONALITIES.juno, JUNO_NOTES_BEFORE),
    loaded_memories: loaded(MEMORIES.nights, MEMORIES.genmaicha),
    created_memories: loaded(MEMORIES.afterNights, MEMORIES.letterLength),
  }),
  checkpoint(EVENTS.story, {
    chat_id: THREADS.story,
    personality_id: PERSONALITIES.marlow,
    created_at: AT.story,
    old_summary: summary(8, ago(16), THREADS.story, STORY_SUMMARY_BEFORE),
    new_summary: summary(9, AT.story, THREADS.story, SUMMARIES[THREADS.story]),
    old_scratchpad: notes(10, ago(16), PERSONALITIES.marlow, MARLOW_NOTES_BEFORE),
    new_scratchpad: notes(11, AT.story, PERSONALITIES.marlow, MARLOW_NOTES),
    loaded_memories: loaded(MEMORIES.keeper, MEMORIES.tiredDrafts),
    created_memories: loaded(MEMORIES.unexplained),
  }),
  checkpoint(EVENTS.tripFirst, {
    chat_id: THREADS.trip,
    personality_id: PERSONALITIES.juno,
    created_at: AT.tripFirst,
    old_summary: summary(12, AT.tripFirst, THREADS.trip, ''),
    new_summary: summary(1, AT.tripFirst, THREADS.trip, TRIP_SUMMARY_BEFORE),
    old_scratchpad: notes(13, AT.letterFirst, PERSONALITIES.juno, JUNO_NOTES_NO_TRIP),
    new_scratchpad: notes(7, AT.tripFirst, PERSONALITIES.juno, JUNO_NOTES_FIRST_TRIP),
    loaded_memories: loaded(MEMORIES.elenaClay, MEMORIES.trains),
    created_memories: loaded(MEMORIES.elenaKnee, MEMORIES.pace, MEMORIES.budget),
    merge_events: [trainsMerged],
  }),
  checkpoint(EVENTS.letterFirst, {
    chat_id: THREADS.letter,
    personality_id: PERSONALITIES.juno,
    created_at: AT.letterFirst,
    old_summary: summary(14, AT.letterFirst, THREADS.letter, ''),
    new_summary: summary(5, AT.letterFirst, THREADS.letter, LETTER_SUMMARY_FIRST),
    old_scratchpad: notes(13, AT.letterFirst, PERSONALITIES.juno, JUNO_NOTES_NO_TRIP),
    new_scratchpad: notes(13, AT.letterFirst, PERSONALITIES.juno, JUNO_NOTES_NO_TRIP),
    loaded_memories: loaded(MEMORIES.nights, MEMORIES.choir),
    created_memories: loaded(MEMORIES.priya),
    merge_events: [vegetarianMerged],
  }),
];

// Who they are, and who they were

const promptOf = (id: string): string => find(personalities, id, 'Personality').system_prompt;

/** Each change is told by the lines it replaced, going back from today's prompt. */
const JUNO_NOW = promptOf(PERSONALITIES.juno);
const JUNO_SILENT = JUNO_NOW.replace(' If you change something by yourself, say so in one line.', '');
const JUNO_CHEERFUL = JUNO_SILENT.replace(
  '- Dry humour, warm underneath. Never a pep talk.',
  '- Cheerful and encouraging. Use emojis to keep it light! 🎉',
);
const JUNO_CURIOUS = JUNO_CHEERFUL.replace(
  '- One question at a time, and only when you want to know the answer.',
  '- Ask plenty of questions to keep the conversation going.',
);
const MARLOW_NOW = promptOf(PERSONALITIES.marlow);

const promptChange = (
  n: number,
  personality_id: string,
  old_prompt: string,
  new_prompt: string,
  created_at: string,
): PersonalityPromptChange => ({
  id: `71c0ad0${n}-0000-4000-8000-0000000000ad`,
  user_id: 'sample-robin',
  personality_id,
  old_prompt,
  new_prompt,
  action: 'edit',
  created_at,
});

export const promptChanges: PersonalityPromptChange[] = [
  // Juno asked for this one herself, and Robin approved it.
  promptChange(1, PERSONALITIES.juno, JUNO_SILENT, JUNO_NOW, ago(9)),
  promptChange(2, PERSONALITIES.marlow, MARLOW_NOW.replace('- No twist for the sake of a twist.\n', ''), MARLOW_NOW, ago(22)),
  promptChange(3, PERSONALITIES.juno, JUNO_CHEERFUL, JUNO_SILENT, ago(47, 3)),
  promptChange(4, PERSONALITIES.juno, JUNO_CURIOUS, JUNO_CHEERFUL, ago(83, 5)),
];
