import { DOCUMENT } from '@angular/common';
import { HttpClient } from '@angular/common/http';
import { Injectable, computed, inject, signal } from '@angular/core';

import { environment } from '../../../environments/environment';
import { CurrentTimezoneReport, UserResponse } from '../models/user.model';
import { detectBrowserTimezone } from '../utils/timezone.helpers';

/**
 * Tells the API which timezone the browser is in, so jobs set to follow the user run at the same
 * local time on a trip (ADR 0x054). Best effort: it reports when a user signs in and whenever the
 * tab becomes visible again, and only when the zone differs from the one the API last heard.
 *
 * When the user's devices keep reporting different zones, the API pauses following and says so;
 * `followingPausedAt` then holds when, until the user resumes.
 */
@Injectable({ providedIn: 'root' })
export class CurrentTimezoneService {
  private readonly http = inject(HttpClient);
  private readonly document = inject(DOCUMENT);
  private readonly url = `${environment.apiUrl}/user/current-timezone`;

  private active = false;
  /** The zone the API has (or is being sent); null when unknown. */
  private known: string | null = null;
  /** A report is waiting for its answer. */
  private inFlight = false;
  /** The zone should be checked again once the report in flight answers. */
  private recheck = false;
  private readonly onVisibilityChange = () => {
    if (this.document.visibilityState === 'visible') this.report();
  };

  private readonly pausedAt = signal<string | null>(null);
  /** When following the user's timezone was paused (ISO time), or null while it is on. */
  readonly followingPausedAt = this.pausedAt.asReadonly();
  readonly followingPaused = computed(() => this.pausedAt() !== null);

  private readonly resumingState = signal(false);
  private readonly resumeErrorState = signal<string | null>(null);
  /** True while a resume request is in flight. */
  readonly resuming = this.resumingState.asReadonly();
  /** Why the last resume failed, for whichever view started it. */
  readonly resumeError = this.resumeErrorState.asReadonly();

  /** Starts reporting for a signed-in user, whose profile carries what the API has now. */
  start(user: UserResponse): void {
    this.known = (user.current_timezone ?? '').trim() || null;
    this.pausedAt.set(user.timezone_following_paused_at ?? null);
    if (!this.active) {
      this.active = true;
      this.document.addEventListener('visibilitychange', this.onVisibilityChange);
    }
    this.report();
  }

  /** Stops reporting (sign-out). */
  stop(): void {
    if (this.active) {
      this.document.removeEventListener('visibilitychange', this.onVisibilityChange);
    }
    this.active = false;
    this.known = null;
    this.pausedAt.set(null);
  }

  /** Ends a pause, then reports this browser's zone straight away. */
  resume(): void {
    if (this.resumingState()) return;
    this.resumingState.set(true);
    this.resumeErrorState.set(null);
    this.http.post<void>(`${this.url}/resume`, {}).subscribe({
      next: () => {
        this.resumingState.set(false);
        this.pausedAt.set(null);
        this.known = null;
        this.report();
      },
      error: () => {
        this.resumingState.set(false);
        this.resumeErrorState.set("Couldn't resume following. Try again.");
      },
    });
  }

  /**
   * Reports one at a time: while a report is in flight, a newer visibility change only marks that
   * the zone should be checked again once it answers, so this tab's reports can't arrive out of
   * order. Each report also says when it was made, and the API ignores one older than the last it
   * applied (another device's newer report, for instance).
   */
  private report(): void {
    if (!this.active || this.pausedAt()) return;
    if (this.inFlight) {
      this.recheck = true;
      return;
    }
    const zone = detectBrowserTimezone();
    if (!zone || zone === this.known) return;
    this.known = zone;
    this.inFlight = true;
    this.http
      .put<CurrentTimezoneReport>(this.url, { timezone: zone, reported_at: new Date().toISOString() })
      .subscribe({
        next: report => {
          if (report?.timezone_following_paused_at) {
            this.pausedAt.set(report.timezone_following_paused_at);
          } else if (report) {
            // The zone the API kept: a report it ignored as older leaves its own, so the next
            // visibility change sends this zone again instead of assuming the API has it.
            this.known = (report.current_timezone ?? '').trim() || null;
          }
          this.settle();
        },
        // Best effort, no backoff on purpose: forget the zone so the next visibility change sends
        // it again rather than assuming the API has it.
        error: () => {
          if (this.known === zone) this.known = null;
          this.settle();
        },
      });
  }

  private settle(): void {
    this.inFlight = false;
    if (this.recheck) {
      this.recheck = false;
      this.report();
    }
  }
}
