import type { CreateMCPServerRequest, MCPServerOAuthDiscovery } from '../../../../core/models/mcp-server.model';

/** Both URLs must be HTTPS, without user info or fragments, and have the same
 * parsed origin and exact pathname (including case, escaping and trailing slash).
 * The backend may add OAuth query parameters such as state and PKCE. The
 * reviewed authorization endpoint, not the MCP resource host, is the reference. */
export function matchingAuthorizationUrl(expected: string, actual: string): string | null {
  try {
    const endpoint = new URL(expected);
    const target = new URL(actual);
    if (
      endpoint.protocol !== 'https:' ||
      target.protocol !== 'https:' ||
      endpoint.username ||
      endpoint.password ||
      target.username ||
      target.password ||
      endpoint.hash ||
      target.hash ||
      endpoint.origin !== target.origin ||
      endpoint.pathname !== target.pathname
    )
      return null;
    return target.href;
  } catch {
    return null;
  }
}

export type ConnectorSetupAuth =
  | { kind: 'header'; token: string }
  | { kind: 'manual'; authUrl: string; tokenUrl: string; clientId: string; secret: string; scopes: string }
  | { kind: 'discovered'; registration: MCPServerOAuthDiscovery['registration']; clientId: string; secret: string };

/** Build only the fields relevant to the chosen authentication mode. */
export function buildCreateRequest(
  proposal: { name: string; description: string; serverUrl: string },
  auth: ConnectorSetupAuth,
): CreateMCPServerRequest {
  const base: CreateMCPServerRequest = {
    name: proposal.name,
    description: proposal.description,
    server_url: proposal.serverUrl,
    default_enabled: false,
    agent_can_enable: false,
    unattended_writes: 'read_only',
    auth_mode: auth.kind === 'header' ? 'header' : 'oauth',
  };
  switch (auth.kind) {
    case 'header':
      return { ...base, authentication: auth.token };
    case 'manual':
      return {
        ...base,
        oauth_auth_url: auth.authUrl.trim(),
        oauth_token_url: auth.tokenUrl.trim(),
        oauth_client_id: auth.clientId.trim(),
        oauth_client_secret: auth.secret,
        oauth_scopes: auth.scopes.trim().split(/\s+/).filter(Boolean),
        oauth_pkce_policy: 'required',
      };
    case 'discovered':
      return auth.registration === 'manual'
        ? { ...base, oauth_auto: true, oauth_client_id: auth.clientId.trim(), oauth_client_secret: auth.secret }
        : { ...base, oauth_auto: true };
  }
}

/** Only return to the known chat route on the current app origin. The backend
 * additionally checks its configured allowed origins. Never forward page queries,
 * fragments or arbitrary paths into the OAuth session. */
export function connectorReturnUrl(origin: string, chatId: string | null): string {
  const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
  return new URL(chatId && uuid.test(chatId) ? '/chat/' + chatId : '/chat', origin).href;
}

/** Bound connector lookup even if the server repeats pages or reports a bad total. */
export const CONNECTOR_LOOKUP_MAX_PAGES = 10;
export const CONNECTOR_LOOKUP_PAGE_SIZE = 100;

/** Classify failures without reading arbitrary error names, messages, bodies or URLs. */
export function connectorSetupFailureKind(error: unknown): string {
  if (error instanceof TypeError) return 'type_error';
  if (error instanceof ReferenceError) return 'reference_error';
  if (error instanceof SyntaxError) return 'syntax_error';
  return 'request_or_other_error';
}
