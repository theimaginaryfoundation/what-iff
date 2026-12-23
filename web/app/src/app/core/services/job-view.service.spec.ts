import type { MockedObject } from "vitest";
import { TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { Subject, of, throwError } from 'rxjs';

import { AgentJob } from '../models/agent-job.model';
import { PaginatedResponse } from '../models/common.model';
import { AgentJobService } from './agent-job.service';
import { JobViewService } from './job-view.service';

describe('JobViewService', () => {
    let service: JobViewService;
    let agentJobService: Pick<MockedObject<AgentJobService>, 'listAgentJobs' | 'runNow' | 'updateAgentJobStatus' | 'deleteAgentJob' | 'getAgentJob'>;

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
            listAgentJobs: vi.fn().mockName("AgentJobService.listAgentJobs"),
            runNow: vi.fn().mockName("AgentJobService.runNow"),
            updateAgentJobStatus: vi.fn().mockName("AgentJobService.updateAgentJobStatus"),
            deleteAgentJob: vi.fn().mockName("AgentJobService.deleteAgentJob"),
            getAgentJob: vi.fn().mockName("AgentJobService.getAgentJob")
        } as unknown as Pick<MockedObject<AgentJobService>, 'listAgentJobs' | 'runNow' | 'updateAgentJobStatus' | 'deleteAgentJob' | 'getAgentJob'>;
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

    it('leaves paused and finished jobs out by default, and counts them', () => {
        agentJobService.listAgentJobs.mockImplementation((_page, _limit, filters) =>
            of({ results: [job], total_count: filters?.exclude_status ? 1 : 6, page: 1 }));
        service.load();
        expect(agentJobService.listAgentJobs).toHaveBeenNthCalledWith(1, 1, 12, { exclude_status: ['paused', 'complete'] });
        expect(agentJobService.listAgentJobs).toHaveBeenNthCalledWith(2, 1, 1, {});
        expect(service.totalCount()).toBe(1);
        expect(service.hiddenCount()).toBe(5);
    });

    it('hides nothing once all statuses are asked for, and Reset returns to the default', () => {
        service.setFilters({ status: '' });
        expect(agentJobService.listAgentJobs).toHaveBeenLastCalledWith(1, 12, {});
        expect(service.hiddenCount()).toBe(0);
        service.clearFilters();
        expect(service.filters().status).toBe('current');
    });

    it('drops the answer of a load that a newer one replaced', () => {
        const slow = new Subject<PaginatedResponse<AgentJob>>();
        agentJobService.listAgentJobs.mockReturnValueOnce(slow);
        service.setFilters({ search: 'd' });
        service.setFilters({ search: 'da', status: 'active' });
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
