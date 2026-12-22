import { test, expect } from './fixtures';
import { createMemory, createWebhookToken, listMemories, type ApiClient, type WebhookToken } from '../sdk/client';
import { shortId } from '../fixtures/unique';

/**
 * The MCP server (ADR 0x065) as an outside agent reaches it: an API token with MCP scopes, JSON-RPC over
 * POST /api/mcp. Saving and searching memories need embeddings, which the mock backend does not have.
 */

interface RpcResponse {
  result?: Record<string, unknown> & {
    tools?: { name: string }[];
    content?: { type: string; text?: string }[];
    isError?: boolean;
  };
  error?: { code: number; message: string };
}

const apiBaseUrl = () => process.env['E2E_API_BASE_URL'] ?? 'http://localhost:8080/api';

async function tokenFor(apiClient: ApiClient, scopes: WebhookToken['scopes']): Promise<string> {
  const { api_token } = await createWebhookToken(apiClient, `e2e-api mcp ${shortId()}`, scopes);
  return api_token;
}

async function rpc(token: string, method: string, params: Record<string, unknown> = {}): Promise<{ status: number; body: RpcResponse }> {
  const response = await fetch(`${apiBaseUrl()}/mcp`, {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${token}`,
      'Content-Type': 'application/json',
      Accept: 'application/json, text/event-stream',
    },
    body: JSON.stringify({ jsonrpc: '2.0', id: 1, method, params }),
  });
  return { status: response.status, body: (await response.json()) as RpcResponse };
}

async function callTool(token: string, name: string, args: Record<string, unknown>): Promise<Record<string, unknown>> {
  const { status, body } = await rpc(token, 'tools/call', { name, arguments: args });
  expect(status).toBe(200);
  expect(body.error).toBeUndefined();
  expect(body.result?.isError ?? false, JSON.stringify(body.result)).toBe(false);
  return JSON.parse(body.result!.content![0]!.text!) as Record<string, unknown>;
}

test.describe('mcp server', () => {
  test('writes an entity page and reads it back', async ({ apiClient }) => {
    const token = await tokenFor(apiClient, ['mcp:read', 'mcp:write']);
    const name = `Project ${shortId()}`;

    await callTool(token, 'entity_write', { action: 'write', name, text: 'Ships in May.' });
    const page = await callTool(token, 'entity_get', { names: [name] });
    expect(page['entities']).toStrictEqual([expect.objectContaining({ name, body: 'Ships in May.' })]);
  });

  test("archives one of the account's memories", async ({ apiClient }) => {
    const token = await tokenFor(apiClient, ['mcp:write']);
    const memory = await createMemory(apiClient, { content: `e2e-api mcp memory ${shortId()}`, level: 'global', type: 'Context', starred: false });

    await callTool(token, 'archive_memory', { memory_id: memory.id! });
    const active = await listMemories(apiClient, { status: 'active' });
    expect(active.some(m => m.id === memory.id)).toBe(false);
  });

  test('offers a token only the tools its scopes allow', async ({ apiClient }) => {
    const readOnly = await tokenFor(apiClient, ['mcp:read']);
    const { body } = await rpc(readOnly, 'tools/list');
    const names = body.result!.tools!.map(t => t.name);
    expect(names).toContain('find_context');
    expect(names).not.toContain('create_memory');

    const refused = await rpc(readOnly, 'tools/call', {
      name: 'entity_write',
      arguments: { action: 'write', name: 'Nope', text: 'x' },
    });
    expect(refused.body.error?.message).toContain('mcp:write');
  });

  test('refuses a token without an MCP scope, and an unknown token', async ({ apiClient }) => {
    const webhookOnly = await tokenFor(apiClient, ['messages:write']);
    expect((await rpc(webhookOnly, 'tools/list')).status).toBe(403);
    expect((await rpc('wht_unknown', 'tools/list')).status).toBe(401);
  });
});
