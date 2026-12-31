import type { MCPServer } from '../../../../core/models/mcp-server.model';
import type { WebhookToken } from '../../../../core/models/webhook-token.model';
import type { DiscordBinding, DiscordBot, DiscordChannel, DiscordGuild } from '../../../discord/discord.service';
import type { SlackApp, SlackBinding, SlackChannel } from '../../../slack/slack.service';
import { CONNECTORS, PERSONALITIES, THREADS } from '../cast';
import { ago } from '../sample-route';

export const connectors: MCPServer[] = [
  {
    id: CONNECTORS.calendar,
    user_id: 'sample-robin',
    name: 'Calendar',
    description: 'Shifts, choir, dentist and trips. Can add things, but asks first.',
    server_url: 'https://calendar.example/mcp',
    auth_mode: 'oauth',
    oauth_issuer: 'https://calendar.example',
    oauth_client_registration: 'dynamic',
    oauth_scopes: ['events.read', 'events.write'],
    oauth_authenticated_at: ago(58),
    oauth_has_access_token: true,
    oauth_has_refresh_token: true,
    status: 'active',
    last_checked_at: ago(0, 3),
    last_healthy_at: ago(0, 3),
    tool_count: 5,
    default_enabled: true,
    agent_can_enable: true,
    unattended_writes: 'read_only',
    created_at: ago(58),
    updated_at: ago(12),
  },
  {
    id: CONNECTORS.notes,
    user_id: 'sample-robin',
    name: 'Home notes',
    description: 'The shopping list, recipes, and where the spare keys are.',
    server_url: 'https://home-notes.example/mcp',
    auth_mode: 'header',
    status: 'active',
    last_checked_at: ago(0, 9),
    last_healthy_at: ago(0, 9),
    tool_count: 8,
    default_enabled: false,
    agent_can_enable: false,
    unattended_writes: 'non_destructive',
    created_at: ago(33),
    updated_at: ago(33),
  },
];

/** The connectors attached to each thread. */
export const attached: Record<string, string[]> = {
  [THREADS.trip]: [CONNECTORS.calendar],
  [THREADS.morning]: [CONNECTORS.calendar],
};

export const webhookTokens: WebhookToken[] = [
  {
    id: 'sample-token-rota',
    user_id: 'sample-robin',
    name: 'Ward rota: tells Juno when a shift moves',
    status: 'active',
    scopes: ['messages:write'],
    last_used_at: ago(2, 5),
    created_at: ago(47),
    updated_at: ago(47),
  },
  {
    id: 'sample-token-phone',
    user_id: 'sample-robin',
    name: 'Old phone',
    status: 'revoked',
    scopes: ['messages:write', 'chat:read'],
    last_used_at: ago(29),
    created_at: ago(90),
    updated_at: ago(26),
  },
];

const FAMILY: DiscordGuild = { id: '900000000000000100', name: 'The Family' };
export const discordServers: DiscordGuild[] = [FAMILY];
export const discordChannels: DiscordChannel[] = [
  { id: '900000000000000101', name: 'general' },
  { id: '900000000000000102', name: 'kyoto' },
  { id: '900000000000000103', name: 'photos-of-miso' },
];

export const discordBots: DiscordBot[] = [
  {
    id: 'sample-discord-juno',
    personality_id: PERSONALITIES.juno,
    application_id: '900000000000000001',
    bot_user_id: '900000000000000001',
    bot_username: 'Juno',
    message_content: true,
    status: 'active',
    created_at: ago(27),
    updated_at: ago(27),
    invite_url: 'https://discord.example/invite-juno',
  },
];

export const discordBindings: DiscordBinding[] = [
  {
    id: 'sample-discord-kyoto',
    bot_id: 'sample-discord-juno',
    chat_id: THREADS.family,
    kind: 'channel',
    guild_id: FAMILY.id,
    channel_id: '900000000000000102',
    guild_name: FAMILY.name,
    channel_name: 'kyoto',
    inbound_enabled: true,
    // Robin, Elena and Aunt Rosa.
    allow_user_ids: ['900000000000000011', '900000000000000012', '900000000000000013'],
    deny_user_ids: [],
    answer_agents: false,
    post_without_asking: false,
    answer_name: true,
    listen: false,
    listen_daily_checks: 50,
    allow_unrestricted: false,
    status: 'active',
    last_activity_at: ago(1, 3),
    created_at: ago(9),
    updated_at: ago(9),
  },
];

export const slackApps: SlackApp[] = [
  {
    id: 'sample-slack-juno',
    personality_id: PERSONALITIES.juno,
    team_id: 'T0SAMPLE1',
    team_name: 'Riverside Choir',
    team_url: 'https://riverside-choir.example',
    app_id: 'A0SAMPLE1',
    bot_user_id: 'U0SAMPLE1',
    bot_id: 'B0SAMPLE1',
    bot_name: 'juno',
    status: 'active',
    last_connected_at: ago(0, 6),
    settings_url: 'https://riverside-choir.example/apps/juno',
    created_at: ago(19),
    updated_at: ago(19),
  },
];

export const slackChannels: SlackChannel[] = [
  { id: 'C0SAMPLE1', name: 'rehearsals', is_private: false, is_member: true, is_archived: false, num_members: 31 },
  { id: 'C0SAMPLE2', name: 'cake-rota', is_private: false, is_member: false, is_archived: false, num_members: 24 },
  { id: 'C0SAMPLE3', name: 'altos', is_private: true, is_member: false, is_archived: false, num_members: 9 },
];

export const slackBindings: SlackBinding[] = [
  {
    id: 'sample-slack-rehearsals',
    app_id: 'sample-slack-juno',
    team_name: 'Riverside Choir',
    chat_id: THREADS.choir,
    channel_id: 'C0SAMPLE1',
    channel_name: 'rehearsals',
    is_private: false,
    inbound_enabled: true,
    allow_user_ids: [],
    deny_user_ids: [],
    answer_agents: false,
    post_without_asking: false,
    allow_unrestricted: false,
    status: 'active',
    last_activity_at: ago(0, 20),
    created_at: ago(19),
    updated_at: ago(19),
  },
];
