import { provideZonelessChangeDetection } from '@angular/core';
import { provideHttpClient, withXhr } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { environment } from '../../../environments/environment';
import { StarterOnboardingService } from './starter-onboarding.service';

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
