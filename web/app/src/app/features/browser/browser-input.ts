import type { BrowserMessage } from './browser-live';

/** Where the picture is drawn in the pane, and how much smaller than the page. */
export interface PictureFit {
  left: number;
  top: number;
  width: number;
  height: number;
  scale: number;
}

/** Fits a page of the given size in a box: never enlarged, centred across, at the top. */
export function fitPicture(box: { width: number; height: number }, page: { width: number; height: number }): PictureFit {
  if (!page.width || !page.height || !box.width || !box.height) return { left: 0, top: 0, width: 0, height: 0, scale: 1 };
  const scale = Math.min(1, box.width / page.width, box.height / page.height);
  const width = page.width * scale;
  return { left: Math.max(0, (box.width - width) / 2), top: 0, width, height: page.height * scale, scale };
}

/** A point in the box as a point on the page, or null when it is beside the picture. */
export function toPagePoint(fit: PictureFit, x: number, y: number, opts: { clamp?: boolean } = {}): { x: number; y: number } | null {
  if (!fit.width) return null;
  let px = x - fit.left;
  let py = y - fit.top;
  if (opts.clamp) {
    px = Math.min(fit.width - 1, Math.max(0, px));
    py = Math.min(fit.height - 1, Math.max(0, py));
  } else if (px < 0 || py < 0 || px >= fit.width || py >= fit.height) {
    return null;
  }
  return { x: Math.round(px / fit.scale), y: Math.round(py / fit.scale) };
}

const LIST_MAX_HEIGHT = 260;
const LIST_MIN_WIDTH = 140;

/** Where a drop-down's choices go in the box: under the control, or over it where there is more room. */
export function placeList(
  rect: readonly [number, number, number, number],
  fit: PictureFit,
  box: { width: number; height: number },
): { left: number; width: number; maxHeight: number; top?: number; bottom?: number } {
  const [x, y, w, h] = rect;
  const width = Math.min(box.width, Math.max(LIST_MIN_WIDTH, w * fit.scale));
  const left = Math.max(0, Math.min(box.width - width, fit.left + x * fit.scale));
  const above = Math.min(box.height, Math.max(0, fit.top + y * fit.scale));
  const under = Math.min(box.height, Math.max(0, fit.top + (y + h) * fit.scale));
  const room = box.height - under;
  if (room >= Math.min(LIST_MAX_HEIGHT, above)) return { left, width, top: under, maxHeight: Math.min(LIST_MAX_HEIGHT, room) };
  return { left, width, bottom: box.height - above, maxHeight: Math.min(LIST_MAX_HEIGHT, above) };
}

type ModifierState = Pick<KeyboardEvent, 'altKey' | 'ctrlKey' | 'metaKey' | 'shiftKey'>;

const ALT = 1;
const CTRL = 2;
const SHIFT = 8;

/** The protocol's modifier bits. The shared browser isn't a Mac, so a Mac's Command counts as Control. */
export function modifierBits(event: ModifierState, mac: boolean): number {
  const ctrl = event.ctrlKey || (mac && event.metaKey);
  return (event.altKey ? ALT : 0) | (ctrl ? CTRL : 0) | (event.shiftKey ? SHIFT : 0);
}

/** Ctrl or Command shortcuts that go to the page. The others stay with the person's own browser. */
const PAGE_SHORTCUTS = new Set(
  ['a', 'b', 'i', 'u', 'x', 'y', 'z', 'Backspace', 'Delete', 'Enter', 'Home', 'End'].concat([
    'ArrowLeft',
    'ArrowRight',
    'ArrowUp',
    'ArrowDown',
  ]),
);
const OWN_KEYS = /^(F\d{1,2}|Unidentified|Process|Dead|Alt|AltGraph|Control|Meta|OS|CapsLock|NumLock|ContextMenu|PrintScreen|Pause)$/;

type KeyInput = ModifierState &
  Pick<KeyboardEvent, 'key' | 'code' | 'keyCode' | 'isComposing'> & { getModifierState?: (key: string) => boolean };
export type KeyMessage = Extract<BrowserMessage, { type: 'key' }>;

/**
 * What a key press sends to the page; 'copy' for the copy shortcut; null for a key that isn't the
 * page's (paste, which arrives as an event of its own, browser shortcuts, text being composed).
 */
export function keyMessage(event: KeyInput, mac: boolean): KeyMessage | 'copy' | null {
  if (event.isComposing || event.keyCode === 229 || OWN_KEYS.test(event.key)) return null;
  const printable = [...event.key].length === 1;
  // AltGr (Ctrl+Alt on Windows) and a Mac's Option write characters rather than run shortcuts.
  const writes = printable && (event.getModifierState?.('AltGraph') || (mac && event.altKey && !event.metaKey && !event.ctrlKey));
  const key = event.key;
  if (!writes) {
    if (mac ? event.metaKey : event.ctrlKey) {
      const name = printable ? key.toLowerCase() : key;
      if (name === 'c' && !event.shiftKey) return 'copy';
      if (!PAGE_SHORTCUTS.has(name)) return null;
      return { type: 'key', event: 'down', key: name, code: event.code, key_code: event.keyCode, modifiers: modifierBits(event, mac) };
    }
    if (event.metaKey || event.ctrlKey || event.altKey) return null;
  }
  return {
    type: 'key',
    event: 'down',
    key,
    code: event.code,
    key_code: event.keyCode,
    ...(printable ? { text: key } : key === 'Enter' ? { text: '\r' } : {}),
    modifiers: writes ? 0 : modifierBits(event, mac),
  };
}

const PRESSED = { Backspace: 8, Enter: 13 } as const;

/** A whole key press, for keys an on-screen keyboard reports only as an edit. */
export function pressKey(key: keyof typeof PRESSED): KeyMessage[] {
  const base = { type: 'key', key, code: key, key_code: PRESSED[key], modifiers: 0 } as const;
  return [
    { ...base, event: 'down', ...(key === 'Enter' ? { text: '\r' } : {}) },
    { ...base, event: 'up' },
  ];
}

/**
 * What turns the text composed so far into the new one, so the page follows a phone's keyboard as
 * it goes: how many characters to delete from the end, then what to add.
 */
export function compositionChange(before: string, after: string): { remove: number; add: string } {
  const from = [...before];
  const to = [...after];
  let same = 0;
  while (same < from.length && same < to.length && from[same] === to[same]) same++;
  return { remove: from.length - same, add: to.slice(same).join('') };
}

/** Counts presses in the same place shortly after each other: double and triple clicks. */
export class ClickCounter {
  private last = { x: 0, y: 0, at: -Infinity, count: 0 };

  press(x: number, y: number, at: number): number {
    const again = at - this.last.at < 500 && Math.abs(x - this.last.x) < 5 && Math.abs(y - this.last.y) < 5;
    this.last = { x, y, at, count: again ? (this.last.count % 3) + 1 : 1 };
    return this.last.count;
  }

  get count(): number {
    return this.last.count;
  }
}

const LINE_PX = 40;

/** A wheel turn in pixels, whatever unit the device reports it in. */
export function wheelPixels(event: Pick<WheelEvent, 'deltaX' | 'deltaY' | 'deltaMode'>, pageHeight: number): { dx: number; dy: number } {
  const unit = event.deltaMode === 1 ? LINE_PX : event.deltaMode === 2 ? pageHeight : 1;
  return { dx: event.deltaX * unit, dy: event.deltaY * unit };
}
