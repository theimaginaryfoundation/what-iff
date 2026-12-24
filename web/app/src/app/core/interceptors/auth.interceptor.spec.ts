import { provideZonelessChangeDetection } from '@angular/core';
import { HttpClient, HttpErrorResponse, provideHttpClient, withInterceptors } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { Router } from '@angular/router';
import { firstValueFrom, of, throwError } from 'rxjs';

import { environment } from '../../../environments/environment';
import { ExternalAuthProvider, NoopExternalAuthProvider } from '../auth/external-auth.provider';
import { AuthService } from '../services/auth.service';
import { CurrentTimezoneService } from '../services/current-timezone.service';
import { LoggerService } from '../services/logger.service';
import { authInterceptor } from './auth.interceptor';

const API = environment.apiUrl;

/** The interceptor attaches the token asynchronously, so a request reaches the backend a tick later. */
const tick = () => new Promise(resolve => setTimeout(resolve, 0));

function configure(providers: unknown[]): void {
  TestBed.configureTestingModule({
    providers: [
      provideZonelessChangeDetection(),
      provideHttpClient(withInterceptors([authInterceptor])),
      provideHttpClientTesting(),
      { provide: ExternalAuthProvider, useClass: NoopExternalAuthProvider },
      ...(providers as never[]),
    ],
  });
}

describe('authInterceptor', () => {
  let token: string | null;
  let auth: {
    getAccessToken: ReturnType<typeof vi.fn>;
    hasExternalSession: ReturnType<typeof vi.fn>;
    refreshToken: ReturnType<typeof vi.fn>;
    logout: ReturnType<typeof vi.fn>;
  };
  let http: HttpClient;
  let backend: HttpTestingController;

  beforeEach(() => {
    token = 'old';
    auth = {
      getAccessToken: vi.fn(() => token),
      hasExternalSession: vi.fn(() => false),
      refreshToken: vi.fn(() => {
        token = 'new';
        return of({ access_token: 'new' });
      }),
      logout: vi.fn(),
    };
    configure([{ provide: AuthService, useValue: auth }]);
    http = TestBed.inject(HttpClient);
    backend = TestBed.inject(HttpTestingController);
  });

  afterEach(() => backend.verify());

  it('sends the stored token, except to login and register', async () => {
    void firstValueFrom(http.get(`${API}/chats`));
    void firstValueFrom(http.post(`${API}/user/login`, {}));
    await tick();
    const chats = backend.expectOne(`${API}/chats`);
    const login = backend.expectOne(`${API}/user/login`);
    expect(chats.request.headers.get('Authorization')).toBe('Bearer old');
    expect(login.request.headers.has('Authorization')).toBe(false);
    chats.flush([]);
    login.flush({});
  });

  it.each([
    'https://images.example.com/a.png',
    '//images.example.com/a.png',
    // The API's address as the start of another host's name.
    `${new URL(API).protocol}//${new URL(API).hostname}.example.com/api/chats`,
    '/assets/notes.md',
  ])('leaves a request that is not for the API alone: %s', async url => {
    const result = firstValueFrom(http.get(url));
    await tick();
    const request = backend.expectOne(url);
    expect(request.request.headers.has('Authorization')).toBe(false);
    request.flush({}, { status: 401, statusText: 'Unauthorized' });

    await expect(result).rejects.toBeInstanceOf(HttpErrorResponse);
    expect(auth.refreshToken).not.toHaveBeenCalled();
    expect(auth.logout).not.toHaveBeenCalled();
  });

  it('refreshes on a 401 and retries the request with the new token', async () => {
    const result = firstValueFrom(http.get(`${API}/chats`));
    await tick();
    backend.expectOne(`${API}/chats`).flush({}, { status: 401, statusText: 'Unauthorized' });
    const retry = backend.expectOne(`${API}/chats`);
    expect(retry.request.headers.get('Authorization')).toBe('Bearer new');
    retry.flush(['ok']);

    await expect(result).resolves.toEqual(['ok']);
    expect(auth.refreshToken).toHaveBeenCalledTimes(1);
  });

  it('passes the 401 on when the refresh is rejected', async () => {
    auth.refreshToken.mockReturnValue(throwError(() => new HttpErrorResponse({ status: 401 })));
    const result = firstValueFrom(http.get(`${API}/chats`));
    await tick();
    backend.expectOne(`${API}/chats`).flush({}, { status: 401, statusText: 'Unauthorized' });

    const error = await result.catch((e: unknown) => e);
    expect(error).toBeInstanceOf(HttpErrorResponse);
    expect((error as HttpErrorResponse).url).toBe(`${API}/chats`);
    expect((error as HttpErrorResponse).status).toBe(401);
  });

  it.each([401, 404, 500])('passes on a %i from the retried request without refreshing again', async status => {
    const result = firstValueFrom(http.get(`${API}/chats`));
    await tick();
    backend.expectOne(`${API}/chats`).flush({}, { status: 401, statusText: 'Unauthorized' });
    backend.expectOne(`${API}/chats`).flush({ message: 'from the retry' }, { status, statusText: 'Failed' });

    const error = (await result.catch((e: unknown) => e)) as HttpErrorResponse;
    expect(error.status).toBe(status);
    expect(error.error).toEqual({ message: 'from the retry' });
    expect(auth.refreshToken).toHaveBeenCalledTimes(1);
  });

  it('retries with the stored token when another request renewed it meanwhile', async () => {
    const result = firstValueFrom(http.get(`${API}/chats`));
    await tick();
    token = 'renewed elsewhere';
    backend.expectOne(`${API}/chats`).flush({}, { status: 401, statusText: 'Unauthorized' });
    const retry = backend.expectOne(`${API}/chats`);
    expect(retry.request.headers.get('Authorization')).toBe('Bearer renewed elsewhere');
    retry.flush(['ok']);

    await expect(result).resolves.toEqual(['ok']);
    expect(auth.refreshToken).not.toHaveBeenCalled();
  });

  it('passes a failed retry on without signing out', async () => {
    const result = firstValueFrom(http.get(`${API}/chats`));
    await tick();
    backend.expectOne(`${API}/chats`).flush({}, { status: 401, statusText: 'Unauthorized' });
    // The session was just renewed, so this 401 is about the request.
    backend.expectOne(`${API}/chats`).flush({ message: 'from the retry' }, { status: 401, statusText: 'Unauthorized' });

    const error = (await result.catch((e: unknown) => e)) as HttpErrorResponse;
    expect(error.error).toEqual({ message: 'from the retry' });
    expect(auth.logout).not.toHaveBeenCalled();
  });

  it('sends a wrong current password only once', async () => {
    const result = firstValueFrom(http.put(`${API}/user/password`, {}));
    await tick();
    backend
      .expectOne(`${API}/user/password`)
      .flush({ code: 'reauthentication_required', message: 'Current password is incorrect' }, { status: 403, statusText: 'Forbidden' });

    const error = (await result.catch((e: unknown) => e)) as HttpErrorResponse;
    expect(error.error.message).toBe('Current password is incorrect');
    backend.expectNone(`${API}/user/password`);
    expect(auth.refreshToken).not.toHaveBeenCalled();
  });

  it.each(['/user/login', '/user/register', '/user/refresh'])('does not refresh after a 401 from %s', async path => {
    const result = firstValueFrom(http.post(`${API}${path}`, {}));
    await tick();
    backend.expectOne(`${API}${path}`).flush({}, { status: 401, statusText: 'Unauthorized' });

    await expect(result).rejects.toBeInstanceOf(HttpErrorResponse);
    expect(auth.refreshToken).not.toHaveBeenCalled();
  });

  it('passes other errors on without refreshing', async () => {
    const result = firstValueFrom(http.get(`${API}/chats`));
    await tick();
    backend.expectOne(`${API}/chats`).flush({}, { status: 503, statusText: 'Service Unavailable' });

    const error = await result.catch((e: unknown) => e);
    expect((error as HttpErrorResponse).status).toBe(503);
    expect(auth.refreshToken).not.toHaveBeenCalled();
  });
});

describe('authInterceptor with AuthService, an expired session at startup', () => {
  let backend: HttpTestingController;
  let router: { navigate: ReturnType<typeof vi.fn> };

  beforeEach(() => {
    sessionStorage.setItem('access_token', 'expired');
    sessionStorage.setItem('refresh_token', 'refresh');
    router = { navigate: vi.fn() };
    configure([
      { provide: Router, useValue: router },
      { provide: LoggerService, useValue: { error: vi.fn() } },
      // A signed-in user starts the browser timezone report (ADR 0x054); that request isn't what
      // these tests are about.
      { provide: CurrentTimezoneService, useValue: { start: vi.fn(), stop: vi.fn() } },
    ]);
    backend = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    backend.verify();
    sessionStorage.clear();
  });

  it('refreshes, and keeps the session when the refresh succeeds', async () => {
    const auth = TestBed.inject(AuthService);
    await tick();
    await tick();
    backend.expectOne(`${API}/user/profile`).flush({}, { status: 401, statusText: 'Unauthorized' });
    await tick();
    backend.expectOne(`${API}/user/refresh`).flush({ access_token: 'fresh', refresh_token: 'refresh-2' });
    await tick();
    const retry = backend.expectOne(`${API}/user/profile`);
    expect(retry.request.headers.get('Authorization')).toBe('Bearer fresh');
    retry.flush({ id: 'u1', username: 'gori' });

    expect(sessionStorage.getItem('access_token')).toBe('fresh');
    expect(auth.isLoggedIn()).toBe(true);
  });

  it('signs out when the refresh is rejected too', async () => {
    const auth = TestBed.inject(AuthService);
    await tick();
    await tick();
    backend.expectOne(`${API}/user/profile`).flush({}, { status: 401, statusText: 'Unauthorized' });
    await tick();
    backend.expectOne(`${API}/user/refresh`).flush({}, { status: 401, statusText: 'Unauthorized' });
    await tick();

    expect(sessionStorage.getItem('access_token')).toBeNull();
    expect(sessionStorage.getItem('refresh_token')).toBeNull();
    expect(auth.isLoggedIn()).toBe(false);
    expect(router.navigate).toHaveBeenCalledWith(['/auth/login']);
  });

  it('signs out when the server rejects the renewed session as well', async () => {
    const auth = TestBed.inject(AuthService);
    await tick();
    await tick();
    backend.expectOne(`${API}/user/profile`).flush({}, { status: 401, statusText: 'Unauthorized' });
    await tick();
    backend.expectOne(`${API}/user/refresh`).flush({ access_token: 'fresh', refresh_token: 'refresh-2' });
    await tick();
    backend.expectOne(`${API}/user/profile`).flush({}, { status: 401, statusText: 'Unauthorized' });
    await tick();

    expect(sessionStorage.getItem('access_token')).toBeNull();
    expect(auth.isLoggedIn()).toBe(false);
    expect(router.navigate).toHaveBeenCalledWith(['/auth/login']);
  });

  it('sends one refresh for requests that expire together, and retries them all', async () => {
    const auth = TestBed.inject(AuthService);
    const chats = firstValueFrom(TestBed.inject(HttpClient).get(`${API}/chats`));
    await tick();
    await tick();
    backend.expectOne(`${API}/user/profile`).flush({}, { status: 401, statusText: 'Unauthorized' });
    backend.expectOne(`${API}/chats`).flush({}, { status: 401, statusText: 'Unauthorized' });
    await tick();
    backend.expectOne(`${API}/user/refresh`).flush({ access_token: 'fresh', refresh_token: 'refresh-2' });
    await tick();
    for (const [url, body] of [
      [`${API}/user/profile`, { id: 'u1', username: 'gori' }],
      [`${API}/chats`, ['ok']],
    ] as const) {
      const retry = backend.expectOne(url);
      expect(retry.request.headers.get('Authorization')).toBe('Bearer fresh');
      retry.flush(body);
    }

    await expect(chats).resolves.toEqual(['ok']);
    expect(sessionStorage.getItem('refresh_token')).toBe('refresh-2');
    expect(auth.isLoggedIn()).toBe(true);
    expect(router.navigate).not.toHaveBeenCalled();
  });

  it('signs out once when requests that expire together have their refresh rejected', async () => {
    TestBed.inject(AuthService);
    const chats = firstValueFrom(TestBed.inject(HttpClient).get(`${API}/chats`)).catch((e: unknown) => e);
    await tick();
    await tick();
    backend.expectOne(`${API}/user/profile`).flush({}, { status: 401, statusText: 'Unauthorized' });
    backend.expectOne(`${API}/chats`).flush({}, { status: 401, statusText: 'Unauthorized' });
    await tick();
    backend.expectOne(`${API}/user/refresh`).flush({}, { status: 401, statusText: 'Unauthorized' });

    expect(((await chats) as HttpErrorResponse).status).toBe(401);
    expect(router.navigate).toHaveBeenCalledTimes(1);
  });

  it.each([0, 500, 503])('keeps the session when the refresh fails with status %i, and a later request refreshes', async status => {
    const auth = TestBed.inject(AuthService);
    await tick();
    await tick();
    backend.expectOne(`${API}/user/profile`).flush({}, { status: 401, statusText: 'Unauthorized' });
    await tick();
    const refresh = backend.expectOne(`${API}/user/refresh`);
    if (status === 0) refresh.error(new ProgressEvent('error'));
    else refresh.flush({}, { status, statusText: 'Down' });
    await tick();

    expect(sessionStorage.getItem('refresh_token')).toBe('refresh');
    expect(auth.isLoggedIn()).toBe(true);
    expect(router.navigate).not.toHaveBeenCalled();

    auth.checkAuthState();
    await tick();
    backend.expectOne(`${API}/user/profile`).flush({}, { status: 401, statusText: 'Unauthorized' });
    await tick();
    backend.expectOne(`${API}/user/refresh`).flush({ access_token: 'fresh', refresh_token: 'refresh-2' });
    await tick();
    backend.expectOne(`${API}/user/profile`).flush({ id: 'u1', username: 'gori' });
    expect(sessionStorage.getItem('access_token')).toBe('fresh');
  });

  it('does not bring a session back when its refresh answers after the user signed out', async () => {
    const auth = TestBed.inject(AuthService);
    await tick();
    await tick();
    backend.expectOne(`${API}/user/profile`).flush({}, { status: 401, statusText: 'Unauthorized' });
    await tick();
    auth.logout();
    backend.expectOne(`${API}/user/refresh`).flush({ access_token: 'fresh', refresh_token: 'refresh-2' });
    await tick();
    expect(sessionStorage.getItem('access_token')).toBeNull();
    expect(auth.isLoggedIn()).toBe(false);
  });

  it.each([200, 401])('leaves a new session alone when the refresh of the old one answers %i late', async status => {
    const auth = TestBed.inject(AuthService);
    await tick();
    await tick();
    backend.expectOne(`${API}/user/profile`).flush({}, { status: 401, statusText: 'Unauthorized' });
    await tick();
    const lateRefresh = backend.expectOne(`${API}/user/refresh`);

    auth.logout();
    const signingIn = auth.login({ username: 'gori', password: 'test-password' }, 'local');
    await tick();
    backend
      .expectOne(`${API}/user/login`)
      .flush({ access_token: 'new-access', refresh_token: 'new-refresh', user: { id: 'u1', username: 'gori' } });
    await signingIn;
    if (status === 200) lateRefresh.flush({ access_token: 'fresh', refresh_token: 'refresh-2' });
    else lateRefresh.flush({}, { status, statusText: 'Unauthorized' });
    await tick();

    expect(sessionStorage.getItem('access_token')).toBe('new-access');
    expect(sessionStorage.getItem('refresh_token')).toBe('new-refresh');
    expect(auth.isLoggedIn()).toBe(true);
    // Once, for the sign-out the user asked for.
    expect(router.navigate).toHaveBeenCalledTimes(1);
  });

  /** Starts the session and gives back two requests that both came back 401. */
  async function twoRejectedRequests() {
    const auth = TestBed.inject(AuthService);
    await tick();
    await tick();
    backend.expectOne(`${API}/user/profile`).flush({ id: 'u1' });
    const http = TestBed.inject(HttpClient);
    const results = ['/chats', '/models'].map(path => firstValueFrom(http.get(`${API}${path}`)).catch((e: unknown) => e));
    await tick();
    for (const path of ['/chats', '/models']) {
      backend.expectOne(`${API}${path}`).flush({}, { status: 401, statusText: 'Unauthorized' });
    }
    await tick();
    return { auth, results };
  }

  it('refreshes once for requests that are rejected together', async () => {
    const { auth, results } = await twoRejectedRequests();
    // Each refresh replaces the refresh token, so a second one would be refused.
    backend.expectOne(`${API}/user/refresh`).flush({ access_token: 'fresh', refresh_token: 'refresh-2' });
    backend.expectOne(`${API}/chats`).flush('chats');
    backend.expectOne(`${API}/models`).flush('models');
    expect(await Promise.all(results)).toEqual(['chats', 'models']);
    expect(auth.isLoggedIn()).toBe(true);

    // The next expiry refreshes again, with the new refresh token.
    auth.refreshToken().subscribe();
    await tick();
    const next = backend.expectOne(`${API}/user/refresh`);
    expect(next.request.body).toEqual({ refresh_token: 'refresh-2' });
    next.flush({ access_token: 'fresh-3', refresh_token: 'refresh-3' });
  });

  it.each([0, 429, 503])('keeps the session when the refresh could not be answered (%i)', async status => {
    const { auth, results } = await twoRejectedRequests();
    const refresh = backend.expectOne(`${API}/user/refresh`);
    if (status === 0) refresh.error(new ProgressEvent('offline'));
    else refresh.flush({}, { status, statusText: 'Unavailable' });

    for (const error of (await Promise.all(results)) as HttpErrorResponse[]) {
      expect(error.status).toBe(status);
    }
    expect(auth.isLoggedIn()).toBe(true);
    expect(sessionStorage.getItem('refresh_token')).toBe('refresh');
  });

  it('does not bring back a session that ended while it was being refreshed', async () => {
    const { auth, results } = await twoRejectedRequests();
    auth.logout();
    backend.expectOne(`${API}/user/refresh`).flush({ access_token: 'fresh', refresh_token: 'refresh-2' });
    for (const error of (await Promise.all(results)) as HttpErrorResponse[]) {
      expect(error.status).toBe(401);
    }
    expect(sessionStorage.getItem('access_token')).toBeNull();
    expect(sessionStorage.getItem('refresh_token')).toBeNull();
  });

  it.each([200, 401])('uses the pair a password change gave when the refresh of the old one answers %i', async status => {
    const { auth, results } = await twoRejectedRequests();
    const change = firstValueFrom(auth.updatePassword({ current_password: 'old-password', new_password: 'new-password' }));
    await tick();
    backend.expectOne(`${API}/user/password`).flush({ message: 'ok', access_token: 'access-2', refresh_token: 'refresh-2' });
    await change;
    const lateRefresh = backend.expectOne(`${API}/user/refresh`);
    if (status === 200) lateRefresh.flush({ access_token: 'late', refresh_token: 'late-refresh' });
    else lateRefresh.flush({}, { status, statusText: 'Unauthorized' });

    for (const path of ['/chats', '/models']) {
      const retry = backend.expectOne(`${API}${path}`);
      expect(retry.request.headers.get('Authorization')).toBe('Bearer access-2');
      retry.flush('ok');
    }
    expect(await Promise.all(results)).toEqual(['ok', 'ok']);
    expect(sessionStorage.getItem('refresh_token')).toBe('refresh-2');
    expect(auth.isLoggedIn()).toBe(true);
  });
});

describe('authInterceptor with an external provider', () => {
  const externalAuth = { available: true, fetchSession: vi.fn() };
  const auth = {
    getAccessToken: vi.fn(() => 'id-token'),
    hasExternalSession: vi.fn(() => true),
    syncExternalTokens: vi.fn(),
    logoutExternal: vi.fn(() => Promise.resolve()),
  };
  let backend: HttpTestingController;

  beforeEach(() => {
    vi.clearAllMocks();
    externalAuth.fetchSession.mockResolvedValue({ accessToken: 'access', idToken: 'id-token' });
    configure([
      { provide: AuthService, useValue: auth },
      { provide: ExternalAuthProvider, useValue: externalAuth },
      { provide: LoggerService, useValue: { error: vi.fn() } },
    ]);
    backend = TestBed.inject(HttpTestingController);
  });

  afterEach(() => backend.verify());

  it.each([401, 404, 500])('passes on a %i from the retried request without signing out', async status => {
    const result = firstValueFrom(TestBed.inject(HttpClient).get(`${API}/chats`)).catch((e: unknown) => e);
    await tick();
    backend.expectOne(`${API}/chats`).flush({}, { status: 401, statusText: 'Unauthorized' });
    await tick();
    backend.expectOne(`${API}/chats`).flush({ message: 'from the retry' }, { status, statusText: 'Failed' });

    expect(((await result) as HttpErrorResponse).error).toEqual({ message: 'from the retry' });
    expect(auth.logoutExternal).not.toHaveBeenCalled();
  });

  it.each([null, { accessToken: 'access' }])(
    'signs out and passes the 401 on, without a retry, when the session is over (%j)',
    async tokens => {
      externalAuth.fetchSession.mockResolvedValue(tokens);
      const result = firstValueFrom(TestBed.inject(HttpClient).get(`${API}/chats`)).catch((e: unknown) => e);
      await tick();
      const request = backend.expectOne(`${API}/chats`);
      expect(request.request.headers.get('Authorization')).toBe('Bearer id-token');
      request.flush({}, { status: 401, statusText: 'Unauthorized' });
      await tick();

      backend.expectNone(`${API}/chats`);
      expect(((await result) as HttpErrorResponse).status).toBe(401);
      expect(auth.logoutExternal).toHaveBeenCalledTimes(1);
    },
  );

  it('keeps the session when the provider cannot be asked, and renews it on the next request', async () => {
    let reachable = false;
    externalAuth.fetchSession.mockImplementation((force?: boolean) =>
      force && !reachable ? Promise.reject(new Error('offline')) : Promise.resolve({ accessToken: 'access', idToken: 'id-token' }),
    );
    const get = () => firstValueFrom(TestBed.inject(HttpClient).get(`${API}/chats`)).catch((e: unknown) => e);
    const rejectOnce = async () => {
      await tick();
      backend.expectOne(`${API}/chats`).flush({}, { status: 401, statusText: 'Unauthorized' });
      await tick();
    };

    const failed = get();
    await rejectOnce();
    backend.expectNone(`${API}/chats`);
    expect(((await failed) as HttpErrorResponse).status).toBe(0);
    expect(auth.logoutExternal).not.toHaveBeenCalled();

    reachable = true;
    const renewed = get();
    await rejectOnce();
    backend.expectOne(`${API}/chats`).flush(['chat']);
    expect(await renewed).toEqual(['chat']);
  });
});
