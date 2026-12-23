import type { Page } from '@playwright/test';
import { test, expect } from '../fixtures';
import { guideShot } from './guide-shot';

// The Discord tab needs a real bot token and server, which the mock backend cannot check, so the
// /api/discord answers are stood in for here: one bot for the persona, a connected channel, and,
// where the shot needs it, the owner's linked DMs.

const channel = {
  id: 'binding-book-club',
  bot_id: 'bot-vix',
  chat_id: 'chat-book-club',
  kind: 'channel',
  guild_id: '1180000000000000001',
  channel_id: '1180000000000000002',
  guild_name: 'Night Owls',
  channel_name: 'book-club',
  inbound_enabled: true,
  allow_user_ids: ['1180000000000000011', '1180000000000000012'],
  deny_user_ids: [],
  answer_agents: false,
  answer_name: false,
  allow_unrestricted: false,
  post_without_asking: false,
  chat_sandboxed: true,
  status: 'active',
  created_at: '2026-12-01T18:00:00Z',
  updated_at: '2026-12-01T18:00:00Z',
};

const dm = {
  ...channel,
  id: 'binding-dm',
  chat_id: 'chat-dm',
  kind: 'dm',
  guild_id: '',
  guild_name: '',
  channel_id: '1180000000000000003',
  channel_name: '',
  allow_user_ids: ['1180000000000000011'],
  chat_sandboxed: false,
};

async function standInForDiscord(page: Page, personalityId: string, bindings: object[]): Promise<void> {
  const bot = {
    id: 'bot-vix',
    personality_id: personalityId,
    application_id: '1180000000000000000',
    bot_user_id: '1180000000000000009',
    bot_username: 'Vix',
    message_content: false,
    status: 'active',
    invite_url: 'https://discord.com/oauth2/authorize?client_id=1180000000000000000',
    created_at: '2026-12-01T17:00:00Z',
    updated_at: '2026-12-01T17:00:00Z',
  };
  await page.route(/\/api\/discord\/bots$/, route => route.fulfill({ json: [bot] }));
  await page.route(/\/api\/discord\/bindings$/, route => route.fulfill({ json: bindings }));
  await page.route(/\/api\/discord\/bots\/[^/]+\/dm-link$/, route =>
    route.fulfill({ json: { code: 'kT4mQ9xWp2Ra', expires_at: new Date(Date.now() + 10 * 60_000).toISOString() } }),
  );
}

test('discord', async ({ authenticatedPage: page, seed }) => {
  const persona = await seed.personality('Vix');

  // A bot with its DMs linked and one connected channel, its allow list open.
  await standInForDiscord(page, persona.id, [channel, dm]);
  await page.goto('/integrations?tab=discord');
  const card = page.getByTestId('discord-bot');
  await expect(card.getByTestId('discord-dm-linked')).toBeVisible();
  await card.getByText('Who can tag Vix here').click();
  await guideShot(card, 'discord/bot-and-channel');

  // Linking the DMs: the code to send the bot.
  await page.unrouteAll({ behavior: 'wait' });
  await standInForDiscord(page, persona.id, [channel]);
  await page.goto('/integrations?tab=discord');
  const dms = page.getByTestId('discord-dm');
  await dms.getByRole('button', { name: 'Link my DMs' }).click();
  await expect(dms.getByTestId('discord-dm-code')).toHaveText('kT4mQ9xWp2Ra');
  await guideShot(dms, 'discord/dm-link');
});
