import { type Page } from '@playwright/test';
import { LESSONS } from '../../../../src/app/features/learning/lessons';
import { expect, test } from '../../../fixtures';

/**
 * Walks every tour of the learning center, stop by stop (ADR 0x068).
 *
 * The tours point at the real screens, so this is what notices when a screen changed and a tour no
 * longer finds its way. A failure names the lesson and the stop: fix the anchor in
 * `features/learning/tour/tour-anchors.ts`, or the stop itself if the feature moved.
 *
 * No account and no backend: the sample space answers itself.
 */
async function openLesson(page: Page, lesson: string): Promise<string[]> {
  const calls: string[] = [];
  page.on('request', request => {
    if (new URL(request.url()).pathname.startsWith('/api/')) calls.push(`${request.method()} ${request.url()}`);
  });
  // What the learning center does before it loads the page again.
  await page.goto('/guides');
  await page.evaluate(visit => sessionStorage.setItem('whatiff-sample-space', JSON.stringify(visit)), { lesson, stop: 0, account: null });
  await page.goto('/chat');
  return calls;
}

for (const lesson of LESSONS) {
  test(`the tour "${lesson.title}" finds everything it points at`, async ({ page }) => {
    const calls = await openLesson(page, lesson.id);

    for (const [i, stop] of lesson.stops.entries()) {
      const card = page.locator(`[data-testid="tour-card"][data-stop="${stop.id}"][data-phase="showing"]`);
      await expect(card, `stop "${stop.id}" shows`).toBeVisible();
      await expect(card, `stop "${stop.id}" finds its target`).not.toHaveAttribute('data-missing');
      await expect(page.locator('.tour__light'), `stop "${stop.id}" has its target on screen`).toHaveCount(stop.anchor ? 1 : 0);
      await card.getByRole('button', { name: i === lesson.stops.length - 1 ? 'Finish' : 'Next' }).click();
    }
    await expect(page.getByTestId('tour-finished')).toBeVisible();
    expect(calls, 'the sample space reaches no server').toStrictEqual([]);
  });
}
