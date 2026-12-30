/**
 * The ids the lessons and the sample data share. The made-up account belongs to Robin.
 * Thread ids look like real ones: the app only shows the panel beside a thread for those.
 */
export const PERSONALITIES = {
  /** Robin's everyday companion, and the default. */
  juno: '5a3b1c00-0000-4000-8000-0000000000a1',
  /** Careful with numbers and sources. */
  atlas: '5a3b1c00-0000-4000-8000-0000000000a2',
  /** Co-writes fiction. */
  marlow: '5a3b1c00-0000-4000-8000-0000000000a3',
  /** Proposed on the approval card of `newFriend`; joins the cast once approved. */
  hana: '5a3b1c00-0000-4000-8000-0000000000a4',
} as const;

export const THREADS = {
  /** The main one: a trip planned with Juno, long enough to have a summary, memories and pictures. */
  trip: '5a3b1c00-0000-4000-8000-0000000000b1',
  /** Where the weekly job posts. Juno has just changed the job's own prompt here. */
  letter: '5a3b1c00-0000-4000-8000-0000000000b2',
  /** A story with Marlow, with the draft as a file. */
  story: '5a3b1c00-0000-4000-8000-0000000000b3',
  /** An Advanced reply from Atlas, with its working notes. */
  energy: '5a3b1c00-0000-4000-8000-0000000000b4',
  /** Juno waits here for a yes or no to making a new personality. */
  newFriend: '5a3b1c00-0000-4000-8000-0000000000b5',
  /** Juno saved a skill here. */
  packing: '5a3b1c00-0000-4000-8000-0000000000b6',
  /** Private: sees only itself. */
  surprise: '5a3b1c00-0000-4000-8000-0000000000b7',
  /** Imported, so archived. */
  sourdough: '5a3b1c00-0000-4000-8000-0000000000b8',
  /** Where the daily "Morning briefing" job posts, with Juno. */
  morning: '5a3b1c00-0000-4000-8000-0000000000b9',
  /** The other end of the Slack channel "#rehearsals", with Juno. Private: choir friends can talk to her there. */
  choir: '5a3b1c00-0000-4000-8000-0000000000ba',
  /** The other end of the Discord channel "#kyoto", with Juno. Private for the same reason. */
  family: '5a3b1c00-0000-4000-8000-0000000000bb',
} as const;

export const JOBS = {
  letter: '5a3b1c00-0000-4000-8000-0000000000c1',
  morning: '5a3b1c00-0000-4000-8000-0000000000c2',
  flights: '5a3b1c00-0000-4000-8000-0000000000c3',
} as const;

export const SKILLS = {
  packing: '5a3b1c00-0000-4000-8000-0000000000d1',
  plainWords: '5a3b1c00-0000-4000-8000-0000000000d2',
  dayPlan: '5a3b1c00-0000-4000-8000-0000000000d3',
} as const;

export const MODES = {
  deepWork: '5a3b1c00-0000-4000-8000-0000000000e1',
  storyTime: '5a3b1c00-0000-4000-8000-0000000000e2',
} as const;

export const CONNECTORS = {
  calendar: '5a3b1c00-0000-4000-8000-0000000000d8',
  notes: '5a3b1c00-0000-4000-8000-0000000000d9',
} as const;

export const FILES = {
  lane: '5a3b1c00-0000-4000-8000-0000000000f1',
  lighthouse: '5a3b1c00-0000-4000-8000-0000000000f2',
  draft: '5a3b1c00-0000-4000-8000-0000000000f3',
  energy: '5a3b1c00-0000-4000-8000-0000000000f4',
  itinerary: '5a3b1c00-0000-4000-8000-0000000000f5',
  /** Pictures from earlier threads: Miso on a suitcase, a clay tea bowl. */
  miso: '5a3b1c00-0000-4000-8000-0000000000f6',
  bowl: '5a3b1c00-0000-4000-8000-0000000000f7',
} as const;

/** Messages a stop opens its thread at (`?checkpoint=`); a thread opens at its end otherwise. */
export const MOMENTS = {
  /** In `letter`: right above the first letter, and the reply that changed the job. */
  jobMade: '5a3b1c00-0000-4000-8000-000000000101',
  jobChanged: '5a3b1c00-0000-4000-8000-000000000102',
  /** In `packing`: the reply that saved the skill. */
  skillSaved: '5a3b1c00-0000-4000-8000-000000000103',
} as const;
