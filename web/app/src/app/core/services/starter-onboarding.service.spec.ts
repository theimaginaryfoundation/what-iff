import { provideZonelessChangeDetection } from '@angular/core';
import { provideHttpClient, withXhr } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { environment } from '../../../environments/environment';
import { LOAD_RETRIES, LOAD_RETRY_DELAY_MS, OnboardingLoad, StarterOnboardingService } from './starter-onboarding.service';

describe('StarterOnboardingService', () => {
  let service: StarterOnboardingService;
  let http: HttpTestingController;
  const url = `${environment.apiUrl}/onboarding`;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [provideZonelessChangeDetection(), provideHttpClient(withXhr()), provideHttpClientTesting()],
    });
    service = TestBed.inject(StarterOnboardingService);
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => http.verify());

  describe('load', () => {
    afterEach(() => vi.useRealTimers());

    it('caches and returns what the server says', () => {
      let got: OnboardingLoad | undefined;
      service.load().subscribe(s => (got = s));
      http.expectOne(url).flush({ status: 'pending', starter_personality_id: null });

      expect(got).toEqual({ status: 'pending', starter_personality_id: null });
      expect(service.state()?.status).toBe('pending');
    });

    it('retries a transient failure and uses the answer', async () => {
      vi.useFakeTimers();
      let got: OnboardingLoad | undefined;
      service.load().subscribe(s => (got = s));
      http.expectOne(url).flush(null, { status: 503, statusText: 'Unavailable' });
      await vi.advanceTimersByTimeAsync(LOAD_RETRY_DELAY_MS);
      http.expectOne(url).flush({ status: 'pending', starter_personality_id: null });

      expect(got?.status).toBe('pending');
      expect(got?.unreachable).toBeUndefined();
    });

    it('reads as unreachable, not "never offered", once retries run out, and caches nothing', async () => {
      vi.useFakeTimers();
      const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
      let got: OnboardingLoad | undefined;
      service.load().subscribe(s => (got = s));
      for (let attempt = 0; attempt <= LOAD_RETRIES; attempt++) {
        http.expectOne(url).error(new ProgressEvent('error'), { status: 0 });
        await vi.advanceTimersByTimeAsync(LOAD_RETRY_DELAY_MS * (attempt + 1));
      }

      expect(got?.unreachable).toBe(true);
      expect(service.state()).toBeNull();
      error.mockRestore();
    });

    it('does not retry a client error', () => {
      const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
      let got: OnboardingLoad | undefined;
      service.load().subscribe(s => (got = s));
      http.expectOne(url).flush(null, { status: 403, statusText: 'Forbidden' });

      expect(got?.unreachable).toBe(true);
      error.mockRestore();
    });

    it('treats a server without onboarding (404) as never offered', () => {
      let got: OnboardingLoad | undefined;
      service.load().subscribe(s => (got = s));
      http.expectOne(url).flush(null, { status: 404, statusText: 'Not Found' });

      expect(got).toEqual({ status: '', starter_personality_id: null });
    });
  });

  it('restart posts to /onboarding/restart and drops the cached state', () => {
    service.state.set({ status: 'chosen', starter_personality_id: null, can_restart: true });

    let done = false;
    service.restart().subscribe(() => (done = true));
    const req = http.expectOne(`${url}/restart`);
    expect(req.request.method).toBe('POST');
    req.flush(null, { status: 204, statusText: 'No Content' });

    expect(done).toBe(true);
    expect(service.state()).toBeNull();
  });

  it('keeps the cached state when the restart is refused', () => {
    const before = { status: 'chosen' as const, starter_personality_id: null, can_restart: true };
    service.state.set(before);

    let failed = false;
    service.restart().subscribe({ error: () => (failed = true) });
    http.expectOne(`${url}/restart`).flush({ message: 'no' }, { status: 409, statusText: 'Conflict' });

    expect(failed).toBe(true);
    expect(service.state()).toBe(before);
  });
});
