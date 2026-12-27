import { Injectable, signal, computed } from '@angular/core';
import { catchError, EMPTY, exhaustMap, finalize, forkJoin, map, Observable, of, Subscription, timer } from 'rxjs';

import { AgentJob, AgentJobFilters, AgentJobStatus, AgentJobScheduleType } from '../models/agent-job.model';
import { AgentJobService } from './agent-job.service';
import { inject } from '@angular/core';
import { isTerminalStatus } from '../../features/agent-job/helpers/job-status.helpers';

/** Every job status, in the order the filter lists them. */
export const JOB_STATUSES: readonly AgentJobStatus[] = ['active', 'needs_values', 'failed', 'paused', 'complete'];

/**
 * The statuses the page opens on: jobs that run, and jobs that want attention. Paused jobs and
 * one-offs that ran are left for the user to ask for (#671).
 */
export const DEFAULT_JOB_STATUSES: readonly AgentJobStatus[] = ['active', 'needs_values', 'failed'];

export interface JobViewFilters {
  search: string;
  /** Jobs in any of these; all of them, or none, shows every job. */
  statuses: readonly AgentJobStatus[];
  scheduleType: AgentJobScheduleType | '';
}

const DEFAULT_FILTERS: JobViewFilters = {
  search: '',
  statuses: DEFAULT_JOB_STATUSES,
  scheduleType: '',
};

@Injectable({ providedIn: 'root' })
export class JobViewService {
  private readonly agentJobService = inject(AgentJobService);
  private pollingSub: Subscription | null = null;
  private loadSub: Subscription | null = null;
  private hiddenSub: Subscription | null = null;

  readonly pageSize = 12;
  readonly jobs = signal<AgentJob[]>([]);
  readonly totalCount = signal(0);
  /** Jobs the status filter left out, matching the other filters. */
  readonly hiddenCount = signal(0);
  readonly currentPage = signal(1);
  readonly loading = signal(false);
  readonly error = signal<string | null>(null);
  readonly deleting = signal(false);
  readonly runningNowIds = signal<Record<string, boolean>>({});
  readonly filters = signal<JobViewFilters>({ ...DEFAULT_FILTERS });

  readonly totalPages = computed(() => Math.max(1, Math.ceil(this.totalCount() / this.pageSize)));

  load(page: number = 1): void {
    // Filters change on every keystroke of the search box: only the newest load may write its answer.
    // Before `loading` is set, since ending the old load clears it.
    this.loadSub?.unsubscribe();
    this.hiddenSub?.unsubscribe();
    this.loading.set(true);
    this.error.set(null);
    // The count belongs to the old filters until countHidden answers for these.
    this.hiddenCount.set(0);
    this.currentPage.set(page);

    this.loadSub = this.agentJobService
      .listAgentJobs(page, this.pageSize, toApiFilters(this.filters()))
      .pipe(finalize(() => this.loading.set(false)))
      .subscribe({
        next: response => {
          this.jobs.set(response.results ?? []);
          this.totalCount.set(response.total_count ?? 0);
          this.countHidden(response.total_count ?? 0);
        },
        error: error => {
          this.jobs.set([]);
          this.totalCount.set(0);
          this.error.set(error instanceof Error ? error.message : 'Failed to load jobs');
        },
      });
  }

  /** How many jobs match the same filters whatever their status, less the ones shown. */
  private countHidden(shown: number): void {
    const filters = this.filters();
    if (!limitsStatus(filters)) return;
    this.hiddenSub = this.agentJobService.listAgentJobs(1, 1, toApiFilters({ ...filters, statuses: [] })).subscribe({
      next: all => this.hiddenCount.set(Math.max(0, (all.total_count ?? 0) - shown)),
      // The list itself loaded; without the count there is just no link to the hidden jobs.
      error: () => this.hiddenCount.set(0),
    });
  }

  /**
   * Puts newer copies of listed jobs in place. One whose status the filter now leaves out goes off
   * the list and into the hidden count, as a reload would do.
   */
  replaceJobs(latest: readonly AgentJob[]): void {
    const byId = new Map(latest.map(job => [job.id, job]));
    const filters = this.filters();
    const updated = this.jobs().map(job => byId.get(job.id) ?? job);
    const kept = limitsStatus(filters) ? updated.filter(job => filters.statuses.includes(job.status)) : updated;
    const removed = updated.length - kept.length;
    this.jobs.set(kept);
    if (removed === 0) return;
    this.totalCount.update(count => Math.max(0, count - removed));
    this.hiddenCount.update(count => count + removed);
    // The page emptied but others remain: show the nearest one.
    if (kept.length === 0 && this.totalCount() > 0) this.load(Math.min(this.currentPage(), this.totalPages()));
  }

  setFilters(partial: Partial<JobViewFilters>): void {
    this.filters.update(current => ({ ...current, ...partial }));
    this.load(1);
  }

  clearFilters(): void {
    this.filters.set({ ...DEFAULT_FILTERS });
    this.load(1);
  }

  runNow(jobId: string): Observable<void> {
    this.runningNowIds.update(ids => ({ ...ids, [jobId]: true }));
    return this.agentJobService.runNow(jobId).pipe(
      map(() => void 0),
      finalize(() => {
        this.runningNowIds.update(ids => {
          const next = { ...ids };
          delete next[jobId];
          return next;
        });
      }),
    );
  }

  updateStatus(jobId: string, status: 'active' | 'paused'): Observable<AgentJob> {
    return this.agentJobService.updateAgentJobStatus(jobId, { status });
  }

  deleteOne(jobId: string): Observable<void> {
    this.deleting.set(true);
    return this.agentJobService.deleteAgentJob(jobId).pipe(finalize(() => this.deleting.set(false)));
  }

  /** Keeps the listed jobs' status current until stopPolling, whatever the list shows meanwhile. */
  startPollingActiveJobs(intervalMs: number = 5000): void {
    this.stopPolling();
    this.pollingSub = timer(intervalMs, intervalMs)
      .pipe(
        // exhaustMap: a tick that comes while the last answers are still on their way is skipped.
        exhaustMap(() => {
          const active = this.jobs().filter(job => !isTerminalStatus(job.status));
          if (active.length === 0) return EMPTY;
          // A job that cannot be read (deleted elsewhere, say) must not hold up the others.
          return forkJoin(active.map(job => this.agentJobService.getAgentJob(job.id).pipe(catchError(() => of(null)))));
        }),
      )
      .subscribe(latest => this.replaceJobs(latest.filter(job => job !== null)));
  }

  stopPolling(): void {
    this.pollingSub?.unsubscribe();
    this.pollingSub = null;
  }
}

/** Whether the status filter leaves anything out. */
function limitsStatus(filters: JobViewFilters): boolean {
  return filters.statuses.length > 0 && filters.statuses.length < JOB_STATUSES.length;
}

function toApiFilters(filters: JobViewFilters): AgentJobFilters {
  const api: AgentJobFilters = {};
  if (filters.search.trim()) api.search = filters.search.trim();
  if (limitsStatus(filters)) api.status = filters.statuses;
  if (filters.scheduleType) api.schedule_type = filters.scheduleType;
  return api;
}
