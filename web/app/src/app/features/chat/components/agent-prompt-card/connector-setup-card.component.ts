import { ChangeDetectionStrategy, Component, computed, DestroyRef, inject, input, output, signal } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { firstValueFrom } from 'rxjs';

import { AgentPromptPayload, AgentPromptResponse } from '../../../../core/models/job.model';
import { CreateMCPServerRequest, MCPServer, MCPServerOAuthDiscovery } from '../../../../core/models/mcp-server.model';
import { AccessGate } from '../../../../core/services/access-gate';
import { MCPServerService } from '../../../../core/services/mcp-server.service';

/** Both URLs must be HTTPS, without user info or fragments, and have the same
 * parsed origin and exact pathname (including case, escaping and trailing slash).
 * The backend may add OAuth query parameters such as state and PKCE. The
 * reviewed authorization endpoint, not the MCP resource host, is the reference. */
export function matchingAuthorizationUrl(expected: string, actual: string): string | null {
  try {
    const endpoint = new URL(expected);
    const target = new URL(actual);
    if (endpoint.protocol !== 'https:' || target.protocol !== 'https:' ||
        endpoint.username || endpoint.password || target.username || target.password ||
        endpoint.hash || target.hash || endpoint.origin !== target.origin ||
        endpoint.pathname !== target.pathname) return null;
    return target.href;
  } catch {
    return null;
  }
}

type ConnectorSetupAuth =
  | { kind: 'header'; token: string }
  | { kind: 'manual'; authUrl: string; tokenUrl: string; clientId: string; secret: string; scopes: string }
  | { kind: 'discovered'; registration: MCPServerOAuthDiscovery['registration']; clientId: string; secret: string };

/** Build only the fields relevant to the chosen authentication mode. */
export function buildCreateRequest(
  proposal: { name: string; description: string; serverUrl: string },
  auth: ConnectorSetupAuth,
): CreateMCPServerRequest {
  const base: CreateMCPServerRequest = {
    name: proposal.name, description: proposal.description, server_url: proposal.serverUrl,
    default_enabled: false, agent_can_enable: false, unattended_writes: 'read_only',
    auth_mode: auth.kind === 'header' ? 'header' : 'oauth',
  };
  switch (auth.kind) {
    case 'header':
      return { ...base, authentication: auth.token };
    case 'manual':
      return {
        ...base, oauth_auth_url: auth.authUrl.trim(), oauth_token_url: auth.tokenUrl.trim(),
        oauth_client_id: auth.clientId.trim(), oauth_client_secret: auth.secret,
        oauth_scopes: auth.scopes.trim().split(/\s+/).filter(Boolean), oauth_pkce_policy: 'required',
      };
    case 'discovered':
      return auth.registration === 'manual'
        ? { ...base, oauth_auto: true, oauth_client_id: auth.clientId.trim(), oauth_client_secret: auth.secret }
        : { ...base, oauth_auto: true };
  }
}

@Component({
  selector: 'app-connector-setup-card',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './connector-setup-card.component.html',
  styleUrl: './connector-setup-card.component.scss',
})
export class ConnectorSetupCardComponent {
  readonly payload = input.required<AgentPromptPayload>();
  readonly chatId = input<string | null>(null);
  readonly answer = output<AgentPromptResponse>();
  private readonly api = inject(MCPServerService);
  private readonly destroyRef = inject(DestroyRef);
  readonly allowed = toSignal(inject(AccessGate).hasAccess(), { initialValue: false });
  readonly busy = signal(false);
  // Bind the human's confirmation to the exact proposed endpoint, never its model-supplied name.
  private readonly reviewedEndpoint = signal('');
  readonly endpointOrigin = computed(() => {
    try {
      const endpoint = new URL(this.payload().url ?? '');
      return endpoint.protocol === 'https:' && !endpoint.username && !endpoint.password &&
        !endpoint.search && !endpoint.hash ? endpoint.origin : '';
    } catch {
      return '';
    }
  });
  readonly endpointConfirmed = computed(() => !!this.endpointOrigin() &&
    this.reviewedEndpoint() === this.payload().url);

  confirmEndpoint(): void {
    if (!this.ready() || !this.endpointOrigin()) return;
    if (this.reviewedEndpoint() !== this.payload().url) {
      // Never reuse a credential, discovery result or saved connector for a changed address.
      this.token.set('');
      this.secret.set('');
      this.clientId.set('');
      this.authUrl.set('');
      this.tokenUrl.set('');
      this.scopes.set('');
      this.discovery.set(null);
      this.existing.set([]);
      this.saved.set(null);
      this.signInUrl.set('');
      this.verified.set(false);
      this.toolCount.set(0);
    }
    this.reviewedEndpoint.set(this.payload().url!);
    this.error.set('');
  }

  private requireEndpointConfirmation(): boolean {
    if (this.endpointConfirmed()) return true;
    this.error.set(this.endpointOrigin()
      ? 'Verify the suggested server address against the provider’s official documentation first.'
      : 'Invalid connector address. Ask the assistant for a valid HTTPS endpoint without credentials, query or fragment.');
    return false;
  }
  readonly error = signal('');
  readonly mode = signal<'oauth' | 'header'>('oauth');
  readonly manual = signal(false);
  readonly discovery = signal<MCPServerOAuthDiscovery | null>(null);
  readonly existing = signal<MCPServer[]>([]);
  readonly saved = signal<MCPServer | null>(null);
  readonly token = signal('');
  readonly clientId = signal('');
  readonly secret = signal('');
  readonly authUrl = signal('');
  readonly tokenUrl = signal('');
  readonly scopes = signal('');
  readonly redirect = signal('');
  readonly signInUrl = signal('');
  readonly signInOrigin = computed(() => {
    try {
      const url = new URL(this.signInUrl());
      return url.protocol === 'https:' && !url.username && !url.password && !url.hash ? url.origin : '';
    } catch {
      return '';
    }
  });
  readonly verified = signal(false);
  readonly toolCount = signal(0);
  readonly canCreate = computed(() => this.endpointConfirmed() && (this.mode() === 'header' ||
    (this.manual() ? !!(this.authUrl().trim() && this.tokenUrl().trim() && this.clientId().trim()) :
      !!this.discovery() && (this.discovery()?.registration !== 'manual' || !!this.clientId().trim()))));

  changeMode(mode: 'oauth' | 'header'): void {
    this.mode.set(mode);
    this.error.set('');
    this.token.set('');
    this.secret.set('');
  }

  private ready(): boolean {
    if (this.destroyRef.destroyed || this.busy()) return false;
    if (!this.allowed()) {
      this.error.set('Connector access is unavailable for this account.');
      return false;
    }
    return true;
  }

  private async run(operation: string, task: () => Promise<void>): Promise<void> {
    if (!this.ready()) return;
    this.busy.set(true);
    this.error.set('');
    try {
      await task();
    } catch {
      // Do not display raw provider errors that might reflect credentials.
      this.error.set(operation + ' failed. Check the address and sign-in settings, retry, or use full connector settings.');
    } finally {
      this.busy.set(false);
    }
  }

  async findExisting(): Promise<void> {
    if (!this.requireEndpointConfirmation()) return;
    await this.run('Connector lookup', async () => {
      const matches: MCPServer[] = [];
      // Search by connector name, then require an exact endpoint match.
      let seen = 0;
      for (let page = 1; !this.destroyRef.destroyed; page++) {
        const result = await firstValueFrom(this.api.listMCPServers(page, 100, { search: this.payload().title }));
        for (const server of result.results) {
          if (server.server_url === this.payload().url && !matches.some(item => item.id === server.id)) matches.push(server);
        }
        seen += result.results.length;
        if (!result.results.length || seen >= result.total_count) break;
      }
      this.existing.set(matches);
      if (!matches.length) this.error.set('No matching connector found in these search results.');
    });
  }

  useExisting(server: MCPServer): void {
    if (!this.ready() || !this.requireEndpointConfirmation()) return;
    if (!this.existing().some(item => item.id === server.id)) {
      this.error.set('Choose a connector from the matching search results.');
      return;
    }
    this.saved.set(server);
    this.token.set('');
    this.secret.set('');
  }

  async discover(): Promise<void> {
    if (!this.requireEndpointConfirmation()) return;
    this.discovery.set(null);
    await this.run('OAuth discovery', async () => {
      this.discovery.set(await firstValueFrom(this.api.discoverOAuth(this.payload().url!)));
    });
  }

  async loadRedirect(): Promise<void> {
    if (!this.requireEndpointConfirmation()) return;
    await this.run('Redirect URI lookup', async () => {
      this.redirect.set((await firstValueFrom(this.api.getOAuthConfig())).redirect_uri);
    });
  }

  async create(): Promise<void> {
    if (!this.requireEndpointConfirmation()) return;
    if (this.saved() || !this.canCreate()) return;
    await this.run('Connector creation', async () => {
      const auth: ConnectorSetupAuth = this.mode() === 'header'
        ? { kind: 'header', token: this.token() }
        : this.manual()
          ? { kind: 'manual', authUrl: this.authUrl(), tokenUrl: this.tokenUrl(),
              clientId: this.clientId(), secret: this.secret(), scopes: this.scopes() }
          : { kind: 'discovered', registration: this.discovery()!.registration,
              clientId: this.clientId(), secret: this.secret() };
      const request = buildCreateRequest({
        name: this.payload().title!, description: this.payload().message!, serverUrl: this.payload().url!,
      }, auth);
      this.saved.set(await firstValueFrom(this.api.createMCPServer(request)));
      this.token.set('');
      this.secret.set('');
    });
  }

  async prepareSignIn(): Promise<void> {
    if (!this.requireEndpointConfirmation()) return;
    this.signInUrl.set('');
    this.verified.set(false);
    await this.run('OAuth sign-in preparation', async () => {
      const server = this.saved();
      if (server?.auth_mode !== 'oauth') return;
      // Bind the browser navigation to the authorization endpoint saved for this connector.
      // A provider can legitimately use a different origin from its MCP server.
      const current = await firstValueFrom(this.api.getMCPServer(server.id));
      if (this.destroyRef.destroyed) return;
      const reviewed = server.oauth_auth_url;
      if (!reviewed || current.server_url !== server.server_url || current.auth_mode !== 'oauth' ||
          current.oauth_auth_url !== reviewed) {
        this.error.set('The saved authorization settings are missing or have changed. Review the connector in Tools.');
        return;
      }
      const { authorization_url } = await firstValueFrom(this.api.startOAuth(server.id, { redirect_after: window.location.href }));
      const url = matchingAuthorizationUrl(reviewed, authorization_url);
      if (!url) {
        this.error.set('Sign-in was blocked because the authorization address did not match the saved provider endpoint.');
        return;
      }
      this.signInUrl.set(url);
    });
  }

  async test(): Promise<void> {
    if (!this.requireEndpointConfirmation()) return;
    this.verified.set(false);
    await this.run('Connection check', async () => {
      const server = this.saved();
      if (!server) return;
      const current = await firstValueFrom(this.api.getMCPServer(server.id));
      if (this.destroyRef.destroyed) return;
      if (current.server_url !== server.server_url || current.auth_mode !== server.auth_mode) {
        this.error.set("The saved connector settings changed. Reopen setup before testing.");
        return;
      }
      const result = await firstValueFrom(this.api.testMCPServerConnection({
        connector_id: server.id, server_url: server.server_url, auth_mode: server.auth_mode,
      }));
      if (!result.pass) {
        this.error.set('Connection check failed. Verify credentials or sign in and try again.');
        return;
      }
      this.toolCount.set(result.tool_count);
      this.verified.set(true);
    });
  }

  async attach(): Promise<void> {
    if (!this.requireEndpointConfirmation()) return;
    const id = this.chatId();
    const server = this.saved();
    if (!id) {
      this.error.set('An active conversation is required to attach a connector.');
      return;
    }
    if (!server || !this.verified()) {
      this.error.set('Check the saved connection successfully before attaching it.');
      return;
    }
    await this.run('Thread attachment', async () => {
      const active = await firstValueFrom(this.api.listActiveForChat(id));
      if (this.destroyRef.destroyed || this.chatId() !== id) return;
      if (!active.some(item => item.id === server.id)) {
        await firstValueFrom(this.api.addToChat(id, server.id));
      }
      if (!this.destroyRef.destroyed && this.chatId() === id) this.answer.emit({ action: 'accept' });
    });
  }
}
