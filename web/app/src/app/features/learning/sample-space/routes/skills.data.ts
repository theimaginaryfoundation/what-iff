import type { Mood } from '../../../../core/models/mood.model';
import { RITUAL_SKILL_FIELD_DEFAULTS, type Ritual, type RitualFile } from '../../../../core/models/ritual.model';
import { CONNECTORS, MODES, PERSONALITIES, SKILLS } from '../cast';
import { ago } from '../sample-route';
import { STRONG_MODEL } from './account';

function skill(rest: Pick<Ritual, 'id' | 'slug' | 'name' | 'description' | 'content' | 'created_at'> & Partial<Ritual>): Ritual {
  return {
    ...RITUAL_SKILL_FIELD_DEFAULTS,
    hotkeys: '',
    personality_id: null,
    mcp_server_ids: [],
    updated_at: rest.created_at,
    ...rest,
  };
}

/** Juno wrote this one, in the "Packing for April" thread. */
export const PACKING_SKILL = skill({
  id: SKILLS.packing,
  slug: 'packing-list',
  name: 'Packing list',
  description: 'Use it when a trip is coming up. Knows about the bad knee and the camera.',
  content: `Write a packing list for one trip.

Ask only what you do not know yet: where, how many nights, train or plane.

Then one list, in this order:
1. Papers and money: passports, tickets, the paper copy of the inn's address.
2. Clothes: one set for every two days. Layers, nothing thick.
3. For Elena: knee brace, folding stick, the flat shoes she has already walked in.
4. Camera: the small lens, both batteries, an empty card.
5. One thing that is only for fun.

25 things at most. Elena has to be able to lift her own bag, so leave out anything "just in case".
End with the evening before: charge the batteries, water the plants, give Priya the key for Miso.`,
  created_at: ago(1, 4),
});

export const PLAIN_WORDS_SKILL = skill({
  id: SKILLS.plainWords,
  slug: 'plain-words',
  name: 'Plain words',
  description: 'Use it for anything another person has to read: emails, notes, letters.',
  content: `Rewrite the text so that a tired person gets it the first time.

- Say what should happen, and by when, in the first two lines.
- Short sentences. One thing in each.
- Everyday words: "use", not "utilise". "About", not "with regard to".
- Keep names, dates, numbers and doses exactly as they are.
- No "I hope this finds you well".

Show the new text first. Below it, one line about anything you left out.`,
  hotkeys: 'ctrl+shift+1',
  created_at: ago(74),
  updated_at: ago(20),
});

export const DAY_PLAN_SKILL = skill({
  id: SKILLS.dayPlan,
  slug: 'day-plan',
  name: 'Day plan',
  description: 'Use it when Robin has too much to do, or asks how to fit something in.',
  content: `Turn what Robin tells you into a day that can really happen.

1. Look in the calendar. Put down what has a fixed time: shifts, appointments, trains.
2. Pick three things to get done, no more. Say which one matters most.
3. Put the hard one where the energy is: before noon, or after four if last night was a night shift.
4. Leave one hour empty. Something always comes up.

After a night shift, sleep is the first appointment and nothing starts before two.
Answer with the times on the left and as few words as you can.`,
  mcp_server_ids: [CONNECTORS.calendar],
  created_at: ago(62),
  updated_at: ago(31),
});

const SCENE_CHECK_SKILL = skill({
  id: 'sample-skill-scene-check',
  slug: 'scene-check',
  name: 'Scene check',
  description: 'Use it when a scene is finished, before changing anything in it.',
  content: `Read the scene and answer in one line each:

- What does the character want here, and what is in the way?
- What is different at the end from the beginning?
- Which sense is missing? (Usually smell.)
- Which line tells the reader something they already know?
- Which sentence would you fight to keep?

Then stop. Rewrite only if Robin asks.`,
  personality_id: PERSONALITIES.marlow,
  created_at: ago(40),
});

export const skills: Ritual[] = [PACKING_SKILL, PLAIN_WORDS_SKILL, DAY_PLAN_SKILL, SCENE_CHECK_SKILL];

/** The files that come with a skill, by skill id. */
export const skillFiles: Record<string, RitualFile[]> = {};

function mode(rest: Pick<Mood, 'id' | 'name' | 'description' | 'prompt_snippet' | 'created_at'> & Partial<Mood>): Mood {
  return {
    recommended_model: '',
    image_ids: [],
    ritual_ids: [],
    personality_ids: [],
    reasoning_effort: null,
    agent_loop: null,
    updated_at: rest.created_at,
    ...rest,
  };
}

export const modes: Mood[] = [
  mode({
    id: MODES.deepWork,
    name: 'Deep work',
    description: 'One hard thing at a time: comparing, planning, working something out.',
    prompt_snippet: `Robin wants to get to the end of one thing.

- Answer first, reasons after.
- Show the numbers you used and where each one came from.
- If something is a guess, call it a guess.
- No small talk. Put other ideas under "Later", three at most.`,
    recommended_model: STRONG_MODEL.id,
    ritual_ids: [SKILLS.dayPlan, SKILLS.plainWords],
    personality_ids: [PERSONALITIES.juno, PERSONALITIES.atlas],
    reasoning_effort: 'high',
    agent_loop: 'advanced',
    created_at: ago(58),
    updated_at: ago(9),
  }),
  mode({
    id: MODES.storyTime,
    name: 'Story time',
    description: 'Writing together. Slower, and nobody steps out of the story.',
    prompt_snippet: `We are writing. Stay inside the story.

- Write one scene at a time, 300 words at most, then hand it back.
- Leave things unsaid. The reader is clever.
- Never end a scene with a lesson.
- Questions about the plot go in one line at the end, in brackets.`,
    ritual_ids: [SCENE_CHECK_SKILL.id],
    personality_ids: [PERSONALITIES.marlow],
    created_at: ago(40),
  }),
  mode({
    id: 'sample-mode-after-a-shift',
    name: 'After a shift',
    description: 'Robin is worn out: just home from a shift, or up since yesterday.',
    prompt_snippet: `Robin has nothing left today.

- Three sentences at most. No lists.
- No advice unless they ask for it.
- What can wait until tomorrow, waits. Offer to remember it.
- If they want to talk about the shift, listen first.`,
    personality_ids: [PERSONALITIES.juno],
    created_at: ago(51),
  }),
];
