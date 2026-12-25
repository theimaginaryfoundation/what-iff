export interface Box {
  readonly top: number;
  readonly left: number;
  readonly width: number;
  readonly height: number;
}

export interface Size {
  readonly width: number;
  readonly height: number;
}

const GAP = 14;
const EDGE = 16;

/** The part of a target that is on screen, with a little room around it; null when all of it is somewhere else. */
export function spotlightBox(target: Box, view: Size, padding = 6): Box | null {
  const onScreen = target.top < view.height && target.left < view.width && target.top + target.height > 0 && target.left + target.width > 0;
  if (!onScreen) return null;
  const top = clamp(target.top - padding, 2, view.height - 2);
  const left = clamp(target.left - padding, 2, view.width - 2);
  const bottom = clamp(target.top + target.height + padding, 2, view.height - 2);
  const right = clamp(target.left + target.width + padding, 2, view.width - 2);
  return { top, left, width: right - left, height: bottom - top };
}

/**
 * Where the tour's card goes: beside the target on the side with room for it, else over the
 * target's far corner (a target that fills the screen leaves no room beside it).
 * Without a target it sits in the middle.
 */
export function cardPosition(spot: Box | null, card: Size, view: Size): { top: number; left: number } {
  const fit = (top: number, left: number) => ({
    top: clamp(top, EDGE, Math.max(EDGE, view.height - card.height - EDGE)),
    left: clamp(left, EDGE, Math.max(EDGE, view.width - card.width - EDGE)),
  });
  if (!spot) return fit((view.height - card.height) / 2, (view.width - card.width) / 2);

  const right = spot.left + spot.width;
  const bottom = spot.top + spot.height;
  const sides = [
    { room: view.width - right - card.width, at: () => fit(spot.top, right + GAP) },
    { room: spot.left - card.width, at: () => fit(spot.top, spot.left - card.width - GAP) },
    { room: view.height - bottom - card.height, at: () => fit(bottom + GAP, spot.left) },
    { room: spot.top - card.height, at: () => fit(spot.top - card.height - GAP, spot.left) },
  ];
  const beside = sides.find(side => side.room >= GAP + EDGE);
  return beside ? beside.at() : fit(bottom - card.height - EDGE, right - card.width - EDGE);
}

/** On a phone the card spans the width, at the end of the screen the target is not at. */
export function phoneEdge(spot: Box | null, view: Size): 'top' | 'bottom' {
  if (!spot) return 'bottom';
  return spot.top + spot.height / 2 > view.height / 2 ? 'top' : 'bottom';
}

function clamp(value: number, min: number, max: number): number {
  return Math.min(Math.max(value, min), max);
}
