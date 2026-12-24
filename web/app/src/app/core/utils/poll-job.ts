import { HttpErrorResponse } from '@angular/common/http';
import { EMPTY, Observable, catchError, exhaustMap, takeWhile, tap, throwError, timer } from 'rxjs';

/** Reads that may fail in a row before giving up; about a minute, so a deploy or a lost connection passes. */
const MAX_FAILED_READS = 30;

/**
 * Reads a job's status every intervalMs until isDone, the finished job included. The job runs on the
 * server whether or not it can be read, so a failed read is asked again (onRetry says so on screen)
 * and only a long run of them, or an answer that will not change, such as 404, fails the stream. A
 * read slower than the interval is waited for.
 */
export function pollJob<T>(
  getStatus: () => Observable<T>,
  intervalMs: number,
  isDone: (job: T) => boolean,
  onRetry: () => void,
): Observable<T> {
  let failures = 0;
  return timer(0, intervalMs).pipe(
    exhaustMap(() =>
      getStatus().pipe(
        tap(() => (failures = 0)),
        catchError((error: unknown) => {
          failures += 1;
          if (failures >= MAX_FAILED_READS || isRefusal(error)) return throwError(() => error);
          onRetry();
          return EMPTY;
        }),
      ),
    ),
    takeWhile(job => !isDone(job), true),
  );
}

/** A 4xx other than a timeout or a rate limit: asking again gets the same answer. */
function isRefusal(error: unknown): boolean {
  const response = error instanceof Error && error.cause instanceof HttpErrorResponse ? error.cause : error;
  if (!(response instanceof HttpErrorResponse)) return false;
  return response.status >= 400 && response.status < 500 && response.status !== 408 && response.status !== 429;
}
