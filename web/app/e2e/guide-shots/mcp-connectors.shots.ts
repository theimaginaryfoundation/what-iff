import { test, expect } from '../fixtures';
import { guideShot } from './guide-shot';

// Connectors need a real server to check, so the answers about them are stood in for here: three
// of them, one attached to the thread. The guide's other images were taken by hand.

const connector = (id: string, name: string, description: string) => ({
  id,
  name,
  description,
  url: `https://${id}.example.com/mcp`,
  enabled: true,
  created_at: '2026-12-01T18:00:00Z',
  updated_at: '2026-12-01T18:00:00Z',
});
const tracker = connector('tracker', 'Tracker', 'Issues and projects');
const others = [connector('grafana', 'Grafana', 'Dashboards and alerts'), connector('wiki', 'Team wiki', 'Pages and notes')];

test('mcp-connectors', async ({ authenticatedPage: page, seed }) => {
  await seed.personality('Vix');
  const thread = await seed.thread();
  await page.route(/\/api\/chat\/[^/]+\/available-mcp-servers(\?.*)?$/, route =>
    route.fulfill({ json: { results: others, page: 1, page_size: 50, total_count: others.length } }),
  );
  await page.route(/\/api\/chat\/[^/]+\/mcp-servers$/, route => route.fulfill({ json: [tracker] }));

  await page.goto(`/chat/${thread.id}`);
  await page.getByRole('button', { name: 'Open tools' }).click();
  const panel = page.locator('app-context-tools-tab');
  await panel.locator('summary', { hasText: 'Connectors' }).click();
  await expect(panel.getByRole('button', { name: 'Detach' })).toBeVisible();
  await expect(panel.getByRole('button', { name: 'Attach' })).toHaveCount(2);
  await guideShot(panel, 'mcp-connectors/thread-tools-panel', { margin: 12 });
});
