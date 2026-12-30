import { TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { Router } from '@angular/router';

import { AuthService } from '../services/auth.service';
import { ExternalAuthProvider, NoopExternalAuthProvider } from '../auth/external-auth.provider';
import { keepSignInAnswer } from '../utils/connector-sign-in-answer';
import { authGuard, guestGuard } from './auth.guard';

describe('authGuard', () => {
  const navigate = vi.fn();
  function setup(signedIn: boolean) {
    TestBed.configureTestingModule({
      providers: [
        provideZonelessChangeDetection(),
        { provide: AuthService, useValue: { isLoggedIn: () => signedIn } },
        { provide: ExternalAuthProvider, useClass: NoopExternalAuthProvider },
        { provide: Router, useValue: { navigate, parseUrl: (url: string) => url } },
      ],
    });
    return TestBed.runInInjectionContext(() => authGuard({} as any, { url: '/chat/latest?tab=1' } as any));
  }
  beforeEach(() => navigate.mockReset());
  afterEach(() => sessionStorage.clear());

  it('lets a signed-in user in', async () => {
    expect(await setup(true)).toBe(true);
    expect(navigate).not.toHaveBeenCalled();
  });

  it('sends others to sign in, and back to the address they asked for', async () => {
    expect(await setup(false)).toBe(false);
    expect(navigate).toHaveBeenCalledWith(['/auth/login'], { queryParams: { returnUrl: '/chat/latest?tab=1' } });
  });

  it('finishes a connector sign-in that waited for the session', async () => {
    keepSignInAnswer({ state: 's' });
    expect(await setup(true)).toBe('/connector-sign-in');
  });

  it('stores the external session before loading the profile, which needs the stored token', async () => {
    const calls: string[] = [];
    const tokens = { accessToken: 'access', idToken: 'id' };
    const authService = {
      isLoggedIn: vi.fn(() => false),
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
