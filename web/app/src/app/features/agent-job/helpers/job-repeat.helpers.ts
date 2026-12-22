import { AgentJob, AgentJobSchedulePreview } from '../../../core/models/agent-job.model';

/**
 * Repeat schedules: a job that runs a set number of times, a fixed interval apart, then completes
 * (ADR 0x060). These helpers word them for the jobs list, the job page and the schedule preview.
 */

type RepeatFields = Pick<AgentJob, 'schedule_type' | 'repeat_interval_minutes' | 'repeat_max_runs'>;

export function isRepeatJob(job: Pick<AgentJob, 'schedule_type'>): boolean {
  return job.schedule_type === 'repeat';
}

/** "30 minutes", "1 hour", "2 days"; falls back to minutes for odd intervals ("90 minutes"). */
export function formatRepeatInterval(minutes: number): string {
  const unit = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`;
  if (minutes >= 1440 && minutes % 1440 === 0) return unit(minutes / 1440, 'day');
  if (minutes >= 60 && minutes % 60 === 0) return unit(minutes / 60, 'hour');
  return unit(minutes, 'minute');
}

/** "Every 30 minutes, 5 times", or '' when the fields are missing. */
export function repeatScheduleLabel(job: RepeatFields | AgentJobSchedulePreview): string {
  const interval = job.repeat_interval_minutes;
  const runs = job.repeat_max_runs;
  if (job.schedule_type !== 'repeat' || !interval || !runs) return '';
  const times = runs === 1 ? 'once' : runs === 2 ? 'twice' : `${runs} times`;
  return `Every ${formatRepeatInterval(interval)}, ${times}`;
}

/** "3 of 5 runs", or null for a job that isn't a repeat job. */
export function repeatProgressLabel(job: RepeatFields & Partial<Pick<AgentJob, 'repeat_run_count'>>): string | null {
  if (!isRepeatJob(job) || !job.repeat_max_runs) return null;
  const done = Math.min(job.repeat_run_count ?? 0, job.repeat_max_runs);
  return `${done} of ${job.repeat_max_runs} runs`;
}

export interface RepeatPreviewRun {
  /** "Run 1 of 5". */
  label: string;
  at: string;
}

/** The preview's runs labelled by their place in the series, and how many more the series has. */
export function repeatPreviewRuns(preview: AgentJobSchedulePreview): { runs: RepeatPreviewRun[]; more: number } {
  const total = preview.repeat_max_runs ?? preview.next_runs.length;
  const runs = preview.next_runs.map((at, i) => ({ label: `Run ${i + 1} of ${total}`, at }));
  return { runs, more: Math.max(total - runs.length, 0) };
}
