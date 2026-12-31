import type { MockedObject } from 'vitest';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { Subject, of, throwError } from 'rxjs';
import { HttpErrorResponse } from '@angular/common/http';
import { ActivatedRoute, convertToParamMap } from '@angular/router';
import { By } from '@angular/platform-browser';
import { HelpHintComponent } from '../../shared/ui/help-hint/help-hint.component';
import { ConfirmationService } from '../../core/services/confirmation.service';
import { MCPServerService } from '../../core/services/mcp-server.service';
import { RitualService } from '../../core/services/ritual.service';
import { IntegrationsConnectorsTabComponent } from './integrations-connectors-tab.component';
import { replaceForTest } from '../../core/utils/replace-property.test-fixtures';

describe('IntegrationsConnectorsTabComponent', () => {
  let fixture: ComponentFixture<IntegrationsConnectorsTabComponent>;
  let component: IntegrationsConnectorsTabComponent;
  let mcpServerService: Pick<
    MockedObject<MCPServerService>,
    | 'listMCPServers'
    | 'getMCPServer'
    | 'createMCPServer'
    | 'updateMCPServer'
    | 'deleteMCPServer'
    | 'testMCPServerConnection'
    | 'startOAuth'
    | 'getOAuthConfig'
    | 'discoverOAuth'
  >;
  let ritualService: Pick<MockedObject<RitualService>, 'listRituals'>;
  let confirmationService: Pick<MockedObject<ConfirmationService>, 'confirm' | 'alert'>;
  let routeParams: Record<string, string>;

  function makeServer(overrides: Partial<Parameters<typeof component.startEdit>[0]> = {}) {
    return {
      id: '4f36536c-90da-4fc4-91eb-5bb8b0e085f3',
      user_id: '9f01f759-5ed8-421f-a40d-6535db3c4dfa',
      name: 'Tracker',
      description: 'desc',
      server_url: 'https://old.example.com/mcp',
      auth_mode: 'header' as const,
      status: 'active',
      default_enabled: false,
      agent_can_enable: false,
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
      ...overrides,
    };
  }

  beforeEach(async () => {
    routeParams = {};
    mcpServerService = {
      listMCPServers: vi.fn().mockName('MCPServerService.listMCPServers'),
      getMCPServer: vi.fn().mockName('MCPServerService.getMCPServer'),
      createMCPServer: vi.fn().mockName('MCPServerService.createMCPServer'),
      updateMCPServer: vi.fn().mockName('MCPServerService.updateMCPServer'),
      deleteMCPServer: vi.fn().mockName('MCPServerService.deleteMCPServer'),
      testMCPServerConnection: vi.fn().mockName('MCPServerService.testMCPServerConnection'),
      startOAuth: vi.fn().mockName('MCPServerService.startOAuth'),
      getOAuthConfig: vi.fn().mockName('MCPServerService.getOAuthConfig'),
      discoverOAuth: vi.fn().mockName('MCPServerService.discoverOAuth'),
    };
    mcpServerService.getOAuthConfig.mockReturnValue(of({ redirect_uri: 'https://api.example.com/api/mcp-servers/oauth/callback' }));
    mcpServerService.listMCPServers.mockReturnValue(of({ results: [], total_count: 0, page: 1 }));
    mcpServerService.testMCPServerConnection.mockReturnValue(of({ pass: true, tool_count: 2, message: 'ok' }));
    ritualService = {
      listRituals: vi.fn().mockName('RitualService.listRituals'),
    };
    ritualService.listRituals.mockReturnValue(of({ results: [], total_count: 0, page: 1 }));

    confirmationService = {
      confirm: vi.fn().mockName('ConfirmationService.confirm'),
      alert: vi.fn().mockName('ConfirmationService.alert'),
    };
    confirmationService.confirm.mockResolvedValue(true);
    confirmationService.alert.mockResolvedValue();

    await TestBed.configureTestingModule({
      imports: [IntegrationsConnectorsTabComponent],
      providers: [
        provideZonelessChangeDetection(),
        { provide: MCPServerService, useValue: mcpServerService },
        { provide: RitualService, useValue: ritualService },
        { provide: ConfirmationService, useValue: confirmationService },
        {
          provide: ActivatedRoute,
          useValue: {
            get snapshot() {
              return { queryParamMap: convertToParamMap(routeParams) };
            },
          },
        },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(IntegrationsConnectorsTabComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
  });

  it('tests connection with unsaved create form values', () => {
    component.formServerURL.set('https://example.com/mcp');
    component.formAuthentication.set('Bearer token');

    component.test();

    expect(mcpServerService.testMCPServerConnection).toHaveBeenCalledWith({
      server_url: 'https://example.com/mcp',
      auth_mode: 'header',
      authentication: 'Bearer token',
    });
    expect(component.testResult()?.pass).toBe(true);
    expect(component.testResult()?.tool_count).toBe(2);
  });

  it('uses connector_id fallback when editing and auth is omitted', () => {
    component.editingServer.set(makeServer());
    component.formServerURL.set('https://new.example.com/mcp');
    component.formAuthentication.set('');
    component.formClearAuthentication.set(false);

    component.test();

    expect(mcpServerService.testMCPServerConnection).toHaveBeenCalledWith({
      server_url: 'https://new.example.com/mcp',
      auth_mode: 'header',
      connector_id: '4f36536c-90da-4fc4-91eb-5bb8b0e085f3',
    });
  });

  it('sends explicit null auth when token is being unset', () => {
    component.editingServer.set(
      makeServer({
        id: 'dd57f6cf-37af-4e71-87bb-6a7f1d5b8979',
        server_url: 'https://mail.example.com/mcp',
      }),
    );
    component.formServerURL.set('https://mail.example.com/mcp');
    component.formClearAuthentication.set(true);

    component.test();

    expect(mcpServerService.testMCPServerConnection).toHaveBeenCalledWith({
      server_url: 'https://mail.example.com/mcp',
      auth_mode: 'header',
      connector_id: 'dd57f6cf-37af-4e71-87bb-6a7f1d5b8979',
      authentication: null,
    });
  });

  it('maps test errors to a failed test result state', () => {
    mcpServerService.testMCPServerConnection.mockReturnValue(throwError(() => new Error('auth failed')));
    component.formServerURL.set('https://bad.example.com/mcp');

    component.test();

    expect(component.testResult()).toEqual({
      pass: false,
      tool_count: 0,
      message: 'auth failed',
    });
  });

  it('disables test for oauth mode', () => {
    component.formAuthMode.set('oauth');
    component.formServerURL.set('https://example.com/mcp');
    component.test();
    expect(mcpServerService.testMCPServerConnection).not.toHaveBeenCalled();
  });

  it('shows oauth status banner from query params', () => {
    routeParams = { oauth_status: 'error', oauth_message: 'bad creds' };
    fixture = TestBed.createComponent(IntegrationsConnectorsTabComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
    expect(component.oauthBanner()).toEqual({ success: false, message: 'bad creds' });
  });

  it('falls back to default oauth success message when blank', () => {
    routeParams = { oauth_status: 'success', oauth_message: '   ' };
    fixture = TestBed.createComponent(IntegrationsConnectorsTabComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
    expect(component.oauthBanner()).toEqual({
      success: true,
      message: 'Connector authenticated successfully.',
    });
  });

  it('handles load servers error path', () => {
    mcpServerService.listMCPServers.mockReturnValueOnce(throwError(() => new Error('boom')));
    component.loadServers();
    expect(component.isLoading()).toBe(false);
    expect(component.servers()).toEqual([]);
    expect(component.totalCount()).toBe(0);
  });

  it('resets form values when starting create', () => {
    component.editingServer.set(makeServer());
    component.formName.set('x');
    component.formDescription.set('y');
    component.formServerURL.set('https://z');
    component.formAuthentication.set('token');
    component.formClearAuthentication.set(true);
    component.formOAuthClientSecret.set('secret');
    component.formClearOAuthClientSecret.set(true);
    component.testResult.set({ pass: true, tool_count: 1, message: 'ok' });
    component.selectedRitualIds.set(['r1']);

    component.startCreate();

    expect(component.editingServer()).toBeNull();
    expect(component.formName()).toBe('');
    expect(component.formAuthMode()).toBe('header');
    expect(component.formClearAuthentication()).toBe(false);
    expect(component.formClearOAuthClientSecret()).toBe(false);
    expect(component.selectedRitualIds()).toEqual([]);
    expect(component.testResult()).toBeNull();
  });

  it('prefers full server details when startEdit get succeeds', () => {
    mcpServerService.getMCPServer.mockReturnValueOnce(
      of(
        makeServer({
          auth_mode: 'oauth',
          oauth_auth_url: 'https://auth.example.com',
          oauth_token_url: 'https://token.example.com',
          oauth_client_id: 'id',
          oauth_scopes: ['openid', 'email'],
          oauth_pkce_policy: 'required',
          default_enabled: true,
          agent_can_enable: true,
          ritual_ids: ['r1'],
        }),
      ),
    );

    component.startEdit(makeServer({ name: 'summary' }));

    expect(component.editingServer()?.name).toBe('Tracker');
    expect(component.formAuthMode()).toBe('oauth');
    expect(component.formOAuthScopes()).toBe('openid email');
    expect(component.formOAuthPKCEPolicy()).toBe('required');
    expect(component.formOAuthSetup()).toBe('manual');
    expect(component.formDefaultEnabled()).toBe(true);
    expect(component.formAgentCanEnable()).toBe(true);
    expect(component.selectedRitualIds()).toEqual(['r1']);
  });

  it('falls back to summary server when get fails in startEdit', () => {
    mcpServerService.getMCPServer.mockReturnValueOnce(throwError(() => new Error('nope')));
    const summary = makeServer({ name: 'summary fallback' });
    component.startEdit(summary);
    expect(component.editingServer()?.name).toBe('summary fallback');
    expect(component.formName()).toBe('summary fallback');
  });

  it('brings the form into view and focuses it when editing starts', () => {
    const heading = fixture.nativeElement.querySelector('[data-testid=connector-form-heading]') as HTMLElement;
    const scroll = vi.fn();
    heading.scrollIntoView = scroll;
    const rect = vi.spyOn(heading, 'getBoundingClientRect');
    document.body.appendChild(fixture.nativeElement);
    mcpServerService.getMCPServer.mockReturnValue(of(makeServer()));

    rect.mockReturnValue({ top: 100, bottom: 120 } as DOMRect);
    component.startEdit(makeServer());
    expect(scroll).not.toHaveBeenCalled();
    expect(document.activeElement).toBe(heading);

    rect.mockReturnValue({ top: 5000, bottom: 5020 } as DOMRect);
    component.startEdit(makeServer());
    expect(scroll).toHaveBeenCalledOnce();
  });

  it('toggles rituals and reports ritual selection', () => {
    component.toggleRitual('r1', true);
    component.toggleRitual('r2', true);
    component.toggleRitual('r1', false);
    expect(component.selectedRitualIds()).toEqual(['r2']);
    expect(component.isRitualSelected('r2')).toBe(true);
    expect(component.isRitualSelected('r1')).toBe(false);
  });

  it('clears test result on auth and form changes', () => {
    component.testResult.set({ pass: true, tool_count: 1, message: 'ok' });
    component.onAuthenticationChange('abc');
    expect(component.formAuthentication()).toBe('abc');
    expect(component.formClearAuthentication()).toBe(false);
    expect(component.testResult()).toBeNull();

    component.testResult.set({ pass: true, tool_count: 1, message: 'ok' });
    component.unsetAuthenticationToken();
    expect(component.formClearAuthentication()).toBe(true);
    expect(component.testResult()).toBeNull();

    component.formOAuthClientSecret.set('secret');
    component.testResult.set({ pass: true, tool_count: 1, message: 'ok' });
    component.unsetOAuthClientSecret();
    expect(component.formClearOAuthClientSecret()).toBe(true);
    expect(component.testResult()).toBeNull();

    component.testResult.set({ pass: true, tool_count: 1, message: 'ok' });
    component.onFormValueChange();
    expect(component.testResult()).toBeNull();
  });

  it('saves create payload and reloads list on success', async () => {
    mcpServerService.createMCPServer.mockReturnValueOnce(of(makeServer()));
    component.formName.set(' Name ');
    component.formDescription.set(' Desc ');
    component.formServerURL.set(' https://new.example.com/mcp ');
    component.formAuthentication.set('token');
    component.formDefaultEnabled.set(true);
    component.formOAuthScopes.set('openid profile');

    await component.save();

    expect(mcpServerService.createMCPServer).toHaveBeenCalledWith({
      name: 'Name',
      description: 'Desc',
      server_url: 'https://new.example.com/mcp',
      auth_mode: 'header',
      authentication: 'token',
      default_enabled: true,
      agent_can_enable: false,
      oauth_auth_url: undefined,
      oauth_token_url: undefined,
      oauth_client_id: undefined,
      oauth_client_secret: undefined,
      oauth_scopes: ['openid', 'profile'],
      oauth_pkce_policy: 'supported',
    });
    expect(component.formName()).toBe('');
    expect(component.isSaving()).toBe(false);
  });

  it('sends fixed arguments on create only when set, and refuses invalid JSON', async () => {
    mcpServerService.createMCPServer.mockReturnValueOnce(of(makeServer()));
    component.formName.set('n');
    component.formDescription.set('d');
    component.formServerURL.set('https://new.example.com/mcp');

    component.formFixedArguments.set('[1]');
    expect(component.fixedArgumentsError()).toContain('JSON object');
    expect(component.canSave()).toBe(false);
    await component.save();
    expect(mcpServerService.createMCPServer).not.toHaveBeenCalled();

    component.formFixedArguments.set('{"meta":{"profile":"https://p.example/x.json"}}');
    expect(component.fixedArgumentsError()).toBe('');
    await component.save();
    expect(mcpServerService.createMCPServer.mock.calls[0][0]).toMatchObject({
      fixed_arguments: { meta: { profile: 'https://p.example/x.json' } },
    });
  });

  it('loads saved fixed arguments into the form and clears them with null on update', async () => {
    mcpServerService.getMCPServer.mockReturnValueOnce(of(makeServer({ id: 'fx-id', fixed_arguments: { tenant: 't-1' } })));
    component.startEdit(makeServer({ id: 'fx-id' }));
    expect(JSON.parse(component.formFixedArguments())).toEqual({ tenant: 't-1' });

    mcpServerService.updateMCPServer.mockReturnValueOnce(of(makeServer()));
    component.formFixedArguments.set('');
    await component.save();
    expect(mcpServerService.updateMCPServer.mock.calls[0][1]).toMatchObject({ fixed_arguments: null });
  });

  it('creates with the connector settings, sending header values only once', async () => {
    mcpServerService.createMCPServer.mockReturnValueOnce(of(makeServer()));
    component.formName.set('n');
    component.formDescription.set('d');
    component.formServerURL.set('https://new.example.com/mcp');
    expect(component.formUnattendedWrites()).toBe('allow');
    expect(component.formViewsEnabled()).toBe(true);

    component.formUnattendedWrites.set('read_only');
    component.formViewsEnabled.set(false);
    component.addCustomHeader();
    component.updateCustomHeader(0, 'name', 'Authorization');
    component.updateCustomHeader(0, 'value', 'k');
    expect(component.customHeadersError()).toContain('authentication token');
    expect(component.canSave()).toBe(false);

    component.updateCustomHeader(0, 'name', 'X-Api-Key');
    expect(component.canSave()).toBe(true);
    await component.save();
    expect(mcpServerService.createMCPServer.mock.calls[0][0]).toMatchObject({
      unattended_writes: 'read_only',
      views_disabled: true,
      custom_headers: [{ name: 'X-Api-Key', value: 'k' }],
    });
  });

  it('loads saved settings and keeps saved header values without knowing them', async () => {
    mcpServerService.getMCPServer.mockReturnValueOnce(
      of(
        makeServer({
          id: 'hd-id',
          unattended_writes: 'non_destructive',
          views_disabled: true,
          custom_header_names: ['X-Api-Key', 'X-Tenant'],
        }),
      ),
    );
    component.startEdit(makeServer({ id: 'hd-id' }));
    expect(component.formUnattendedWrites()).toBe('non_destructive');
    expect(component.formViewsEnabled()).toBe(false);
    expect(component.formCustomHeaders().map(r => r.name)).toEqual(['X-Api-Key', 'X-Tenant']);

    component.removeCustomHeader(1);
    mcpServerService.updateMCPServer.mockReturnValueOnce(of(makeServer()));
    await component.save();
    expect(mcpServerService.updateMCPServer.mock.calls[0][1]).toMatchObject({
      unattended_writes: 'non_destructive',
      views_disabled: true,
      custom_headers: [{ name: 'X-Api-Key' }],
    });
  });

  it('saves update payload with explicit null token clears', async () => {
    component.editingServer.set(makeServer({ id: 'edit-id', auth_mode: 'oauth' }));
    mcpServerService.updateMCPServer.mockReturnValueOnce(of(makeServer()));
    component.formOAuthSetup.set('manual'); // as startEdit sets it for settings typed in
    component.formName.set('n');
    component.formDescription.set('d');
    component.formServerURL.set('https://s.example.com/mcp');
    component.formAuthMode.set('oauth');
    component.formClearAuthentication.set(true);
    component.formClearOAuthClientSecret.set(true);
    component.formOAuthScopes.set('a b');
    component.selectedRitualIds.set(['r1', 'r2']);
    component.formAgentCanEnable.set(true);

    await component.save();

    expect(mcpServerService.updateMCPServer).toHaveBeenCalledWith(
      'edit-id',
      expect.objectContaining({
        agent_can_enable: true,
        authentication: null,
        oauth_client_secret: null,
        ritual_ids: ['r1', 'r2'],
        oauth_scopes: ['a', 'b'],
        oauth_pkce_policy: 'supported',
      }),
    );
    expect(component.isSaving()).toBe(false);
  });

  it('alerts when save fails', async () => {
    mcpServerService.createMCPServer.mockReturnValueOnce(throwError(() => new Error('save failed')));
    component.formName.set('n');
    component.formDescription.set('d');
    component.formServerURL.set('https://s.example.com/mcp');

    await component.save();
    await Promise.resolve();

    expect(confirmationService.alert).toHaveBeenCalled();
    expect(component.isSaving()).toBe(false);
  });

  it('does nothing when save is invalid', async () => {
    component.formName.set('');
    await component.save();
    expect(mcpServerService.createMCPServer).not.toHaveBeenCalled();
  });

  it('deletes after confirmation and reloads', async () => {
    mcpServerService.deleteMCPServer.mockReturnValueOnce(of(void 0));
    await component.delete(makeServer({ id: 'deadbeef' }));
    expect(confirmationService.confirm).toHaveBeenCalled();
    expect(mcpServerService.deleteMCPServer).toHaveBeenCalledWith('deadbeef');
  });

  it('does not delete when confirmation is cancelled', async () => {
    confirmationService.confirm.mockResolvedValueOnce(false);
    await component.delete(makeServer());
    expect(mcpServerService.deleteMCPServer).not.toHaveBeenCalled();
  });

  it('alerts when delete fails', async () => {
    mcpServerService.deleteMCPServer.mockReturnValueOnce(throwError(() => new Error('delete failed')));
    await component.delete(makeServer({ id: 'deadbeef' }));
    await Promise.resolve();
    expect(confirmationService.alert).toHaveBeenCalled();
  });

  it('calculates pages and labels auth actions', () => {
    component.totalCount.set(0);
    component.pageSize.set(10);
    expect(component.getTotalPages()).toBe(1);
    component.totalCount.set(25);
    expect(component.getTotalPages()).toBe(3);

    expect(component.authActionLabel(makeServer({ auth_mode: 'header' }))).toBe('');
    expect(
      component.authActionLabel(makeServer({ auth_mode: 'oauth', oauth_has_access_token: false, oauth_has_refresh_token: false })),
    ).toBe('Authenticate');
    expect(component.authActionLabel(makeServer({ auth_mode: 'oauth', oauth_has_access_token: true }))).toBe('Reauthenticate');
    expect(component.authActionLabel(makeServer({ auth_mode: 'oauth', oauth_has_access_token: true, status: 'needs_more_access' }))).toBe(
      'Reconnect for more access',
    );
  });

  it('starts oauth only for oauth connectors', () => {
    const originalHref = window.location.href;
    mcpServerService.startOAuth.mockReturnValueOnce(of({ authorization_url: '' }));
    component.authenticate(makeServer({ auth_mode: 'header' }));
    expect(mcpServerService.startOAuth).not.toHaveBeenCalled();

    component.authenticate(makeServer({ auth_mode: 'oauth', id: 'oauth-id' }));
    expect(mcpServerService.startOAuth).toHaveBeenCalledWith('oauth-id', { redirect_after: originalHref });
  });

  it('fetches the redirect URI only once oauth mode is chosen, and shows it', () => {
    expect(mcpServerService.getOAuthConfig).not.toHaveBeenCalled();

    component.formAuthMode.set('oauth');
    fixture.detectChanges();
    component.formAuthMode.set('header');
    fixture.detectChanges();
    component.formAuthMode.set('oauth');
    component.formOAuthSetup.set('manual'); // the redirect URI is for an app registered by hand
    fixture.detectChanges();

    expect(mcpServerService.getOAuthConfig).toHaveBeenCalledTimes(1);
    expect(component.oauthRedirectUriState()).toBe('loaded');
    const field = fixture.debugElement.query(By.css('[data-testid="oauth-redirect-uri"]'));
    expect(field.nativeElement.textContent.trim()).toBe('https://api.example.com/api/mcp-servers/oauth/callback');
  });

  it('explains when the redirect URI cannot be loaded', () => {
    mcpServerService.getOAuthConfig.mockReturnValueOnce(throwError(() => new Error('nope')));
    component.formAuthMode.set('oauth');
    component.formOAuthSetup.set('manual');
    fixture.detectChanges();

    expect(component.oauthRedirectUriState()).toBe('error');
    expect(fixture.nativeElement.textContent).toContain("Couldn't load this server's redirect URI");
  });

  it('copies the redirect URI', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    replaceForTest(navigator, 'clipboard', { value: { writeText, write: () => Promise.resolve() } });
    component.formAuthMode.set('oauth');
    fixture.detectChanges();

    await component.copyRedirectUri();

    expect(writeText).toHaveBeenCalledWith('https://api.example.com/api/mcp-servers/oauth/callback');
    expect(component.redirectUriCopied()).toBe(true);
  });

  it('copies the redirect URI on a page without the Clipboard API, and shows it for two seconds after the last press', async () => {
    vi.useFakeTimers();
    replaceForTest(navigator, 'clipboard', { value: undefined });
    replaceForTest(document, 'execCommand', { value: vi.fn(() => true) });
    try {
      component.formAuthMode.set('oauth');
      fixture.detectChanges();
      await component.copyRedirectUri();
      vi.advanceTimersByTime(1500);
      await component.copyRedirectUri();
      vi.advanceTimersByTime(1500);
      expect(component.redirectUriCopied()).toBe(true);
      vi.advanceTimersByTime(500);
      expect(component.redirectUriCopied()).toBe(false);
    } finally {
      vi.useRealTimers();
    }
  });

  it('shows the Bearer format as the token placeholder and links hints to the connectors guide', () => {
    const token = fixture.debugElement.query(By.css('input[placeholder="Bearer your-token"]'));
    expect(token).toBeTruthy();

    const hints = fixture.debugElement.queryAll(By.directive(HelpHintComponent));
    const labels = hints.map(h => h.componentInstance.label());
    expect(labels).toContain('How do I enter the token?');
    expect(hints.every(h => h.componentInstance.guide() === 'connectors')).toBe(true);
  });

  it('alerts when oauth start fails', async () => {
    mcpServerService.startOAuth.mockReturnValueOnce(throwError(() => new Error('oauth failed')));
    component.authenticate(makeServer({ auth_mode: 'oauth' }));
    await Promise.resolve();
    expect(confirmationService.alert).toHaveBeenCalled();
  });
  describe('automatic OAuth setup (issue #517)', () => {
    const discovery = {
      resource: 'https://mcp.example.com/mcp',
      issuer: 'https://auth.example.com',
      authorization_endpoint: 'https://auth.example.com/authorize',
      token_endpoint: 'https://auth.example.com/token',
      scopes: ['read', 'offline_access'],
      client_id_metadata_document_supported: true,
      iss_parameter_supported: true,
      registration: 'metadata_document' as const,
    };

    function newOAuthConnector(): void {
      component.startCreate();
      component.formName.set('Files');
      component.formDescription.set('My files');
      component.onServerURLChange('https://mcp.example.com/mcp');
      component.formAuthMode.set('oauth');
    }

    it('starts new OAuth connectors in automatic setup', () => {
      newOAuthConnector();
      expect(component.formOAuthSetup()).toBe('auto');
      expect(component.showRedirectUri()).toBe(false);
    });

    it('saves a new connector with just its URL and oauth_auto', async () => {
      newOAuthConnector();
      component.formOAuthAuthURL.set('https://ignored.example.com'); // left over from manual: not sent
      mcpServerService.createMCPServer.mockReturnValueOnce(of(makeServer()));

      await component.save();

      const payload = mcpServerService.createMCPServer.mock.calls[0][0];
      expect(payload).toMatchObject({ server_url: 'https://mcp.example.com/mcp', auth_mode: 'oauth', oauth_auto: true });
      expect(payload.oauth_auth_url).toBeUndefined();
      expect(payload.oauth_client_id).toBeUndefined();
      expect(payload.oauth_pkce_policy).toBeUndefined();
    });

    it('sends the person’s own client ID when they have one', async () => {
      newOAuthConnector();
      component.formOAuthOwnClient.set(true);
      component.formOAuthClientID.set(' mine ');
      component.formOAuthClientSecret.set('s3cret');
      mcpServerService.createMCPServer.mockReturnValueOnce(of(makeServer()));

      await component.save();

      expect(mcpServerService.createMCPServer.mock.calls[0][0]).toMatchObject({
        oauth_auto: true,
        oauth_client_id: 'mine',
        oauth_client_secret: 's3cret',
      });
    });

    // An empty field keeps the saved secret; only the button removes it.
    it.each([
      ['keeps', undefined],
      ['removes', null],
    ] as const)('%s the saved client secret on a move', async (does, secret) => {
      component.editingServer.set(
        makeServer({ auth_mode: 'oauth', oauth_issuer: 'https://auth.example.com', oauth_client_registration: 'manual' }),
      );
      component.formName.set('Files');
      component.formDescription.set('My files');
      component.formAuthMode.set('oauth');
      component.formOAuthSetup.set('auto');
      component.formOAuthOwnClient.set(true);
      component.formOAuthClientID.set('mine');
      component.onServerURLChange('https://other.example.com/mcp');
      mcpServerService.updateMCPServer.mockReturnValue(of(makeServer()));

      if (does === 'removes') component.unsetOAuthClientSecret();
      await component.save();

      const payload = mcpServerService.updateMCPServer.mock.lastCall![1];
      expect(payload).toMatchObject({ oauth_auto: true, oauth_client_id: 'mine' });
      expect(payload.oauth_client_secret).toBe(secret);
    });

    it('shows what the server says on Check server', () => {
      newOAuthConnector();
      mcpServerService.discoverOAuth.mockReturnValueOnce(of(discovery));
      component.checkOAuth();
      fixture.detectChanges();

      expect(mcpServerService.discoverOAuth).toHaveBeenCalledWith('https://mcp.example.com/mcp');
      expect(component.discoveryState()).toBe('found');
      const box = fixture.debugElement.query(By.css('[data-testid="oauth-discovery"]')).nativeElement as HTMLElement;
      expect(box.textContent).toContain('https://auth.example.com');
      expect(box.textContent).toContain('read offline_access');
      expect(box.textContent).toContain('Nothing to register');
    });

    it('asks for a client ID when the server can’t register WhatIff', () => {
      newOAuthConnector();
      mcpServerService.discoverOAuth.mockReturnValueOnce(of({ ...discovery, registration: 'manual' as const }));
      component.checkOAuth();
      expect(component.showOwnClientFields()).toBe(true);
      expect(component.showRedirectUri()).toBe(true);
    });

    it('offers a header token when the server needs no sign-in', () => {
      newOAuthConnector();
      mcpServerService.discoverOAuth.mockReturnValueOnce(
        throwError(
          () =>
            new HttpErrorResponse({
              status: 422,
              error: { code: 'mcp_oauth_not_required', message: 'This server did not ask for sign-in.' },
            }),
        ),
      );
      component.checkOAuth();
      expect(component.discoveryState()).toBe('not_required');
      expect(component.discoveryError()).toBe('This server did not ask for sign-in.');

      component.useHeaderAuth();
      expect(component.formAuthMode()).toBe('header');
    });

    it('points to manual entry when the settings can’t be read', () => {
      newOAuthConnector();
      mcpServerService.discoverOAuth.mockReturnValueOnce(
        throwError(
          () =>
            new HttpErrorResponse({
              status: 422,
              error: { code: 'mcp_oauth_discovery_failed', message: 'no OAuth metadata' },
            }),
        ),
      );
      component.checkOAuth();
      expect(component.discoveryState()).toBe('failed');
      expect(component.discoveryError()).toBe('no OAuth metadata');
    });

    it('forgets the check when the URL changes', () => {
      newOAuthConnector();
      mcpServerService.discoverOAuth.mockReturnValueOnce(of(discovery));
      component.checkOAuth();
      component.onServerURLChange('https://other.example.com/mcp');
      expect(component.discovery()).toBeNull();
      expect(component.discoveryState()).toBe('idle');
    });

    it('keeps a discovered connector’s sign-in when only its name changes', async () => {
      const discovered = makeServer({
        id: 'edit-id',
        auth_mode: 'oauth' as const,
        server_url: 'https://mcp.example.com/mcp',
        oauth_issuer: 'https://auth.example.com',
        oauth_client_registration: 'dynamic' as const,
        oauth_auth_url: 'https://auth.example.com/authorize',
        oauth_token_url: 'https://auth.example.com/token',
        oauth_client_id: 'dyn-1',
        oauth_pkce_policy: 'required' as const,
      });
      mcpServerService.getMCPServer.mockReturnValueOnce(of(discovered));
      component.startEdit(discovered);
      expect(component.formOAuthSetup()).toBe('auto');
      component.formName.set('Renamed');
      mcpServerService.updateMCPServer.mockReturnValueOnce(of(discovered));

      await component.save();

      const payload = mcpServerService.updateMCPServer.mock.calls[0][1];
      expect(payload.oauth_auto).toBeUndefined();
      expect(payload.oauth_client_id).toBe('dyn-1');
    });

    it('reads a discovered connector’s sign-in again when its URL changes', async () => {
      const discovered = makeServer({
        id: 'edit-id',
        auth_mode: 'oauth' as const,
        server_url: 'https://mcp.example.com/mcp',
        oauth_issuer: 'https://auth.example.com',
        oauth_client_registration: 'dynamic' as const,
      });
      mcpServerService.getMCPServer.mockReturnValueOnce(of(discovered));
      component.startEdit(discovered);
      component.onServerURLChange('https://new.example.com/mcp');
      mcpServerService.updateMCPServer.mockReturnValueOnce(of(discovered));

      await component.save();

      expect(mcpServerService.updateMCPServer.mock.calls[0][1]).toMatchObject({
        server_url: 'https://new.example.com/mcp',
        oauth_auto: true,
      });
    });

    it('lets a signed-in OAuth connector be tested', () => {
      const signedIn = makeServer({
        id: 'edit-id',
        auth_mode: 'oauth' as const,
        oauth_has_access_token: true,
        server_url: 'https://mcp.example.com/mcp',
      });
      component.editingServer.set(signedIn);
      component.formAuthMode.set('oauth');
      component.formServerURL.set('https://mcp.example.com/mcp');
      expect(component.canTest()).toBe(true);

      component.test();
      expect(mcpServerService.testMCPServerConnection).toHaveBeenCalledWith(
        expect.objectContaining({
          connector_id: 'edit-id',
          auth_mode: 'oauth',
        }),
      );
    });
  });

  it('says so when the connectors cannot be loaded, and offers another try', () => {
    mcpServerService.listMCPServers.mockReturnValueOnce(throwError(() => new HttpErrorResponse({ status: 503 })));
    component.loadServers();
    fixture.detectChanges();
    const alert = fixture.nativeElement.querySelector('[role="alert"]') as HTMLElement;
    expect(alert.textContent).toContain('Could not load your connectors.');
    expect(fixture.nativeElement.textContent).not.toContain('No connectors configured.');
    alert.querySelector('button')!.click();
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('[role="alert"]')).toBeNull();
    expect(fixture.nativeElement.textContent).toContain('No connectors configured.');
  });

  it('drops a sign-in check for an address since replaced', () => {
    const late = new Subject<never>();
    mcpServerService.discoverOAuth.mockReturnValue(late);
    component.onServerURLChange('https://a.example/mcp');
    component.checkOAuth();
    component.onServerURLChange('https://b.example/mcp');
    late.error(new HttpErrorResponse({ status: 422, error: { code: 'mcp_oauth_not_required' } }));
    expect(component.discoveryState()).toBe('idle');
    expect(component.discoveryError()).toBe('');
  });

  it('empties the form when the connector being edited is deleted, and only then', async () => {
    const edited = makeServer();
    mcpServerService.getMCPServer.mockReturnValue(of(edited));
    mcpServerService.deleteMCPServer.mockReturnValue(of(undefined));
    component.startEdit(edited);
    await component.delete(makeServer({ id: 'another' }));
    expect(component.editingServer()?.id).toBe(edited.id);
    await component.delete(edited);
    expect(component.editingServer()).toBeNull();
    expect(component.formName()).toBe('');
  });
});
