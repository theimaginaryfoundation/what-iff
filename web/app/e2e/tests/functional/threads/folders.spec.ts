import { test, expect } from '../../../fixtures';
import { seedName } from '../../../fixtures/unique';
import { MUTATION_ACK_TIMEOUT } from '../../../timeouts';

/**
 * Folders and shared sandboxes from the screens a person uses. The rules behind them (who may be in
 * which, what is shared, what deleting keeps) are in api-tests/chat-groups.spec.ts.
 */

test('makes a folder, moves threads into it and deletes it without losing them', async ({
  seed,
  threadFolders,
  threadListPanel,
  userWithPersonality,
}) => {
  const [first, second, other] = await seed.threads(3);
  const folder = seedName('folder');
  await threadListPanel.navigateTo();
  seed.adoptFolder(await threadFolders.create(folder));
  await expect(threadListPanel.emptyMessage).toHaveText(`No threads in “${folder}” yet.`);
  await threadFolders.showAll();

  await threadListPanel.toggleSelect(first.name);
  await threadListPanel.toggleSelect(second.name);
  await threadListPanel.runBulkAction('Move to folder…');
  await threadFolders.moveTo(folder);

  await threadFolders.choose(folder);
  await expect(threadFolders.chip(folder)).toHaveAccessibleName(/2 threads/);
  await expect(threadListPanel.row(first.name)).toBeVisible();
  await expect(threadListPanel.row(second.name)).toBeVisible();
  await expect(threadListPanel.row(other.name)).toBeHidden();

  await threadFolders.deleteChosen();
  await expect(threadListPanel.row(first.name)).toBeVisible();
  await expect(threadListPanel.row(other.name)).toBeVisible();
});

test('threads started in a shared sandbox keep one set of notes', async ({
  chatPage,
  page,
  seed,
  threadFolders,
  threadListPanel,
  userWithPersonality,
}) => {
  const { personality } = userWithPersonality;
  const sandbox = await seed.folder(seedName('sandbox'), 'sandbox');
  const second = await seed.thread(seedName('second'), { personalityId: personality.id, groupId: sandbox.id });
  await threadListPanel.navigateTo();

  await threadFolders.choose(sandbox.name);
  await threadFolders.bar.getByRole('button', { name: 'New thread here' }).click();
  await expect(threadFolders.folderSelect).toHaveValue(sandbox.id);
  await expect(threadFolders.sandboxCheckbox).toBeChecked();
  await expect(threadFolders.sandboxCheckbox).toBeDisabled();
  seed.adoptThread(await threadFolders.startThread(seedName('first'), personality.name));

  await chatPage.openContextPanel();
  await chatPage.selectContextTab('Scratchpad');
  const saved = page.waitForResponse(r => r.request().method() === 'PATCH' && r.url().endsWith('/context'), {
    timeout: MUTATION_ACK_TIMEOUT,
  });
  await chatPage.fillScratchpad('The door is locked.');
  expect((await saved).ok()).toBe(true);

  await page.goto(`/chat/${second.id}`);
  await chatPage.openContextPanel();
  await chatPage.selectContextTab('Scratchpad');
  await expect(chatPage.scratchpadInput).toHaveValue('The door is locked.');
  await expect(page.getByTestId('scratchpad-shared-sandbox')).toContainText(sandbox.name);
});

test('drags a thread from the sidebar onto a folder', async ({
  isMobile,
  page,
  seed,
  threadFolders,
  threadListPanel,
  userWithPersonality,
}) => {
  /* eslint-disable-next-line playwright/no-skipped-test -- a conditional, per-project skip; the rule can't tell it from a blanket skip. */
  test.skip(isMobile, 'Dragging is for a mouse; a touch screen has the menu.');
  const thread = await seed.thread(seedName('dragged'), { personalityId: userWithPersonality.personality.id });
  const folder = await seed.folder(seedName('folder'));
  // Opened, so the sidebar lists it under Recent Threads.
  await page.goto(`/chat/${thread.id}`);
  await threadFolders.sidebarFolder(folder.name).waitFor();
  const row = page.locator('.app-sidebar__recent').getByRole('button', { name: thread.name, exact: true });
  const moved = page.waitForResponse(r => r.request().method() === 'PATCH' && r.url().endsWith(`/chat/${thread.id}`), {
    timeout: MUTATION_ACK_TIMEOUT,
  });
  await row.dragTo(threadFolders.sidebarFolder(folder.name));
  expect((await moved).ok()).toBe(true);
  await threadListPanel.navigateTo();
  await expect(threadFolders.chip(folder.name)).toHaveAccessibleName(/1 thread/);
});

test('hides a folder from the sidebar and brings it back', async ({
  page,
  seed,
  shell,
  threadFolders,
  threadListPanel,
  userWithPersonality,
}) => {
  const folder = await seed.folder(seedName('folder'));
  await threadListPanel.navigateTo();
  await shell.prepareSidebar();
  await threadFolders.chooseFromMenu(folder.name, 'Hide from sidebar');
  await expect(threadFolders.sidebarFolder(folder.name)).toBeHidden();

  await page.reload();
  await shell.prepareSidebar();
  await threadFolders.sidebar.getByTestId('sidebar-hidden-folders').click();
  await threadFolders.chooseFromMenu(folder.name, 'Show in sidebar');
  await expect(threadFolders.sidebarFolder(folder.name)).toBeVisible();
  await expect(threadFolders.sidebar.getByTestId('sidebar-hidden-folders')).toBeHidden();
});
