import {
  ClickCounter,
  compositionChange,
  fitPicture,
  keyMessage,
  modifierBits,
  placeList,
  pressKey,
  toPagePoint,
  wheelPixels,
} from './browser-input';

function key(k: string, more: Partial<KeyboardEvent> = {}) {
  return { key: k, code: '', keyCode: 65, isComposing: false, altKey: false, ctrlKey: false, metaKey: false, shiftKey: false, ...more };
}

describe('browser input', () => {
  it('maps a point in the pane to the page, scaled and centred', () => {
    const fit = fitPicture({ width: 500, height: 300 }, { width: 800, height: 600 });
    expect(fit).toEqual({ left: 50, top: 0, width: 400, height: 300, scale: 0.5 });
    expect(toPagePoint(fit, 150, 100)).toEqual({ x: 200, y: 200 });
    expect(toPagePoint(fit, 20, 100)).toBeNull();
    // A drag that leaves the picture stays at its edge.
    expect(toPagePoint(fit, 20, 900, { clamp: true })).toEqual({ x: 0, y: 598 });
  });

  it('never enlarges the page, and has no points before the first picture', () => {
    expect(fitPicture({ width: 2000, height: 1500 }, { width: 1600, height: 1400 })).toMatchObject({ left: 200, scale: 1 });
    expect(toPagePoint(fitPicture({ width: 500, height: 300 }, { width: 0, height: 0 }), 10, 10)).toBeNull();
  });

  it('puts a drop-down under its control, or above it near the bottom', () => {
    const box = { width: 600, height: 400 };
    const fit = fitPicture(box, { width: 600, height: 400 });
    expect(placeList([20, 30, 200, 24], fit, box)).toEqual({ left: 20, width: 200, top: 54, maxHeight: 260 });
    expect(placeList([500, 350, 90, 24], fit, box)).toEqual({ left: 460, width: 140, bottom: 50, maxHeight: 260 });
  });

  it('sends characters with their text, and named keys without', () => {
    expect(keyMessage(key('A', { shiftKey: true, code: 'KeyA' }), false)).toEqual({
      type: 'key',
      event: 'down',
      key: 'A',
      code: 'KeyA',
      key_code: 65,
      text: 'A',
      modifiers: 8,
    });
    expect(keyMessage(key('Tab', { keyCode: 9 }), false)).not.toHaveProperty('text');
    expect(keyMessage(key('Enter', { keyCode: 13 }), false)).toMatchObject({ text: '\r' });
  });

  it('sends editing shortcuts to the page and leaves the rest to the person’s browser', () => {
    expect(keyMessage(key('a', { ctrlKey: true }), false)).toMatchObject({ key: 'a', modifiers: 2 });
    expect(keyMessage(key('a', { ctrlKey: true }), false)).not.toHaveProperty('text');
    expect(keyMessage(key('c', { ctrlKey: true }), false)).toBe('copy');
    for (const k of ['v', 't', 'w', 'r', 'l', '+']) expect(keyMessage(key(k, { ctrlKey: true }), false)).toBeNull();
    for (const k of ['F5', 'F12', 'Meta', 'Unidentified']) expect(keyMessage(key(k), false)).toBeNull();
    expect(keyMessage(key('a', { keyCode: 229 }), false)).toBeNull();
  });

  it('turns a Mac’s Command into Control, and Option and AltGr characters into text', () => {
    expect(modifierBits(key('z', { metaKey: true, shiftKey: true }), true)).toBe(10);
    expect(keyMessage(key('z', { metaKey: true }), true)).toMatchObject({ key: 'z', modifiers: 2 });
    expect(keyMessage(key('@', { altKey: true }), true)).toMatchObject({ text: '@', modifiers: 0 });
    const altGr = { ...key('€', { altKey: true, ctrlKey: true }), getModifierState: (k: string) => k === 'AltGraph' };
    expect(keyMessage(altGr, false)).toMatchObject({ text: '€', modifiers: 0 });
  });

  it('follows a phone keyboard’s composition with deletes and additions', () => {
    expect(compositionChange('', 'he')).toEqual({ remove: 0, add: 'he' });
    expect(compositionChange('helo', 'hello')).toEqual({ remove: 1, add: 'lo' });
    expect(compositionChange('hi 👋', 'hi ')).toEqual({ remove: 1, add: '' });
    expect(pressKey('Backspace').map(m => m.event)).toEqual(['down', 'up']);
  });

  it('counts quick presses in one place as double and triple clicks', () => {
    const clicks = new ClickCounter();
    expect([clicks.press(10, 10, 0), clicks.press(11, 10, 200), clicks.press(11, 11, 400), clicks.press(11, 11, 500)]).toEqual([
      1, 2, 3, 1,
    ]);
    expect(clicks.press(60, 10, 600)).toBe(1);
    expect(clicks.press(60, 10, 2000)).toBe(1);
  });

  it('reads wheel turns in pixels, lines and pages', () => {
    expect(wheelPixels({ deltaX: 1, deltaY: 2, deltaMode: 0 }, 600)).toEqual({ dx: 1, dy: 2 });
    expect(wheelPixels({ deltaX: 0, deltaY: 3, deltaMode: 1 }, 600)).toEqual({ dx: 0, dy: 120 });
    expect(wheelPixels({ deltaX: 0, deltaY: 1, deltaMode: 2 }, 600)).toEqual({ dx: 0, dy: 600 });
  });
});
