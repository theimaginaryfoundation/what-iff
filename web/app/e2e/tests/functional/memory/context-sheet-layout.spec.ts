import { test, expect, seedName, type Locator } from '../../../fixtures';

/**
 * Regression coverage for the chat context panel's Memories tab when it opens as a bottom sheet
 * (below 1024px). The sheet is a fixed 85dvh, and on a short tablet or a phone the Sandbox card,
 * scope tabs and actions once took all of it, so the memory list rendered with no height at all
 * and Add memory slid off the bottom (what-iff#542).
 */

const VIEWPORTS = [
  { label: 'zoomed tablet', width: 796, height: 556 },
  { label: 'phone', width: 390, height: 844 },
] as const;

async function box(locator: Locator, label: string) {
  const b = await locator.boundingBox();
  expect(b, `${label} should have a rendered bounding box`).not.toBeNull();
  return b!;
}

for (const viewport of VIEWPORTS) {
  test(`the Memories sheet shows its list and keeps Add memory reachable (${viewport.label})`, async ({
    chatPage,
    page,
    seed,
    userWithPersonality,
  }) => {
    await page.setViewportSize({ width: viewport.width, height: viewport.height });
    const thread = await seed.thread();
    const memories = await seed.memories(3, {
      content: seedName('sheet-memory'),
      level: 'thread',
      chat_id: thread.id,
    });

    await chatPage.navigateTo(thread.id as string);
    await chatPage.openContextPanel();
    await chatPage.selectContextTab('Memories');

    // The tab lists newest first, so the item at the top of the list is the last one seeded.
    // Look it up by its own text rather than by position.
    const newest = memories[memories.length - 1].content as string;
    const firstItem = chatPage.contextPanel.locator('.memory-item').filter({ hasText: newest });
    await expect(firstItem).toBeVisible();

    const panel = await box(chatPage.contextPanel, 'Context panel');
    const item = await box(firstItem, 'Newest memory item');
    expect(item.height, 'The newest memory item should have a real height').toBeGreaterThan(0);
    expect(item.y, 'The newest memory item should start inside the sheet').toBeGreaterThanOrEqual(panel.y - 1);
    expect(item.y, 'The newest memory item should start inside the sheet').toBeLessThan(panel.y + panel.height);

    const addMemory = chatPage.contextPanel.getByRole('button', { name: 'Add memory' });
    await expect(addMemory).toBeInViewport();
  });
}
