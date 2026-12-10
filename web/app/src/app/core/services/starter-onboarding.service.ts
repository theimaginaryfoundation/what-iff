import { HttpClient } from '@angular/common/http';
import { Injectable, inject, signal } from '@angular/core';
import { Observable, catchError, of, tap } from 'rxjs';

import { environment } from '../../../environments/environment';
import { OnboardingChoice, OnboardingState } from '../models/starter-onboarding.model';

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

  /** Reads the account's onboarding. Never errors: a failure reads as "never offered". */
  load(): Observable<OnboardingState> {
    return this.http.get<OnboardingState>(this.apiUrl).pipe(
      tap(state => this.state.set(state)),
      catchError(err => {
        console.warn('Could not load onboarding', err);
        return of(NOT_OFFERED);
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
