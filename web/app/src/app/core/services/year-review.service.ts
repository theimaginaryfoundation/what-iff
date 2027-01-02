import { HttpClient } from '@angular/common/http';
import { Injectable, inject } from '@angular/core';
import { Observable } from 'rxjs';

import { environment } from '../../../environments/environment';
import { YearInReview } from '../models/year-review.model';
import { detectBrowserTimezone } from '../utils/timezone.helpers';

@Injectable({ providedIn: 'root' })
export class YearReviewService {
  private readonly http = inject(HttpClient);

  /** The signed-in person's year; 404 for a year that is still to come or passed without a message. */
  get(year: number): Observable<YearInReview> {
    const tz = detectBrowserTimezone();
    return this.http.get<YearInReview>(`${environment.apiUrl}/user/year/${year}`, { params: tz ? { tz } : {} });
  }
}
