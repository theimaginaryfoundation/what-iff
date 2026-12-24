import { HttpErrorResponse } from '@angular/common/http';
import { EMPTY, Observable, catchError, defer, exhaustMap, takeWhile, tap, throwError, timer } from 'rxjs';

import { Job, JobStatus } from '../models/job.model';

/** The statuses after which a job never changes. Mirrors the terminal `models.JobStatus` values on the server. */
const TERMINAL_JOB_STATUSES: readonly JobStatus[] = ['complete', 'failed', 'cancelled'];

export function isTerminalJobStatus(status: JobStatus): boolean {
  return TERMINAL_JOB_STATUSES.includes(status);
}

/** How many checks in a row may fail before polling gives up: a minute or so, enough for the API to restart. */
const MAX_FAILED_POLLS = 30;

/** Answers that will not change by asking again. */
const REFUSED = [401, 403, 404];

/**
 * Checks a job every `intervalMs` and emits each answer, the terminal one last. A failed check says
 * nothing about the job, so it is skipped; the stream errors only when the server refuses the
 * request or keeps failing. `check` may rethrow the response as an Error's `cause`.
 */
export function pollJobUntilTerminal(check: () => Observable<Job>, intervalMs: number): Observable<Job> {
  return defer(() => {
    let failures = 0;
    return timer(0, intervalMs).pipe(
      // exhaustMap, not switchMap: switchMap would cancel every answer that takes longer than the interval.
      exhaustMap(() =>
        check().pipe(
          tap(() => (failures = 0)),
          catchError((error: unknown) => {
            failures += 1;
            return failures >= MAX_FAILED_POLLS || isRefused(error) ? throwError(() => error) : EMPTY;
          }),
        ),
      ),
      takeWhile(job => !isTerminalJobStatus(job.status), true),
    );
  });
}

function isRefused(error: unknown): boolean {
  const response = error instanceof Error ? error.cause : error;
  return response instanceof HttpErrorResponse && REFUSED.includes(response.status);
}
