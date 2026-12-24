import { HttpErrorResponse } from '@angular/common/http';
import { Observable, Subject, of, throwError } from 'rxjs';

import { pollJob } from './poll-job';

interface Status {
  status: string;
}

describe('pollJob', () => {
  const running = { status: 'processing' };
  const complete = { status: 'complete' };
  const down = () => throwError(() => new Error('down', { cause: new HttpErrorResponse({ status: 502 }) }));

  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  function follow(getStatus: () => Observable<Status>) {
    const seen: string[] = [];
    const retried = vi.fn(() => void seen.push('retry'));
    pollJob(getStatus, 1000, job => job.status === 'complete', retried).subscribe({
      next: job => seen.push(job.status),
      error: () => seen.push('error'),
      complete: () => seen.push('end'),
    });
    return seen;
  }

  it('reads until the job is done, the last answer included', () => {
    const read = vi.fn<() => Observable<Status>>().mockReturnValueOnce(of(running)).mockReturnValue(of(complete));
    const seen = follow(read);
    vi.advanceTimersByTime(5000);
    expect(seen).toEqual(['processing', 'complete', 'end']);
    expect(read).toHaveBeenCalledTimes(2);
  });

  it('asks again after a failed read', () => {
    const read = vi
      .fn<() => Observable<Status>>()
      .mockReturnValueOnce(of(running))
      .mockReturnValueOnce(down())
      .mockReturnValue(of(complete));
    const seen = follow(read);
    vi.advanceTimersByTime(5000);
    expect(seen).toEqual(['processing', 'retry', 'complete', 'end']);
  });

  it('gives up after a long run of failed reads', () => {
    const seen = follow(down);
    vi.advanceTimersByTime(60_000);
    expect(seen.filter(s => s === 'retry')).toHaveLength(29);
    expect(seen.at(-1)).toBe('error');
  });

  it('gives up at once on a job that is not there', () => {
    const seen = follow(() => throwError(() => new Error('gone', { cause: new HttpErrorResponse({ status: 404 }) })));
    vi.advanceTimersByTime(5000);
    expect(seen).toEqual(['error']);
  });

  it('waits for a read slower than the interval', () => {
    const slow = new Subject<Status>();
    const read = vi.fn(() => slow as Observable<Status>);
    const seen = follow(read);
    vi.advanceTimersByTime(3500);
    expect(read).toHaveBeenCalledTimes(1);
    slow.next(complete);
    expect(seen).toEqual(['complete', 'end']);
  });
});
