import { describe, expect, it } from 'vitest';

import { clashesWithHotkey, defaultTalkKey, formatTalkKey, talkKeyDown, talkKeyFromEvent, talkKeyUp } from './talk-key';

const press = (init: KeyboardEventInit) => new KeyboardEvent('keydown', init);

describe('the talk key', () => {
  it('defaults to ⌥Space on a Mac and Ctrl+Space elsewhere, named as each OS names keys', () => {
    expect(formatTalkKey(defaultTalkKey(true), true)).toBe('⌥Space');
    expect(formatTalkKey(defaultTalkKey(false), false)).toBe('Ctrl+Space');
    expect(formatTalkKey({ code: 'KeyD', ctrl: true, alt: false, shift: true, meta: false }, false)).toBe('Ctrl+Shift+D');
  });

  it('matches the physical key, as ⌥ changes the character a Mac types', () => {
    const mac = defaultTalkKey(true);
    expect(talkKeyDown(press({ code: 'Space', key: ' ', altKey: true }), mac)).toBe(true);
    expect(talkKeyDown(press({ code: 'Space', key: ' ', altKey: true, shiftKey: true }), mac)).toBe(false);
    expect(talkKeyDown(press({ code: 'Space', key: ' ' }), mac)).toBe(false);
    // Let go by its key or by its modifier, whichever comes up first.
    expect(talkKeyUp(new KeyboardEvent('keyup', { code: 'Space' }), mac)).toBe(true);
    expect(talkKeyUp(new KeyboardEvent('keyup', { code: 'AltLeft', key: 'Alt' }), mac)).toBe(true);
    expect(talkKeyUp(new KeyboardEvent('keyup', { code: 'ShiftLeft', key: 'Shift' }), mac)).toBe(false);
  });

  it('takes a key with a modifier, or a function key, but not one that would type or a modifier alone', () => {
    expect(talkKeyFromEvent(press({ code: 'KeyD', ctrlKey: true }))).toEqual({
      code: 'KeyD',
      ctrl: true,
      alt: false,
      shift: false,
      meta: false,
    });
    expect(talkKeyFromEvent(press({ code: 'F8' }))).toMatchObject({ code: 'F8' });
    expect(talkKeyFromEvent(press({ code: 'KeyD' }))).toBeNull();
    expect(talkKeyFromEvent(press({ code: 'KeyD', shiftKey: true }))).toBeNull();
    expect(talkKeyFromEvent(press({ code: 'ControlLeft', ctrlKey: true }))).toBeNull();
  });

  it('clashes with a skill hotkey on the same key and modifiers, not a sequence or another key', () => {
    const key = defaultTalkKey(false);
    expect(clashesWithHotkey(key, 'Ctrl+Space')).toBe(true);
    expect(clashesWithHotkey(key, 'Ctrl+Shift+Space')).toBe(false);
    expect(clashesWithHotkey(key, 'Ctrl+K')).toBe(false);
    expect(clashesWithHotkey({ ...key, code: 'KeyJ' }, 'Ctrl+J')).toBe(true);
    expect(clashesWithHotkey({ ...key, code: 'KeyJ' }, 'Ctrl+J+K')).toBe(false);
  });
});
