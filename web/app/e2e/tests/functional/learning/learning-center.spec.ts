import { LESSONS } from '../../../../src/app/features/learning/lessons';
import { authenticateAsNewUser, expect, signInAs, test } from '../../../fixtures';
import { deleteUser } from '../../../fixtures/api';

/** The learning center itself: into the sample space, back out, and progress on the account (ADR 0x068).
 * What starts from "no lesson finished" is @mock-only: elsewhere all tests share one account. */

test(
  'a finished tour counts, and leaves the account as it was',
  { tag: '@mock-only' },
  async ({ page, seed, shell, userWithPersonality }) => {
    const thread = await seed.thread();
    await page.goto(`/chat/${thread.id}`);
    await expect(page.getByText(thread.name).first()).toBeVisible();
    const before = await page.evaluate(() => ({ local: { ...localStorage }, session: { ...sessionStorage } }));

    await shell.prepareSidebar();
    await page.getByTestId('open-learning-center').click();
    await expect(page.getByTestId('learn-progress')).toContainText('0 of');
    await page.getByTestId('learn-start').click();

    // The sample space: Robin's data, none of this account's.
    const card = page.getByTestId('tour-card');
    await expect(card).toBeVisible();
    await expect(page.getByText(thread.name)).toHaveCount(0);
    await card.getByRole('button', { name: 'Hide the tour and look around' }).click();
    await page.getByRole('button', { name: 'Carry on' }).click();
    for (const [i, stop] of LESSONS[0].stops.entries()) {
      await expect(card).toHaveAttribute('data-stop', stop.id);
      await expect(card).toHaveAttribute('data-phase', 'showing');
      await card.getByRole('button', { name: i === LESSONS[0].stops.length - 1 ? 'Finish' : 'Next' }).click();
    }
    await page.getByRole('button', { name: 'Back to the learning center' }).click();

    await expect(page.getByTestId('learn-news')).toContainText('First look');
    await expect(page.getByTestId('learn-progress')).toContainText('1 of');
    // Still signed in, with everything the browser kept as it was before the visit.
    const after = await page.evaluate(() => ({ local: { ...localStorage }, session: { ...sessionStorage } }));
    expect(after.session).toStrictEqual(before.session);
    expect(after.local).toStrictEqual(before.local);
  },
);

test('leaving a tour early goes back to the learning center', { tag: '@mock-only' }, async ({ page, userWithPersonality }) => {
  await page.goto('/learn');
  await page.getByTestId('lesson-jobs').click();
  await page.getByTestId('tour-card').getByRole('button', { name: 'Leave the tour' }).click();
  await expect(page).toHaveURL(/\/learn$/);
  await expect(page.getByTestId('learn-progress')).toContainText('0 of');
});

test('the Back button leaves a tour, whichever stop it is at', async ({ page, userWithPersonality }) => {
  await page.goto('/learn');
  await page.getByTestId('lesson-jobs').click();
  const card = page.getByTestId('tour-card');
  await expect(card).toHaveAttribute('data-phase', 'showing');
  await card.getByRole('button', { name: 'Next' }).click();
  await expect(card).toHaveAttribute('data-stop', LESSONS.find(lesson => lesson.id === 'jobs')!.stops[1].id);
  await page.goBack();
  await expect(page).toHaveURL(/\/learn$/);
  await expect(card).toHaveCount(0);
  await expect(page.getByTestId('learn-progress')).toContainText('0 of');
});

test(
  'a newcomer is offered the tour in a first chat, until they turn it down',
  { tag: '@mock-only' },
  async ({ page, seed, userWithPersonality }) => {
    const thread = await seed.thread();
    await page.goto(`/chat/${thread.id}`);
    const invite = page.getByTestId('tour-invite');
    await invite.getByRole('button', { name: 'Show me around' }).click();
    const card = page.getByTestId('tour-card');
    await expect(card).toHaveAttribute('data-phase', 'showing');
    await card.getByRole('button', { name: 'Leave the tour' }).click();
    await expect(page).toHaveURL(/\/learn$/);

    await page.goto(`/chat/${thread.id}`);
    await invite.getByRole('button', { name: 'Not now' }).click();
    await expect(invite).toHaveCount(0);
    await page.reload();
    await expect(page.getByText(thread.name).first()).toBeVisible();
    await expect(invite).toHaveCount(0);
  },
);

test('chat opens on the thread list when the last thread was deleted elsewhere', async ({ page, userWithPersonality }) => {
  await page.goto('/learn');
  await page.evaluate(() => localStorage.setItem('lastChatId', '00000000-0000-4000-8000-000000000000'));
  await page.goto('/chat');
  // First, or the address is right for the moment before /chat goes to the last thread.
  await expect.poll(() => page.evaluate(() => localStorage.getItem('lastChatId'))).toBeNull();
  await expect(page.locator('app-thread-list-panel aside.panel')).toBeVisible();
  await expect(page).toHaveURL(/\/chat$/);
  await expect(page.getByText(/not found|Failed to load/i)).toHaveCount(0);
});

test('"Tidy your own threads" shows the list, not the thread open last', async ({ page, seed, userWithPersonality }) => {
  const thread = await seed.thread();
  await page.goto(`/chat/${thread.id}`);
  await expect(page.getByText(thread.name).first()).toBeVisible();
  const lesson = LESSONS.find(({ tryIt }) => tryIt?.threadList)!;
  await page.goto('/learn');
  await page.getByTestId(`lesson-${lesson.id}`).click();
  const card = page.getByTestId('tour-card');
  for (const [i, stop] of lesson.stops.entries()) {
    await expect(card).toHaveAttribute('data-stop', stop.id);
    await expect(card).toHaveAttribute('data-phase', 'showing');
    await card.getByRole('button', { name: i === lesson.stops.length - 1 ? 'Finish' : 'Next' }).click();
  }
  await page.getByRole('button', { name: lesson.tryIt!.label }).click();
  await expect(page.locator('app-thread-list-panel aside.panel').getByText(thread.name)).toBeVisible();
  await expect(page).toHaveURL(/\/chat$/);
});

// Deployed builds supply the keys and never ask for one.
test('needs no provider key: nothing covers it after a tour', { tag: '@mock-only' }, async ({ page }) => {
  const { user, accessToken } = await authenticateAsNewUser({ providerKey: false });
  try {
    await signInAs(page, user);
    await page.getByTestId('provider-key-prompt').waitFor();
    await page.getByRole('button', { name: 'See what it does first' }).click();
    const card = page.getByTestId('tour-card');
    await expect(card).toHaveAttribute('data-phase', 'showing');

    await card.getByRole('button', { name: 'Leave the tour' }).click();
    await expect(page).toHaveURL(/\/learn$/);
    await expect(page.getByTestId('learn-progress')).toBeVisible();
    await expect(page.locator('app-provider-key-prompt')).toHaveCount(0);
    await page.getByTestId('lesson-jobs').click();
    await expect(card).toContainText('Let it work while you are away');
  } finally {
    await deleteUser(accessToken);
  }
});
