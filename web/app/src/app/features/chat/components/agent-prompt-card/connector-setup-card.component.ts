import { ChangeDetectionStrategy, Component, computed, DestroyRef, inject, input, output, signal } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { firstValueFrom } from 'rxjs';

import { AgentPromptPayload, AgentPromptResponse } from '../../../../core/models/job.model';
import { MCPServer, MCPServerOAuthDiscovery } from '../../../../core/models/mcp-server.model';
import { AccessGate } from '../../../../core/services/access-gate';
import { ConnectorSignInService } from '../../../../core/services/connector-sign-in.service';
import { MCPServerService } from '../../../../core/services/mcp-server.service';

import {
  buildCreateRequest,
  matchingAuthorizationUrl,
  connectorReturnUrl,
  connectorSetupFailureKind,
  CONNECTOR_LOOKUP_MAX_PAGES,
  CONNECTOR_LOOKUP_PAGE_SIZE,
  type ConnectorSetupAuth,
} from './connector-setup.helpers';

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
  private readonly signIns = inject(ConnectorSignInService);
  private readonly destroyRef = inject(DestroyRef);
  readonly allowed = toSignal(inject(AccessGate).hasAccess(), { initialValue: false });
  readonly busy = signal(false);
  // Bind the human's confirmation to the exact proposed endpoint, never its model-supplied name.
  private readonly reviewedEndpoint = signal('');
  readonly endpointOrigin = computed(() => {
    try {
      const endpoint = new URL(this.payload().url ?? '');
      return endpoint.protocol === 'https:' && !endpoint.username && !endpoint.password && !endpoint.search && !endpoint.hash
        ? endpoint.origin
        : '';
    } catch {
      return '';
    }
  });
  readonly endpointConfirmed = computed(() => !!this.endpointOrigin() && this.reviewedEndpoint() === this.payload().url);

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
    this.error.set(
      this.endpointOrigin()
        ? 'Verify the suggested server address against the provider’s official documentation first.'
        : 'Invalid connector address. Ask the assistant for a valid HTTPS endpoint without credentials, query or fragment.',
    );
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
  readonly canCreate = computed(
    () =>
      this.endpointConfirmed() &&
      (this.mode() === 'header' ||
        (this.manual()
          ? !!(this.authUrl().trim() && this.tokenUrl().trim() && this.clientId().trim())
          : !!this.discovery() && (this.discovery()?.registration !== 'manual' || !!this.clientId().trim()))),
  );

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
    } catch (error: unknown) {
      // Fixed operation labels and a fixed failure category are safe to log;
      // raw error messages, stacks and response bodies can contain credentials.
      console.warn('Connector setup failed', operation, connectorSetupFailureKind(error));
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
      const seenIds = new Set<string>();
      let complete = false;
      for (let page = 1; page <= CONNECTOR_LOOKUP_MAX_PAGES && !this.destroyRef.destroyed; page++) {
        const result = await firstValueFrom(this.api.listMCPServers(page, CONNECTOR_LOOKUP_PAGE_SIZE, { search: this.payload().title }));
        if (this.destroyRef.destroyed) return;
        const before = seenIds.size;
        for (const server of result.results) {
          if (seenIds.has(server.id)) continue;
          seenIds.add(server.id);
          if (server.server_url === this.payload().url) matches.push(server);
        }
        if (!result.results.length || (result.total_count > 0 && seenIds.size >= result.total_count)) {
          complete = true;
          break;
        }
        if (seenIds.size === before) break;
      }
      if (this.destroyRef.destroyed) return;
      this.existing.set(matches);
      if (!complete) {
        this.error.set('Connector lookup was limited or incomplete. Check full connector settings before creating a duplicate.');
      } else if (!matches.length) {
        this.error.set('No matching connector found in these search results.');
      }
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
      const auth: ConnectorSetupAuth =
        this.mode() === 'header'
          ? { kind: 'header', token: this.token() }
          : this.manual()
            ? {
                kind: 'manual',
                authUrl: this.authUrl(),
                tokenUrl: this.tokenUrl(),
                clientId: this.clientId(),
                secret: this.secret(),
                scopes: this.scopes(),
              }
            : { kind: 'discovered', registration: this.discovery()!.registration, clientId: this.clientId(), secret: this.secret() };
      const request = buildCreateRequest(
        {
          name: this.payload().title!,
          description: this.payload().message!,
          serverUrl: this.payload().url!,
        },
        auth,
      );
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
      if (!reviewed || current.server_url !== server.server_url || current.auth_mode !== 'oauth' || current.oauth_auth_url !== reviewed) {
        this.error.set('The saved authorization settings are missing or have changed. Review the connector in Tools.');
        return;
      }
      const { authorization_url } = await firstValueFrom(
        this.api.startOAuth(server.id, { redirect_after: connectorReturnUrl(window.location.origin, this.chatId()) }),
      );
      const url = matchingAuthorizationUrl(reviewed, authorization_url);
      if (!url) {
        this.error.set('Sign-in was blocked because the authorization address did not match the saved provider endpoint.');
        return;
      }
      // The provider opens in a new tab, which may have no session of its own when it comes back.
      this.signIns.expectAnswer(url);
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
        this.error.set('The saved connector settings changed. Reopen setup before testing.');
        return;
      }
      const result = await firstValueFrom(
        this.api.testMCPServerConnection({
          connector_id: server.id,
          server_url: server.server_url,
          auth_mode: server.auth_mode,
        }),
      );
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
