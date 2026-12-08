import { test, expect } from '../../../fixtures';

test.describe('user guides', () => {
  test('a help hint opens its guide in a new tab, with no sign-in', async ({ userWithPersonality }) => {
    const { page } = userWithPersonality;
    await page.goto('/memories');
    await page.getByRole('button', { name: 'What is memory?' }).click();
    const opened = page.context().waitForEvent('page');
    await page.getByRole('link', { name: /Read the guide/ }).click();
    const guide = await opened;

    // The new tab has no session (tokens are in sessionStorage), so this fails if guides ever need one.
    await expect(guide).toHaveURL(/\/guides\/memory-and-context$/);
    await expect(guide.getByRole('heading', { level: 1 })).toContainText('Memory & Context');
    await expect(page).toHaveURL(/\/memories/);
  });

  test('a link to a heading lands on it, below the header', async ({ page }) => {
    await page.goto('/guides/mcp-connectors#oauth');
    const heading = page.getByRole('heading', { name: 'Sign In with OAuth' });
    await expect(heading).toBeInViewport();
    await expect(page.getByRole('link', { name: 'WhatIff Guides' })).toBeInViewport();
  });

  test('every guide in the list opens', async ({ page }) => {
    await page.goto('/guides');
    const links = page.getByRole('main').getByRole('link');
    await expect(links.first()).toBeVisible();
    const hrefs = await links.evaluateAll(all => all.map(a => a.getAttribute('href') ?? ''));
    for (const href of hrefs) {
      await page.goto(href);
      await expect(page.getByRole('article').getByRole('heading', { level: 2 }).first()).toBeVisible();
    }
  });
});
