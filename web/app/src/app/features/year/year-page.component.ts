import { AsyncPipe } from '@angular/common';
import { HttpErrorResponse } from '@angular/common/http';
import { ChangeDetectionStrategy, Component, computed, inject, signal } from '@angular/core';
import { takeUntilDestroyed, toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { Subject, catchError, combineLatest, map, of, startWith, switchMap, tap } from 'rxjs';

import { YearInReview } from '../../core/models/year-review.model';
import { AuthImagePipe } from '../../core/pipes/auth-image.pipe';
import { YearReviewService } from '../../core/services/year-review.service';
import { apiErrorMessage } from '../../core/utils/api-error.helpers';
import { AvatarComponent, ButtonComponent, SpinnerComponent, TooltipDirective } from '../../shared/ui';
import { YearCalendarComponent } from './year-calendar.component';
import * as copy from './year-copy';

type State = { kind: 'loading' } | { kind: 'ready'; review: YearInReview } | { kind: 'empty' } | { kind: 'error'; message: string };

/** "Your year": a person's year with their personalities, told once down one page. Only they see it. */
@Component({
  selector: 'app-year-page',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [
    AsyncPipe,
    RouterLink,
    AuthImagePipe,
    AvatarComponent,
    ButtonComponent,
    SpinnerComponent,
    TooltipDirective,
    YearCalendarComponent,
  ],
  templateUrl: './year-page.component.html',
  styleUrl: './year-page.component.scss',
})
export class YearPageComponent {
  private readonly service = inject(YearReviewService);
  private readonly retry$ = new Subject<void>();

  protected readonly copy = copy;
  protected readonly now = new Date();
  protected readonly thisYear = this.now.getFullYear();
  /** The year asked for, as it is in the address. */
  protected readonly year = toSignal(inject(ActivatedRoute).paramMap.pipe(map(p => p.get('year') ?? '')), { requireSync: true });
  protected readonly state = signal<State>({ kind: 'loading' });

  protected readonly review = computed(() => {
    const s = this.state();
    return s.kind === 'ready' ? s.review : null;
  });

  /** Today where the review counts its days. */
  protected readonly today = computed(() => {
    const parts = new Intl.DateTimeFormat('en-CA', {
      timeZone: this.review()?.timezone,
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
    });
    return parts.format(this.now);
  });

  /** The 24 bars, as shares of the tallest. */
  protected readonly hours = computed(() => {
    const hours = this.review()?.hours ?? [];
    const most = Math.max(1, ...hours);
    return hours.map((n, hour) => ({ hour, share: n / most, favorite: hour === this.review()?.favorite_hour, tip: copy.hourTip(hour, n) }));
  });
  protected readonly hourLabels = [0, 6, 12, 18].map(hour => ({ hour, name: copy.hourName(hour) }));

  constructor() {
    combineLatest([inject(ActivatedRoute).paramMap, this.retry$.pipe(startWith(undefined))])
      .pipe(
        map(([params]) => params.get('year') ?? ''),
        tap(() => this.state.set({ kind: 'loading' })),
        switchMap(year => (/^\d{4}$/.test(year) ? this.load(Number(year)) : of<State>({ kind: 'empty' }))),
        takeUntilDestroyed(),
      )
      .subscribe(state => this.state.set(state));
  }

  protected retry(): void {
    this.retry$.next();
  }

  private load(year: number) {
    return this.service.get(year).pipe(
      map((review): State => (review.messages_sent > 0 ? { kind: 'ready', review } : { kind: 'empty' })),
      catchError((err: unknown) =>
        of<State>(
          err instanceof HttpErrorResponse && err.status === 404
            ? { kind: 'empty' }
            : { kind: 'error', message: apiErrorMessage(err, 'Your year could not be loaded.') },
        ),
      ),
    );
  }
}
