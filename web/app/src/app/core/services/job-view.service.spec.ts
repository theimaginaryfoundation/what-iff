import type { MockedObject } from 'vitest';
import { TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { Subject, of, throwError } from 'rxjs';

import { AgentJob } from '../models/agent-job.model';
import { PaginatedResponse } from '../models/common.model';
import { AgentJobService } from './agent-job.service';
import { DEFAULT_JOB_STATUSES, JOB_STATUSES, JobViewService } from './job-view.service';

describe('JobViewService', () => {
  let service: JobViewService;
  let agentJobService: Pick<
    MockedObject<AgentJobService>,
    'listAgentJobs' | 'runNow' | 'updateAgentJobStatus' | 'deleteAgentJob' | 'getAgentJob'
  >;

  const job: AgentJob = {
    id: 'job-1',
    user_id: 'user-1',
    title: 'Morning check-in',
    prompt: 'Prompt',
    schedule_input: 'daily',
    schedule_type: 'cron',
    schedule: '0 8 * * *',
    run_at: null,
    timezone: 'UTC',
    status: 'active',
    next_run_at: null,
    last_run_at: null,
    last_error: null,
    run_count: 2,
    created_at: '2025-01-01T00:00:00Z',
    updated_at: '2025-01-02T00:00:00Z',
  };

  beforeEach(() => {
    agentJobService = {
      listAgentJobs: vi.fn().mockName('AgentJobService.listAgentJobs'),
      runNow: vi.fn().mockName('AgentJobService.runNow'),
      updateAgentJobStatus: vi.fn().mockName('AgentJobService.updateAgentJobStatus'),
      deleteAgentJob: vi.fn().mockName('AgentJobService.deleteAgentJob'),
      getAgentJob: vi.fn().mockName('AgentJobService.getAgentJob'),
    } as unknown as Pick<
      MockedObject<AgentJobService>,
      'listAgentJobs' | 'runNow' | 'updateAgentJobStatus' | 'deleteAgentJob' | 'getAgentJob'
    >;
    agentJobService.listAgentJobs.mockReturnValue(of({ results: [job], total_count: 1, page: 1 }));
    agentJobService.runNow.mockReturnValue(of({ status: 'triggered' }));
    agentJobService.getAgentJob.mockReturnValue(of(job));
    agentJobService.deleteAgentJob.mockReturnValue(of(void 0));
    agentJobService.updateAgentJobStatus.mockReturnValue(of(job));

    TestBed.configureTestingModule({
      providers: [provideZonelessChangeDetection(), JobViewService, { provide: AgentJobService, useValue: agentJobService }],
    });
    service = TestBed.inject(JobViewService);
  });

  it('loads jobs with filters', () => {
    service.setFilters({ search: 'daily' });
    expect(agentJobService.listAgentJobs).toHaveBeenCalled();
    expect(service.jobs().length).toBe(1);
    expect(service.filters().search).toBe('daily');
  });

  it('opens on jobs that run or want attention, and counts the rest', () => {
    agentJobService.listAgentJobs.mockImplementation((_page, _limit, filters) =>
      of({ results: [job], total_count: filters?.status ? 1 : 6, page: 1 }),
    );
    service.load();
    expect(agentJobService.listAgentJobs).toHaveBeenNthCalledWith(1, 1, 12, { status: ['active', 'needs_values', 'failed'] });
    expect(agentJobService.listAgentJobs).toHaveBeenNthCalledWith(2, 1, 1, {});
    expect(service.totalCount()).toBe(1);
    expect(service.hiddenCount()).toBe(5);
  });

  it('shows every job with all statuses ticked or none, and Reset returns to the default', () => {
    for (const statuses of [JOB_STATUSES, []]) {
      service.setFilters({ statuses });
      expect(agentJobService.listAgentJobs).toHaveBeenLastCalledWith(1, 12, {});
      expect(service.hiddenCount()).toBe(0);
    }
    service.clearFilters();
    expect(service.filters().statuses).toEqual(DEFAULT_JOB_STATUSES);
  });

  it('forgets the hidden count of the old filters while the new one loads', () => {
    service.load();
    service.hiddenCount.set(4);
    agentJobService.listAgentJobs.mockReturnValueOnce(of({ results: [job], total_count: 1, page: 1 })).mockReturnValueOnce(new Subject());
    service.setFilters({ search: 'x' });
    expect(service.loading()).toBe(false);
    expect(service.hiddenCount()).toBe(0);
  });

  it('takes a job off the list when its new status is not shown', () => {
    const other = { ...job, id: 'job-2' };
    agentJobService.listAgentJobs.mockReturnValue(of({ results: [job, other], total_count: 2, page: 1 }));
    service.load();
    service.replaceJobs([{ ...job, status: 'paused' }]);
    expect(service.jobs().map(j => j.id)).toEqual(['job-2']);
    expect(service.totalCount()).toBe(1);
    expect(service.hiddenCount()).toBe(1);
    service.replaceJobs([{ ...other, status: 'failed' }]);
    expect(service.jobs()[0].status).toBe('failed');
  });

  it('loads the nearest page when the shown one empties', () => {
    agentJobService.listAgentJobs.mockReturnValue(of({ results: [job], total_count: 13, page: 2 }));
    service.load(2);
    service.replaceJobs([{ ...job, status: 'complete' }]);
    expect(agentJobService.listAgentJobs).toHaveBeenCalledWith(1, 12, expect.anything());
    expect(service.currentPage()).toBe(1);
  });

  it('drops the answer of a load that a newer one replaced', () => {
    const slow = new Subject<PaginatedResponse<AgentJob>>();
    agentJobService.listAgentJobs.mockReturnValueOnce(slow);
    service.setFilters({ search: 'd' });
    service.setFilters({ search: 'da', statuses: ['active'] });
    slow.next({ results: [], total_count: 0, page: 1 });
    expect(service.jobs().length).toBe(1);
    expect(service.loading()).toBe(false);
  });

  it('sets error on failed load', () => {
    agentJobService.listAgentJobs.mockReturnValue(throwError(() => new Error('boom')));
    service.load();
    expect(service.error()).toBe('boom');
  });

  it('tracks run-now in-flight ids', () => {
    service.runNow('job-1').subscribe();
    expect(agentJobService.runNow).toHaveBeenCalledWith('job-1');
    expect(service.runningNowIds()['job-1']).toBeUndefined();
  });

  it('keeps polling past a job that cannot be read, and picks up jobs listed later', () => {
    vi.useFakeTimers();
    try {
      service.startPollingActiveJobs(20);
      vi.advanceTimersByTime(50);
      expect(agentJobService.getAgentJob).not.toHaveBeenCalled();

      agentJobService.listAgentJobs.mockReturnValue(of({ results: [job, { ...job, id: 'job-2' }], total_count: 2, page: 1 }));
      agentJobService.getAgentJob.mockImplementation(id =>
        id === 'job-1' ? throwError(() => new Error('not found')) : of({ ...job, id, run_count: 3 }),
      );
      service.load();
      vi.advanceTimersByTime(40);
      expect(service.jobs().map(j => j.run_count)).toEqual([2, 3]);
      expect(agentJobService.getAgentJob).toHaveBeenCalledTimes(4);
    } finally {
      service.stopPolling();
      vi.useRealTimers();
    }
  });

  it('waits for slow answers instead of asking again', () => {
    vi.useFakeTimers();
    try {
      agentJobService.getAgentJob.mockReturnValue(new Subject());
      service.load();
      service.startPollingActiveJobs(20);
      vi.advanceTimersByTime(100);
      expect(agentJobService.getAgentJob).toHaveBeenCalledTimes(1);
    } finally {
      service.stopPolling();
      vi.useRealTimers();
    }
  });

  it('polls active jobs and can stop polling', () => {
    vi.useFakeTimers();
    service.load();
    service.startPollingActiveJobs(20);
    vi.advanceTimersByTime(25);
    expect(agentJobService.getAgentJob).toHaveBeenCalledWith('job-1');
    service.stopPolling();
    vi.useRealTimers();
  });
});
