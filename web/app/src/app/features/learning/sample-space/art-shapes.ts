/** Flat SVG shapes, as text. `d` is path data; the rest are plain numbers and colours. */
export const fill = (d: string, color: string) => `<path d="${d}" fill="${color}"/>`;

export const line = (d: string, color: string, width: number) =>
  `<path d="${d}" fill="none" stroke="${color}" stroke-width="${width}" stroke-linecap="round" stroke-linejoin="round"/>`;

export const dot = (x: number, y: number, r: number, color: string) => `<circle cx="${x}" cy="${y}" r="${r}" fill="${color}"/>`;

export const oval = (x: number, y: number, rx: number, ry: number, color: string) =>
  `<ellipse cx="${x}" cy="${y}" rx="${rx}" ry="${ry}" fill="${color}"/>`;

export const ring = (x: number, y: number, r: number, color: string, width: number) =>
  `<circle cx="${x}" cy="${y}" r="${r}" fill="none" stroke="${color}" stroke-width="${width}"/>`;

export const box = (x: number, y: number, width: number, height: number, color: string, radius = 0) =>
  `<rect x="${x}" y="${y}" width="${width}" height="${height}" rx="${radius}" fill="${color}"/>`;

export const at = (x: number, y: number, what: string, scale = 1, turn = 0) =>
  `<g transform="translate(${x} ${y}) rotate(${turn}) scale(${scale})">${what}</g>`;

export const faded = (opacity: number, what: string) => `<g opacity="${opacity}">${what}</g>`;

export const flipped = (width: number, what: string) => `<g transform="translate(${width} 0) scale(-1 1)">${what}</g>`;

export const dots = (color: string, spots: readonly [x: number, y: number, r: number][]) =>
  spots.map(([x, y, r]) => dot(x, y, r, color)).join('');

/** A square picture, `size` units wide. */
export const canvas = (size: number, what: string) =>
  `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${size} ${size}" width="1024" height="1024">${what}</svg>`;

const PETAL = 'M0 0 C-16 -12 -12 -30 0 -26 C12 -30 16 -12 0 0Z';
export const blossom = (color: string, middle: string) =>
  [0, 72, 144, 216, 288].map(turn => at(0, 0, fill(PETAL, color), 1, turn)).join('') + dot(0, 0, 6, middle);

export const star = (color: string) => fill('M0 -14 L3 -3 L14 0 L3 3 L0 14 L-3 3 L-14 0 L-3 -3Z', color);
