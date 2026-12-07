import { ChangeDetectionStrategy, Component, computed, DestroyRef, inject, input, output, signal } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { firstValueFrom } from 'rxjs';

import { AgentPromptPayload, AgentPromptResponse } from '../../../../core/models/job.model';
import { CreateMCPServerRequest, MCPServer, MCPServerOAuthDiscovery } from '../../../../core/models/mcp-server.model';
import { AccessGate } from '../../../../core/services/access-gate';
import { MCPServerService } from '../../../../core/services/mcp-server.service';

@Component({
  selector: 'app-connector-setup-card',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <div class="setup">
      <strong>{{ payload().title }}</strong>
      <p>{{ payload().message }}</p>
      <p class="endpoint">{{ payload().url }}</p>
      @if (!allowed()) {
        <p>Connector access is unavailable for this account. Open Tools to check access.</p>
      } @else if (!saved()) {
        <p>Review the service address before connecting. Credentials entered here go to the connector API, not your personality.</p>
        <button type="button" [disabled]="busy()" (click)="findExisting()">Find existing connectors</button>
        @for (item of existing(); track item.id) {
          <button type="button" [disabled]="busy()" (click)="useExisting(item)">Use existing: {{ item.name }} ({{ item.auth_mode }})</button>
        }
        <label>Authentication
          <select [value]="mode()" (change)="changeMode($any($event.target).value)" [disabled]="busy()">
            <option value="oauth">OAuth</option><option value="header">Header token or public server</option>
          </select>
        </label>
        @if (mode() === 'oauth') {
          <label><input type="checkbox" [checked]="manual()" (change)="manual.set($any($event.target).checked)" [disabled]="busy()"> Enter OAuth endpoints by hand</label>
          @if (!manual()) {
            <button type="button" [disabled]="busy()" (click)="discover()">Check server</button>
            @if (discovery(); as d) {
              <p>Signs in with: {{ d.issuer }}</p>
              <p>Permissions: {{ d.scopes?.join(' ') || 'Provider defaults' }}</p>
              <p>Client registration: {{ d.registration }}</p>
            }
          } @else {
            <label>Authorization URL<input [value]="authUrl()" (input)="authUrl.set($any($event.target).value)" [disabled]="busy()"></label>
            <label>Token URL<input [value]="tokenUrl()" (input)="tokenUrl.set($any($event.target).value)" [disabled]="busy()"></label>
            <label>Scopes (space separated)<input [value]="scopes()" (input)="scopes.set($any($event.target).value)" [disabled]="busy()"></label>
          }
          @if (manual() || discovery()?.registration === 'manual') {
            <p>Register your OAuth app with the provider using this exact redirect URI:</p>
            <button type="button" [disabled]="busy()" (click)="loadRedirect()">Show redirect URI</button>
            @if (redirect()) { <p class="endpoint">{{ redirect() }}</p> }
            <label>Client ID<input [value]="clientId()" (input)="clientId.set($any($event.target).value)" [disabled]="busy()"></label>
            <label>Client secret (if required)<input type="password" autocomplete="off" [value]="secret()" (input)="secret.set($any($event.target).value)" [disabled]="busy()"></label>
          }
        } @else {
          <label>Authorization header value (include Bearer if required; blank for a public server)
            <input type="password" autocomplete="off" [value]="token()" (input)="token.set($any($event.target).value)" [disabled]="busy()">
          </label>
        }
        <button type="button" class="primary" [disabled]="busy() || !canCreate()" (click)="create()">Create connector</button>
      } @else {
        <p>Saved connector: {{ saved()?.name }}. This card does not change its new-thread defaults.</p>
        @if (saved()?.auth_mode === 'oauth') {
          <button type="button" [disabled]="busy()" (click)="prepareSignIn()">Prepare provider sign-in</button>
          @if (signInUrl(); as url) {
            <a [href]="url" target="_blank" rel="noopener noreferrer">Open provider sign-in in a new tab</a>
            <p>After approving access, return to this tab and check the connection.</p>
          }
        }
        <button type="button" [disabled]="busy()" (click)="test()">Check connection</button>
        @if (verified()) {
          <p>Connection successful. Tools discovered: {{ toolCount() }}.</p>
          <button type="button" class="primary" [disabled]="busy() || !chatId()" (click)="attach()">Attach to this conversation</button>
        }
        <p>If you dismiss this card, the saved connector remains in Tools.</p>
      }
      @if (error()) { <p role="alert" class="error">{{ error() }}</p> }
      @if (busy()) { <p role="status">Working…</p> }
      <a href="/integrations" target="_blank" rel="noopener noreferrer">Open full connector settings</a>
    </div>
  `,
  styles: [`
    .setup { display: grid; gap: .6rem; padding: .75rem; max-height: min(60vh, 36rem); overflow-y: auto; font-size: .875rem; }
    p { margin: 0; color: var(--text-secondary); } .endpoint { overflow-wrap: anywhere; font-family: monospace; }
    label { display: grid; gap: .25rem; }
    input:not([type=checkbox]), select, button { font: inherit; border: 1px solid var(--border); border-radius: .4rem; padding: .45rem; background: var(--bg-card); color: var(--text-primary); }
    button { cursor: pointer; text-align: left; } button:disabled { opacity: .5; cursor: default; }
    button.primary { border-color: var(--accent); color: var(--accent); font-weight: 600; }
    a { color: var(--accent); overflow-wrap: anywhere; } p.error { color: var(--danger); }
  `],
})
export class ConnectorSetupCardComponent {
  readonly payload = input.required<AgentPromptPayload>();
  readonly chatId = input<string | null>(null);
  readonly answer = output<AgentPromptResponse>();
  private readonly api = inject(MCPServerService);
  private readonly destroyRef = inject(DestroyRef);
  readonly allowed = toSignal(inject(AccessGate).hasAccess(), { initialValue: false });
  readonly busy = signal(false);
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
  readonly verified = signal(false);
  readonly toolCount = signal(0);
  readonly canCreate = computed(() => this.mode() === 'header' ||
    (this.manual() ? !!(this.authUrl().trim() && this.tokenUrl().trim() && this.clientId().trim()) :
      !!this.discovery() && (this.discovery()?.registration !== 'manual' || !!this.clientId().trim())));

  changeMode(mode: 'oauth' | 'header'): void {
    this.mode.set(mode);
    this.error.set('');
    this.token.set('');
    this.secret.set('');
  }

  private async run(task: () => Promise<void>): Promise<void> {
    if (this.destroyRef.destroyed || this.busy() || !this.allowed() || !this.chatId()) return;
    this.busy.set(true);
    this.error.set('');
    try {
      await task();
    } catch {
      // Do not display raw provider errors that might reflect credentials.
      this.error.set('The request failed. Check the address and sign-in settings, retry, or use full connector settings.');
    } finally {
      this.busy.set(false);
    }
  }

  async findExisting(): Promise<void> {
    await this.run(async () => {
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
    if (this.busy() || !this.allowed() || !this.chatId() || !this.existing().some(item => item.id === server.id)) return;
    this.saved.set(server);
    this.token.set('');
    this.secret.set('');
  }

  async discover(): Promise<void> {
    this.discovery.set(null);
    await this.run(async () => {
      this.discovery.set(await firstValueFrom(this.api.discoverOAuth(this.payload().url!)));
    });
  }

  async loadRedirect(): Promise<void> {
    await this.run(async () => {
      this.redirect.set((await firstValueFrom(this.api.getOAuthConfig())).redirect_uri);
    });
  }

  async create(): Promise<void> {
    if (this.saved() || !this.canCreate()) return;
    await this.run(async () => {
      const request: CreateMCPServerRequest = {
        name: this.payload().title!, description: this.payload().message!,
        server_url: this.payload().url!, default_enabled: false,
        auth_mode: this.mode(), unattended_writes: 'read_only',
      };
      if (this.mode() === 'header') {
        request.authentication = this.token();
      } else if (this.manual()) {
        Object.assign(request, {
          oauth_auth_url: this.authUrl().trim(), oauth_token_url: this.tokenUrl().trim(),
          oauth_client_id: this.clientId().trim(), oauth_client_secret: this.secret(),
          oauth_scopes: this.scopes().trim().split(/\s+/).filter(Boolean), oauth_pkce_policy: 'required',
        });
      } else {
        request.oauth_auto = true;
        if (this.discovery()?.registration === 'manual') {
          request.oauth_client_id = this.clientId().trim();
          request.oauth_client_secret = this.secret();
        }
      }
      this.saved.set(await firstValueFrom(this.api.createMCPServer(request)));
      this.token.set('');
      this.secret.set('');
    });
  }

  async prepareSignIn(): Promise<void> {
    this.signInUrl.set('');
    this.verified.set(false);
    await this.run(async () => {
      const server = this.saved();
      if (server?.auth_mode !== 'oauth') return;
      const { authorization_url } = await firstValueFrom(this.api.startOAuth(server.id, { redirect_after: window.location.href }));
      const url = new URL(authorization_url);
      if (url.protocol !== 'https:' || url.username || url.password) throw new Error('Unsafe authorization URL');
      this.signInUrl.set(url.href);
    });
  }

  async test(): Promise<void> {
    this.verified.set(false);
    await this.run(async () => {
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
    const id = this.chatId();
    const server = this.saved();
    if (!id || !server || !this.verified()) return;
    await this.run(async () => {
      const active = await firstValueFrom(this.api.listActiveForChat(id));
      if (this.destroyRef.destroyed || this.chatId() !== id) return;
      if (!active.some(item => item.id === server.id)) {
        await firstValueFrom(this.api.addToChat(id, server.id));
      }
      if (!this.destroyRef.destroyed && this.chatId() === id) this.answer.emit({ action: 'accept' });
    });
  }
}
