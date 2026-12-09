import { mkdirSync } from 'node:fs';
import { dirname, join } from 'node:path';
import type { Locator } from '@playwright/test';

const root = process.env['GUIDE_SHOTS_DIR'] ?? join(__dirname, '..', '..', 'guides', 'images');

/**
 * Saves a guide's screenshot: `guideShot(dialog, 'voice/add-voice')` writes
 * `guides/images/voice/add-voice@2x.png`. Shoot the panel being explained, not the whole window.
 * A part of a panel has no edge of its own, so give it some `margin` in pixels.
 */
export async function guideShot(target: Locator, name: string, { margin = 0 } = {}): Promise<void> {
  const path = join(root, `${name}@2x.png`);
  mkdirSync(dirname(path), { recursive: true });
  await target.scrollIntoViewIfNeeded();
  const box = margin ? await target.boundingBox() : null;
  if (!box) {
    await target.screenshot({ path, animations: 'disabled', caret: 'hide' });
    return;
  }
  const clip = { x: box.x - margin, y: box.y - margin, width: box.width + margin * 2, height: box.height + margin * 2 };
  await target.page().screenshot({ path, clip, animations: 'disabled', caret: 'hide' });
}
