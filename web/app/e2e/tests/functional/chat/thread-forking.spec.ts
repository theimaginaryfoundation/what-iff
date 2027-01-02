import { test, expect } from '../../../fixtures';
import { LLM_REPLY_TIMEOUT, UI_REACTION_TIMEOUT } from '../../../timeouts';

/** Forking a thread from a reply, and re-running the latest reply, against the real API (ADR 0x063). */

test('forks a thread from a reply, with links between the original and the fork', async ({ chatPage, page, seed, userWithPersonality }) => {
  const thread = await seed.thread(undefined, { personalityId: userWithPersonality.personality.id });
  await chatPage.navigateTo(thread.id as string);
  await chatPage.sendMessage('Plan a day in Kyoto.');
  await expect(chatPage.assistantBubbles).toHaveCount(1, { timeout: LLM_REPLY_TIMEOUT });
  await expect(chatPage.stopButton).toBeHidden({ timeout: LLM_REPLY_TIMEOUT });
  await chatPage.sendMessage('Now a day in Osaka.');
  await expect(chatPage.assistantBubbles).toHaveCount(2, { timeout: LLM_REPLY_TIMEOUT });
  await expect(chatPage.stopButton).toBeHidden({ timeout: LLM_REPLY_TIMEOUT });
  const originalName = await chatPage.headingText.innerText();

  await chatPage.forkFrom(chatPage.assistantBubbles.first());

  await expect(chatPage.headingText).toHaveText(`[fork]: ${originalName}`, { timeout: UI_REACTION_TIMEOUT });
  await expect(chatPage.messageText('Plan a day in Kyoto.')).toBeVisible();
  await expect(chatPage.messageText('Now a day in Osaka.')).toHaveCount(0);
  await expect(page.getByRole('separator', { name: 'Forked here' })).toBeVisible();

  await chatPage.forkedFrom.getByRole('link', { name: originalName }).click();
  await expect(page).toHaveURL(new RegExp(`/chat/${thread.id}$`));
  await expect(chatPage.messageText('Now a day in Osaka.')).toBeVisible({ timeout: UI_REACTION_TIMEOUT });

  await chatPage.forksMadeHere.getByRole('link', { name: `[fork]: ${originalName}` }).click();
  await expect(chatPage.headingText).toHaveText(`[fork]: ${originalName}`, { timeout: UI_REACTION_TIMEOUT });
});

test('re-runs the latest reply in place', async ({ chatPage, page, seed, userWithPersonality }) => {
  const thread = await seed.thread(undefined, { personalityId: userWithPersonality.personality.id });
  await chatPage.navigateTo(thread.id as string);
  await chatPage.sendMessage('Suggest a name for my boat.');
  await expect(chatPage.assistantBubbles).toHaveCount(1, { timeout: LLM_REPLY_TIMEOUT });
  await expect(chatPage.stopButton).toBeHidden({ timeout: LLM_REPLY_TIMEOUT });
  const [replaced] = await chatPage.assistantMessageIds();

  await chatPage.rerunLastReply();

  // The mock model echoes, so the new reply reads the same: its id is what tells them apart.
  await expect.poll(() => chatPage.assistantMessageIds(), { timeout: LLM_REPLY_TIMEOUT }).toStrictEqual([expect.not.stringMatching(replaced)]);
  await expect(chatPage.stopButton).toBeHidden({ timeout: LLM_REPLY_TIMEOUT });
  const [current] = await chatPage.assistantMessageIds();

  await page.reload();
  await expect.poll(() => chatPage.assistantMessageIds(), { timeout: UI_REACTION_TIMEOUT }).toStrictEqual([current]);
});
