import { provideZonelessChangeDetection } from '@angular/core';
import { HttpClient, provideHttpClient, withInterceptors } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { Router } from '@angular/router';
import { firstValueFrom } from 'rxjs';

import { accountLockInterceptor } from './account-lock.interceptor';

describe('accountLockInterceptor', () => {
  let http: HttpClient;
  let backend: HttpTestingController;
  let router: { url: string; navigateByUrl: ReturnType<typeof vi.fn> };

  beforeEach(() => {
    router = { url: '/chat', navigateByUrl: vi.fn(() => Promise.resolve(true)) };
    TestBed.configureTestingModule({
      providers: [
        provideZonelessChangeDetection(),
        provideHttpClient(withInterceptors([accountLockInterceptor])),
        provideHttpClientTesting(),
        { provide: Router, useValue: router },
      ],
    });
    http = TestBed.inject(HttpClient);
    backend = TestBed.inject(HttpTestingController);
  });

  afterEach(() => backend.verify());

  it('sends a locked account to the restore screen and still fails the request', async () => {
    const result = firstValueFrom(http.get('/api/chat'));
    backend.expectOne('/api/chat').flush({ code: 'account_pending_deletion', message: 'locked' }, { status: 403, statusText: 'Forbidden' });
    await expect(result).rejects.toMatchObject({ status: 403 });
    expect(router.navigateByUrl).toHaveBeenCalledWith('/account-deletion');
  });

  it('leaves other 403s alone', async () => {
    const result = firstValueFrom(http.get('/api/chat'));
    backend.expectOne('/api/chat').flush({ code: 'forbidden', message: 'no' }, { status: 403, statusText: 'Forbidden' });
    await expect(result).rejects.toMatchObject({ status: 403 });
    expect(router.navigateByUrl).not.toHaveBeenCalled();
  });

  it('does not navigate again from the restore screen', async () => {
    router.url = '/account-deletion';
    const result = firstValueFrom(http.get('/api/chat'));
    backend.expectOne('/api/chat').flush({ code: 'account_pending_deletion', message: 'locked' }, { status: 403, statusText: 'Forbidden' });
    await expect(result).rejects.toMatchObject({ status: 403 });
    expect(router.navigateByUrl).not.toHaveBeenCalled();
  });
});
