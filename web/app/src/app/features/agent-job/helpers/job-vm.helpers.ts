import { AgentJob, AgentJobStatus } from '../../../core/models/agent-job.model';
import { isRepeatJob, repeatProgressLabel, repeatScheduleLabel } from './job-repeat.helpers';
import { JobStatusTone, jobStatusDescription, jobStatusLabel, jobStatusTone } from './job-status.helpers';

export interface JobCardVm {
  id: string;
  title: string;
  promptExcerpt: string;
  scheduleTypeLabel: string;
  scheduleValue: string;
  status: AgentJobStatus;
  statusLabel: string;
  statusDescription: string;
  statusTone: JobStatusTone;
  timezone: string;
  followsUserTimezone: boolean;
  nextRunLabel: string;
  lastRunLabel: string;
  runCount: number;
  /** "3 of 5 runs" for a repeat job, else null (the card shows runCount). */
  repeatProgress: string | null;
  /** Repeat jobs run at fixed intervals, so the card doesn't show a timezone for them. */
  isRepeat: boolean;
  /** Tooltip for Run now: what it does to the schedule. */
  runNowTooltip: string;
  canRunNow: boolean;
  canPauseResume: boolean;
}

export function toJobCardVm(job: AgentJob): JobCardVm {
  const scheduleTypeLabel = scheduleTypeLabelFor(job);
  const scheduleValue = scheduleValueFor(job);

  return {
    id: job.id,
    title: (job.title || 'Untitled job').trim(),
    promptExcerpt: excerpt(job.prompt, 120),
    scheduleTypeLabel,
    scheduleValue,
    status: job.status,
    statusLabel: jobStatusLabel(job),
    statusDescription: jobStatusDescription(job),
    statusTone: jobStatusTone(job),
    timezone: job.effective_timezone || job.timezone,
    followsUserTimezone: !!job.follow_user_timezone,
    nextRunLabel: formatDate(job.next_run_at),
    lastRunLabel: formatDate(job.last_run_at),
    runCount: job.run_count,
    repeatProgress: repeatProgressLabel(job),
    isRepeat: isRepeatJob(job),
    runNowTooltip: runNowTooltip(job),
    canRunNow: canRunJobNow(job),
    canPauseResume: job.status === 'active' || (job.status === 'paused' && !hasMissingParameters(job)),
  };
}

function scheduleTypeLabelFor(job: AgentJob): string {
  switch (job.schedule_type) {
    case 'cron':
      return 'Recurring';
    case 'repeat':
      return 'Repeats';
    default:
      return 'One-off';
  }
}

function scheduleValueFor(job: AgentJob): string {
  switch (job.schedule_type) {
    case 'cron':
      return job.schedule || job.schedule_input;
    case 'repeat':
      return repeatScheduleLabel(job) || job.schedule_input;
    default:
      return job.run_at || job.schedule_input;
  }
}

/** What Run now does to the job's schedule, for its tooltip (the jobs list and the job page). */
export function runNowTooltip(job: Pick<AgentJob, 'schedule_type' | 'repeat_max_runs'>): string {
  switch (job.schedule_type) {
    case 'cron':
      return 'Run once now; the schedule stays the same';
    case 'repeat':
      return job.repeat_max_runs
        ? `Run once now; it counts as one of the ${job.repeat_max_runs} runs and the next run stays as it is`
        : 'Run once now; it counts as one of the runs and the next run stays as it is';
    default:
      return 'Run it now instead; the job then counts as done';
  }
}

/** A job with a parameter that has no value can't run, be resumed or be run by hand (ADR 0x044). */
export function hasMissingParameters(job: Pick<AgentJob, 'missing_parameters'>): boolean {
  return (job.missing_parameters?.length ?? 0) > 0;
}

/** Run now is offered for active and paused jobs whose parameters all have values. */
export function canRunJobNow(job: Pick<AgentJob, 'status' | 'missing_parameters'>): boolean {
  return (job.status === 'active' || job.status === 'paused') && !hasMissingParameters(job);
}

export function formatDate(raw?: string | null): string {
  if (!raw) return '—';
  const date = new Date(raw);
  if (Number.isNaN(date.getTime())) return '—';
  return date.toLocaleString();
}

export function excerpt(value: string, maxLen: number): string {
  const normalized = (value || '').trim();
  if (normalized.length <= maxLen) {
    return normalized;
  }
  return `${normalized.slice(0, maxLen - 1).trimEnd()}…`;
}
