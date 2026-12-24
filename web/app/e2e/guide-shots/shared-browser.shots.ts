import type { Page, WebSocketRoute } from '@playwright/test';
import { test, expect } from '../fixtures';
import { guideShot } from './guide-shot';

// The mock backend has no browser to share and the pictures must not depend on somebody's website,
// so the browser's API and live view are stood in for here, showing a restaurant that doesn't exist.

const ADDRESS = 'https://harbourtable.example/book';
const booking = (width: number) => `<!doctype html><meta charset="utf-8"><style>
  body{margin:0;font:16px/1.5 Georgia,serif;color:#1f2a2e;background:#faf7f1;width:${width}px}
  header{background:#1f4a4f;color:#fff;padding:22px 32px;font-size:24px}
  main{padding:24px 32px;max-width:460px} h1{font-size:26px;margin:0 0 4px}
  label{display:block;margin:16px 0 4px;font:600 14px sans-serif}
  .f{border:1px solid #b9b3a4;background:#fff;border-radius:6px;padding:9px 12px;font:15px sans-serif}
  .t{display:flex;gap:8px;flex-wrap:wrap}.t span{border:1px solid #1f4a4f;border-radius:6px;padding:7px 14px;font:15px sans-serif}
  .t .on{background:#1f4a4f;color:#fff} b.go{display:inline-block;margin-top:24px;background:#c4552d;color:#fff;border-radius:6px;padding:11px 22px;font:600 15px sans-serif}
</style><header>Harbour Table</header><main><h1>Book a table</h1>We hold tables for fifteen minutes.
<label>Party</label><div class="f">4 people</div><label>Day</label><div class="f">Friday 15 January</div>
<label>Time</label><div class="t"><span>18:30</span><span class="on">19:00</span><span>19:30</span><span>20:15</span></div>
<label>Name</label><div class="f">Robin</div><b class="go">Request booking</b></main>`;

async function picture(page: Page, width: number, height: number): Promise<Buffer> {
  const drawing = await page.context().newPage();
  await drawing.setViewportSize({ width, height });
  await drawing.setContent(booking(width));
  const jpeg = await drawing.screenshot({ type: 'jpeg', quality: 92 });
  await drawing.close();
  return jpeg;
}

/** Answers for the browser of any thread, open and showing the booking page. */
async function standInForBrowser(page: Page): Promise<void> {
  const browser = { id: 'browser-1', control: 'agent', created_at: new Date().toISOString() };
  let control = 'agent';
  await page.route(/\/api\/chat\/[^/]+\/browser$/, route => route.fulfill({ json: { enabled: true, browser } }));
  await page.route(/\/api\/chat\/[^/]+\/browser\/ticket$/, route => route.fulfill({ json: { ticket: 'one-use' } }));
  await page.routeWebSocket(/\/api\/browser\/live$/, (ws: WebSocketRoute) => {
    const state = () =>
      ws.send(
        JSON.stringify({
          type: 'state',
          url: ADDRESS,
          title: 'Book a table | Harbour Table',
          can_back: true,
          can_forward: false,
          tabs: [{ id: 't1', url: ADDRESS, title: 'Book a table | Harbour Table', active: true }],
          control,
          activity: { label: 'Clicked “19:00”', at: new Date().toISOString() },
        }),
      );
    ws.onMessage(async raw => {
      const message = JSON.parse(String(raw)) as { type: string; width?: number; height?: number; control?: string };
      if (message.type === 'resize') ws.send(await picture(page, message.width ?? 640, message.height ?? 600));
      if (message.type === 'control') control = message.control ?? control;
      if (message.type === 'control' || message.type === 'ticket') state();
    });
  });
}

test('shared browser', async ({ authenticatedPage: page, seed }) => {
  await page.setViewportSize({ width: 1440, height: 860 });
  const persona = await seed.personality('Vix');
  const thread = await seed.thread('Friday dinner', { personalityId: persona.id });
  await standInForBrowser(page);
  const at = (minute: number) => new Date(Date.UTC(2026, 11, 20, 18, minute)).toISOString();
  await page.route(/\/api\/chat\/[^/]+\/chat-message(\?.*)?$/, route =>
    route.request().method() === 'GET'
      ? route.fulfill({
          json: {
            total_count: 2,
            page: 1,
            results: [
              {
                id: '00000000-0000-4000-8000-000000000002',
                chat_id: thread.id,
                origin: 'Assistant',
                generation_personality: persona.name,
                message:
                  'Harbour Table has **19:00** on Friday for four, so I picked that and put it under Robin. I haven’t sent it.\n\nThey hold tables for fifteen minutes, in case the train is late. Shall I request the booking?',
                created_at: at(2),
                updated_at: at(2),
              },
              {
                id: '00000000-0000-4000-8000-000000000001',
                chat_id: thread.id,
                origin: 'User',
                message: 'Find us a table for four on Friday around seven, and stop before you book it.',
                created_at: at(0),
                updated_at: at(0),
              },
            ],
          },
        })
      : route.fallback(),
  );

  await page.goto(`/chat/${thread.id}`);
  await page.getByRole('button', { name: 'Collapse sidebar' }).click();
  const pane = page.locator('.browser-pane');
  await expect(pane.getByText('Clicked “19:00”')).toBeVisible();
  await expect(page.getByText('Shall I request the booking?')).toBeVisible();
  // A canvas is 300 pixels wide until the first picture is drawn on it.
  await expect.poll(() => pane.locator('canvas').evaluate((c: HTMLCanvasElement) => c.width)).toBeGreaterThan(320);
  await guideShot(page.locator('body'), 'shared-browser/beside-the-thread');

  await pane.getByRole('button', { name: 'Take over' }).click();
  await expect(pane.getByRole('button', { name: 'Give back' })).toBeVisible();
  await guideShot(pane.locator('footer'), 'shared-browser/take-over');
});
