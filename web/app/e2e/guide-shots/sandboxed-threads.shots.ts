import { test, expect } from '../fixtures';
import { ConfirmationModal, ThreadFolders } from '../poms';
import { createMemory, patchChatContext } from '../sdk/client';
import { guideShot } from './guide-shot';

// sandbox-tools@2x.png is older than this script and still taken by hand.
test('sandboxed threads', async ({ authenticatedPage: page, apiClient, chatPage, seed }) => {
  const persona = await seed.personality('Juniper');
  const thread = await seed.thread('Book club', { personalityId: persona.id, contextScope: 'sandbox' });
  for (const content of [
    'Sam is hosting book club on Thursday; the group is picking up at chapter 12.',
    'Priya is bringing tea to Thursday’s book club.',
  ]) {
    await createMemory(apiClient, { content, level: 'thread', chat_id: thread.id, type: 'Context', starred: false });
  }

  await page.setViewportSize({ width: 1280, height: 640 });
  await page.goto(`/chat/${thread.id}`);
  await chatPage.openContextPanel();
  await chatPage.selectContextTab('Memories');
  await expect(chatPage.contextPanel).toContainText('Priya is bringing tea');
  await page.mouse.move(0, 0); // off the tab, whose tooltip covers the panel
  await expect(page.getByRole('tooltip')).toBeHidden();
  await guideShot(chatPage.contextPanel, 'sandboxed-threads/sandbox-card');

  await chatPage.contextPanel.getByRole('button', { name: 'Remove from sandbox' }).click();
  const confirmation = new ConfirmationModal(page);
  await guideShot(confirmation.dialog, 'sandboxed-threads/turn-off-confirm');
  await confirmation.cancel();

  // Starting the first thread of a shared sandbox.
  const folders = new ThreadFolders(page);
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.getByRole('button', { name: 'New thread', exact: true }).click();
  await folders.newThreadDialog.getByTestId('new-thread-title').fill('Session 1');
  await folders.newThreadDialog.getByRole('option', { name: 'Juniper' }).click();
  await folders.folderSelect.selectOption('new:sandbox');
  await folders.newThreadDialog.getByTestId('new-thread-folder-name').fill('Thornwood campaign');
  await expect(folders.sandboxCheckbox).toBeChecked();
  await guideShot(folders.newThreadDialog, 'sandboxed-threads/shared-start');
  await folders.newThreadDialog.getByRole('button', { name: 'Cancel' }).click();

  // The notes its threads share.
  const sandbox = await seed.folder('Thornwood campaign', 'sandbox');
  const session = await seed.thread('Session 2', { personalityId: persona.id, groupId: sandbox.id });
  const notes = [
    'Party: Mira (ranger), Oswin (bard), Tolliver (rogue, owes Mira 12 gold).',
    'The mill door is locked; the key is with the ferryman.',
    'Next: Oswin wants to ask about the bell under the lake.',
  ];
  await patchChatContext(apiClient, session.id, notes.join('\n'));
  await page.setViewportSize({ width: 1280, height: 640 });
  await page.goto(`/chat/${session.id}`);
  await chatPage.openContextPanel();
  await chatPage.selectContextTab('Scratchpad');
  await expect(chatPage.scratchpadInput).toHaveValue(/ferryman/);
  await page.mouse.move(0, 0);
  await expect(page.getByRole('tooltip')).toBeHidden();
  await guideShot(chatPage.contextPanel, 'sandboxed-threads/shared-notes');
});
