import { TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { Router } from '@angular/router';

import { AuthService } from '../services/auth.service';
import { ExternalAuthProvider, NoopExternalAuthProvider } from '../auth/external-auth.provider';
import { keepSignInAnswer } from '../utils/connector-sign-in-answer';
import { authGuard, guestGuard } from './auth.guard';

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

describe('authGuard', () => {
  const navigate = vi.fn();
  const run = (signedIn: boolean) => {
    TestBed.configureTestingModule({
      providers: [
        provideZonelessChangeDetection(),
        { provide: AuthService, useValue: { isLoggedIn: () => signedIn } },
        { provide: ExternalAuthProvider, useClass: NoopExternalAuthProvider },
        { provide: Router, useValue: { navigate, parseUrl: (url: string) => url } },
      ],
    });
    return TestBed.runInInjectionContext(() => authGuard({} as any, { url: '/chat' } as any));
  };
  beforeEach(() => navigate.mockReset());
  afterEach(() => sessionStorage.clear());

  it('lets a signed-in person through, and sends others to sign in', async () => {
    expect(await run(true)).toBe(true);
    expect(navigate).not.toHaveBeenCalled();
    TestBed.resetTestingModule();
    expect(await run(false)).toBe(false);
    expect(navigate).toHaveBeenCalledWith(['/auth/login'], { queryParams: { returnUrl: '/chat' } });
  });

  it('finishes a connector sign-in that waited for the session', async () => {
    keepSignInAnswer({ state: 's' });
    expect(await run(true)).toBe('/connector-sign-in');
  });
});
