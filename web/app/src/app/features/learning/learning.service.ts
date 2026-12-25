import { HttpClient, HttpErrorResponse } from '@angular/common/http';
import { Injectable, computed, inject, signal } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { environment } from '../../../environments/environment';
import { AuthService } from '../../core/services/auth.service';
import { ConfirmationService } from '../../core/services/confirmation.service';
import { UnsavedChangesService } from '../../core/services/unsaved-changes.service';
import type { Lesson } from './learning.model';
import { FinishedLesson, enterSampleSpace, finishedLessons, forgetFinished, inSampleSpace } from './sample-space/visit';

interface LearningResponse {
  /** Ids of finished lessons, oldest first. */
  completed: string[];
  /** Credits each lesson still pays this account. Empty where lessons pay nothing. */
  rewards: Record<string, number>;
  /** What the lesson just finished paid. */
  granted_credits?: number;
}

/** An account's progress in the learning center, and the way into the sample space (ADR 0x068). */
@Injectable({ providedIn: 'root' })
export class LearningService {
  private readonly http = inject(HttpClient);
  private readonly auth = inject(AuthService);
  private readonly unsaved = inject(UnsavedChangesService);
  private readonly confirmation = inject(ConfirmationService);
  private readonly url = `${environment.apiUrl}/learning`;

  private readonly progress = signal<LearningResponse | null>(null);
  /** The progress could not be read or saved. The lessons work regardless. */
  readonly failed = signal(false);
  /** Lessons the server has just been told about, and what they paid. */
  readonly news = signal<{ readonly lessons: readonly string[]; readonly credits: number } | null>(null);

  readonly loaded = computed(() => this.progress() !== null);
  readonly completed = computed(() => new Set(this.progress()?.completed));
  readonly rewards = computed(() => this.progress()?.rewards ?? {});

  /** Saves what was finished in the sample space since last time, then reads where the account is. */
  async load(): Promise<void> {
    if (inSampleSpace()) return;
    this.failed.set(false);
    try {
      const waiting = finishedLessons();
      const me = waiting.length ? await this.account() : null;
      const mine = waiting.filter(finished => finished.account === null || finished.account === me);
      let credits = 0;
      for (const finished of mine) credits += await this.complete(finished);
      if (mine.length) this.news.set({ lessons: mine.map(finished => finished.lesson), credits });
      this.progress.set(await firstValueFrom(this.http.get<LearningResponse>(this.url)));
    } catch {
      this.failed.set(true);
    }
  }

  /** Opens a lesson: loads this tab again as the sample space, at the lesson's first stop. */
  async start(lesson: Lesson): Promise<void> {
    if (this.unsaved.hasPending() && !(await this.confirmation.confirmDiscardChanges())) return;
    // Without the profile the lesson still opens. It then counts for whoever opens the learning center next.
    const account = await this.account().catch(() => null);
    enterSampleSpace({ lesson: lesson.id, stop: 0, account }, lesson.stops[0].route);
  }

  /** Starts the lesson everybody is offered first. */
  async startFirst(): Promise<void> {
    const { LESSONS } = await import('./lessons');
    return this.start(LESSONS[0]);
  }

  private async complete(finished: FinishedLesson): Promise<number> {
    try {
      const saved = await firstValueFrom(this.http.post<LearningResponse>(`${this.url}/complete`, { lesson_id: finished.lesson }));
      forgetFinished([finished]);
      return saved.granted_credits ?? 0;
    } catch (error) {
      // A lesson the server will never take must not stand in the way of the others.
      if (!(error instanceof HttpErrorResponse) || error.status !== 400) throw error;
      forgetFinished([finished]);
      return 0;
    }
  }

  /** Right after a page load, as on the way out of a tour, the profile is still on its way. */
  private async account(): Promise<string> {
    return (this.auth.currentUser() ?? (await firstValueFrom(this.auth.getUserProfile()))).id;
  }
}
