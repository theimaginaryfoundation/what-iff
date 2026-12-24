import { HttpErrorResponse } from '@angular/common/http';
import { Observable, map, of, throwError, timer } from 'rxjs';

import { Job, JobStatus } from '../models/job.model';
import { pollJobUntilTerminal } from './poll-job';

const job = (status: JobStatus) => ({ id: 'job-1', status }) as Job;
const failWith = (status: number) => throwError(() => new HttpErrorResponse({ status }));

describe('pollJobUntilTerminal', () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  /** Polls every 100 ms; each check gives the next answer, and the last one repeats. */
  function poll(...answers: Observable<Job>[]) {
    const onRetry = vi.fn();
    const check = vi.fn(() => answers[Math.min(check.mock.calls.length, answers.length) - 1]);
    const seen: string[] = [];
    pollJobUntilTerminal(check, 100, onRetry).subscribe({
      next: j => seen.push(j.status),
      error: () => seen.push('error'),
      complete: () => seen.push('done'),
    });
    return { check, onRetry, seen };
  }

  it.each(['complete', 'failed', 'cancelled'] as const)('ends after a %s job', status => {
    const { check, seen } = poll(of(job('processing')), of(job(status)));
    vi.advanceTimersByTime(1000);
    expect(seen).toEqual(['processing', status, 'done']);
    expect(check).toHaveBeenCalledTimes(2);
  });

  it('waits for an answer slower than the interval', () => {
    const { check, seen } = poll(timer(250).pipe(map(() => job('complete'))));
    vi.advanceTimersByTime(1000);
    expect(seen).toEqual(['complete', 'done']);
    expect(check).toHaveBeenCalledTimes(1);
  });

  it.each([0, 408, 429, 500, 502])('says it is trying again after a check that fails with %i, and goes on', status => {
    const { onRetry, seen } = poll(failWith(status), of(job('complete')));
    vi.advanceTimersByTime(1000);
    expect(seen).toEqual(['complete', 'done']);
    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  it.each([400, 401, 403, 404])('gives up at once on a %i, also as the cause of an Error', status => {
    const cause = new HttpErrorResponse({ status });
    for (const error of [cause, new Error('mapped', { cause })]) {
      const { check, onRetry, seen } = poll(throwError(() => error));
      vi.advanceTimersByTime(1000);
      expect(seen).toEqual(['error']);
      expect(check).toHaveBeenCalledTimes(1);
      expect(onRetry).not.toHaveBeenCalled();
    }
  });

  it('gives up when the server keeps failing', () => {
    const { check, onRetry, seen } = poll(failWith(503));
    vi.advanceTimersByTime(60_000);
    expect(seen).toEqual(['error']);
    expect(check).toHaveBeenCalledTimes(30);
    expect(onRetry).toHaveBeenCalledTimes(29);
  });
});
