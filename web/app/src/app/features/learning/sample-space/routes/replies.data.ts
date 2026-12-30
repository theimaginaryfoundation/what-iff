import type { ExpressionKey } from '../art';
import { PERSONALITIES } from '../cast';

type Line = readonly [face: ExpressionKey, text: string];

/** What a message seems to ask for, checked in this order. */
const WISHES = {
  paint: /\b(paint|draw|sketch|picture|image|photo)\b/i,
  schedule: /\b(every (day|week|morning|evening|sunday|monday|friday)|remind me|each (day|week|morning))\b/i,
  remember: /\b(remember|don't forget|note that|keep in mind)\b/i,
  search: /\b(search|look up|find out|find me|google|weather|news|latest|price of|how much is)\b/i,
};
type Wish = keyof typeof WISHES;

interface Voice extends Partial<Record<Wish, Line>> {
  /** For everything else, one after the other. */
  talk: readonly Line[];
}

const JUNO: Voice = {
  talk: [
    [
      'content',
      `I'd like to answer that properly, but this is the sample space. There's no model behind me in here, only a few lines somebody wrote.

In your own account I'd read your message together with my notes about you, and answer in about this many words.`,
    ],
    [
      'happy',
      `Still the sample space, still only me and my script.

In your own account this is where I'd ask you one question, and still know the answer next month.`,
    ],
    [
      'surprised',
      `You're being very kind to the cardboard version of me. In the sample space nobody is thinking on the other end.

In your own account there would be, and you'd have an answer by now.`,
    ],
  ],
  paint: [
    'happy',
    `I can't paint a new one in the sample space, all the pictures in here are already hung.

In your own account it takes me about half a minute, and then we argue about the colours.`,
  ],
  schedule: [
    'content',
    `In the sample space I can only nod.

In your own account I'd make that a job: what to do, and when. After that it turns up by itself, like the Sunday letters.`,
  ],
  remember: [
    'thinking',
    `I'll keep it until you reload the page. That's how long anything lasts in the sample space.

In your own account I'd save it as a memory, and you could read it, change it or throw it out.`,
  ],
  search: [
    'thinking',
    `I can't look anything up from in here, this is the sample space.

In your own account I'd search the web, read a page or two, and show you where I got it.`,
  ],
};

const ATLAS: Voice = {
  talk: [
    [
      'content',
      `This is the sample space, so there is no model behind this reply. I would rather say that than give you a number I made up.

In your own account I would answer first, and then show the sums.`,
    ],
    [
      'thinking',
      `A fair question, and I can't work on it here. The sample space has a few fixed replies, and this is one of them.

In your own account I would ask for the one figure that is missing, and do the rest myself.`,
    ],
    [
      'happy',
      `The same answer as before, to two decimal places: this is the sample space.

In your own account I would check what you told me earlier before I calculated anything.`,
    ],
  ],
  paint: [
    'confused',
    `I can't make new pictures in the sample space. They are also not my strongest subject.

In your own account I would paint it, and then I would worry about the proportions.`,
  ],
  schedule: [
    'content',
    `I can't set that up in the sample space.

In your own account I would make it a job, at the same time every week, and report only what has changed.`,
  ],
  remember: [
    'content',
    `Recorded until you reload the page, which is how long things last in the sample space.

In your own account it would become a memory, with a date on it.`,
  ],
  search: [
    'thinking',
    `I can't look that up from here, and I won't guess. This is the sample space.

In your own account I would find two sources, compare them, and tell you where they disagree.`,
  ],
};

const MARLOW: Voice = {
  talk: [
    [
      'thinking',
      `The lamp is lit, but there's nobody in the tower. This is the sample space, and these lines were written long before you came.

In your own account I'd ask what your character wants, and then I'd wait.`,
    ],
    [
      'content',
      `I would love to see where that goes. In the sample space the next page is blank.

In your own account I'd give you two versions, and tell you which one I would keep.`,
    ],
    [
      'sad',
      `A good line, and I have only borrowed ones to answer it with. That's the sample space.

In your own account I'd read the draft once more before I said a word about it.`,
    ],
  ],
  paint: [
    'content',
    `The sample space has only the pictures that are already on its walls.

In your own account you'd tell me what the weather is doing, and I'd do the rest.`,
  ],
  schedule: [
    'tired',
    `Nothing happens on time in the sample space.

In your own account I could turn up every Sunday evening and ask you for one paragraph.`,
  ],
  remember: [
    'thinking',
    `I'll hold on to it until you reload the page. The sample space forgets everything, like the sea.

In your own account it would stay, and come back when the story needs it.`,
  ],
  search: [
    'confused',
    `I can't leave the island. This is the sample space.

In your own account I'd look it up, and bring back the one detail that makes it true.`,
  ],
};

const HANA: Voice = {
  talk: [
    [
      'happy',
      `はじめまして。ハナです。
*Hajimemashite. Hana desu.* That means "Nice to meet you. I'm Hana."

This is the sample space, so I have only a few lines. In your own account I would ask which of your nine words is your favourite, and we would start there.`,
    ],
    [
      'content',
      `ベンチはありますか。
*Benchi wa arimasu ka?* That means "Is there a bench?"

I can't read your answers in the sample space. In your own account you would write it back to me now, and I would correct one thing. Only one.`,
    ],
    [
      'content',
      `もう一度、お願いします。
*Mō ichido, onegai shimasu.* That means "Once more, please." You will need it often, and that is fine.

I can't really hear you in the sample space. In your own account we would use every new word three times before we stopped.`,
    ],
    [
      'thinking',
      `ゆっくりで、いいですよ。
*Yukkuri de, ii desu yo.* That means "Slowly is fine."

This is the sample space, so my lines are fixed. In your own account I would answer what you wrote, first in simple Japanese and then in English.`,
    ],
  ],
};

const VOICES: Record<string, Voice> = {
  [PERSONALITIES.juno]: JUNO,
  [PERSONALITIES.atlas]: ATLAS,
  [PERSONALITIES.marlow]: MARLOW,
  [PERSONALITIES.hana]: HANA,
};

/** For a personality made in the sample space. */
const SOMEBODY_NEW: Voice = {
  talk: [
    [
      'content',
      `This is the sample space, so I can't think for myself yet. These lines were written in advance.

In your own account I would answer in the voice you just gave me.`,
    ],
  ],
};

const turn: Record<string, number> = {};

/** The next line of a personality, picked by what the message asks for. */
export function nextLine(personality: string, message: string): Line {
  const voice = VOICES[personality] ?? SOMEBODY_NEW;
  const wish = (Object.keys(WISHES) as Wish[]).find(key => voice[key] && WISHES[key].test(message));
  const wished = wish && voice[wish];
  if (wished) return wished;
  const n = turn[personality] ?? 0;
  turn[personality] = n + 1;
  return voice.talk[n % voice.talk.length];
}

export const HANA_INTRO = "Then you want somebody patient. I've written her down for you. Have a look before you say yes.";
export const HANA_APPROVED = `Done, Hana is in your cast now.

She says everything twice, once in simple Japanese and once in English, and she won't laugh at your nine words. Start a new thread and pick her.

I'll stay here and be a little jealous.`;
export const hanaDeclined = (note: string): string =>
  note
    ? `Fair. I haven't saved anything.

Your note says "${note}"

In your own account I'd change her with that in mind and show you again. In the sample space I have only the one Hana.`
    : `Then we leave it. Nothing was saved.

You can have one from me, though: *Benchi wa arimasu ka?* That's "Is there a bench?", and it will get you and your mum through most of the week.`;
