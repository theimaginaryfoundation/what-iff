import {
  Component,
  DOCUMENT,
  ElementRef,
  OnInit,
  computed,
  effect,
  inject,
  signal,
  viewChild,
  ChangeDetectionStrategy,
} from '@angular/core';
import { CommonModule } from '@angular/common';
import { FormsModule } from '@angular/forms';
import { TooltipDirective } from '../../shared/ui/tooltip/tooltip.directive';
import { HelpHintComponent } from '../../shared/ui/help-hint/help-hint.component';
import { Subscription } from 'rxjs';
import { ActivatedRoute } from '@angular/router';
import { ConfirmationService } from '../../core/services/confirmation.service';
import { MCPServerService } from '../../core/services/mcp-server.service';
import { RitualService } from '../../core/services/ritual.service';
import {
  MCPServer,
  CreateMCPServerRequest,
  UpdateMCPServerRequest,
  TestMCPServerConnectionRequest,
  TestMCPServerConnectionResponse,
  MCPServerOAuthDiscovery,
  MCPUnattendedWrites,
} from '../../core/models/mcp-server.model';
import { apiErrorMessage, hasErrorCode } from '../../core/utils/api-error.helpers';
import { writeTextToClipboard } from '../../core/utils/clipboard.helpers';
import { loadAllPages } from '../../core/utils/load-all-pages';
import { Ritual } from '../../core/models/ritual.model';
import { EntityMarketplaceOutletComponent } from '../../extensions/entity-marketplace-outlet.component';
import { MarketplaceBrowseLinkComponent } from '../../extensions/marketplace-browse-link.component';
import { CheckboxComponent } from '../../shared/ui/checkbox/checkbox.component';
import { ButtonComponent } from '../../shared/ui/button/button.component';
import { IconButtonComponent } from '../../shared/ui/icon-button/icon-button.component';
import { TrashIconComponent } from '../../shared/ui/icons/icons';
import { formatFixedArguments, parseFixedArguments } from './fixed-arguments.helpers';
import {
  CustomHeaderRow,
  MAX_CUSTOM_HEADERS,
  customHeadersError,
  customHeadersPayload,
  rowsFromSavedNames,
} from './custom-headers.helpers';

@Component({
  selector: 'app-integrations-connectors-tab',
  standalone: true,
  imports: [
    ButtonComponent,
    CheckboxComponent,
    IconButtonComponent,
    TrashIconComponent,
    CommonModule,
    FormsModule,
    HelpHintComponent,
    TooltipDirective,
    EntityMarketplaceOutletComponent,
    MarketplaceBrowseLinkComponent,
  ],
  changeDetection: ChangeDetectionStrategy.Eager,
  templateUrl: './integrations-connectors-tab.component.html',
})
export class IntegrationsConnectorsTabComponent implements OnInit {
  private confirmationService = inject(ConfirmationService);
  private mcpServerService = inject(MCPServerService);
  private ritualService = inject(RitualService);
  private route = inject(ActivatedRoute);
  private document = inject(DOCUMENT);
  private readonly formHeading = viewChild<ElementRef<HTMLElement>>('formHeading');

  isLoading = signal(false);
  loadError = signal<string | null>(null);
  private discoveryLoad?: Subscription;
  isSaving = signal(false);
  isTesting = signal(false);
  servers = signal<MCPServer[]>([]);
  totalCount = signal(0);
  search = signal('');
  currentPage = signal(1);
  pageSize = signal(10);
  editingServer = signal<MCPServer | null>(null);

  formName = signal('');
  formDescription = signal('');
  formServerURL = signal('');
  formAuthMode = signal<'header' | 'oauth'>('header');
  formAuthentication = signal('');
  formClearAuthentication = signal(false);
  formOAuthAuthURL = signal('');
  formOAuthTokenURL = signal('');
  formOAuthClientID = signal('');
  formOAuthClientSecret = signal('');
  formClearOAuthClientSecret = signal(false);
  formOAuthScopes = signal('');
  formOAuthPKCEPolicy = signal<'required' | 'supported' | 'not_supported'>('supported');
  /**
   * How the OAuth sign-in is set up: read from the server (issue #517), or typed in. New
   * connectors start automatic; a connector set up by hand stays manual until switched.
   */
  formOAuthSetup = signal<'auto' | 'manual'>('auto');
  /** In automatic setup, whether the person has their own client ID to use. */
  formOAuthOwnClient = signal(false);
  discovery = signal<MCPServerOAuthDiscovery | null>(null);
  discoveryState = signal<'idle' | 'checking' | 'found' | 'not_required' | 'failed'>('idle');
  discoveryError = signal('');
  formDefaultEnabled = signal(false);
  formAgentCanEnable = signal(false);
  /** Fixed tool arguments as JSON text (issue #561); blank means none. */
  formFixedArguments = signal('');
  /** What turns nobody is watching may run on this connector (ADR 0x061). */
  formUnattendedWrites = signal<MCPUnattendedWrites>('allow');
  /** Interactive views (MCP Apps) shown for this connector; saved negated as views_disabled. */
  formViewsEnabled = signal(true);
  /** Custom request headers; saved values stay on the server (see CustomHeaderRow). */
  formCustomHeaders = signal<CustomHeaderRow[]>([]);
  readonly maxCustomHeaders = MAX_CUSTOM_HEADERS;
  rituals = signal<Ritual[]>([]);
  selectedRitualIds = signal<string[]>([]);
  testResult = signal<TestMCPServerConnectionResponse | null>(null);
  oauthBanner = signal<{ success: boolean; message: string } | null>(null);
  /** The redirect_uri to register with OAuth providers, read from this server's config. */
  oauthRedirectUri = signal<string | null>(null);
  oauthRedirectUriState = signal<'idle' | 'loading' | 'loaded' | 'error'>('idle');
  redirectUriCopied = signal(false);
  private redirectUriCopiedTimer?: ReturnType<typeof setTimeout>;

  /** Why the fixed-arguments text can't be saved, or empty when it can. */
  fixedArgumentsError = computed(() => {
    const parsed = parseFixedArguments(this.formFixedArguments());
    return parsed.ok ? '' : parsed.error;
  });

  /** Why the custom headers can't be saved, or empty when they can. */
  customHeadersError = computed(() => customHeadersError(this.formCustomHeaders()));

  /** Whether any header row still stands for a saved value, to explain the empty field. */
  hasSavedCustomHeader = computed(() => this.formCustomHeaders().some(row => !!row.savedName));

  canSave = computed(() => {
    return (
      this.fixedArgumentsError() === '' &&
      this.customHeadersError() === '' &&
      this.formName().trim() !== '' &&
      this.formDescription().trim() !== '' &&
      this.formServerURL().trim() !== '' &&
      !this.isSaving()
    );
  });

  /** An OAuth connector can be tested once it is signed in, with its token. */
  canTestOAuth = computed(() => {
    const editing = this.editingServer();
    return (
      !!editing && editing.auth_mode === 'oauth' && !!editing.oauth_has_access_token && this.formServerURL().trim() === editing.server_url
    );
  });

  canTest = computed(() => {
    return (
      (this.formAuthMode() !== 'oauth' || this.canTestOAuth()) &&
      this.formServerURL().trim() !== '' &&
      !this.isTesting() &&
      !this.isSaving()
    );
  });

  /** Whether the client ID and secret fields show in automatic setup. */
  showOwnClientFields = computed(() => this.formOAuthOwnClient() || this.discovery()?.registration === 'manual');

  /** Whether the redirect URI shows: someone may have to register it with a provider. */
  showRedirectUri = computed(() => this.formOAuthSetup() === 'manual' || this.showOwnClientFields());

  constructor() {
    // Fetched the first time the OAuth fields show, so header-token-only users never ask.
    effect(() => {
      if (this.formAuthMode() === 'oauth' && this.oauthRedirectUriState() === 'idle') {
        this.loadOAuthRedirectUri();
      }
    });
  }

  ngOnInit(): void {
    const status = this.route.snapshot.queryParamMap.get('oauth_status');
    const message = this.route.snapshot.queryParamMap.get('oauth_message');
    if (status === 'success' || status === 'error') {
      this.oauthBanner.set({
        success: status === 'success',
        message: message?.trim() || (status === 'success' ? 'Connector authenticated successfully.' : 'Connector authentication failed.'),
      });
    }
    this.loadServers();
    this.loadRituals();
  }

  loadRituals(): void {
    loadAllPages((page, limit) => this.ritualService.listRituals(page, limit)).subscribe({
      next: rituals => this.rituals.set(rituals),
      error: () => this.rituals.set([]),
    });
  }

  loadServers(): void {
    this.isLoading.set(true);
    this.loadError.set(null);
    this.mcpServerService
      .listMCPServers(this.currentPage(), this.pageSize(), {
        search: this.search().trim() || undefined,
      })
      .subscribe({
        next: response => {
          this.servers.set(response.results || []);
          this.totalCount.set(response.total_count || 0);
          this.isLoading.set(false);
        },
        error: err => {
          this.isLoading.set(false);
          this.loadError.set(apiErrorMessage(err, 'Could not load your connectors.'));
          this.servers.set([]);
          this.totalCount.set(0);
        },
      });
  }

  onSearch(): void {
    this.currentPage.set(1);
    this.loadServers();
  }

  onPageChange(page: number): void {
    this.currentPage.set(page);
    this.loadServers();
  }

  startCreate(): void {
    this.editingServer.set(null);
    this.formName.set('');
    this.formDescription.set('');
    this.formServerURL.set('');
    this.formAuthMode.set('header');
    this.formAuthentication.set('');
    this.formClearAuthentication.set(false);
    this.formOAuthAuthURL.set('');
    this.formOAuthTokenURL.set('');
    this.formOAuthClientID.set('');
    this.formOAuthClientSecret.set('');
    this.formClearOAuthClientSecret.set(false);
    this.formOAuthScopes.set('');
    this.formOAuthPKCEPolicy.set('supported');
    this.formOAuthSetup.set('auto');
    this.formOAuthOwnClient.set(false);
    this.clearDiscovery();
    this.formDefaultEnabled.set(false);
    this.formAgentCanEnable.set(false);
    this.formFixedArguments.set('');
    this.setConnectorSettingsFor(null);
    this.selectedRitualIds.set([]);
    this.clearTestResult();
  }

  /** Loads the settings of ADR 0x061 into the form; null for a new connector's defaults. */
  private setConnectorSettingsFor(server: MCPServer | null): void {
    this.formUnattendedWrites.set(server?.unattended_writes ?? 'allow');
    this.formViewsEnabled.set(!server?.views_disabled);
    this.formCustomHeaders.set(rowsFromSavedNames(server?.custom_header_names));
  }

  addCustomHeader(): void {
    if (this.formCustomHeaders().length >= MAX_CUSTOM_HEADERS) return;
    this.formCustomHeaders.update(rows => [...rows, { name: '', value: '' }]);
    this.onFormValueChange();
  }

  removeCustomHeader(index: number): void {
    this.formCustomHeaders.update(rows => rows.filter((_, i) => i !== index));
    this.onFormValueChange();
  }

  updateCustomHeader(index: number, field: 'name' | 'value', text: string): void {
    this.formCustomHeaders.update(rows => rows.map((row, i) => (i === index ? { ...row, [field]: text } : row)));
    this.onFormValueChange();
  }

  startEdit(server: MCPServer): void {
    this.mcpServerService.getMCPServer(server.id).subscribe({
      next: full => {
        this.editingServer.set(full);
        this.formName.set(full.name);
        this.formDescription.set(full.description);
        this.formServerURL.set(full.server_url);
        this.formAuthMode.set((full.auth_mode || 'header') as 'header' | 'oauth');
        this.formAuthentication.set('');
        this.formClearAuthentication.set(false);
        this.formOAuthAuthURL.set(full.oauth_auth_url || '');
        this.formOAuthTokenURL.set(full.oauth_token_url || '');
        this.formOAuthClientID.set(full.oauth_client_id || '');
        this.formOAuthClientSecret.set('');
        this.formClearOAuthClientSecret.set(false);
        this.formOAuthScopes.set((full.oauth_scopes || []).join(' '));
        this.formOAuthPKCEPolicy.set((full.oauth_pkce_policy || 'supported') as 'required' | 'supported' | 'not_supported');
        this.setOAuthSetupFor(full);
        this.formDefaultEnabled.set(full.default_enabled);
        this.formAgentCanEnable.set(!!full.agent_can_enable);
        this.formFixedArguments.set(formatFixedArguments(full.fixed_arguments));
        this.setConnectorSettingsFor(full);
        this.selectedRitualIds.set(full.ritual_ids ? [...full.ritual_ids] : []);
        this.clearTestResult();
        this.revealForm();
      },
      error: () => {
        this.editingServer.set(server);
        this.formName.set(server.name);
        this.formDescription.set(server.description);
        this.formServerURL.set(server.server_url);
        this.formAuthMode.set((server.auth_mode || 'header') as 'header' | 'oauth');
        this.formAuthentication.set('');
        this.formClearAuthentication.set(false);
        this.formOAuthAuthURL.set(server.oauth_auth_url || '');
        this.formOAuthTokenURL.set(server.oauth_token_url || '');
        this.formOAuthClientID.set(server.oauth_client_id || '');
        this.formOAuthClientSecret.set('');
        this.formClearOAuthClientSecret.set(false);
        this.formOAuthScopes.set((server.oauth_scopes || []).join(' '));
        this.formOAuthPKCEPolicy.set((server.oauth_pkce_policy || 'supported') as 'required' | 'supported' | 'not_supported');
        this.setOAuthSetupFor(server);
        this.formDefaultEnabled.set(server.default_enabled);
        this.formAgentCanEnable.set(!!server.agent_can_enable);
        this.formFixedArguments.set(formatFixedArguments(server.fixed_arguments));
        this.setConnectorSettingsFor(server);
        this.selectedRitualIds.set(server.ritual_ids ? [...server.ritual_ids] : []);
        this.clearTestResult();
        this.revealForm();
      },
    });
  }

  /**
   * Brings the form into view and moves focus to its heading. On a narrow screen the form is below
   * the list, so without this a tap on Edit changes nothing the person can see (#664).
   */
  private revealForm(): void {
    const heading = this.formHeading()?.nativeElement;
    if (!heading) return;
    const { top, bottom } = heading.getBoundingClientRect();
    if (top < 0 || bottom > window.innerHeight) {
      const reduceMotion = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
      heading.scrollIntoView?.({ block: 'start', behavior: reduceMotion ? 'auto' : 'smooth' });
    }
    heading.focus({ preventScroll: true });
  }

  isRitualSelected(ritualId: string): boolean {
    return this.selectedRitualIds().includes(ritualId);
  }

  toggleRitual(ritualId: string, checked: boolean): void {
    const next = new Set(this.selectedRitualIds());
    if (checked) {
      next.add(ritualId);
    } else {
      next.delete(ritualId);
    }
    this.selectedRitualIds.set([...next]);
  }

  onAuthenticationChange(value: string): void {
    this.formAuthentication.set(value);
    this.formClearAuthentication.set(false);
    this.clearTestResult();
  }

  unsetAuthenticationToken(): void {
    this.formAuthentication.set('');
    this.formClearAuthentication.set(true);
    this.clearTestResult();
  }

  unsetOAuthClientSecret(): void {
    this.formOAuthClientSecret.set('');
    this.formClearOAuthClientSecret.set(true);
    this.clearTestResult();
  }

  loadOAuthRedirectUri(): void {
    this.oauthRedirectUriState.set('loading');
    this.mcpServerService.getOAuthConfig().subscribe({
      next: config => {
        const uri = config?.redirect_uri?.trim();
        this.oauthRedirectUri.set(uri || null);
        this.oauthRedirectUriState.set(uri ? 'loaded' : 'error');
      },
      error: () => this.oauthRedirectUriState.set('error'),
    });
  }

  async copyRedirectUri(): Promise<void> {
    const uri = this.oauthRedirectUri();
    if (!uri) return;
    if (!(await writeTextToClipboard(this.document, uri))) {
      await this.confirmationService.alert({
        message: 'Unable to copy automatically. Please select the redirect URI and copy it manually.',
        type: 'warning',
      });
      return;
    }
    this.redirectUriCopied.set(true);
    clearTimeout(this.redirectUriCopiedTimer);
    this.redirectUriCopiedTimer = setTimeout(() => this.redirectUriCopied.set(false), 2000);
  }

  onFormValueChange(): void {
    this.clearTestResult();
  }

  /** The connector URL changed: what was read from the old one no longer applies. */
  onServerURLChange(value: string): void {
    this.formServerURL.set(value);
    this.clearDiscovery();
    this.clearTestResult();
  }

  setOAuthSetup(setup: 'auto' | 'manual'): void {
    this.formOAuthSetup.set(setup);
    this.clearTestResult();
  }

  /**
   * Reads how to sign in to the connector from its server, to show before saving. Saving reads
   * it again (and registers a client), so this is a preview, not a step the save depends on.
   */
  checkOAuth(): void {
    const url = this.formServerURL().trim();
    if (!url || this.discoveryState() === 'checking') return;
    this.discoveryState.set('checking');
    this.discoveryError.set('');
    this.discovery.set(null);
    this.discoveryLoad = this.mcpServerService.discoverOAuth(url).subscribe({
      next: d => {
        this.discovery.set(d);
        this.discoveryState.set('found');
      },
      error: err => {
        if (hasErrorCode(err, 'mcp_oauth_not_required')) {
          this.discoveryState.set('not_required');
        } else {
          this.discoveryState.set('failed');
        }
        this.discoveryError.set(apiErrorMessage(err, "Couldn't read this server's sign-in settings."));
      },
    });
  }

  /** The server needs no sign-in: back to a header token, which may be left empty. */
  useHeaderAuth(): void {
    this.formAuthMode.set('header');
    this.clearDiscovery();
  }

  registrationNote(d: MCPServerOAuthDiscovery): string {
    switch (d.registration) {
      case 'metadata_document':
        return 'WhatIff identifies itself to this server with its own client description. Nothing to register.';
      case 'dynamic':
        return 'WhatIff registers itself with this server when you save. Nothing to set up.';
      default:
        return "This server can't register WhatIff by itself. Register an OAuth app with the provider, using the redirect URI below, and enter its client ID.";
    }
  }

  test(): void {
    if (!this.canTest()) return;

    this.isTesting.set(true);
    this.clearTestResult();
    const payload = this.buildTestPayload();

    this.mcpServerService.testMCPServerConnection(payload).subscribe({
      next: result => {
        this.isTesting.set(false);
        this.testResult.set(result);
      },
      error: error => {
        this.isTesting.set(false);
        this.testResult.set({
          pass: false,
          tool_count: 0,
          message: error?.message || 'Connection test failed.',
        });
      },
    });
  }

  async save(): Promise<void> {
    if (!this.canSave()) return;

    this.isSaving.set(true);
    const editing = this.editingServer();
    const request$ = editing
      ? (() => {
          const payload: UpdateMCPServerRequest = {
            name: this.formName().trim(),
            description: this.formDescription().trim(),
            server_url: this.formServerURL().trim(),
            auth_mode: this.formAuthMode(),
            authentication: this.formClearAuthentication() ? null : this.formAuthentication(),
            default_enabled: this.formDefaultEnabled(),
            agent_can_enable: this.formAgentCanEnable(),
            fixed_arguments: this.fixedArgumentsValue(),
            unattended_writes: this.formUnattendedWrites(),
            views_disabled: !this.formViewsEnabled(),
            custom_headers: customHeadersPayload(this.formCustomHeaders()),
            ritual_ids: [...this.selectedRitualIds()],
            ...(this.autoOAuthOnUpdate(editing)
              ? {
                  ...this.autoOAuthFields(),
                  ...(this.showOwnClientFields() && this.formClearOAuthClientSecret() ? { oauth_client_secret: null } : {}),
                }
              : {
                  oauth_auth_url: this.formOAuthAuthURL().trim() || undefined,
                  oauth_token_url: this.formOAuthTokenURL().trim() || undefined,
                  oauth_client_id: this.formOAuthClientID().trim() || undefined,
                  oauth_client_secret: this.formClearOAuthClientSecret() ? null : this.formOAuthClientSecret().trim() || undefined,
                  oauth_scopes: this.formOAuthScopes().trim() === '' ? [] : this.formOAuthScopes().trim().split(/\s+/),
                  oauth_pkce_policy: this.formOAuthPKCEPolicy(),
                }),
          };
          return this.mcpServerService.updateMCPServer(editing.id, payload);
        })()
      : (() => {
          const payload: CreateMCPServerRequest = {
            name: this.formName().trim(),
            description: this.formDescription().trim(),
            server_url: this.formServerURL().trim(),
            auth_mode: this.formAuthMode(),
            authentication: this.formAuthentication(),
            default_enabled: this.formDefaultEnabled(),
            agent_can_enable: this.formAgentCanEnable(),
            ...(this.fixedArgumentsValue() ? { fixed_arguments: this.fixedArgumentsValue() } : {}),
            // Like fixed_arguments, sent only when not the default.
            ...(this.formUnattendedWrites() !== 'allow' ? { unattended_writes: this.formUnattendedWrites() } : {}),
            ...(!this.formViewsEnabled() ? { views_disabled: true } : {}),
            ...(this.formCustomHeaders().length ? { custom_headers: customHeadersPayload(this.formCustomHeaders()) } : {}),
            ...(this.formAuthMode() === 'oauth' && this.formOAuthSetup() === 'auto'
              ? this.autoOAuthFields()
              : {
                  oauth_auth_url: this.formOAuthAuthURL().trim() || undefined,
                  oauth_token_url: this.formOAuthTokenURL().trim() || undefined,
                  oauth_client_id: this.formOAuthClientID().trim() || undefined,
                  oauth_client_secret: this.formOAuthClientSecret().trim() || undefined,
                  oauth_scopes: this.formOAuthScopes().trim() === '' ? [] : this.formOAuthScopes().trim().split(/\s+/),
                  oauth_pkce_policy: this.formOAuthPKCEPolicy(),
                }),
          };
          return this.mcpServerService.createMCPServer(payload);
        })();

    request$.subscribe({
      next: () => {
        this.isSaving.set(false);
        this.startCreate();
        this.loadServers();
      },
      error: async error => {
        this.isSaving.set(false);
        await this.confirmationService.alert({
          message: error?.message || 'Failed to save connector.',
          type: 'danger',
        });
      },
    });
  }

  async delete(server: MCPServer): Promise<void> {
    const confirmed = await this.confirmationService.confirm({
      title: 'Delete Connector',
      message: `Delete "${server.name}"? This cannot be undone.`,
      type: 'danger',
      confirmText: 'Delete',
      cancelText: 'Cancel',
    });
    if (!confirmed) return;

    this.mcpServerService.deleteMCPServer(server.id).subscribe({
      next: () => {
        // The form has nothing left to save to.
        if (this.editingServer()?.id === server.id) this.startCreate();
        this.loadServers();
      },
      error: async error => {
        await this.confirmationService.alert({
          message: error?.message || 'Failed to delete connector.',
          type: 'danger',
        });
      },
    });
  }

  getTotalPages(): number {
    return Math.max(1, Math.ceil(this.totalCount() / this.pageSize()));
  }

  trackByServerId(index: number, server: MCPServer): string {
    return server.id;
  }

  authActionLabel(server: MCPServer): string {
    if ((server.auth_mode || 'header') !== 'oauth') return '';
    // The server asked for access the sign-in didn't grant (MCPServerStatusNeedsMoreAccess on the
    // server); reconnecting asks for it.
    if (server.status === 'needs_more_access') return 'Reconnect for more access';
    return server.oauth_has_refresh_token || server.oauth_has_access_token ? 'Reauthenticate' : 'Authenticate';
  }

  authenticate(server: MCPServer): void {
    if ((server.auth_mode || 'header') !== 'oauth') return;
    this.mcpServerService.startOAuth(server.id, { redirect_after: window.location.href }).subscribe({
      next: res => {
        if (res.authorization_url) {
          window.location.href = res.authorization_url;
        }
      },
      error: async error => {
        await this.confirmationService.alert({
          message: error?.message || 'Failed to start connector authentication.',
          type: 'danger',
        });
      },
    });
  }

  /** The parsed fixed arguments to send: an object, or null to have none (clears a saved one). */
  private fixedArgumentsValue(): Record<string, unknown> | null {
    const parsed = parseFixedArguments(this.formFixedArguments());
    return parsed.ok ? parsed.value : null;
  }

  private clearTestResult(): void {
    this.testResult.set(null);
  }

  private clearDiscovery(): void {
    // A check still running was for the address or connector the form showed before.
    this.discoveryLoad?.unsubscribe();
    this.discovery.set(null);
    this.discoveryState.set('idle');
    this.discoveryError.set('');
  }

  /** Automatic for a connector whose sign-in was read from its server, manual otherwise. */
  private setOAuthSetupFor(server: MCPServer): void {
    this.formOAuthSetup.set(server.auth_mode !== 'oauth' || server.oauth_issuer ? 'auto' : 'manual');
    this.formOAuthOwnClient.set(server.oauth_client_registration === 'manual' && !!server.oauth_issuer);
    this.clearDiscovery();
  }

  /**
   * Whether an update reads the sign-in from the server again: in automatic setup, when the
   * connector is new to it, its URL changed, or the person checked the server again.
   */
  private autoOAuthOnUpdate(editing: MCPServer): boolean {
    if (this.formAuthMode() !== 'oauth' || this.formOAuthSetup() !== 'auto') return false;
    return (
      editing.auth_mode !== 'oauth' ||
      !editing.oauth_issuer ||
      this.formServerURL().trim() !== editing.server_url ||
      this.discoveryState() === 'found' ||
      this.formOAuthOwnClient() !== (editing.oauth_client_registration === 'manual')
    );
  }

  /** The fields an automatic setup sends: just the flag, and the person's own client if any. */
  private autoOAuthFields(): Partial<CreateMCPServerRequest> {
    const own = this.showOwnClientFields();
    return {
      oauth_auto: true,
      oauth_client_id: own ? this.formOAuthClientID().trim() || undefined : undefined,
      oauth_client_secret: own ? this.formOAuthClientSecret().trim() || undefined : undefined,
    };
  }

  private buildTestPayload(): TestMCPServerConnectionRequest {
    const editing = this.editingServer();
    const payload: TestMCPServerConnectionRequest = {
      server_url: this.formServerURL().trim(),
      auth_mode: this.formAuthMode(),
    };

    if (editing) {
      payload.connector_id = editing.id;
    }
    // Left out, the test uses the saved headers; sent when the form has some or removed them all.
    if (this.formCustomHeaders().length || editing?.custom_header_names?.length) {
      payload.custom_headers = customHeadersPayload(this.formCustomHeaders());
    }

    if (this.formClearAuthentication()) {
      payload.authentication = null;
      return payload;
    }

    const auth = this.formAuthentication().trim();
    if (auth !== '') {
      payload.authentication = auth;
    }

    return payload;
  }
}
