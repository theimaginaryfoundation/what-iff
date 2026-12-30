import { provideZonelessChangeDetection } from '@angular/core';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { Router } from '@angular/router';

import { environment } from '../../../environments/environment';
import { ExternalAuthProvider, NoopExternalAuthProvider } from '../auth/external-auth.provider';
import { AuthService } from './auth.service';
import { ConfirmationService } from './confirmation.service';
import { CurrentTimezoneService } from './current-timezone.service';
import { UnsavedChangesService } from './unsaved-changes.service';
import { LoggerService } from './logger.service';

const PROFILE_URL = `${environment.apiUrl}/user/profile`;

describe('AuthService session check at startup', () => {
  let http: HttpTestingController;

  /** Starts the service with a stored session and returns its pending profile request. */
  async function start() {
    TestBed.inject(AuthService);
    await new Promise(resolve => setTimeout(resolve, 0));
    return http.expectOne(PROFILE_URL);
  }

  beforeEach(() => {
    sessionStorage.setItem('access_token', 'access');
    sessionStorage.setItem('refresh_token', 'refresh');
    TestBed.configureTestingModule({
      providers: [
        provideZonelessChangeDetection(),
        provideHttpClient(),
        provideHttpClientTesting(),
        { provide: Router, useValue: { navigate: vi.fn() } },
        { provide: ExternalAuthProvider, useClass: NoopExternalAuthProvider },
        { provide: LoggerService, useValue: { error: vi.fn() } },
      ],
    });
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    http.verify();
    sessionStorage.clear();
  });

  it('keeps the session when the browser cancels the request, as navigating away does', async () => {
    (await start()).error(new ProgressEvent('abort'), { status: 0, statusText: 'Unknown Error' });
    expect(sessionStorage.getItem('access_token')).toBe('access');
    expect(sessionStorage.getItem('refresh_token')).toBe('refresh');
    expect(TestBed.inject(AuthService).isLoggedIn()).toBe(true);
  });

  it('keeps the session on a server error', async () => {
    (await start()).flush({ message: 'down' }, { status: 503, statusText: 'Service Unavailable' });
    expect(sessionStorage.getItem('access_token')).toBe('access');
  });

  it.each([401, 403])('signs out when the server rejects the session (%i)', async status => {
    (await start()).flush({ message: 'no' }, { status, statusText: 'Rejected' });
    expect(sessionStorage.getItem('access_token')).toBeNull();
    expect(sessionStorage.getItem('refresh_token')).toBeNull();
    expect(TestBed.inject(AuthService).isLoggedIn()).toBe(false);
  });

  it('does not show the old user when the answer comes after signing out', async () => {
    const pending = await start();
    TestBed.inject(AuthService).logout();
    pending.flush({ id: 'u1', username: 'gori' });
    expect(TestBed.inject(AuthService).isLoggedIn()).toBe(false);
    expect(TestBed.inject(AuthService).currentUser()).toBeNull();
  });
});

describe('AuthService sign-out with unsaved edits', () => {
  const confirmDiscardChanges = vi.fn();
  const navigate = vi.fn();

  beforeEach(() => {
    sessionStorage.setItem('access_token', 'access');
    confirmDiscardChanges.mockReset();
    navigate.mockReset();
    TestBed.configureTestingModule({
      providers: [
        provideZonelessChangeDetection(),
        provideHttpClient(),
        provideHttpClientTesting(),
        { provide: Router, useValue: { navigate } },
        { provide: ExternalAuthProvider, useClass: NoopExternalAuthProvider },
        { provide: LoggerService, useValue: { error: vi.fn() } },
        { provide: ConfirmationService, useValue: { confirmDiscardChanges } },
      ],
    });
    TestBed.inject(UnsavedChangesService).set(true);
  });

  afterEach(() => sessionStorage.clear());

  it('stays signed in when the user keeps editing', async () => {
    confirmDiscardChanges.mockResolvedValue(false);
    await TestBed.inject(AuthService).logoutPreferred('local');
    expect(sessionStorage.getItem('access_token')).toBe('access');
    expect(navigate).not.toHaveBeenCalled();
  });

  it('signs out once the user agrees to discard the edits', async () => {
    confirmDiscardChanges.mockResolvedValue(true);
    await TestBed.inject(AuthService).logoutPreferred('local');
    expect(sessionStorage.getItem('access_token')).toBeNull();
    expect(navigate).toHaveBeenCalledWith(['/auth/login']);
  });
});

describe('AuthService account changes', () => {
  let http: HttpTestingController;
  let auth: AuthService;

  beforeEach(async () => {
    sessionStorage.setItem('access_token', 'access');
    sessionStorage.setItem('refresh_token', 'refresh');
    TestBed.configureTestingModule({
      providers: [
        provideZonelessChangeDetection(),
        provideHttpClient(),
        provideHttpClientTesting(),
        { provide: Router, useValue: { navigate: vi.fn() } },
        { provide: ExternalAuthProvider, useClass: NoopExternalAuthProvider },
        { provide: LoggerService, useValue: { error: vi.fn() } },
        { provide: CurrentTimezoneService, useValue: { start: vi.fn(), stop: vi.fn() } },
      ],
    });
    http = TestBed.inject(HttpTestingController);
    auth = TestBed.inject(AuthService);
    await new Promise(resolve => setTimeout(resolve, 0));
    http.expectOne(PROFILE_URL).error(new ProgressEvent('abort'));
  });

  afterEach(() => {
    http.verify();
    sessionStorage.clear();
  });

  function change(answer: object): void {
    auth.updatePassword({ current_password: 'old-password', new_password: 'new-password' }).subscribe();
    http.expectOne(`${environment.apiUrl}/user/password`).flush(answer);
  }

  it('keeps this browser signed in with the new session', () => {
    change({ message: 'ok', access_token: 'access-2', refresh_token: 'refresh-2' });
    expect(sessionStorage.getItem('access_token')).toBe('access-2');
    expect(sessionStorage.getItem('refresh_token')).toBe('refresh-2');
  });

  it('leaves the stored tokens alone when the answer has none', () => {
    change({ message: 'ok' });
    expect(sessionStorage.getItem('access_token')).toBe('access');
  });

  it('stays signed out when a password change answers after signing out', () => {
    auth.updatePassword({ current_password: 'old-password', new_password: 'new-password' }).subscribe();
    auth.logout();
    http.expectOne(`${environment.apiUrl}/user/password`).flush({ message: 'ok', access_token: 'access-2', refresh_token: 'refresh-2' });
    expect(sessionStorage.getItem('access_token')).toBeNull();
    expect(sessionStorage.getItem('refresh_token')).toBeNull();
  });
});
