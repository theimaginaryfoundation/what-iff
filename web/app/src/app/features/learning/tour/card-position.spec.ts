import { Box, cardPosition, phoneEdge, spotlightBox } from './card-position';

const VIEW = { width: 1440, height: 900 };
const CARD = { width: 368, height: 220 };

const overlaps = (a: Box, b: Box): boolean =>
  a.left < b.left + b.width && b.left < a.left + a.width && a.top < b.top + b.height && b.top < a.top + a.height;

describe('cardPosition', () => {
  const spots: Record<string, Box> = {
    'a sidebar button': { top: 300, left: 10, width: 200, height: 40 },
    'the panel on the right': { top: 60, left: 1100, width: 330, height: 700 },
    'a wide bar at the top': { top: 10, left: 300, width: 1100, height: 60 },
    'the message box': { top: 780, left: 320, width: 1100, height: 100 },
  };

  for (const [name, spot] of Object.entries(spots)) {
    it(`sits beside ${name}, on screen and off the target`, () => {
      const at = cardPosition(spot, CARD, VIEW);
      expect(overlaps({ ...at, ...CARD }, spot)).toBe(false);
      expect(at.top).toBeGreaterThanOrEqual(0);
      expect(at.left).toBeGreaterThanOrEqual(0);
      expect(at.top + CARD.height).toBeLessThanOrEqual(VIEW.height);
      expect(at.left + CARD.width).toBeLessThanOrEqual(VIEW.width);
    });
  }

  it('stays on screen over a target that leaves no room beside it', () => {
    const at = cardPosition({ top: 0, left: 0, width: 1440, height: 900 }, CARD, VIEW);
    expect(at).toEqual({ top: 900 - 220 - 16, left: 1440 - 368 - 16 });
  });

  it('sits in the middle without a target', () => {
    expect(cardPosition(null, CARD, VIEW)).toEqual({ top: 340, left: 536 });
  });
});

describe('spotlightBox', () => {
  it('adds a little room and keeps to the screen', () => {
    expect(spotlightBox({ top: 100, left: 100, width: 50, height: 20 }, VIEW)).toEqual({ top: 94, left: 94, width: 62, height: 32 });
    expect(spotlightBox({ top: -500, left: 0, width: 1440, height: 5000 }, VIEW)).toEqual({ top: 2, left: 2, width: 1436, height: 896 });
  });

  it('lights up nothing when the target is off screen, instead of dimming the whole app', () => {
    expect(spotlightBox({ top: -300, left: 100, width: 200, height: 100 }, VIEW)).toBeNull();
    expect(spotlightBox({ top: 900, left: 100, width: 200, height: 100 }, VIEW)).toBeNull();
    expect(spotlightBox({ top: 100, left: -400, width: 200, height: 100 }, VIEW)).toBeNull();
  });
});

describe('phoneEdge', () => {
  const phone = { width: 390, height: 844 };

  it('puts the card at the end of the screen the target is not at', () => {
    expect(phoneEdge({ top: 700, left: 0, width: 390, height: 100 }, phone)).toBe('top');
    expect(phoneEdge({ top: 60, left: 0, width: 390, height: 100 }, phone)).toBe('bottom');
    expect(phoneEdge(null, phone)).toBe('bottom');
  });
});
