import { at, blossom, box, canvas, dot, dots, faded, fill, flipped, line, oval, star } from './art-shapes';

/** Everything on the left of the lane runs to this point; the right side is the same, flipped. */
const FAR = { x: 400, y: 430 };
/** The height at `x` of a line that starts at `y` on the left edge and runs to the far point. */
const along = (y: number, x: number) => Math.round(y + ((FAR.y - y) * x) / FAR.x);
/** A piece of a wall: between two distances and two heights. */
const wall = (x1: number, x2: number, top: number, bottom: number, color: string) =>
  fill(`M${x1} ${along(top, x1)} L${x2} ${along(top, x2)} L${x2} ${along(bottom, x2)} L${x1} ${along(bottom, x1)}Z`, color);

/** A window or door with light behind its paper and thin wooden bars. */
function screen(x1: number, x2: number, top: number, bottom: number, light: string, wood: string, bars: number): string {
  const posts = Array.from({ length: bars + 1 }, (_, i) => Math.round(x1 + ((x2 - x1) * i) / bars));
  const width = 7 * (1 - x1 / 460);
  return (
    wall(x1, x2, top, bottom, light) +
    line(posts.map(x => `M${x} ${along(top, x)} V${along(bottom, x)}`).join(' '), wood, width) +
    line(`M${x1} ${along((top + bottom) / 2, x1)} L${x2} ${along((top + bottom) / 2, x2)}`, wood, width)
  );
}

function lantern(x: number, y: number, size: number): string {
  return at(
    x,
    y,
    faded(0.22, dot(0, 40, 92, '#ffb35c')) +
      line('M0 -26 V4', '#2a1f3d', 4) +
      oval(0, 42, 31, 40, '#e2512f') +
      oval(0, 42, 17, 40, '#f9844a') +
      oval(0, 42, 5, 40, '#ffd08a') +
      box(-17, 0, 34, 8, '#2a1f3d', 3) +
      box(-17, 76, 34, 8, '#2a1f3d', 3),
    size,
  );
}

function houses(doors: readonly string[]): string {
  const [near, middle, far] = doors;
  return (
    // The far house, then the nearer ones over it.
    wall(272, 340, 170, 700, '#4a3560') +
    screen(280, 330, 260, 380, '#f2b45e', '#3a294f', 4) +
    screen(280, 330, 500, 690, far, '#3a294f', 4) +
    wall(262, 348, 110, 190, '#2f2547') +
    wall(166, 276, 120, 740, '#5a3b5c') +
    screen(184, 262, 235, 385, '#f7c069', '#3f2946', 6) +
    screen(180, 226, 500, 735, middle, '#3f2946', 4) +
    wall(160, 284, 430, 470, '#372a50') +
    wall(152, 290, 50, 150, '#372a50') +
    wall(-10, 170, 90, 790, '#6b4153') +
    screen(18, 142, 215, 385, '#ffce7a', '#472a3c', 7) +
    screen(20, 116, 510, 785, near, '#472a3c', 5) +
    // A short curtain over the door.
    wall(20, 116, 500, 585, '#3d5a94') +
    line(`M52 ${along(530, 52)} V${along(585, 52)} M84 ${along(530, 84)} V${along(585, 84)}`, '#2c4375', 4) +
    wall(-10, 180, 430, 482, '#2f2442') +
    wall(-10, 186, -10, 110, '#2f2442')
  );
}

function stroller(coat: string, hair: string, extra: string): string {
  return (
    line('M-9 92 V128 M9 92 V128', '#2a1f3d', 12) +
    fill('M-24 104 C-28 40 -18 22 0 22 C18 22 28 40 24 104Z', coat) +
    dot(0, 6, 17, '#e0ac86') +
    fill('M-18 8 C-20 -18 20 -18 18 8 C10 16 -10 16 -18 8Z', hair) +
    extra
  );
}

/** A lantern-lit lane in Kyoto at dusk, and two people taking their time. */
export function lane(): string {
  const joints = [470, 492, 524, 570, 636, 728];
  const branch =
    line('M810 30 C740 60 660 50 566 118 M716 58 C690 96 670 120 640 158 M640 74 C620 60 600 56 576 60', '#6b4153', 10) +
    dots('#f7b4c6', [
      [574, 60, 9],
      [600, 118, 8],
      [664, 158, 9],
      [748, 74, 9],
      [560, 142, 7],
    ]) +
    [
      [562, 116, 0.75],
      [604, 88, 0.65],
      [612, 58, 0.55],
      [648, 82, 0.8],
      [638, 158, 0.75],
      [672, 116, 0.65],
      [688, 54, 0.75],
      [722, 74, 0.6],
      [744, 38, 0.8],
      [780, 58, 0.7],
    ]
      .map(([x, y, size], i) => at(x, y, blossom(i % 2 ? '#fbd3dc' : '#f7b4c6', '#d9627e'), size, i * 25))
      .join('');
  return canvas(
    800,
    box(0, 0, 800, 800, '#3a3a75') +
      dots('#5c4a86', [[400, 430, 400]]) +
      dots('#a0608a', [[400, 430, 290]]) +
      dots('#e08a78', [[400, 430, 200]]) +
      dots('#f8bd80', [[400, 430, 118]]) +
      fill('M230 430 C290 372 330 396 380 384 C440 364 500 380 570 430Z', '#7a5286') +
      // The pagoda at the end of the lane.
      [0, 1, 2, 3]
        .map(
          i =>
            fill(
              `M${352 + i * 8} ${412 - i * 34} L${400 - 24 + i * 5} ${394 - i * 34} H${424 - i * 5} L${448 - i * 8} ${412 - i * 34}Z`,
              '#4b3568',
            ) + box(380 + i * 3, 408 - i * 34, 40 - i * 6, 22, '#5d4379'),
        )
        .join('') +
      line('M400 292 V262', '#4b3568', 5) +
      fill('M-10 800 V600 L330 462 H470 L810 600 V800Z', '#5b4a78') +
      line(joints.map(y => `M${400 - (y - 430) * 1.06} ${y} H${400 + (y - 430) * 1.06}`).join(' '), '#4a3b68', 4) +
      line('M400 470 V800 M376 470 L250 800 M424 470 L550 800 M352 470 L80 800 M448 470 L720 800', '#4a3b68', 4) +
      faded(
        0.45,
        oval(214, 716, 30, 58, '#f59a55') +
          oval(586, 716, 30, 58, '#f59a55') +
          oval(306, 590, 13, 30, '#f59a55') +
          oval(494, 590, 13, 30, '#f59a55'),
      ) +
      houses(['#ffd98f', '#f7c069', '#f2b45e']) +
      flipped(800, houses(['#f7c069', '#ffd98f', '#f2b45e'])) +
      branch +
      [0, 800]
        .map(edge =>
          [
            [150, 446, 1.15],
            [236, 440, 0.72],
            [292, 436, 0.48],
            [326, 434, 0.32],
          ]
            .map(([x, y, size]) => lantern(Math.abs(edge - x), y, size))
            .join(''),
        )
        .join('') +
      at(372, 520, stroller('#d9a441', '#5b3a2b', '')) +
      at(424, 530, stroller('#6fa08c', '#e6e2ea', dot(0, -14, 8, '#e6e2ea') + line('M27 66 L36 120', '#2a1f3d', 5)), 0.94),
  );
}

/** Skerry Point at night: the lamp is lit, and far out something answers. */
export function lighthouse(): string {
  const stars: [number, number, number][] = [
    [80, 90, 3],
    [150, 210, 2.5],
    [230, 60, 4],
    [310, 150, 2.5],
    [390, 60, 3],
    [470, 110, 2.5],
    [660, 70, 4],
    [740, 160, 3],
    [700, 270, 2.5],
    [60, 320, 2.5],
    [420, 330, 2],
    [190, 400, 2],
    [760, 390, 2.5],
    [600, 40, 2.5],
  ];
  const wave = (x: number, y: number, long: number) => `M${x} ${y} q${long / 4} -9 ${long / 2} 0 t${long / 2} 0`;
  return canvas(
    800,
    box(0, 0, 800, 800, '#141a3a') +
      fill('M0 250 C200 210 520 300 800 240 V800 H0Z', '#1c2650') +
      fill('M0 420 C260 380 540 450 800 400 V800 H0Z', '#273668') +
      dots('#f3e4bd', stars) +
      at(120, 150, star('#f3e4bd'), 1) +
      at(690, 180, star('#f3e4bd'), 0.8) +
      faded(0.2, fill('M560 238 L-20 120 V470Z', '#ffe7a3')) +
      faded(0.35, fill('M560 238 L-20 210 V380Z', '#ffe7a3')) +
      faded(0.2, fill('M560 238 L820 190 V300Z', '#ffe7a3')) +
      box(0, 560, 800, 240, '#16294f') +
      // The answer.
      faded(0.3, dot(112, 548, 26, '#ffb35c')) +
      dot(112, 548, 7, '#ffd08a') +
      faded(0.8, line('M106 576 H118 M100 594 H124 M106 614 H118', '#ffb35c', 5)) +
      line(
        [wave(30, 640, 120), wave(230, 610, 150), wave(190, 700, 170), wave(20, 750, 140), wave(400, 660, 90), wave(360, 760, 160)].join(
          ' ',
        ),
        '#33508a',
        6,
      ) +
      faded(0.5, line('M300 580 H420 M250 640 H350 M330 730 H420', '#f3e4bd', 5)) +
      // Rock, cottage, tower.
      fill('M400 800 C410 700 440 690 470 640 C500 600 540 606 570 590 H680 C730 600 740 640 800 650 V800Z', '#0e1530') +
      fill('M470 800 C480 730 520 720 540 680 C600 650 700 660 730 700 C760 730 780 740 800 750 V800Z', '#1a2447') +
      box(636, 540, 108, 70, '#d9cdbb') +
      fill('M624 546 L650 500 H730 L756 546Z', '#8f3b34') +
      box(700, 478, 16, 34, '#6d2c2a') +
      box(660, 560, 24, 26, '#ffd36e') +
      box(706, 562, 20, 48, '#5a3a35') +
      fill('M524 296 H596 L618 612 H502Z', '#f4ecdd') +
      fill('M518 372 H602 L606 432 H514Z M510 494 H610 L614 554 H506Z', '#c8473b') +
      faded(0.14, fill('M566 296 H596 L618 612 H580Z', '#0e1530')) +
      box(552, 330, 16, 26, '#33406e', 8) +
      box(552, 452, 16, 26, '#ffd36e', 8) +
      faded(0.3, dot(560, 238, 74, '#ffe7a3')) +
      box(508, 282, 104, 16, '#0e1530', 4) +
      box(528, 204, 64, 78, '#ffe7a3') +
      dot(560, 240, 17, '#fffaf0') +
      line('M528 204 V282 M560 204 V222 M560 260 V282 M592 204 V282', '#0e1530', 6) +
      fill('M516 206 C520 164 600 164 604 206Z', '#c8473b') +
      line('M560 172 V148', '#c8473b', 7),
  );
}

/** Miso, asleep on the suitcase. */
export function miso(): string {
  const fur = '#7d8595';
  const face = '#99a1af';
  const dark = '#5f6776';
  return canvas(
    800,
    box(0, 0, 800, 800, '#f6dfc3') +
      box(0, 600, 800, 200, '#cf9468') +
      line('M0 664 H800 M0 736 H800 M180 600 V664 M520 664 V736 M300 736 V800 M660 600 V664', '#b97f55', 5) +
      // A window with the evening in it.
      box(84, 70, 210, 250, '#fffaf1', 10) +
      box(102, 88, 174, 214, '#f2a27a') +
      dot(212, 236, 44, '#f9cf86') +
      fill('M102 258 C150 226 210 270 276 244 V302 H102Z', '#c86f63') +
      line('M189 88 V302 M102 190 H276', '#fffaf1', 11) +
      // A plant.
      fill('M640 560 H744 L728 650 H656Z', '#c2604a') +
      [-46, -18, 12, 42]
        .map((turn, i) => at(692, 566, fill('M0 0 C-34 -40 -30 -120 0 -168 C30 -120 34 -40 0 0Z', i % 2 ? '#6f9a72' : '#5a835f'), 1, turn))
        .join('') +
      faded(0.16, oval(390, 716, 290, 26, '#3a1f14')) +
      // The suitcase.
      line('M330 440 C330 396 450 396 450 440', '#2a5a60', 20) +
      box(130, 436, 520, 272, '#3f8289', 34) +
      box(130, 556, 520, 14, '#2f6a71') +
      box(214, 436, 44, 272, '#e7b65c') +
      box(522, 436, 44, 272, '#e7b65c') +
      box(206, 540, 60, 42, '#b98435', 8) +
      box(514, 540, 60, 42, '#b98435', 8) +
      at(330, 636, dot(0, 0, 34, '#fbeed8') + dot(0, 0, 21, '#d9573f'), 1) +
      at(440, 640, box(-46, -26, 92, 52, '#fbeed8', 8) + line('M-28 8 L-8 -12 L8 4 L18 -6 L30 8', '#3f6a94', 7), 1, -8) +
      // The sock that would not go in.
      fill('M604 548 H646 V624 C648 640 690 636 694 660 C696 684 664 684 640 680 C612 676 604 656 604 630Z', '#d9573f') +
      line('M606 572 H644 M606 596 H644 M606 620 H644', '#fbeed8', 9) +
      // The cat.
      fill('M176 440 C150 330 250 246 392 246 C540 246 610 340 590 440Z', fur) +
      line('M430 256 C440 286 436 306 424 324 M482 274 C490 300 486 320 474 338 M530 306 C534 328 530 346 518 360', dark, 13) +
      line('M588 424 C560 470 380 462 316 440', dark, 40) +
      at(
        268,
        356,
        fill(
          'M-104 -6 C-108 -50 -106 -90 -96 -118 C-74 -110 -46 -92 -30 -76Z M104 -6 C108 -50 106 -90 96 -118 C74 -110 46 -92 30 -76Z',
          face,
        ) +
          fill(
            'M-88 -50 C-92 -70 -90 -84 -86 -96 C-74 -90 -62 -82 -54 -72Z M88 -50 C92 -70 90 -84 86 -96 C74 -90 62 -82 54 -72Z',
            '#e7a4a0',
          ) +
          oval(0, 0, 110, 86, face) +
          line('M0 -80 V-50 M-24 -76 L-20 -52 M24 -76 L20 -52', dark, 11) +
          line('M-64 -2 C-54 14 -34 14 -24 -2 M24 -2 C34 14 54 14 64 -2', '#2b2f3a', 9) +
          oval(0, 34, 40, 26, '#c9ced6') +
          fill('M-11 18 H11 L0 32Z', '#d9727a') +
          line('M0 32 C-4 46 -20 46 -24 38 M0 32 C4 46 20 46 24 38', '#2b2f3a', 6) +
          line('M-66 26 L-128 16 M-66 40 L-126 46 M66 26 L128 16 M66 40 L126 46', '#f6efe6', 5),
        1,
        -5,
      ) +
      oval(210, 440, 46, 20, '#c9ced6') +
      oval(304, 444, 46, 20, '#c9ced6') +
      line('M470 170 H500 L470 206 H500 M526 104 H568 L526 154 H568', '#c86f63', 11),
  );
}

/** A tea bowl with a glaze that ran a little. */
export function bowl(): string {
  return canvas(
    800,
    box(0, 0, 800, 800, '#c9d6c3') +
      dot(400, 330, 250, '#dde6d6') +
      box(0, 560, 800, 240, '#a8714a') +
      line('M0 620 H800 M0 700 H800', '#96623e', 5) +
      box(120, 596, 560, 44, '#6e4530', 18) +
      line('M330 236 C300 196 356 170 330 124 M400 216 C366 170 432 140 400 84 M470 236 C440 196 496 170 470 124', '#ffffff', 14) +
      // Clay, then the glaze over it.
      box(330, 560, 140, 42, '#8f4e30', 10) +
      fill('M196 322 C200 470 270 578 400 578 C530 578 600 470 604 322Z', '#bd6d43') +
      fill(
        'M196 322 C198 384 212 432 232 470 C244 490 256 452 270 470 C286 500 292 540 306 540 C322 540 318 478 336 472 C356 468 354 512 372 514 C390 514 388 462 408 458 C430 456 428 520 446 524 C462 526 462 476 480 470 C500 466 500 502 516 500 C534 494 534 448 550 448 C570 446 602 392 604 322Z',
        '#3d6c9e',
      ) +
      fill('M212 366 C216 404 226 438 240 462 L262 452 C246 426 238 398 234 366Z', '#6f9cc7') +
      oval(400, 322, 204, 50, '#5688b8') +
      oval(400, 326, 182, 38, '#2c5079') +
      oval(400, 334, 164, 28, '#93a84f') +
      oval(368, 330, 60, 9, '#b4c46f') +
      at(622, 566, blossom('#fff4f4', '#e3a64a'), 1.3, 12) +
      at(172, 582, blossom('#f7b4c6', '#d9627e'), 0.9, 40),
  );
}
