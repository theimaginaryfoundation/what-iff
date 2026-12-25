import type { ExpressionKey } from './art';
import { at, blossom, canvas, dot, dots, faded, fill, line, oval, ring, star } from './art-shapes';

type Eyes = 'open' | 'smiling' | 'wide' | 'sad' | 'closed' | 'hearts' | 'aside';
type Mouth = 'grin' | 'smile' | 'frown' | 'scowl' | 'oh' | 'wobble' | 'yawn' | 'soft' | 'side';

interface Mood {
  eyes: Eyes;
  mouth: Mouth;
  /** How high each brow sits, and how far its inner end drops (up when negative). Left, then right. */
  brows: [lift: number, frown: number, liftRight?: number, frownRight?: number];
  blush: number;
  /** Degrees the head leans, and how far the shoulders come up. */
  lean: number;
  shoulders: number;
}

const MOODS: Record<ExpressionKey, Mood> = {
  happy: { eyes: 'smiling', mouth: 'grin', brows: [6, -3], blush: 0.75, lean: -4, shoulders: 6 },
  content: { eyes: 'open', mouth: 'smile', brows: [0, -2], blush: 0.5, lean: 0, shoulders: 0 },
  sad: { eyes: 'sad', mouth: 'frown', brows: [0, -16], blush: 0.3, lean: 6, shoulders: -8 },
  angry: { eyes: 'open', mouth: 'scowl', brows: [-10, 16], blush: 0.9, lean: 0, shoulders: 12 },
  surprised: { eyes: 'wide', mouth: 'oh', brows: [12, -5], blush: 0.4, lean: -2, shoulders: 10 },
  confused: { eyes: 'open', mouth: 'wobble', brows: [-5, 8, 10, -4], blush: 0.3, lean: -9, shoulders: 0 },
  tired: { eyes: 'closed', mouth: 'yawn', brows: [2, -6], blush: 0.2, lean: -10, shoulders: -12 },
  'in-love': { eyes: 'hearts', mouth: 'soft', brows: [8, -5], blush: 1, lean: -7, shoulders: 6 },
  thinking: { eyes: 'aside', mouth: 'side', brows: [8, -3, -4, 6], blush: 0.3, lean: -6, shoulders: 0 },
};

interface Look {
  back: string;
  halo: string;
  /** Behind the figure, in the corners. */
  scenery: string;
  skin: string;
  shade: string;
  ink: string;
  brow: string;
  blush: string;
  clothes: string;
  hairBehind: string;
  hairInFront: string;
  /** Over the face: glasses, freckles, a beard. */
  extras: string;
  /** How square the jaw is, and where the chin ends. */
  jaw: number;
  chin: number;
  lashes?: boolean;
  /** Hair over the ears. */
  earsHidden?: boolean;
  /** The sleeve and cuff of the hand under the chin, for a mood that has one. */
  sleeve: [string, string];
  /** What the little marks beside the head are drawn in. */
  mark: string;
}

const HEART = 'M0 14 C-30 -8 -14 -30 0 -12 C14 -30 30 -8 0 14Z';
const leaf = (color: string) => fill('M0 0 C-26 -26 -22 -70 0 -96 C22 -70 26 -26 0 0Z', color);
const SHOULDERS = 'M72 540 C78 436 140 404 208 390 L304 390 C372 404 434 436 440 540Z';

const LOOKS = {
  juno: {
    back: '#eeb76f',
    halo: '#f8d9a4',
    scenery: at(70, 470, leaf('#7d9a5b'), 1.5, -28) + at(70, 470, leaf('#94b06d'), 1.3, 14) + at(456, 480, leaf('#7d9a5b'), 1.3, 24),
    skin: '#b9774c',
    shade: '#9d6039',
    ink: '#33201c',
    brow: '#33201c',
    blush: '#d9603f',
    jaw: 2,
    chin: 332,
    lashes: true,
    clothes:
      fill(SHOULDERS, '#c2502f') +
      line('M96 476 C160 452 352 452 416 476 M88 506 C160 482 352 482 424 506', '#f3e3c3', 9) +
      fill('M200 372 C214 404 298 404 312 372 L322 402 C300 436 212 436 190 402Z', '#a94024'),
    hairBehind: dots('#33201c', [
      [256, 122, 88],
      [178, 144, 64],
      [334, 144, 64],
      [146, 274, 42],
      [366, 274, 42],
    ]),
    hairInFront:
      dots('#33201c', [
        [192, 150, 28],
        [232, 138, 32],
        [282, 138, 32],
        [322, 152, 28],
      ]) +
      line('M136 190 C156 84 356 84 376 190', '#f3e3c3', 22) +
      dots('#33201c', [
        [128, 212, 50],
        [384, 212, 50],
        [166, 178, 17],
        [346, 178, 17],
      ]),
    extras:
      dots('#9d6039', [
        [196, 268, 4],
        [212, 276, 4],
        [206, 260, 4],
        [316, 268, 4],
        [300, 276, 4],
        [306, 260, 4],
      ]) +
      ring(166, 282, 15, '#f7cf5e', 6) +
      ring(346, 282, 15, '#f7cf5e', 6),
    sleeve: ['#a94024', '#f3e3c3'],
    mark: '#a94024',
  },
  atlas: {
    back: '#86abf3',
    halo: '#c4d8fb',
    scenery: '',
    skin: '#f0c5a2',
    shade: '#d9a37d',
    ink: '#22304f',
    brow: '#8896b3',
    blush: '#ea8f78',
    clothes:
      fill(SHOULDERS, '#fbfaf6') +
      fill('M72 540 C78 436 136 406 196 392 L250 540Z M440 540 C434 436 376 406 316 392 L262 540Z', '#2c4375') +
      fill('M244 418 H268 L278 560 H234Z', '#d8694a') +
      fill('M204 376 L256 420 L226 446 L190 396Z M308 376 L256 420 L286 446 L322 396Z', '#ffffff') +
      line('M356 496 V464', '#f0b94a', 9) +
      line('M334 498 H378', '#1f3157', 7),
    jaw: 16,
    chin: 340,
    hairBehind: fill('M156 246 C138 130 190 92 258 92 C330 92 374 132 356 246Z', '#dfe6f2'),
    hairInFront: fill(
      'M158 236 C140 150 176 84 262 82 C340 80 376 140 354 236 C350 204 342 188 330 176 C286 184 232 178 206 152 C200 180 172 192 158 236Z',
      '#f3f6fb',
    ),
    extras:
      fill('M256 272 C240 262 212 270 206 292 C226 286 244 290 256 282 C268 290 286 286 306 292 C300 270 272 262 256 272Z', '#f3f6fb') +
      ring(206, 234, 35, '#22304f', 8) +
      ring(306, 234, 35, '#22304f', 8) +
      line('M241 230 C250 224 262 224 271 230', '#22304f', 8),
    sleeve: ['#22365f', '#ffffff'],
    mark: '#2c4375',
  },
  marlow: {
    back: '#4b3479',
    halo: '#f3e4bd',
    scenery:
      dots('#e8d5a5', [
        [118, 178, 22],
        [96, 262, 13],
        [396, 156, 15],
        [404, 300, 24],
      ]) +
      at(66, 74, star('#f3e4bd'), 1.2) +
      at(470, 330, star('#f3e4bd'), 0.9) +
      at(478, 214, star('#f3e4bd'), 0.6) +
      at(34, 226, star('#f3e4bd'), 0.6),
    skin: '#e6b891',
    shade: '#c99470',
    ink: '#2b1d38',
    brow: '#7c4230',
    blush: '#d9756f',
    jaw: 12,
    chin: 336,
    clothes:
      fill(SHOULDERS, '#7a4db3') +
      line('M150 440 V520 M196 452 V520 M316 452 V520 M362 440 V520', '#6a3fa0', 8) +
      fill('M190 360 C208 390 304 390 322 360 L336 408 C306 444 206 444 176 408Z', '#8d62c6'),
    hairBehind: fill('M152 170 H360 C368 220 364 276 350 300 H162 C148 276 144 220 152 170Z', '#7c4230'),
    hairInFront:
      fill(
        'M160 252 C152 220 154 180 162 168 H350 C358 180 360 220 352 252 C350 230 344 206 332 190 H180 C168 206 162 230 160 252Z',
        '#94533b',
      ) +
      fill('M142 172 C140 78 196 50 256 50 C316 50 372 78 370 172Z', '#7a4db3') +
      line('M256 52 V140 M212 60 C200 86 196 112 194 140 M300 60 C312 86 316 112 318 140', '#6a3fa0', 7) +
      `<rect x="130" y="140" width="252" height="44" rx="20" fill="#a27de0"/>`,
    extras: fill(
      'M161 240 C166 262 178 276 194 276 C212 262 238 262 256 272 C274 262 300 262 318 276 C334 276 346 262 351 240 C360 316 320 366 256 366 C192 366 152 316 161 240Z',
      '#94533b',
    ),
    sleeve: ['#6a3fa0', '#a27de0'],
    mark: '#9b6dd6',
  },
  hana: {
    back: '#efa3b6',
    halo: '#fbd9e0',
    scenery:
      at(72, 84, blossom('#fff4f4', '#e3a64a'), 1.3) +
      at(462, 322, blossom('#fff4f4', '#e3a64a'), 1, 30) +
      at(48, 214, blossom('#f8c6d1', '#e3a64a'), 0.8, 12),
    skin: '#f6d2b4',
    shade: '#e0ad8b',
    ink: '#2b2430',
    brow: '#2b2430',
    blush: '#ee7f86',
    jaw: 8,
    chin: 328,
    lashes: true,
    earsHidden: true,
    clothes:
      fill(SHOULDERS, '#fffaf1') +
      fill(
        'M72 540 C78 436 136 406 196 392 C206 430 236 452 240 540Z M440 540 C434 436 376 406 316 392 C306 430 276 452 272 540Z',
        '#7fa08a',
      ) +
      dot(222, 492, 7, '#fffaf1'),
    hairBehind: fill('M146 236 C128 116 200 80 256 80 C312 80 384 116 366 236 L376 330 C346 356 166 356 136 330Z', '#2b2430'),
    hairInFront:
      fill(
        'M154 270 C140 148 200 102 256 102 C312 102 372 148 358 270 C352 240 350 206 342 180 C300 188 212 188 170 180 C162 206 160 240 154 270Z',
        '#3a3140',
      ) + at(350, 150, blossom('#f6728f', '#ffe08a'), 1.2, 10),
    extras: '',
    sleeve: ['#6b8c76', '#fffaf1'],
    mark: '#b84a66',
  },
} satisfies Record<string, Look>;

/** `side` is -1 for the eye on the left, 1 for the one on the right. */
function eye(side: 1 | -1, eyes: Eyes, look: Look): string {
  const x = 256 + side * 50;
  const y = 234;
  const ball = (rx: number, ry: number, dx = 0) =>
    oval(x + dx, y, rx, ry, look.ink) + dot(x + dx + rx / 3, y - ry / 2.6, rx * 0.38, '#fff');
  const lash = look.lashes ? line(`M${x + side * 13} ${y - 11} L${x + side * 23} ${y - 17}`, look.ink, 6) : '';
  const arc = (from: number, to: number) =>
    line(`M${x - 18} ${y + from} C${x - 12} ${y + to} ${x + 12} ${y + to} ${x + 18} ${y + from}`, look.ink, 8);
  switch (eyes) {
    case 'open':
      return ball(14, 19) + lash;
    case 'aside':
      return ball(14, 19, 6) + lash;
    case 'wide':
      return oval(x, y, 24, 28, '#fff') + ball(12, 14);
    case 'sad':
      return ball(15, 19) + dot(x - 5, y + 8, 3.5, '#fff');
    case 'smiling':
      return arc(5, -15);
    case 'closed':
      return arc(-2, 13);
    case 'hearts':
      return at(x, y + 6, fill(HEART, '#e2415e'), 1.15);
  }
}

function mouth(kind: Mouth, look: Look): string {
  const lip = (d: string) => line(d, look.ink, 7);
  const inside = '#7a2b35';
  switch (kind) {
    case 'grin':
      return (
        fill('M218 280 C230 288 282 288 294 280 C292 318 220 318 218 280Z', inside) +
        fill('M224 283 C240 289 272 289 288 283 L285 293 H227Z', '#fff')
      );
    case 'smile':
      return lip('M230 286 C242 300 270 300 282 286');
    case 'frown':
      return lip('M232 300 C244 286 268 286 280 300');
    case 'scowl':
      return lip('M230 302 C238 288 262 284 284 294');
    case 'oh':
      return oval(256, 298, 15, 19, inside);
    case 'wobble':
      return lip('M228 296 C238 284 246 284 254 294 C262 304 272 304 284 290');
    case 'yawn':
      return oval(256, 298, 19, 16, inside) + oval(256, 307, 11, 6, '#d9727a');
    case 'soft':
      return fill('M234 284 C246 290 266 290 278 284 C276 308 236 308 234 284Z', inside);
    case 'side':
      return lip('M254 296 C264 298 274 294 282 286');
  }
}

/** The little sign beside the head that carries a mood at a glance. */
function mark(key: ExpressionKey, look: Look): string {
  const c = look.mark;
  switch (key) {
    case 'happy':
      return line('M98 170 L78 158 M106 136 L94 116 M414 170 L434 158 M406 136 L418 116', c, 9);
    case 'sad':
      return fill('M190 262 C180 280 180 292 190 294 C200 292 200 280 190 262Z', '#6db3e8');
    case 'angry':
      return line('M384 96 C388 112 398 120 414 122 M424 84 C424 98 432 108 446 110 M392 142 C402 140 410 144 414 154', c, 9);
    case 'surprised':
      return line('M256 34 V10 M196 44 L184 22 M316 44 L328 22', c, 10);
    case 'confused':
      return line('M398 92 C398 66 440 66 438 94 C436 112 418 112 418 132', c, 12) + dot(418, 156, 8, c);
    case 'tired':
      return line('M392 124 H420 L392 156 H420 M430 70 H450 L430 94 H450', c, 9);
    case 'in-love':
      return at(410, 118, fill(HEART, '#e2415e'), 1.5, 14) + at(100, 150, fill(HEART, '#e2415e'), 1.1, -16);
    case 'thinking':
      return dot(392, 150, 8, c) + dot(412, 122, 11, c) + dot(440, 86, 16, c);
    case 'content':
      return '';
  }
}

/** A hand under the chin, one finger along the cheek. */
function hand(look: Look): string {
  const skin = (d: string) => `<path d="${d}" fill="${look.skin}" stroke="${look.shade}" stroke-width="6" stroke-linejoin="round"/>`;
  return (
    line('M400 560 L312 404', look.sleeve[0], 72) +
    line('M334 388 L282 418', look.sleeve[1], 22) +
    at(286, 356, skin('M-34 -2 C-38 -24 -18 -30 0 -22 L10 -60 C14 -74 34 -70 32 -56 L28 8 C28 32 14 44 -4 42 C-24 40 -30 20 -34 -2Z'), 1, 4)
  );
}

/** One face: the same figure for everybody, in their own hair and clothes, moved by the mood. */
export function portrait(who: keyof typeof LOOKS, key: ExpressionKey): string {
  const look: Look = LOOKS[who];
  const { jaw, chin } = look;
  const mood = MOODS[key];
  const [lift, frown, liftRight = lift, frownRight = frown] = mood.brows;
  const brow = (x: number, up: number, drop: number, side: 1 | -1) => {
    const y = 196 - up;
    return line(`M${x - side * 20} ${y + 3 - drop / 3} Q${x} ${y - 7} ${x + side * 18} ${y + drop}`, look.brow, 9);
  };
  const face =
    (look.earsHidden ? '' : oval(166, 240, 17, 23, look.shade) + oval(346, 240, 17, 23, look.shade)) +
    fill(`M166 214 C164 138 348 138 346 214 C348 288 ${308 + jaw} ${chin} 256 ${chin} C${204 - jaw} ${chin} 164 288 166 214Z`, look.skin) +
    faded(mood.blush * 0.6, oval(197, 270, 20, 13, look.blush) + oval(315, 270, 20, 13, look.blush)) +
    line('M252 256 C250 264 254 268 262 266', look.shade, 7) +
    eye(-1, mood.eyes, look) +
    eye(1, mood.eyes, look) +
    brow(206, lift, frown, 1) +
    brow(306, liftRight, frownRight, -1);
  const head = (what: string) => `<g transform="rotate(${mood.lean} 256 372)">${what}</g>`;
  return canvas(
    512,
    `<rect width="512" height="512" fill="${look.back}"/>` +
      dot(256, 236, 200, look.halo) +
      look.scenery +
      head(look.hairBehind) +
      fill('M216 300 H296 V392 C286 418 226 418 216 392Z', look.shade) +
      at(0, -14 - mood.shoulders, look.clothes) +
      head(face + look.extras + mouth(mood.mouth, look) + look.hairInFront) +
      (key === 'thinking' ? hand(look) : '') +
      mark(key, look),
  );
}
