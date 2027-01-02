import { YearInReview, YearPersonality } from '../../core/models/year-review.model';
import { isSoFar, parseDay } from './year-dates';

/**
 * Every sentence on the "Your year" page, so that one message, one day or one personality reads as
 * well as thousands do. A function answers null when there is nothing worth saying, and the page
 * leaves that part out: it never shows a zero.
 */

/** Below these, a favourite hour or weekday is chance rather than habit. */
const HABIT_DAYS = 7;
const HABIT_MESSAGES = 20;
const SHORTEST_STREAK = 3;
/** Below this, "your longest thread" says nothing. */
const LONG_THREAD = 10;

export const num = (n: number): string => n.toLocaleString();

const count = (n: number, one: string, many = `${one}s`): string => `${num(n)} ${n === 1 ? one : many}`;

const list = (parts: string[]): string => new Intl.ListFormat('en', { type: 'conjunction' }).format(parts).replace(/, and /, ' and ');

/** Keeps a date on one line. */
const unbroken = (text: string): string => text.replace(/\s/g, '\u00a0');

const format = (date: string, options: Intl.DateTimeFormatOptions): string =>
  unbroken(new Intl.DateTimeFormat(undefined, { ...options, timeZone: 'UTC' }).format(parseDay(date)));

export const dayAndMonth = (date: string): string => format(date, { day: 'numeric', month: 'long' });

export const fullDay = (date: string): string => format(date, { weekday: 'long', day: 'numeric', month: 'long' });

function dayRange(start: string, end: string): string {
  const f = new Intl.DateTimeFormat(undefined, { day: 'numeric', month: 'long', timeZone: 'UTC' });
  return unbroken(f.formatRange(parseDay(start), parseDay(end)));
}

/** An hour as people write it where they are: "10 PM", or "22:00" where clocks have 24 hours. */
export function hourName(hour: number): string {
  const at = new Date(Date.UTC(2026, 0, 1, hour));
  const format = new Intl.DateTimeFormat(undefined, { hour: 'numeric', timeZone: 'UTC' });
  if (format.resolvedOptions().hour12) return unbroken(format.format(at));
  return new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit', timeZone: 'UTC' }).format(at);
}

export const hourTip = (hour: number, n: number): string => `${hourName(hour)}: ${n ? `${messages(n)} from you` : 'nothing'}`;

/** 4 January 2026 was a Sunday, which is 0. */
export function weekdayName(weekday: number, style: 'long' | 'narrow' = 'long'): string {
  return new Intl.DateTimeFormat(undefined, { weekday: style, timeZone: 'UTC' }).format(new Date(Date.UTC(2026, 0, 4 + weekday)));
}

export const messages = (n: number): string => count(n, 'message');

export function title(year: number, now: Date): string {
  return isSoFar(year, now) ? `Your ${year} so far` : `Your ${year}`;
}

/** "You, Vix and 4 others exchanged 12,408 messages this year." */
export function opening(r: YearInReview, now: Date): string {
  const when = r.year === now.getFullYear() ? 'this year' : `in ${r.year}`;
  if (r.messages_received === 0) return `You sent ${messages(r.messages_sent)} ${when}.`;
  const total = messages(r.messages_sent + r.messages_received);
  const [first, second] = r.personalities;
  if (!first) return `You exchanged ${total} ${when}.`;
  let who = `You and ${first.name}`;
  if (r.personality_count === 2 && second) who = `You, ${first.name} and ${second.name}`;
  else if (r.personality_count > 1) who = `You, ${first.name} and ${count(r.personality_count - 1, 'other')}`;
  return `${who} exchanged ${total} ${when}.`;
}

export function openingDetail(r: YearInReview): string | null {
  const threads = r.threads_started > 1 ? `, and started ${count(r.threads_started, 'thread')}` : '';
  if (r.messages_received === 0) return null;
  return `You wrote ${num(r.messages_sent)} of them${threads}.`;
}

export function calendarHeadline(r: YearInReview): string {
  return r.days_talked === 1 ? 'You talked on one day.' : `You talked on ${num(r.days_talked)} days.`;
}

export function peopleHeadline(r: YearInReview): string {
  return r.personality_count === 1 ? `All of it was with ${r.personalities[0].name}.` : 'The ones you talked with most.';
}

export function personLine(p: YearPersonality): string {
  const on = dayAndMonth(p.first_message_on);
  return p.messages === 1 ? `1 message, on ${on}.` : `${messages(p.messages)}, from ${on} on.`;
}

export function morePeople(r: YearInReview): string | null {
  const more = r.personality_count - r.personalities.length;
  if (more <= 0) return null;
  return more === 1 ? 'And one more.' : `And ${num(more)} more.`;
}

export function hasHabits(r: YearInReview): boolean {
  return r.favorite_hour !== null && r.favorite_weekday !== null && r.days_talked >= HABIT_DAYS && r.messages_sent >= HABIT_MESSAGES;
}

export function streak(r: YearInReview): string | null {
  const s = r.longest_streak;
  if (!s || s.days < SHORTEST_STREAK) return null;
  return `Your longest streak was ${num(s.days)} days in a row, ${dayRange(s.start, s.end)}.`;
}

export function busiestDay(r: YearInReview): string | null {
  if (!r.busiest_day || r.days_talked < 2) return null;
  return `Your busiest day was ${fullDay(r.busiest_day.date)}, with ${messages(r.busiest_day.messages)}.`;
}

export function rhythmHeadline(r: YearInReview): string | null {
  if (hasHabits(r)) return `You wrote most around ${hourName(r.favorite_hour!)}, and most of all on a ${weekdayName(r.favorite_weekday!)}.`;
  return streak(r) ?? busiestDay(r);
}

/** What the rhythm part says under its headline: whatever the headline has not said already. */
export function rhythmLines(r: YearInReview): string[] {
  const headline = rhythmHeadline(r);
  return [streak(r), busiestDay(r)].filter((line): line is string => line !== null && line !== headline);
}

export function firstMessageHeadline(r: YearInReview): string | null {
  const first = r.first_message;
  if (!first) return null;
  const to = first.personality_name ? `, with a message to ${first.personality_name}` : '';
  return `It began on ${dayAndMonth(first.date)}${to}.`;
}

/** The link's words, with the thread's name when it has one. */
export function openThread(r: YearInReview): string {
  const name = r.first_message?.chat_name;
  return name ? `Open “${name}”` : 'Open the thread';
}

/** The longest thread, in words that fit whether it is named, is the first thread, or is sandboxed. */
export function longestThread(r: YearInReview): { before: string; name?: string; chatId?: string; after: string } | null {
  const t = r.longest_thread;
  if (!t || t.messages < LONG_THREAD) return null;
  if (!t.chat_id || !t.name) return { before: `Your longest thread ran to ${messages(t.messages)}.`, after: '' };
  if (t.chat_id === r.first_message?.chat_id) {
    return { before: `That thread became your longest, with ${messages(t.messages)}.`, after: '' };
  }
  return { before: 'Your longest thread was ', name: t.name, chatId: t.chat_id, after: `, with ${messages(t.messages)}.` };
}

/** "Together you made 42 images and 12 files, and saved 87 memories." */
export function madeHeadline(r: YearInReview): string | null {
  const { images, files, memories, entities } = r.made;
  const said = (parts: (string | 0)[]): string => list(parts.filter((part): part is string => !!part));
  const made = said([images && count(images, 'image'), files && count(files, 'file')]);
  const saved = said([memories && count(memories, 'memory', 'memories'), entities && count(entities, 'page of notes', 'pages of notes')]);
  const verbs = [made && `made ${made}`, saved && `saved ${saved}`].filter(Boolean);
  return verbs.length ? `Together you ${verbs.join(', and ')}.` : null;
}

/** Where those things are kept. */
export function madePlaces(r: YearInReview): { name: string; path: string }[] {
  const { images, files, memories, entities } = r.made;
  return [
    ...(images + files ? [{ name: 'Gallery', path: '/gallery' }] : []),
    ...(memories + entities ? [{ name: 'Memories', path: '/memories' }] : []),
  ];
}

export function closing(year: number, now: Date): string {
  return isSoFar(year, now) ? 'The rest of the year is still to come.' : `That was your ${year}. Here's to the next one.`;
}
