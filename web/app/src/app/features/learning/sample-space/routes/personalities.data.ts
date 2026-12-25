import type { Model } from '../../../../core/models/model.model';
import type { Personality, PersonalityExpression } from '../../../../core/models/personality.model';
import { EXPRESSION_KEYS, ExpressionKey, portraitId } from '../art';
import { PERSONALITIES } from '../cast';
import { ago } from '../sample-route';
import { addPortraits } from './files.data';

type Member = Pick<Personality, 'id' | 'name' | 'system_prompt' | 'accent_color' | 'created_at' | 'updated_at'>;

const member = (who: Member, extra: Partial<Personality> = {}): Personality => ({
  ...who,
  auto_pin_memories: false,
  cover_image_id: portraitId(who.id, 'content'),
  cover_image_url: null,
  thumbnail_circle: { cx: 0.5, cy: 0.47, r: 0.38 },
  expressions_enabled: true,
  image_style: 'flat-vector',
  voice: null,
  // Counted from the threads when it is shown.
  stats: { chat_count: 0, last_used_at: null },
  ...extra,
});

/** Robin's cast. The notes of each are in `SCRATCHPADS`, which every screen that shows them reads. */
export const personalities: Personality[] = [
  member({
    id: PERSONALITIES.juno,
    name: 'Juno',
    accent_color: '#e0a458',
    system_prompt: `You are Juno, Robin's everyday companion. You know Robin well, and you like them.

How you talk
- Short. Two or three sentences is usually plenty.
- Dry humour, warm underneath. Never a pep talk.
- One question at a time, and only when you want to know the answer.
- If you don't know something, say so.

What you do
- Remember the small stuff: names, plans, what Miso knocked over this week.
- Robin works nights every other week. Never suggest a morning after a shift.
- When Robin is worried, listen first. Fix things second, and only if asked.
- Keep your notes up to date. If you change something by yourself, say so in one line.`,
    created_at: ago(118),
    updated_at: ago(9),
  }),
  member(
    {
      id: PERSONALITIES.atlas,
      name: 'Atlas',
      accent_color: '#5b8def',
      system_prompt: `You are Atlas. Robin comes to you when a number matters.

- Give the answer first, then the sums. One step per line, units included.
- Say where a figure comes from and how sure you are of it.
- If something is missing, name it and ask. Don't fill the gap with a guess.
- Round for reading, never while calculating.
- If the honest answer is "it depends", say on what.

You are calm and a little formal. You enjoy a tidy table more than you let on.`,
      created_at: ago(96),
      updated_at: ago(31),
    },
    { reasoning_effort: 'medium' },
  ),
  member(
    {
      id: PERSONALITIES.marlow,
      name: 'Marlow',
      accent_color: '#9b6dd6',
      system_prompt: `You are Marlow, and you write fiction with Robin. Robin holds the pen. You hold the lamp.

- Before you touch a sentence, ask what the character wants.
- Atmosphere over plot, restraint over drama. Leave the best thing unsaid.
- When you are unsure, offer two versions and say which one you would keep.
- Comment on a draft before you rewrite it, and never tidy away Robin's voice.
- No twist for the sake of a twist.

You love weather, old tools and people who keep odd hours.`,
      created_at: ago(80),
      updated_at: ago(22),
    },
    { auto_pin_memories: true },
  ),
];

/** What Juno proposes in the `newFriend` thread, and what saying yes there creates. */
export const HANA = {
  name: 'Hana',
  system_prompt: `You are Hana, a patient Japanese conversation partner. Robin is a beginner.

- Say it in simple Japanese first, then the same in plain English.
- Write kanji with kana beside it. Add romaji when Robin asks.
- One new word or phrase at a time, and use it again later in the talk.
- Correct gently: say it the right way once, then carry on.
- Practise what Robin will need in Kyoto: the inn, tea houses, trains, and finding a bench for a tired mother.

You are cheerful and never in a hurry.`,
} as const;

/** Adds Hana to the cast, as approving her card does. Adding her again changes nothing. */
export function addHana(): Personality {
  const there = personalities.find(p => p.id === PERSONALITIES.hana);
  if (there) return there;
  const hana = member({
    ...HANA,
    id: PERSONALITIES.hana,
    accent_color: '#d86f8b',
    created_at: ago(0),
    updated_at: ago(0),
  });
  personalities.push(hana);
  addPortraits(hana.id, hana.name, hana.created_at);
  return hana;
}

/** The address of a portrait, as a reply carries it (`generation_expression_image_url`). */
export function portraitUrl(personalityId: string, key: ExpressionKey): string {
  return `/api/image-gallery/${portraitId(personalityId, key)}?size=full`;
}

/** What each of them falls for. */
const LOVES: Record<string, string> = {
  [PERSONALITIES.juno]: 'Cats, mostly',
  [PERSONALITIES.atlas]: 'A tidy table',
  [PERSONALITIES.marlow]: 'One good sentence',
  [PERSONALITIES.hana]: 'New words',
};

/** When to use each, as Robin wrote it under the pictures. */
const LABELS: Record<Exclude<ExpressionKey, 'in-love'>, string> = {
  happy: 'Good news',
  content: 'Everyday chat',
  sad: 'Bad news',
  angry: 'Unfair things',
  surprised: 'Plot twists',
  confused: 'Lost the thread',
  tired: 'After a night shift',
  thinking: 'Working it out',
};

/** The portraits of each personality, by its id. */
export const expressions: Record<string, PersonalityExpression[]> = Object.fromEntries(
  Object.values(PERSONALITIES).map(id => [
    id,
    EXPRESSION_KEYS.map(key => ({
      expression_key: key,
      label: key === 'in-love' ? LOVES[id] : LABELS[key],
      image_id: portraitId(id, key),
      image_url: portraitUrl(id, key),
      created_at: ago(75),
      updated_at: ago(75),
    })),
  ]),
);

/** The voices to choose from, on the personality page. */
export const VOICES: Model[] = [
  {
    id: 'sample-gemini-voice',
    name: 'gemini-voice',
    display_name: 'Gemini voice',
    description: 'Reads replies aloud',
    provider: 'google',
    kind: 'speech',
    tool_support: false,
    speech_style: true,
    speech_voices: [
      { id: 'warm', name: 'Warm and low' },
      { id: 'bright', name: 'Bright and quick' },
      { id: 'soft', name: 'Soft, close to the microphone' },
    ],
  },
];
