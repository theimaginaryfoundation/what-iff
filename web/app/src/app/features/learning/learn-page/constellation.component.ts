import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';

import type { ChapterId } from '../learning.model';

type Point = readonly [x: number, y: number];

/**
 * Where a chapter's stars sit in its 240 by 84 patch of sky. A chapter uses as many as it has
 * lessons; there are a few to spare, for new lessons and for the ones a build adds.
 */
const SHAPES: Record<ChapterId, readonly Point[]> = {
  first: [[120, 42]],
  basics: [
    [34, 58],
    [86, 24],
    [142, 40],
    [204, 20],
    [186, 66],
    [128, 72],
    [70, 74],
  ],
  control: [
    [40, 26],
    [112, 60],
    [196, 32],
    [160, 14],
    [84, 16],
    [212, 66],
    [60, 68],
  ],
  doing: [
    [26, 30],
    [74, 58],
    [122, 34],
    [168, 62],
    [214, 24],
    [168, 18],
    [98, 14],
  ],
};

/** Faint stars behind the ones that count. */
const DUST: readonly Point[] = [
  [12, 12],
  [56, 10],
  [101, 47],
  [150, 8],
  [178, 44],
  [228, 48],
  [18, 74],
  [108, 78],
  [226, 10],
  [62, 40],
  [146, 76],
  [204, 76],
];

/**
 * A chapter's progress as a constellation: a star per lesson, lit once it is finished, with lines
 * that draw in between lit neighbours. A picture of what the lesson list beside it says in words,
 * so it is hidden from screen readers. The idea is from what-iff#523.
 */
@Component({
  selector: 'app-constellation',
  standalone: true,
  template: `
    <!-- The single star of the first look fills its box. The others must show whole, however wide the card is. -->
    <svg
      viewBox="0 0 240 84"
      [attr.preserveAspectRatio]="chapter() === 'first' ? 'xMidYMid slice' : 'xMidYMid meet'"
      aria-hidden="true"
      focusable="false"
    >
      @for (dust of dust; track $index) {
        <circle class="dust" [attr.cx]="dust[0]" [attr.cy]="dust[1]" r="0.7" />
      }
      @for (line of lines(); track $index) {
        <line [attr.x1]="line.from[0]" [attr.y1]="line.from[1]" [attr.x2]="line.to[0]" [attr.y2]="line.to[1]" [class.lit]="line.lit" />
      }
      @for (star of stars(); track $index) {
        <g [attr.transform]="'translate(' + star.at[0] + ' ' + star.at[1] + ')'" [class.lit]="star.lit">
          @if (star.lit) {
            <circle class="glow" r="9" />
          }
          <path class="star" d="M0-5.5 1.5-1.5 5.5 0 1.5 1.5 0 5.5-1.5 1.5-5.5 0-1.5-1.5Z" />
        </g>
      }
    </svg>
  `,
  styles: `
    :host {
      display: block;
      background: linear-gradient(160deg, var(--sky-top), var(--sky-bottom));
    }

    svg {
      display: block;
      width: 100%;
      height: 100%;
    }

    .dust {
      fill: rgb(255 255 255 / 35%);
    }

    line {
      stroke: rgb(255 255 255 / 22%);
      stroke-dasharray: 2 3;
      stroke-width: 0.8;
    }

    line.lit {
      stroke: var(--bookmark-gold);
      stroke-dasharray: none;
      stroke-width: 1;
    }

    .star {
      fill: rgb(255 255 255 / 45%);
    }

    .lit .star {
      fill: #ffe3a3;
      transform: scale(1.25);
    }

    .glow {
      fill: var(--bookmark-gold);
      opacity: 0.28;
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ConstellationComponent {
  /** How many lessons a chapter has stars for. */
  static room(chapter: ChapterId): number {
    return SHAPES[chapter].length;
  }

  readonly chapter = input.required<ChapterId>();
  /** One per lesson, in order: is it finished? */
  readonly lit = input.required<readonly boolean[]>();

  protected readonly dust = DUST;
  protected readonly stars = computed(() => {
    const shape = SHAPES[this.chapter()];
    return this.lit()
      .slice(0, shape.length)
      .map((lit, i) => ({ at: shape[i], lit }));
  });
  protected readonly lines = computed(() =>
    this.stars()
      .slice(1)
      .map((to, i) => ({ from: this.stars()[i].at, to: to.at, lit: to.lit && this.stars()[i].lit })),
  );
}
