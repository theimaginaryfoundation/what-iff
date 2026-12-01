import { Injectable, signal } from '@angular/core';

import { normalizeKey, parseHotkey } from '../../../../core/utils/hotkey.utils';

/**
 * The hold-to-talk key (ADR 0x052 §10): held, it records a dictation until it is let go; tapped,
 * it starts one that keeps going until the next tap.
 *
 * It is a physical key (`KeyboardEvent.code`) with modifiers, not the character typed: on a Mac,
 * Option changes the character (⌥Space types a no-break space, ⌥D types ∂), so the character
 * would never match. It is kept per device, as which keys an OS leaves to the page differs: ⌘Space
 * and ⌃Space are the Mac's (Spotlight, input sources), Alt+Space is Windows' window menu.
 */
export interface TalkKey {
  code: string;
  ctrl: boolean;
  alt: boolean;
  shift: boolean;
  meta: boolean;
}

/** Whether this is a Mac, where Option is the modifier to use and the symbols are ⌃⌥⇧⌘. */
export function onMac(): boolean {
  const nav = typeof navigator === 'undefined' ? null : navigator;
  const platform = (nav as { userAgentData?: { platform?: string } } | null)?.userAgentData?.platform ?? nav?.platform ?? '';
  return /mac/i.test(platform);
}

/** ⌥Space on a Mac, Ctrl+Space elsewhere: neither is taken by the OS out of the box. */
export function defaultTalkKey(mac = onMac()): TalkKey {
  return { code: 'Space', ctrl: !mac, alt: mac, shift: false, meta: false };
}

const MODIFIER_CODES = new Set([
  'ControlLeft',
  'ControlRight',
  'AltLeft',
  'AltRight',
  'ShiftLeft',
  'ShiftRight',
  'MetaLeft',
  'MetaRight',
  'OSLeft',
  'OSRight',
  'CapsLock',
  'Fn',
]);

/** Whether a key event is the talk key being pressed: its key with exactly its modifiers. */
export function talkKeyDown(event: KeyboardEvent, key: TalkKey): boolean {
  return (
    event.code === key.code &&
    event.ctrlKey === key.ctrl &&
    event.altKey === key.alt &&
    event.shiftKey === key.shift &&
    event.metaKey === key.meta
  );
}

/** Whether a key coming up lets go of the talk key: its key, or one of its modifiers. */
export function talkKeyUp(event: KeyboardEvent, key: TalkKey): boolean {
  if (event.code === key.code) return true;
  return (
    (key.ctrl && event.key === 'Control') ||
    (key.alt && event.key === 'Alt') ||
    (key.shift && event.key === 'Shift') ||
    (key.meta && event.key === 'Meta')
  );
}

/**
 * The talk key a key press names, for choosing one; null for a modifier on its own, or a key with
 * no modifier (it would type), except the function keys, which type nothing.
 */
export function talkKeyFromEvent(event: KeyboardEvent): TalkKey | null {
  if (!event.code || MODIFIER_CODES.has(event.code)) return null;
  const key: TalkKey = { code: event.code, ctrl: event.ctrlKey, alt: event.altKey, shift: event.shiftKey, meta: event.metaKey };
  const modified = key.ctrl || key.alt || key.meta;
  return modified || /^F\d{1,2}$/.test(event.code) ? key : null;
}

/** A physical key's name: Space, D, 7, F5, ↑. */
export function keyName(code: string): string {
  const letter = /^Key([A-Z])$/.exec(code);
  if (letter) return letter[1];
  const digit = /^(?:Digit|Numpad)(\d)$/.exec(code);
  if (digit) return digit[1];
  const named: Record<string, string> = {
    Space: 'Space',
    Backquote: '`',
    Minus: '-',
    Equal: '=',
    BracketLeft: '[',
    BracketRight: ']',
    Backslash: '\\',
    Semicolon: ';',
    Quote: "'",
    Comma: ',',
    Period: '.',
    Slash: '/',
    ArrowUp: '↑',
    ArrowDown: '↓',
    ArrowLeft: '←',
    ArrowRight: '→',
    Enter: 'Enter',
    Tab: 'Tab',
  };
  return named[code] ?? code;
}

/** How a talk key reads: ⌥Space on a Mac, Ctrl+Space elsewhere. */
export function formatTalkKey(key: TalkKey, mac = onMac()): string {
  if (mac) {
    return `${key.ctrl ? '⌃' : ''}${key.alt ? '⌥' : ''}${key.shift ? '⇧' : ''}${key.meta ? '⌘' : ''}${keyName(key.code)}`;
  }
  const parts = [key.ctrl && 'Ctrl', key.alt && 'Alt', key.shift && 'Shift', key.meta && 'Meta', keyName(key.code)];
  return parts.filter(Boolean).join('+');
}

/**
 * Whether a skill's hotkey ("Ctrl+Space", "Ctrl+J+K") would fire on the talk key too: a one-key
 * hotkey with the same modifiers on the same key. Skill hotkeys name the character typed, so a
 * letter, digit or Space is compared; other keys can't be told apart this way and aren't.
 */
export function clashesWithHotkey(key: TalkKey, hotkey: string): boolean {
  const parsed = parseHotkey(hotkey);
  if (parsed.keys.length !== 1) return false;
  const { ctrl, alt, shift, meta } = parsed.modifiers;
  if (ctrl !== key.ctrl || alt !== key.alt || shift !== key.shift || meta !== key.meta) return false;
  return normalizeKey(parsed.keys[0]) === normalizeKey(keyName(key.code));
}

const STORAGE_KEY = 'whatiff.talk-key';

function readStored(): TalkKey | null {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return null;
    const k = JSON.parse(raw) as Partial<TalkKey>;
    if (typeof k.code !== 'string' || !k.code) return null;
    return { code: k.code, ctrl: !!k.ctrl, alt: !!k.alt, shift: !!k.shift, meta: !!k.meta };
  } catch {
    return null;
  }
}

/** This device's talk key: the one chosen in Settings, else the default for its OS. */
@Injectable({ providedIn: 'root' })
export class TalkKeyService {
  readonly mac = onMac();
  private readonly chosen = signal<TalkKey | null>(readStored());
  readonly key = signal<TalkKey>(this.chosen() ?? defaultTalkKey(this.mac));
  /** Whether the key is the OS default rather than one chosen. */
  readonly isDefault = signal(this.chosen() === null);

  label(key = this.key()): string {
    return formatTalkKey(key, this.mac);
  }

  set(key: TalkKey): void {
    this.chosen.set(key);
    this.key.set(key);
    this.isDefault.set(false);
    try {
      localStorage.setItem(STORAGE_KEY, JSON.stringify(key));
    } catch {
      // Storage may be blocked; the key holds until the page reloads.
    }
  }

  reset(): void {
    this.chosen.set(null);
    this.key.set(defaultTalkKey(this.mac));
    this.isDefault.set(true);
    try {
      localStorage.removeItem(STORAGE_KEY);
    } catch {
      // As above.
    }
  }
}
