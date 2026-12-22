import type { Locator, Page } from '@playwright/test';
import { test, expect } from '../../../fixtures';

// CSS pixels, not hardware pixels. Override the viewport in the spec so the
// ordinary chromium-desktop PR shard also exercises narrow, touch-enabled UI.
// Full runs additionally exercise the same cases in Chromium and WebKit mobile.
const viewports = [
  { name: 'compact-320', width: 320, height: 568 },
  { name: 'compact-360', width: 360, height: 640 },
  { name: 'small-375', width: 375, height: 667 },
  { name: 'modern-390', width: 390, height: 844 },
  { name: 'large-430', width: 430, height: 932 },
  { name: 'landscape-568', width: 568, height: 320 },
] as const;

// Sub-pixel layout (fractional widths, zoomed text) can round a fitting page
// up by one CSS pixel; anything more is a real horizontal scroll.
const overflowTolerancePx = 1;

async function expectNoPageOverflow(page: Page): Promise<void> {
  // Local scrolling in a table, code block or editor is allowed. Only the
  // document itself must fit the layout viewport.
  await expect
    .poll(() =>
      page.evaluate(() =>
        Math.max(
          document.documentElement.scrollWidth - document.documentElement.clientWidth,
          document.body.scrollWidth - document.documentElement.clientWidth,
        ),
      ),
    )
    .toBeLessThanOrEqual(overflowTolerancePx);
}

async function expectReachable(control: Locator): Promise<void> {
  await expect(control).toBeVisible();
  await expect(control).toBeEnabled();
  // Check before tap: Playwright can otherwise scroll an off-screen button
  // into view, masking a trapped overlay. Tap itself checks hit interception.
  await expect(control).toBeInViewport({ ratio: 1 });
}

for (const { name, width, height } of viewports) {
  test.describe(`compact mobile ${name} (${width}x${height}) @mock-only`, () => {
    test.use({ viewport: { width, height }, isMobile: true, hasTouch: true });

    test('navigation opens, reaches another page and releases the drawer', async ({ page, shell, userWithPersonality }) => {
      await shell.navigateTo('chat');
      const menu = page.getByRole('button', { name: 'Open navigation menu', exact: true });
      await expectReachable(menu);
      await menu.tap();
      const gallery = shell.navTab('gallery');
      await expect(gallery).toBeVisible();
      await gallery.tap();
      await expect(userWithPersonality.page).toHaveURL(/\/gallery(\/|\?|$)/);
      await expectReachable(menu);
      await expect(page.locator('.app-layout__sidebar-backdrop')).toBeHidden();
      await expectNoPageOverflow(page);
    });

    test('full-screen command palette has a touch exit even with a short viewport', async ({
      page, shell, commandPalette, userWithPersonality,
    }) => {
      await shell.navigateTo('chat');
      await expect(userWithPersonality.page.getByRole('button', { name: 'Open navigation menu' })).toBeVisible();
      await commandPalette.open();
      await expect(commandPalette.dialog).toBeVisible();
      await expect(commandPalette.input).toBeInViewport({ ratio: 1 });

      const close = commandPalette.dialog.getByRole('button', { name: 'Close command palette' });
      await expectReachable(close);
      // Simulate reduced content height while the search input is focused.
      // This is not a real OS soft keyboard; native device verification is separate.
      await commandPalette.search('a long search query '.repeat(8));
      await page.setViewportSize({ width, height: Math.max(200, Math.floor(height * 0.55)) });
      await expectReachable(close);
      await close.tap();
      await expect(commandPalette.dialog).toBeHidden();

      await page.setViewportSize({ width, height });
      await commandPalette.open();
      await expectReachable(close);
      await close.tap();
      await expect(commandPalette.dialog).toBeHidden();
      await expectNoPageOverflow(page);
    });

    test('profile dialog remains dismissible after scrolling to form actions', async ({
      page, shell, profileSettingsModal, userWithPersonality,
    }) => {
      await shell.navigateTo('chat');
      await expect(userWithPersonality.page.getByRole('button', { name: 'Open navigation menu' })).toBeVisible();
      await profileSettingsModal.open();
      await expect(profileSettingsModal.heading).toBeVisible();
      const dialog = page.getByRole('dialog').filter({ has: profileSettingsModal.heading });
      const close = dialog.getByRole('button', { name: 'Close', exact: true });
      await expectReachable(close);
      const save = dialog.getByRole('button', { name: 'Save Changes' });
      await save.scrollIntoViewIfNeeded();
      // Not ratio 1: in landscape the scrolled-to button can sit a fraction of a
      // pixel past the dialog's edge after rounding (CI measured 0.986).
      await expect(save).toBeInViewport({ ratio: 0.95 });
      // Scrolling the form should not push the exit control out of reach.
      await expectReachable(close);
      await close.tap();
      await expect(dialog).toBeHidden();
      await expectNoPageOverflow(page);
    });

    test('long chat title, context sheet and composer survive shrinking and rotation', async ({
      page, chatPage, seed, userWithPersonality,
    }) => {
      const thread = await seed.thread('Mobile layout ' + 'VeryLongThreadTitle'.repeat(4), {
        personalityId: userWithPersonality.personality.id,
      });
      await chatPage.navigateTo(thread.id as string);
      await expectReachable(chatPage.closeThreadButton);
      await expectReachable(chatPage.contextPanelToggle);
      await expect(chatPage.composerInput).toBeInViewport({ ratio: 1 });
      await expectNoPageOverflow(page);

      await chatPage.contextPanelToggle.tap();
      await expect(chatPage.contextPanel).toBeVisible();
      // The mobile sheet has no header of its own (app-layout's ui-sheet sets
      // showHeader false), so the panel's own close button is the touch exit.
      const sheetClose = page.getByRole('button', { name: 'Close context panel' });
      await expectReachable(sheetClose);
      await sheetClose.tap();
      await expect(chatPage.contextPanel).toBeHidden();

      await chatPage.composerInput.fill('First line\nSecond line\nThird line');
      await page.setViewportSize({ width, height: Math.max(200, Math.floor(height * 0.55)) });
      await expect(chatPage.composerInput).toBeInViewport({ ratio: 1 });
      await expectReachable(page.getByRole('button', { name: 'Send message' }));
      await expectNoPageOverflow(page);

      await page.setViewportSize({ width: height, height: width });
      await expectReachable(chatPage.closeThreadButton);
      await expect(chatPage.composerInput).toHaveValue('First line\nSecond line\nThird line');
      await page.setViewportSize({ width, height });
      await expectReachable(chatPage.closeThreadButton);
      await chatPage.closeThreadButton.tap();
      await expect(page.getByRole('heading', { name: 'Thread Manager' })).toBeVisible();
    });
  });
}
