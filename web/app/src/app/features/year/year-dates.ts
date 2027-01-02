/** Which year "Your year" is about, and when it is offered. All in the browser's own time. */

/** The year a plain link opens: last year during January, when it has only just ended. */
export function defaultYear(now: Date): number {
  return now.getMonth() === 0 ? now.getFullYear() - 1 : now.getFullYear();
}

/** The year a link opens for an account made at `joined`: never one it was not here for. */
export function yearToOpen(now: Date, joined?: string): number {
  return Math.max(defaultYear(now), joined ? new Date(joined).getFullYear() : 0);
}

/** The year the card offers, from 15 December to 31 January; null the rest of the year. */
export function yearOnOffer(now: Date): number | null {
  const month = now.getMonth();
  const offered = month === 0 || (month === 11 && now.getDate() >= 15);
  return offered ? defaultYear(now) : null;
}

/** Whether the page says "so far": the running year, until December. */
export function isSoFar(year: number, now: Date): boolean {
  return year === now.getFullYear() && now.getMonth() < 11;
}

/** The API's YYYY-MM-DD as a UTC date. Format it with `timeZone: 'UTC'`, so no timezone moves it. */
export function parseDay(date: string): Date {
  return new Date(`${date}T00:00:00Z`);
}

export function dayKey(date: Date): string {
  return date.toISOString().slice(0, 10);
}
