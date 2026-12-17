import { AgentJobSchedulePreview } from '../../../core/models/agent-job.model';
import { formatRepeatInterval, repeatPreviewRuns, repeatProgressLabel, repeatScheduleLabel } from './job-repeat.helpers';

describe('job-repeat.helpers', () => {
  it('words intervals in the largest whole unit', () => {
    expect(formatRepeatInterval(5)).toBe('5 minutes');
    expect(formatRepeatInterval(60)).toBe('1 hour');
    expect(formatRepeatInterval(90)).toBe('90 minutes');
    expect(formatRepeatInterval(120)).toBe('2 hours');
    expect(formatRepeatInterval(1440)).toBe('1 day');
    expect(formatRepeatInterval(4320)).toBe('3 days');
  });

  it('labels a repeat schedule', () => {
    expect(repeatScheduleLabel({ schedule_type: 'repeat', repeat_interval_minutes: 30, repeat_max_runs: 5 })).toBe(
      'Every 30 minutes, 5 times',
    );
    expect(repeatScheduleLabel({ schedule_type: 'repeat', repeat_interval_minutes: 60, repeat_max_runs: 2 })).toBe('Every 1 hour, twice');
    expect(repeatScheduleLabel({ schedule_type: 'cron', repeat_interval_minutes: null, repeat_max_runs: null })).toBe('');
  });

  it('shows progress through the series, capped at its total', () => {
    expect(repeatProgressLabel({ schedule_type: 'repeat', repeat_interval_minutes: 30, repeat_max_runs: 5, repeat_run_count: 3 })).toBe(
      '3 of 5 runs',
    );
    expect(repeatProgressLabel({ schedule_type: 'repeat', repeat_interval_minutes: 30, repeat_max_runs: 5 })).toBe('0 of 5 runs');
    expect(repeatProgressLabel({ schedule_type: 'repeat', repeat_interval_minutes: 30, repeat_max_runs: 2, repeat_run_count: 9 })).toBe(
      '2 of 2 runs',
    );
    expect(repeatProgressLabel({ schedule_type: 'at', repeat_interval_minutes: null, repeat_max_runs: null })).toBeNull();
  });

  it('numbers the preview runs and counts the rest', () => {
    const preview: AgentJobSchedulePreview = {
      schedule_type: 'repeat',
      schedule: null,
      run_at: null,
      timezone: 'UTC',
      human_summary: '',
      next_runs: ['2026-03-01T10:30:00Z', '2026-03-01T11:00:00Z'],
      repeat_interval_minutes: 30,
      repeat_max_runs: 12,
    };
    const { runs, more } = repeatPreviewRuns(preview);
    expect(runs.map(r => r.label)).toEqual(['Run 1 of 12', 'Run 2 of 12']);
    expect(more).toBe(10);
  });
});
