import { TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { Router } from '@angular/router';

import { AuthService } from '../services/auth.service';
import { ExternalAuthProvider, NoopExternalAuthProvider } from '../auth/external-auth.provider';
import { keepSignInAnswer, keptSignInAnswer } from '../utils/connector-sign-in-answer';
import { LOAD_PAGE, authGuard, guestGuard } from './auth.guard';

describe('authGuard', () => {
  const navigate = vi.fn();
  function setup(needsFreshPage: boolean, signedIn = true) {
    const loadPage = vi.fn();
    TestBed.configureTestingModule({
      providers: [
        provideZonelessChangeDetection(),
        { provide: AuthService, useValue: { isLoggedIn: () => signedIn, needsFreshPage: () => needsFreshPage } },
        { provide: ExternalAuthProvider, useClass: NoopExternalAuthProvider },
        { provide: Router, useValue: { navigate, parseUrl: (url: string) => url } },
        { provide: LOAD_PAGE, useValue: loadPage },
      ],
    });
    const allowed = TestBed.runInInjectionContext(() => authGuard({} as any, { url: '/chat/latest?tab=1' } as any));
    return { allowed, loadPage };
  }
  beforeEach(() => navigate.mockReset());
  afterEach(() => sessionStorage.clear());

  it('lets a signed-in user in', async () => {
    const { allowed, loadPage } = setup(false);
    expect(await allowed).toBe(true);
    expect(loadPage).not.toHaveBeenCalled();
    expect(navigate).not.toHaveBeenCalled();
  });

  it('sends others to sign in, and back to the address they asked for', async () => {
    expect(await setup(false, false).allowed).toBe(false);
    expect(navigate).toHaveBeenCalledWith(['/auth/login'], { queryParams: { returnUrl: '/chat/latest?tab=1' } });
  });

  it('loads the page from the start after a sign-in that follows a sign-out', async () => {
    const { allowed, loadPage } = setup(true);
    expect(await allowed).toBe(false);
    expect(loadPage).toHaveBeenCalledWith('/chat/latest?tab=1');
  });

  it('finishes a connector sign-in that waited for the session', async () => {
    keepSignInAnswer({ state: 's' });
    const { allowed, loadPage } = setup(false);
    expect(await allowed).toBe('/connector-sign-in');
    expect(loadPage).not.toHaveBeenCalled();
  });

  it('loads the page from the start first when both apply, and keeps the connector sign-in for it', async () => {
    keepSignInAnswer({ state: 's' });
    const { allowed, loadPage } = setup(true);
    expect(await allowed).toBe(false);
    expect(loadPage).toHaveBeenCalledWith('/chat/latest?tab=1');
    expect(keptSignInAnswer()).toEqual({ state: 's' });
  });

  it('stores the external session before loading the profile, which needs the stored token', async () => {
    const calls: string[] = [];
    const tokens = { accessToken: 'access', idToken: 'id' };
    const authService = {
      isLoggedIn: vi.fn(() => false),
      needsFreshPage: () => false,
      syncExternalTokens: vi.fn(() => calls.push('sync')),
      checkAuthState: vi.fn(() => calls.push('check')),
    };
    TestBed.configureTestingModule({
      providers: [
        provideZonelessChangeDetection(),
        { provide: AuthService, useValue: authService },
        { provide: ExternalAuthProvider, useValue: { available: true, fetchSession: () => Promise.resolve(tokens) } },
        { provide: Router, useValue: { navigate: vi.fn() } },
      ],
    });

    const allowed = await TestBed.runInInjectionContext(() => authGuard({} as any, { url: '/memory' } as any));

    expect(allowed).toBe(true);
    expect(calls).toEqual(['sync', 'check']);
    expect(authService.syncExternalTokens).toHaveBeenCalledWith(tokens, expect.any(String));
  });
});

describe('guestGuard', () => {
  it('redirects authenticated users to chat', async () => {
    const authService = {
      isLoggedIn: vi.fn().mockName('AuthService.isLoggedIn'),
    };
    const router = {
      navigate: vi.fn().mockName('Router.navigate'),
    };
    authService.isLoggedIn.mockReturnValue(true);

    TestBed.configureTestingModule({
      providers: [
        provideZonelessChangeDetection(),
        { provide: AuthService, useValue: authService },
        { provide: ExternalAuthProvider, useClass: NoopExternalAuthProvider },
        { provide: Router, useValue: router },
      ],
    });

    const allowed = await TestBed.runInInjectionContext(() => guestGuard({} as any, {} as any));

    expect(allowed).toBe(false);
    expect(router.navigate).toHaveBeenCalledWith(['/chat']);
  });

  it('allows an authenticated user onto a route that opts in via data.allowAuthenticated', async () => {
    const authService = {
      isLoggedIn: vi.fn().mockName('AuthService.isLoggedIn'),
    };
    const router = {
      navigate: vi.fn().mockName('Router.navigate'),
    };
    // Even though a session exists, the opt-out short-circuits before any
    // redirect — so isLoggedIn should not even be consulted.
    authService.isLoggedIn.mockReturnValue(true);

    TestBed.configureTestingModule({
      providers: [
        provideZonelessChangeDetection(),
        { provide: AuthService, useValue: authService },
        { provide: ExternalAuthProvider, useClass: NoopExternalAuthProvider },
        { provide: Router, useValue: router },
      ],
    });

    // Parent route with the flag living on the activating child (mirrors the
    // `/auth` -> `callback` shape).
    const route = { firstChild: { firstChild: null, data: { allowAuthenticated: true } } };
    const allowed = await TestBed.runInInjectionContext(() => guestGuard(route as any, {} as any));

    expect(allowed).toBe(true);
    expect(router.navigate).not.toHaveBeenCalled();
  });
});
