import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { environment } from '../../../environments/environment';
import { detectBrowserTimezone } from '../utils/timezone.helpers';
import { YearReviewService } from './year-review.service';

describe('YearReviewService', () => {
  it("asks for the year with the browser's timezone", () => {
    TestBed.configureTestingModule({ providers: [provideHttpClient(), provideHttpClientTesting()] });
    TestBed.inject(YearReviewService).get(2026).subscribe();

    const http = TestBed.inject(HttpTestingController);
    const { request } = http.expectOne(r => r.url === `${environment.apiUrl}/user/year/2026`);
    expect(request.method).toBe('GET');
    expect(request.params.get('tz')).toBe(detectBrowserTimezone() || null);
    http.verify();
  });
});
