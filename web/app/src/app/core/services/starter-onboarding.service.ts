import { HttpClient, HttpErrorResponse } from '@angular/common/http';
import { Injectable, inject, signal } from '@angular/core';
import { Observable, catchError, of, retry, tap, throwError, timer } from 'rxjs';

import { environment } from '../../../environments/environment';
import { OnboardingChoice, OnboardingState } from '../models/starter-onboarding.model';

/**
 * What {@link StarterOnboardingService.load} resolves to: the server's state, or, when it could
 * not be read, a "never offered" state marked `unreachable` so callers can tell the two apart.
 */
export type OnboardingLoad = OnboardingState & { unreachable?: true };

/** How often, and how far apart, load() retries a transient failure before giving up. */
export const LOAD_RETRIES = 2;
export const LOAD_RETRY_DELAY_MS = 400;

/**
 * New-account onboarding (ADR 0x057): the account's status, the starter catalogue it may choose
 * from, and choosing or skipping. The last state read is kept in {@link state} so the chat page
 * can show the chosen starter's chips without asking again.
 */
@Injectable({ providedIn: 'root' })
export class StarterOnboardingService {
  private readonly http = inject(HttpClient);
  private readonly apiUrl = `${environment.apiUrl}/onboarding`;

  /** The last onboarding state read (or set by a choice), or null before the first read. */
  readonly state = signal<OnboardingState | null>(null);

  /**
   * Reads the account's onboarding. Never errors, so the app is never blocked on it. The server
   * answers "never offered" with a 200 (status ''), so a failure is not that: a transient one
   * (network, 5xx, 429) is retried a couple of times, then reads as `unreachable` for the caller
   * to handle. A 404 is a server without onboarding at all, which is "never offered". A failed
   * read is not cached in {@link state}, so the next load() asks again.
   */
  load(): Observable<OnboardingLoad> {
    return this.http.get<OnboardingState>(this.apiUrl).pipe(
      retry({
        count: LOAD_RETRIES,
        delay: (err, attempt) => (isTransient(err) ? timer(LOAD_RETRY_DELAY_MS * attempt) : throwError(() => err)),
      }),
      tap(state => this.state.set(state)),
      catchError((err): Observable<OnboardingLoad> => {
        if (err instanceof HttpErrorResponse && err.status === 404) return of(NOT_OFFERED);
        console.error('Could not load onboarding', err);
        return of(UNREACHABLE);
      }),
    );
  }

  /** Installs the chosen starter. Errors reach the caller (the chooser shows them). */
  choose(optionId: string): Observable<OnboardingChoice> {
    return this.http.post<OnboardingChoice>(`${this.apiUrl}/choose`, { option_id: optionId }).pipe(
      tap(choice =>
        this.state.set({
          status: 'chosen',
          option_id: optionId,
          starter_personality_id: choice.personality_id,
          starters: choice.starters,
        }),
      ),
    );
  }

  /** Records that the account sets things up itself. */
  skip(): Observable<void> {
    return this.http.post<void>(`${this.apiUrl}/skip`, {}).pipe(
      tap(() => {
        const current = this.state();
        this.state.set({ status: 'skipped', starter_personality_id: current?.starter_personality_id ?? null });
      }),
    );
  }

  /**
   * Reopens the starter chooser for an account that deleted its only personality. Errors reach
   * the caller (409: it has one again, or a choice is still installing). The cached state is
   * dropped so the guard and the chooser read the new "pending" from the server.
   */
  restart(): Observable<void> {
    return this.http.post<void>(`${this.apiUrl}/restart`, {}).pipe(tap(() => this.state.set(null)));
  }

  /** Forgets the cached state. Called on logout. */
  clearCache(): void {
    this.state.set(null);
  }
}

const NOT_OFFERED: OnboardingState = { status: '', starter_personality_id: null };
const UNREACHABLE: OnboardingLoad = { ...NOT_OFFERED, unreachable: true };

/** A failure worth asking again for: no response, a timeout, rate limiting or a server error. */
function isTransient(err: unknown): boolean {
  if (!(err instanceof HttpErrorResponse)) return false;
  return err.status === 0 || err.status === 408 || err.status === 429 || err.status >= 500;
}
