import type { AgentJobSchedulePreview } from '../../../../core/models/agent-job.model';
import { SampleError } from '../sample-route';

const DAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
const PREVIEW_RUNS = 3;
const LEAST_MINUTES = 5;

const TIMEZONE = Intl.DateTimeFormat().resolvedOptions().timeZone;

/**
 * Reads a schedule in plain words. The real app asks a small model, which understands nearly
 * anything; this knows the common phrases and says so about the rest.
 */
export function readSchedule(input: string): AgentJobSchedulePreview {
  const text = input.trim().toLowerCase();
  const read = everyFewMinutes(text) ?? everyWeek(text) ?? once(text);
  if (!read) {
    throw new SampleError(
      422,
      'The sample space only knows a few phrases, like "every Sunday at 6pm", "every weekday at 9am" or "tomorrow at noon". Your own account understands far more.',
    );
  }
  return read;
}

/** The last time a weekly or daily schedule came round. */
export function lastRun(input: string): string {
  const { days, hour, minute } = weekly(input.toLowerCase())!;
  return runs(days, hour, minute, -1)[0].toISOString();
}

/** "every 30 minutes", "every 2 hours, 5 times" */
function everyFewMinutes(text: string): AgentJobSchedulePreview | null {
  const every = /every (?:(\d+) )?(minute|hour)s?/.exec(text);
  if (!every) return null;
  const count = Number(every[1] ?? 1);
  const minutes = every[2] === 'hour' ? count * 60 : count;
  if (minutes < LEAST_MINUTES) throw new SampleError(422, `A job can run every ${LEAST_MINUTES} minutes at most.`);

  const label = `Every ${count === 1 ? every[2] : `${count} ${every[2]}s`}`;
  const times = Number(/(\d+) times/.exec(text)?.[1] ?? 0);
  const next = Array.from({ length: Math.min(times || PREVIEW_RUNS, PREVIEW_RUNS) }, (_, i) => inMinutes((i + 1) * minutes));
  if (times) {
    return {
      ...preview('repeat', `${label}, ${times} times`, next),
      repeat_interval_minutes: minutes,
      repeat_max_runs: times,
    };
  }
  return { ...preview('cron', label, next), schedule: minutes < 60 ? `0 0/${minutes} * * * ?` : `0 0 0/${Math.round(minutes / 60)} * * ?` };
}

/** "every Sunday at 6pm", "weekdays at 9", "every morning" */
function everyWeek(text: string): AgentJobSchedulePreview | null {
  const read = weekly(text);
  if (!read) return null;
  const { days, hour, minute, label } = read;
  const cronDays = days.length === 7 ? '*' : days.map(day => DAYS[day].slice(0, 3).toUpperCase()).join(',');
  return {
    ...preview('cron', `${label} at ${clock(hour, minute)}`, runs(days, hour, minute, 1)),
    schedule: `0 ${minute} ${hour} ? * ${cronDays}`,
  };
}

function weekly(text: string): { days: number[]; hour: number; minute: number; label: string } | null {
  if (!/\b(every|each|daily|weekly|weekdays|weekends)\b/.test(text) && !/\b\w+days\b/.test(text)) return null;
  const time = timeOfDay(text) ?? { hour: 9, minute: 0 };
  const named = namedDays(text);
  if (/weekday/.test(text)) return { ...time, days: [1, 2, 3, 4, 5], label: 'Every weekday' };
  if (/weekend/.test(text)) return { ...time, days: [0, 6], label: 'Every Saturday and Sunday' };
  if (named.length) return { ...time, days: named, label: `Every ${named.map(day => DAYS[day]).join(' and ')}` };
  if (/daily|day|morning|afternoon|evening|night/.test(text)) return { ...time, days: [0, 1, 2, 3, 4, 5, 6], label: 'Every day' };
  return null;
}

/** "in 2 hours", "tomorrow at 6pm", "on Friday at 3" */
function once(text: string): AgentJobSchedulePreview | null {
  const soon = /in (\d+|an?) (minute|hour|day)s?/.exec(text);
  if (soon) {
    const minutes = (Number(soon[1]) || 1) * { minute: 1, hour: 60, day: 1440 }[soon[2] as 'minute' | 'hour' | 'day'];
    return at(inMinutes(minutes));
  }
  const time = timeOfDay(text);
  const [day] = namedDays(text);
  const { hour, minute } = time ?? { hour: 9, minute: 0 };
  if (day !== undefined) return at(runs([day], hour, minute, 1)[0]);
  if (/tomorrow/.test(text)) return at(onDay(1, hour, minute));
  return time ? at(runs([0, 1, 2, 3, 4, 5, 6], hour, minute, 1)[0]) : null;
}

function at(date: Date): AgentJobSchedulePreview {
  const day = date.toLocaleDateString('en-US', { weekday: 'long', month: 'long', day: 'numeric' });
  return { ...preview('at', `Once, on ${day} at ${clock(date.getHours(), date.getMinutes())}`, [date]), run_at: date.toISOString() };
}

function preview(type: AgentJobSchedulePreview['schedule_type'], summary: string, next: Date[]): AgentJobSchedulePreview {
  return {
    schedule_type: type,
    schedule: null,
    run_at: null,
    timezone: TIMEZONE,
    human_summary: summary,
    next_runs: next.map(date => date.toISOString()),
  };
}

function namedDays(text: string): number[] {
  return DAYS.flatMap((day, index) => (new RegExp(`\\b${day.slice(0, 3)}(${day.slice(3)}s?)?\\b`, 'i').test(text) ? [index] : []));
}

function timeOfDay(text: string): { hour: number; minute: number } | null {
  if (/\bnoon\b/.test(text)) return { hour: 12, minute: 0 };
  if (/\bmidnight\b/.test(text)) return { hour: 0, minute: 0 };
  const said = /(?:\bat |^)(\d{1,2})(?:[:.](\d{2}))?\s*(am|pm)?\b/.exec(text) ?? /\b(\d{1,2})(?:[:.](\d{2}))?\s*(am|pm)\b/.exec(text);
  if (said) {
    const hour = said[3] ? (Number(said[1]) % 12) + (said[3] === 'pm' ? 12 : 0) : Number(said[1]);
    const minute = Number(said[2] ?? 0);
    return hour < 24 && minute < 60 ? { hour, minute } : null;
  }
  const part = /morning|afternoon|evening|night/.exec(text)?.[0];
  return part ? { hour: { morning: 8, afternoon: 15, evening: 18, night: 21 }[part]!, minute: 0 } : null;
}

/** The next runs on these weekdays, or with `step` -1 the latest ones. */
function runs(days: number[], hour: number, minute: number, step: 1 | -1): Date[] {
  const found: Date[] = [];
  for (let day = 0; found.length < PREVIEW_RUNS; day += step) {
    const date = onDay(day, hour, minute);
    if (days.includes(date.getDay()) && (date.getTime() - Date.now()) * step > 0) found.push(date);
  }
  return found;
}

function onDay(daysAhead: number, hour: number, minute: number): Date {
  const date = new Date();
  date.setDate(date.getDate() + daysAhead);
  date.setHours(hour, minute, 0, 0);
  return date;
}

function inMinutes(minutes: number): Date {
  return new Date(Date.now() + minutes * 60_000);
}

function clock(hour: number, minute: number): string {
  return `${hour % 12 || 12}:${String(minute).padStart(2, '0')} ${hour < 12 ? 'AM' : 'PM'}`;
}
