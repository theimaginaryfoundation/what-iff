import { AgentJob } from '../../../core/models/agent-job.model';
import { excerpt, formatDate, toJobCardVm } from './job-vm.helpers';

describe('job-vm.helpers', () => {
    const job: AgentJob = {
        id: 'job-1',
        user_id: 'user-1',
        title: 'Morning check-in',
        prompt: 'Summarize updates and blockers for the day.',
        schedule_input: 'every day at 8 AM',
        schedule_type: 'cron',
        schedule: '0 8 * * *',
        run_at: null,
        timezone: 'UTC',
        status: 'active',
        next_run_at: '2026-01-01T00:00:00Z',
        last_run_at: '2025-12-31T00:00:00Z',
        last_error: null,
        run_count: 4,
        created_at: '2025-01-01T00:00:00Z',
        updated_at: '2025-12-31T00:00:00Z',
    };

    it('maps API model into card view model', () => {
        const vm = toJobCardVm(job);
        expect(vm.id).toBe('job-1');
        expect(vm.title).toBe('Morning check-in');
        expect(vm.scheduleTypeLabel).toBe('Recurring');
        expect(vm.statusLabel).toBe('Active');
        expect(vm.canRunNow).toBe(true);
        expect(vm.canPauseResume).toBe(true);
    });

    it('shows a scheduler-paused recurring job as a schedule error, not a plain pause', () => {
        const vm = toJobCardVm({
            ...job,
            status: 'paused',
            last_error: 'failed to compute next_run_at: invalid cron schedule',
        });
        expect(vm.statusLabel).toBe('Paused: schedule error');
        expect(vm.statusTone).toBe('danger');
        expect(vm.statusDescription).toContain('invalid cron schedule');
        expect(toJobCardVm({ ...job, status: 'paused' }).statusLabel).toBe('Paused');
    });

    it('shows a repeat job as "Repeats" with its series and progress', () => {
        const vm = toJobCardVm({
            ...job,
            schedule_type: 'repeat',
            schedule: null,
            schedule_input: 'every 30 minutes, 5 times',
            repeat_interval_minutes: 30,
            repeat_max_runs: 5,
            repeat_run_count: 3,
        });
        expect(vm.scheduleTypeLabel).toBe('Repeats');
        expect(vm.scheduleValue).toBe('Every 30 minutes, 5 times');
        expect(vm.repeatProgress).toBe('3 of 5 runs');
        expect(vm.isRepeat).toBe(true);
        expect(vm.runNowTooltip).toContain('counts as one of the 5 runs');
        expect(toJobCardVm(job).repeatProgress).toBeNull();
        expect(toJobCardVm(job).runNowTooltip).toBe('Run once now; the schedule stays the same');
    });

    it('formats missing dates and truncates prompt excerpt', () => {
        expect(formatDate(null)).toBe('—');
        expect(excerpt('abcdef', 4)).toBe('abc…');
    });
});
