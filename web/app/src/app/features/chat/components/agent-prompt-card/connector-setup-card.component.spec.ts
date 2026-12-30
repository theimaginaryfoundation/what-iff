import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { of, throwError } from 'rxjs';

import { AgentPromptResponse } from '../../../../core/models/job.model';
import { MCPServer } from '../../../../core/models/mcp-server.model';
import { AccessGate } from '../../../../core/services/access-gate';
import { ConnectorSignInService } from '../../../../core/services/connector-sign-in.service';
import { MCPServerService } from '../../../../core/services/mcp-server.service';
import { ConnectorSetupCardComponent } from './connector-setup-card.component';
import { buildCreateRequest, matchingAuthorizationUrl, connectorReturnUrl, CONNECTOR_LOOKUP_MAX_PAGES } from './connector-setup.helpers';

describe('ConnectorSetupCardComponent', () => {
  const server: MCPServer = {
    id: 'connector-1',
    user_id: 'user-1',
    name: 'Tracker',
    description: 'Issues',
    server_url: 'https://mcp.example.com/mcp',
    auth_mode: 'header',
    status: 'active',
    default_enabled: false,
    agent_can_enable: false,
    created_at: '',
    updated_at: '',
  };
  const api = {
    createMCPServer: vi.fn(),
    listMCPServers: vi.fn(),
    getMCPServer: vi.fn(),
    testMCPServerConnection: vi.fn(),
    listActiveForChat: vi.fn(),
    addToChat: vi.fn(),
    discoverOAuth: vi.fn(),
    startOAuth: vi.fn(),
  };
  const signIns = { expectAnswer: vi.fn() };
  let fixture: ComponentFixture<ConnectorSetupCardComponent>;
  let card: ConnectorSetupCardComponent;
  let answers: AgentPromptResponse[];

  beforeEach(async () => {
    vi.resetAllMocks();
    api.createMCPServer.mockReturnValue(of(server));
    api.listMCPServers.mockReturnValue(of({ results: [server], total_count: 1, page: 1 }));
    api.getMCPServer.mockReturnValue(of(server));
    api.testMCPServerConnection.mockReturnValue(of({ pass: true, tool_count: 2 }));
    api.listActiveForChat.mockReturnValue(of([]));
    api.addToChat.mockReturnValue(of(undefined));
    await TestBed.configureTestingModule({
      imports: [ConnectorSetupCardComponent],
      providers: [
        provideZonelessChangeDetection(),
        { provide: MCPServerService, useValue: api },
        { provide: ConnectorSignInService, useValue: signIns },
        { provide: AccessGate, useValue: { hasAccess: () => of(true) } },
      ],
    }).compileComponents();
    fixture = TestBed.createComponent(ConnectorSetupCardComponent);
    fixture.componentRef.setInput('payload', {
      kind: 'connector_setup',
      title: server.name,
      message: server.description,
      url: server.server_url,
    });
    fixture.componentRef.setInput('chatId', 'chat-1');
    card = fixture.componentInstance;
    answers = [];
    card.answer.subscribe(answer => answers.push(answer));
    fixture.detectChanges();
  });

  it('does not create, authenticate or attach on render', () => {
    expect(api.createMCPServer).not.toHaveBeenCalled();
    expect(api.startOAuth).not.toHaveBeenCalled();
    expect(api.addToChat).not.toHaveBeenCalled();
    expect(answers).toEqual([]);
  });

  it.each(['not a URL', 'http://mcp.example.com/mcp', 'https://user@mcp.example.com/mcp'])(
    'blocks all setup actions for invalid endpoint %s',
    async url => {
      fixture.componentRef.setInput('payload', {
        kind: 'connector_setup',
        title: server.name,
        message: server.description,
        url,
      });
      fixture.detectChanges();
      expect(fixture.nativeElement.textContent).toContain('Setup is blocked');
      expect(fixture.nativeElement.querySelector('button')).toBeNull();
      expect(fixture.nativeElement.querySelector('input[type=password]')).toBeNull();
      card.confirmEndpoint();
      await card.findExisting();
      await card.discover();
      await card.create();
      await card.attach();
      expect(card.endpointConfirmed()).toBe(false);
      expect(api.listMCPServers).not.toHaveBeenCalled();
      expect(api.discoverOAuth).not.toHaveBeenCalled();
      expect(api.createMCPServer).not.toHaveBeenCalled();
      expect(api.addToChat).not.toHaveBeenCalled();
    },
  );

  it('does not expose credential inputs or call connector APIs before endpoint confirmation', async () => {
    expect(card.endpointConfirmed()).toBe(false);
    expect(fixture.nativeElement.textContent).toContain('https://mcp.example.com');
    expect(fixture.nativeElement.querySelector('input[type=password]')).toBeNull();
    card.changeMode('header');
    card.token.set('Bearer test-only-token');
    await card.create();
    await card.discover();
    expect(api.createMCPServer).not.toHaveBeenCalled();
    expect(api.discoverOAuth).not.toHaveBeenCalled();

    // Exercise the actual user confirmation button instead of setting state.
    const button: HTMLButtonElement = fixture.nativeElement.querySelector('button.primary');
    button.click();
    fixture.detectChanges();
    expect(card.endpointConfirmed()).toBe(true);
    expect(fixture.nativeElement.querySelector('input[type=password]')).not.toBeNull();
    fixture.componentRef.setInput('payload', {
      kind: 'connector_setup',
      title: 'Tracker',
      message: 'Issues',
      url: 'https://lookalike.example.net/mcp',
    });
    fixture.detectChanges();
    expect(card.endpointConfirmed()).toBe(false);
    await card.create();
    expect(api.createMCPServer).not.toHaveBeenCalled();
  });

  it('keeps the token in the connector API and attaches only after an explicit successful test', async () => {
    card.confirmEndpoint();
    card.changeMode('header');
    card.token.set('Bearer test-only-token');
    await card.create();
    expect(api.createMCPServer).toHaveBeenCalledWith(
      expect.objectContaining({
        authentication: 'Bearer test-only-token',
        default_enabled: false,
        unattended_writes: 'read_only',
      }),
    );
    expect(card.token()).toBe('');
    expect(answers).toEqual([]);
    await card.attach();
    expect(api.addToChat).not.toHaveBeenCalled();
    await card.test();
    expect(card.verified()).toBe(true);
    expect(api.addToChat).not.toHaveBeenCalled();
    await card.attach();
    expect(api.addToChat).toHaveBeenCalledWith('chat-1', server.id);
    expect(answers).toEqual([{ action: 'accept' }]);
  });

  it('does not create a second connector or reattach an existing association', async () => {
    card.confirmEndpoint();
    card.changeMode('header');
    await card.create();
    await card.create();
    expect(api.createMCPServer).toHaveBeenCalledTimes(1);
    await card.test();
    api.listActiveForChat.mockReturnValue(of([server]));
    await card.attach();
    expect(api.addToChat).not.toHaveBeenCalled();
    expect(answers).toEqual([{ action: 'accept' }]);
  });

  it('keeps a failed test recoverable and does not attach', async () => {
    card.confirmEndpoint();
    card.changeMode('header');
    await card.create();
    api.testMCPServerConnection.mockReturnValue(of({ pass: false, tool_count: 0 }));
    await card.test();
    expect(card.verified()).toBe(false);
    await card.attach();
    expect(api.addToChat).not.toHaveBeenCalled();
    expect(answers).toEqual([]);
    api.testMCPServerConnection.mockReturnValue(of({ pass: true, tool_count: 2 }));
    await card.test();
    expect(card.verified()).toBe(true);
  });

  it('does not echo API errors which might contain a credential', async () => {
    const log = vi.spyOn(console, 'warn').mockImplementation(() => {});
    card.confirmEndpoint();
    card.changeMode('header');
    api.createMCPServer.mockReturnValue(throwError(() => new Error('private-token')));
    await card.create();
    expect(card.error()).not.toContain('private-token');
    expect(card.saved()).toBeNull();
    expect(log).toHaveBeenCalledWith('Connector setup failed', 'Connector creation', 'request_or_other_error');
    expect(JSON.stringify(log.mock.calls)).not.toContain('private-token');
    log.mockRestore();
  });

  it('stops lookup on repeated pages without duplicating results', async () => {
    card.confirmEndpoint();
    api.listMCPServers.mockReturnValue(of({ results: [server], total_count: 9999 }));
    await card.findExisting();
    expect(api.listMCPServers).toHaveBeenCalledTimes(2);
    expect(card.existing()).toEqual([server]);
    expect(card.error()).toContain('incomplete');
  });

  it('caps lookup even if each page is different and total_count never resolves', async () => {
    card.confirmEndpoint();
    api.listMCPServers.mockImplementation((page: number) =>
      of({
        results: [{ ...server, id: 'connector-' + page }],
        total_count: 999999,
      }),
    );
    await card.findExisting();
    expect(api.listMCPServers).toHaveBeenCalledTimes(CONNECTOR_LOOKUP_MAX_PAGES);
    expect(card.existing()).toHaveLength(CONNECTOR_LOOKUP_MAX_PAGES);
    expect(card.error()).toContain('incomplete');
  });

  it('allows account-level lookup without a chat but does not attach or confirm', async () => {
    card.confirmEndpoint();
    fixture.componentRef.setInput('chatId', null);
    await card.findExisting();
    expect(api.listMCPServers).toHaveBeenCalled();
    card.useExisting(server);
    await card.test();
    expect(card.verified()).toBe(true);
    await card.attach();
    expect(api.listActiveForChat).not.toHaveBeenCalled();
    expect(api.addToChat).not.toHaveBeenCalled();
    expect(answers).toEqual([]);
    expect(card.error()).toContain('active conversation');
  });

  it('allows explicit account-level creation without a chat but not automatic attachment', async () => {
    card.confirmEndpoint();
    fixture.componentRef.setInput('chatId', null);
    card.changeMode('header');
    await card.create();
    expect(api.createMCPServer).toHaveBeenCalledWith(
      expect.objectContaining({
        default_enabled: false,
        unattended_writes: 'read_only',
      }),
    );
    expect(api.addToChat).not.toHaveBeenCalled();
    expect(answers).toEqual([]);
  });

  it('binds the sign-in URL to the saved authorization origin and path', async () => {
    card.confirmEndpoint();
    const endpoint = 'https://auth.example.com/oauth/authorize';
    const oauth = { ...server, auth_mode: 'oauth' as const, oauth_auth_url: endpoint };
    api.getMCPServer.mockReturnValue(of(oauth));
    card.saved.set(oauth);
    api.startOAuth.mockReturnValue(of({ authorization_url: 'https://other.example.com/oauth/authorize?state=123' }));
    await card.prepareSignIn();
    expect(card.signInUrl()).toBe('');
    expect(card.error()).toContain('did not match');
    expect(signIns.expectAnswer).not.toHaveBeenCalled();
    api.startOAuth.mockReturnValue(of({ authorization_url: endpoint + '?state=123' }));
    await card.prepareSignIn();
    expect(card.signInUrl()).toBe(endpoint + '?state=123');
    expect(signIns.expectAnswer).toHaveBeenCalledExactlyOnceWith(endpoint + '?state=123');
    expect(matchingAuthorizationUrl(endpoint, 'https://auth.example.com/other')).toBeNull();
    expect(matchingAuthorizationUrl(endpoint, 'http://auth.example.com/oauth/authorize')).toBeNull();
    expect(matchingAuthorizationUrl(endpoint, 'https://user@auth.example.com/oauth/authorize')).toBeNull();
  });

  it('does not throw when the sign-in URL is missing or malformed', () => {
    expect(card.signInOrigin()).toBe('');
    card.signInUrl.set('not a URL');
    expect(card.signInOrigin()).toBe('');
    card.signInUrl.set('https://auth.example.com/oauth?state=123');
    expect(card.signInOrigin()).toBe('https://auth.example.com');
  });

  it('preserves exact authorization path matching', () => {
    const endpoint = 'https://auth.example.com/oauth/authorize';
    expect(matchingAuthorizationUrl(endpoint, endpoint + '/')).toBeNull();
    expect(matchingAuthorizationUrl(endpoint, 'https://auth.example.com/OAuth/authorize')).toBeNull();
    expect(matchingAuthorizationUrl(endpoint, 'https://auth.example.com/oauth/%61uthorize')).toBeNull();
    expect(matchingAuthorizationUrl(endpoint, endpoint + '#fragment')).toBeNull();
    expect(matchingAuthorizationUrl(endpoint, endpoint + '?state=123')).toBe(endpoint + '?state=123');
  });

  it('requires discovery before automatic OAuth creation', async () => {
    card.confirmEndpoint();
    const oauth = { ...server, auth_mode: 'oauth' as const };
    api.createMCPServer.mockReturnValue(of(oauth));
    api.discoverOAuth.mockReturnValue(
      of({
        issuer: 'https://auth.example.com',
        scopes: ['read'],
        registration: 'dynamic',
      }),
    );
    await card.create();
    expect(api.createMCPServer).not.toHaveBeenCalled();
    await card.discover();
    await card.create();
    expect(api.createMCPServer).toHaveBeenCalledWith(
      expect.objectContaining({
        auth_mode: 'oauth',
        oauth_auto: true,
        default_enabled: false,
      }),
    );
    expect(api.startOAuth).not.toHaveBeenCalled();
    expect(answers).toEqual([]);
  });
});

describe('buildCreateRequest', () => {
  const proposal = { name: 'Tracker', description: 'Issues', serverUrl: 'https://mcp.example.com/mcp' };
  const base = {
    name: proposal.name,
    description: proposal.description,
    server_url: proposal.serverUrl,
    default_enabled: false,
    agent_can_enable: false,
    unattended_writes: 'read_only',
  };
  it('sends only the header credential for header authentication', () => {
    expect(buildCreateRequest(proposal, { kind: 'header', token: 'Bearer test' })).toEqual({
      ...base,
      auth_mode: 'header',
      authentication: 'Bearer test',
    });
  });
  it('builds manual OAuth with PKCE and normalized scopes without changing the secret', () => {
    expect(
      buildCreateRequest(proposal, {
        kind: 'manual',
        authUrl: ' https://auth.example.com/authorize ',
        tokenUrl: ' https://auth.example.com/token ',
        clientId: ' client ',
        secret: ' secret ',
        scopes: ' read   write ',
      }),
    ).toEqual({
      ...base,
      auth_mode: 'oauth',
      oauth_auth_url: 'https://auth.example.com/authorize',
      oauth_token_url: 'https://auth.example.com/token',
      oauth_client_id: 'client',
      oauth_client_secret: ' secret ',
      oauth_scopes: ['read', 'write'],
      oauth_pkce_policy: 'required',
    });
  });
  it.each(['dynamic', 'metadata_document'] as const)('omits stale client credentials for %s registration', registration => {
    expect(buildCreateRequest(proposal, { kind: 'discovered', registration, clientId: 'old', secret: 'old' })).toEqual({
      ...base,
      auth_mode: 'oauth',
      oauth_auto: true,
    });
  });
  it('includes credentials for discovery with manual client registration', () => {
    expect(buildCreateRequest(proposal, { kind: 'discovered', registration: 'manual', clientId: ' client ', secret: 'secret' })).toEqual({
      ...base,
      auth_mode: 'oauth',
      oauth_auto: true,
      oauth_client_id: 'client',
      oauth_client_secret: 'secret',
    });
  });
});

describe('connectorReturnUrl', () => {
  const origin = 'https://app.example.com';
  it('returns to the exact thread for a UUID', () => {
    const id = '4f72a00e-42cd-4c4e-b3ad-a08acdeb1512';
    expect(connectorReturnUrl(origin, id)).toBe(origin + '/chat/' + id);
  });
  it.each([null, '../redirect', '//other.example.com', 'chat?next=evil', 'chat#fragment'])('falls back to the chat route for %s', id => {
    expect(connectorReturnUrl(origin, id)).toBe(origin + '/chat');
  });
});
