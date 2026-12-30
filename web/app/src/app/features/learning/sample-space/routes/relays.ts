import { isSandboxed } from '../../../../core/models/chat.model';
import type { DiscordBinding } from '../../../discord/discord.service';
import type { SlackBinding, SlackChannel, SlackManifest } from '../../../slack/slack.service';
import { SampleCall, SampleRoute, ago, find, notFound, remove } from '../sample-route';
import { discordBindings, discordBots, discordChannels, discordServers, slackApps, slackBindings, slackChannels } from './connectors.data';
import { personalities } from './personalities.data';
import { createThread } from './threads';
import { CHATS } from './threads.data';

type Binding = DiscordBinding | SlackBinding;

/** The channels that get their thread's next reply. */
const pending = new Set<string>();

const withThread = <T extends Binding>(binding: T): T => ({
  ...binding,
  chat_sandboxed: isSandboxed(CHATS.find(c => c.id === binding.chat_id)),
});

/** What the switch above a thread's message box asks for. */
function inThread(bindings: readonly Binding[], chatId: string) {
  const here = bindings.filter(b => b.chat_id === chatId).map(withThread);
  return { bindings: here, pending_binding_ids: here.map(b => b.id).filter(id => pending.has(id)), links: [] };
}

/** Without a thread the channel gets one of its own, and that one is private. */
function threadFor(body: SampleCall['body'], personality: string | undefined, relay: string): string {
  const chosen = body['chat_id'];
  if (typeof chosen === 'string' && chosen) return chosen;
  return createThread({ name: `${relay} · #${body['channel_name']}`, personality_id: personality, context_scope: 'sandbox' }).id;
}

const newBinding = () => ({
  id: crypto.randomUUID(),
  channel_id: '',
  channel_name: '',
  inbound_enabled: true,
  allow_user_ids: [],
  deny_user_ids: [],
  answer_agents: false,
  post_without_asking: false,
  allow_unrestricted: false,
  status: 'active' as const,
  created_at: ago(0),
  updated_at: ago(0),
});

function connectDiscord(body: SampleCall['body']): DiscordBinding {
  const bot = discordBots.find(b => b.id === body['bot_id']);
  const binding: DiscordBinding = {
    ...newBinding(),
    bot_id: '',
    kind: 'channel',
    guild_id: '',
    guild_name: '',
    answer_name: false,
    listen: false,
    listen_daily_checks: 50,
    ...body,
    chat_id: threadFor(body, bot?.personality_id, 'Discord'),
  };
  discordBindings.push(binding);
  return withThread(binding);
}

function connectSlack(body: SampleCall['body']): SlackBinding {
  const app = slackApps.find(a => a.id === body['app_id']);
  const binding: SlackBinding = {
    ...newBinding(),
    app_id: '',
    team_name: app?.team_name,
    is_private: false,
    ...body,
    chat_id: threadFor(body, app?.personality_id, 'Slack'),
  };
  slackBindings.push(binding);
  return withThread(binding);
}

function change<T extends Binding>(bindings: readonly T[], { params, body }: SampleCall): T {
  const { reactivate, ...settings } = body;
  return withThread(Object.assign(find(bindings, params['id'], 'Channel'), settings, { updated_at: ago(0) }));
}

function join(channelId: string): SlackChannel {
  const channel = find(slackChannels, channelId, 'Channel');
  return Object.assign(channel, { is_member: true, num_members: (channel.num_members ?? 0) + 1 });
}

/** Pause and resume. New tokens would have to be tried out on the real thing. */
function changeApp<T extends { id: string; status: string }>(apps: readonly T[], { params, body }: SampleCall): T {
  const app = find(apps, params['id'], 'App');
  if (typeof body['enabled'] === 'boolean') Object.assign(app, { status: body['enabled'] ? 'active' : 'disabled' });
  return app;
}

/** What a new Slack app for this personality is made from. */
function manifest(personalityId: string | null): SlackManifest {
  const { name } = find(personalities, personalityId ?? '', 'Personality');
  const scopes = ['channels:history', 'channels:read', 'channels:join', 'chat:write', 'files:read', 'files:write', 'users:read'];
  const events = ['message.channels', 'channel_rename', 'channel_left', 'app_uninstalled'];
  return {
    manifest: {
      display_information: { name },
      features: { bot_user: { display_name: name, always_online: true } },
      oauth_config: { scopes: { bot: scopes } },
      settings: { event_subscriptions: { bot_events: events }, socket_mode_enabled: true },
    },
    create_url: 'https://riverside-choir.example/apps/new',
    scopes,
    events,
  };
}

function off(): never {
  throw notFound('This');
}

/** The same calls for Discord and Slack: list, connect, change and disconnect a channel, and the switch in its thread. */
const channelRoutes = (base: string, bindings: Binding[], connect: (body: SampleCall['body']) => Binding): SampleRoute[] => [
  [`GET ${base}/bindings`, () => bindings.map(withThread)],
  [`POST ${base}/bindings`, ({ body }) => connect(body)],
  [`PATCH ${base}/bindings/:id`, call => change(bindings, call)],
  [`DELETE ${base}/bindings/:id`, ({ params }) => remove(bindings, params['id'])],
  [`GET ${base}/chats/:id`, ({ params }) => inThread(bindings, params['id'])],
  [
    `PUT ${base}/chats/:id/pending/:binding`,
    ({ params }) => {
      pending.add(params['binding']);
    },
  ],
  [
    `DELETE ${base}/chats/:id/pending/:binding`,
    ({ params }) => {
      pending.delete(params['binding']);
    },
  ],
];

export const RELAY_ROUTES: readonly SampleRoute[] = [
  ...channelRoutes('/discord', discordBindings, connectDiscord),
  ['GET /discord/bots', () => discordBots],
  ['PATCH /discord/bots/:id', call => changeApp(discordBots, call)],
  ['DELETE /discord/bots/:id', ({ params }) => remove(discordBots, params['id'])],
  ['POST /discord/bots/:id/sync-profile', ({ params }) => ({ bot: find(discordBots, params['id'], 'Bot'), avatar_synced: true })],
  ['GET /discord/bots/:id/guilds', () => discordServers],
  ['GET /discord/bots/:id/guilds/:guild/channels', () => discordChannels],

  ...channelRoutes('/slack', slackBindings, connectSlack),
  ['GET /slack/manifest', ({ query }) => manifest(query.get('personality_id'))],
  ['GET /slack/apps', () => slackApps],
  ['PATCH /slack/apps/:id', call => changeApp(slackApps, call)],
  ['DELETE /slack/apps/:id', ({ params }) => remove(slackApps, params['id'])],
  ['GET /slack/apps/:id/channels', () => slackChannels],
  ['POST /slack/apps/:id/channels/:channel/join', ({ params }) => join(params['channel'])],

  // 404 is how the API says these are switched off, and then the app hides them.
  ['GET /buzz/bindings', off],
  ['GET /buzz/agents', off],
  ['GET /buzz/chats/:id', off],
  ['GET /remote-sync', off],
  ['POST /remote-sync/wake', off],
];
