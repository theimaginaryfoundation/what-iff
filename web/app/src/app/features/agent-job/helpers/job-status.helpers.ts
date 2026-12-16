import { AgentJob, AgentJobStatus } from '../../../core/models/agent-job.model';

export type JobStatusTone = 'success' | 'warning' | 'danger' | 'neutral';

export function statusLabel(status: AgentJobStatus): string {
  switch (status) {
    case 'active':
      return 'Active';
    case 'paused':
      return 'Paused';
    case 'failed':
      return 'Failed';
    case 'complete':
      return 'Complete';
    case 'needs_values':
      return 'Needs setup';
    default:
      return status;
  }
}

/** Short explanation of what a status means for scheduling, for the status badge tooltip. */
export function statusDescription(status: AgentJobStatus): string {
  switch (status) {
    case 'active':
      return 'Runs on its schedule';
    case 'paused':
      return 'Scheduled runs are skipped until you resume it';
    case 'failed':
      return 'This one-off job ran but hit an error';
    case 'complete':
      return 'This one-off job has run and won\'t run again';
    case 'needs_values':
      return 'Some parameters have no value; it won\'t run until they do';
    default:
      return '';
  }
}

export function statusTone(status: AgentJobStatus): JobStatusTone {
  switch (status) {
    case 'active':
      return 'success';
    case 'paused':
    case 'needs_values':
      return 'warning';
    case 'failed':
      return 'danger';
    case 'complete':
    default:
      return 'neutral';
  }
}

export function isTerminalStatus(status: AgentJobStatus): boolean {
  return status === 'complete' || status === 'failed';
}

/**
 * Prefix the scheduler writes into `last_error` when it pauses a recurring job because it
 * couldn't compute the next run (`ScheduleErrorMarker` in internal/agentjobs/scheduler/job.go).
 * A user pause always clears `last_error`, so this is what tells the two kinds of pause apart.
 */
const SCHEDULE_ERROR_MARKER = 'failed to compute next_run_at:';

export type JobStatusFields = Pick<AgentJob, 'status' | 'schedule_type' | 'last_error'> &
  Partial<Pick<AgentJob, 'missing_parameters' | 'parameters' | 'repeat_max_runs'>>;

/**
 * Why the scheduler paused a recurring job, or null when the job isn't in that state (including
 * jobs the user paused).
 */
export function scheduleFailureReason(job: JobStatusFields): string | null {
  if (job.status !== 'paused' || job.schedule_type === 'at' || !job.last_error) return null;
  const at = job.last_error.indexOf(SCHEDULE_ERROR_MARKER);
  if (at < 0) return null;
  return job.last_error.slice(at + SCHEDULE_ERROR_MARKER.length).trim() || 'unknown error';
}

/**
 * Prefixes of the reasons the scheduler stores in `last_error` for runs the account's plan or
 * credits did not allow (`SkippedRunMarker` and `SlowedRunMarker` in
 * internal/agentjobs/scheduler/plan.go). The job is still active and picks up again by itself.
 */
const PLAN_NOTE_LABELS: Readonly<Record<string, string>> = { 'Paused: ': 'On hold', 'Slowed: ': 'Slowed' };

/** Why the plan or credits hold an active job back, as a badge label and a sentence; null when nothing does. */
export function planHoldNote(job: Pick<JobStatusFields, 'status' | 'last_error'>): { label: string; reason: string } | null {
  if (job.status !== 'active' || !job.last_error) return null;
  for (const [marker, label] of Object.entries(PLAN_NOTE_LABELS)) {
    if (job.last_error.startsWith(marker)) {
      const reason = job.last_error.slice(marker.length);
      return { label, reason: reason.charAt(0).toUpperCase() + reason.slice(1) };
    }
  }
  return null;
}

/** Badge text for a job; a scheduler-paused recurring job reads differently from a user pause. */
export function jobStatusLabel(job: JobStatusFields): string {
  if (scheduleFailureReason(job) !== null) return 'Paused: schedule error';
  return planHoldNote(job)?.label ?? statusLabel(job.status);
}

/** Tooltip for the status badge, including the reason when the scheduler paused the job. */
export function jobStatusDescription(job: JobStatusFields): string {
  if (job.status === 'needs_values' && job.missing_parameters?.length) {
    return `Waiting for values: ${missingParameterLabels(job).join(', ')}`;
  }
  if (job.schedule_type === 'repeat' && job.status === 'complete') {
    const runs = job.repeat_max_runs;
    return runs ? `All ${runs} runs are done; it won't run again` : "All its runs are done; it won't run again";
  }
  const reason = scheduleFailureReason(job);
  return reason === null
    ? (planHoldNote(job)?.reason ?? statusDescription(job.status))
    : `Paused: couldn't schedule the next run (${reason}). Fix the schedule, then resume it`;
}

export function jobStatusTone(job: JobStatusFields): JobStatusTone {
  if (scheduleFailureReason(job) !== null) return 'danger';
  return planHoldNote(job) ? 'warning' : statusTone(job.status);
}

/** Labels of the job's parameters that have no value, for messages (falls back to the name). */
export function missingParameterLabels(job: Partial<Pick<AgentJob, 'missing_parameters' | 'parameters'>>): string[] {
  const byName = new Map((job.parameters ?? []).map(p => [p.name, p.label?.trim() || p.name]));
  return (job.missing_parameters ?? []).map(name => byName.get(name) ?? name);
}
