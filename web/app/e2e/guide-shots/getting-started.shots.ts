import { test, expect } from '../fixtures';
import { ThreadFolders } from '../poms';
import { guideShot } from './guide-shot';

// Only the thread and folder screens; getting-started-1.png to -10.png are older than this script.
test('getting started', async ({ authenticatedPage: page, seed, threadListPanel }) => {
  const persona = await seed.personality('Juniper');
  const personalityId = persona.id;
  const garden = await seed.folder('Garden');
  const trip = await seed.folder('Lisbon trip');
  await seed.thread('Packing list', { personalityId, groupId: trip.id });
  await seed.thread('Birthday ideas for Sam', { personalityId, tags: ['family'] });
  await seed.thread('Where to stay', { personalityId, groupId: trip.id, tags: ['booking'] });
  await seed.thread('Tomatoes and blight', { personalityId, groupId: garden.id });
  await seed.thread('What to plant in March', { personalityId, groupId: garden.id, isFavorite: true });

  await page.setViewportSize({ width: 1440, height: 600 }); // room for every column, and no more rows than there are
  await threadListPanel.navigateTo();
  const folders = new ThreadFolders(page);
  await expect(folders.chip('Garden')).toBeVisible();
  await expect(threadListPanel.row('What to plant in March')).toBeVisible();
  await guideShot(page.locator('app-thread-list-panel aside.panel'), 'getting-started/thread-manager');

  const section = page.locator('app-sidebar-folders');
  await section.getByRole('button', { name: /^Garden/ }).click();
  await expect(section.getByText('Tomatoes and blight')).toBeVisible();
  await guideShot(section, 'getting-started/sidebar-folders', { margin: 8 });
});
