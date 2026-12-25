import type { MCPServer } from '../../../../core/models/mcp-server.model';
import type { CreateWebhookTokenResponse, WebhookToken } from '../../../../core/models/webhook-token.model';
import { SampleCall, SampleRoute, ago, find, paged, remove } from '../sample-route';
import { attached, connectors, webhookTokens } from './connectors.data';
import { skills } from './skills.data';

const connector = ({ params }: SampleCall): MCPServer => find(connectors, params['id'], 'Connector');

/** With the skills that bring it along: the link itself is kept on the skill. */
const withSkills = (server: MCPServer): MCPServer => ({
  ...server,
  ritual_ids: skills.filter(s => s.mcp_server_ids?.includes(server.id)).map(s => s.id),
});

function matching(from: readonly MCPServer[], query: URLSearchParams): MCPServer[] {
  const search = query.get('search')?.toLowerCase() ?? '';
  return from.filter(c => `${c.name} ${c.description}`.toLowerCase().includes(search)).map(withSkills);
}

function save(server: MCPServer, body: SampleCall['body']): MCPServer {
  // Secrets are never sent back, so they are not kept either.
  const { authentication, custom_headers, oauth_client_secret, oauth_auto, ritual_ids, ...settings } = body;
  Object.assign(server, settings, { updated_at: ago(0) });
  if (Array.isArray(ritual_ids)) {
    for (const skill of skills) {
      const others = (skill.mcp_server_ids ?? []).filter(id => id !== server.id);
      skill.mcp_server_ids = ritual_ids.includes(skill.id) ? [...others, server.id] : others;
    }
  }
  return withSkills(server);
}

function create(body: SampleCall['body']): MCPServer {
  const server: MCPServer = {
    id: crypto.randomUUID(),
    user_id: 'sample-robin',
    name: '',
    description: '',
    server_url: '',
    auth_mode: 'header',
    status: 'active',
    default_enabled: false,
    agent_can_enable: false,
    created_at: ago(0),
    updated_at: ago(0),
  };
  connectors.push(server);
  return save(server, body);
}

function test(url: unknown): { pass: boolean; tool_count: number; message?: string } {
  const known = connectors.find(c => c.server_url === url && c.tool_count);
  return known
    ? { pass: true, tool_count: known.tool_count! }
    : {
        pass: false,
        tool_count: 0,
        message: 'The sample space never leaves this page, so there is nothing to connect to. In your own account this checks the address.',
      };
}

function createToken(body: SampleCall['body']): CreateWebhookTokenResponse {
  const token: WebhookToken = {
    id: crypto.randomUUID(),
    user_id: 'sample-robin',
    name: '',
    status: 'active',
    scopes: ['messages:write'],
    created_at: ago(0),
    updated_at: ago(0),
    ...body,
  };
  webhookTokens.unshift(token);
  return { token, api_token: 'sample-token-that-opens-nothing' };
}

const attachedTo = (chatId: string): string[] => (attached[chatId] ??= []);

export const CONNECTOR_ROUTES: readonly SampleRoute[] = [
  ['GET /mcp-servers', ({ query }) => paged(matching(connectors, query), query)],
  ['POST /mcp-servers', ({ body }) => create(body)],
  ['POST /mcp-servers/test-connection', ({ body }) => test(body['server_url'])],
  ['GET /mcp-servers/oauth/config', () => ({ redirect_uri: 'https://whatiff.example/api/mcp-servers/oauth/callback' })],
  ['GET /mcp-servers/:id', call => withSkills(connector(call))],
  ['PUT /mcp-servers/:id', call => save(connector(call), call.body)],
  ['DELETE /mcp-servers/:id', ({ params }) => remove(connectors, params['id'])],

  [
    'GET /chat/:id/mcp-servers',
    ({ params, query }) =>
      matching(
        connectors.filter(c => attachedTo(params['id']).includes(c.id)),
        query,
      ),
  ],
  [
    'GET /chat/:id/available-mcp-servers',
    ({ params, query }) =>
      paged(
        matching(
          connectors.filter(c => !attachedTo(params['id']).includes(c.id)),
          query,
        ),
        query,
      ),
  ],
  [
    'POST /chat/:id/mcp-servers/:server',
    ({ params }) => {
      attachedTo(params['id']).push(find(connectors, params['server'], 'Connector').id);
    },
  ],
  [
    'DELETE /chat/:id/mcp-servers/:server',
    ({ params }) => {
      attached[params['id']] = attachedTo(params['id']).filter(id => id !== params['server']);
    },
  ],

  ['GET /webhook-tokens', () => webhookTokens],
  ['POST /webhook-tokens', ({ body }) => createToken(body)],
  [
    'DELETE /webhook-tokens/:id',
    ({ params }) => {
      find(webhookTokens, params['id'], 'Token').status = 'revoked';
    },
  ],
];
