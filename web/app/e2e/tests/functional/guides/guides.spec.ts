import type { Page } from '@playwright/test';
import { test, expect } from '../../../fixtures';

/** Small screens keep the guide menu behind a button, and close it again when a guide opens. */
async function openMenuIfClosed(page: Page): Promise<void> {
  const button = page.getByRole('button', { name: 'All guides', expanded: false });
  if (await button.isVisible()) await button.click();
}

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

  test('every guide in the menu opens', async ({ page }) => {
    await page.goto('/guides');
    // Only there once the list has loaded, which also closes the menu: opening it sooner would be undone.
    await expect(page.getByRole('heading', { level: 1, name: 'Guides', exact: true })).toBeVisible();
    // Hidden included, so a guide's link can still be checked once the menu has closed over it.
    const menu = page.getByRole('navigation', { name: 'Guides', exact: true, includeHidden: true });
    const links = menu.getByRole('link', { includeHidden: true });
    await expect(links).not.toHaveCount(0);
    // Clicks, not page.goto: reloading the app for every guide runs out of time in CI.
    for (const link of await links.all()) {
      await openMenuIfClosed(page);
      await link.click();
      await expect(link).toHaveAttribute('aria-current', 'page');
      await expect(page.getByRole('article').getByRole('heading', { level: 2 }).first()).toBeVisible();
    }
  });
});
