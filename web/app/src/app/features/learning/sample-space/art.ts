import { portrait } from './art-portraits';
import { bowl, lane, lighthouse, miso } from './art-scenes';
import { FILES, PERSONALITIES } from './cast';

/** The app's nine standard moods, in the order the grid shows them. */
export const EXPRESSION_KEYS = ['happy', 'content', 'sad', 'angry', 'surprised', 'confused', 'tired', 'in-love', 'thinking'] as const;
export type ExpressionKey = (typeof EXPRESSION_KEYS)[number];

/** The picture of a personality in a mood, as an id of the image gallery. */
export function portraitId(personalityId: string, key: ExpressionKey): string {
  return `${personalityId.slice(0, -4)}${personalityId.slice(-2)}${EXPRESSION_KEYS.indexOf(key) + 1}0`;
}

/** How to draw each picture, by its id. */
const drawings = new Map<string, () => string>([
  ...(['juno', 'atlas', 'marlow', 'hana'] as const).flatMap(who =>
    EXPRESSION_KEYS.map((key): [string, () => string] => [portraitId(PERSONALITIES[who], key), () => portrait(who, key)]),
  ),
  [FILES.lane, lane],
  [FILES.lighthouse, lighthouse],
  [FILES.miso, miso],
  [FILES.bowl, bowl],
]);

const drawn = new Map<string, Blob>();

/** One of the sample pictures, drawn in code: no files and no network. */
export function picture(id: string): Blob | undefined {
  const draw = drawings.get(id);
  if (draw && !drawn.has(id)) drawn.set(id, new Blob([draw()], { type: 'image/svg+xml' }));
  return drawn.get(id);
}
