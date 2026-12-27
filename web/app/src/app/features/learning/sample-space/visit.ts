/**
 * The sample space (ADR 0x068): the real app over made-up data, for one browser tab.
 *
 * A visit starts and ends with a page load, so everything that differs is settled before the app
 * starts: `isolateStorage` gives the page empty stores of its own, and `app.config.ts` answers
 * every API call from the sample data. Nothing of the person's account is read or written.
 *
 * This file is in the first bundle, so it stays small and imports nothing.
 */
const VISIT_KEY = 'whatiff-sample-space';
const FINISHED_KEY = 'whatiff-learning-finished';
/** Marks the page's own empty store as signed in. No server issued it or would accept it. */
const SAMPLE_TOKEN = 'sample-space';
/** How the app looks is the one thing a visit takes along. */
const CARRIED_KEYS = ['userThemePreference', 'userTextSize'];
/** The app's own note of the thread to go back to (ChatService). */
const LAST_THREAD_KEY = 'lastChatId';
/** Marks the history entry of the page a visit started from. */
const REAL_PAGE = 'whatiffRealPage';

/** Where the tab is in a lesson, so a reload carries on from there. */
export interface SampleVisit {
  readonly lesson: string;
  readonly stop: number;
  /** Whose visit it is: a lesson finished here counts for this account. */
  readonly account: string | null;
}

/** A lesson finished in the sample space that the server has not been told about yet. */
export interface FinishedLesson {
  readonly lesson: string;
  readonly account: string | null;
}

/** The browser's own stores, taken before `isolateStorage` puts the page's own in their place. */
const session = window.sessionStorage;
const local = window.localStorage;

// Going back to the page the visit started from ends the visit, also when the browser loads that page afresh.
if (window.history.state?.[REAL_PAGE]) session.removeItem(VISIT_KEY);

const visitAtLoad = parse<SampleVisit | null>(session.getItem(VISIT_KEY), null);
let visit = visitAtLoad;
/** On the way into the sample space: the person has already agreed to drop what is unsaved. */
let entering = false;

/** Where this page's visit is now; null in the real app. */
export function sampleVisit(): SampleVisit | null {
  return visitAtLoad && visit;
}

export function inSampleSpace(): boolean {
  return visitAtLoad !== null;
}

export function saveVisit(now: SampleVisit): void {
  visit = now;
  session.setItem(VISIT_KEY, JSON.stringify(now));
}

/** Loads the sample space at `url`. Call it from the real app, once nothing on the page would be lost. */
export function enterSampleSpace(start: SampleVisit, url: string): void {
  entering = true;
  window.history.replaceState({ ...window.history.state, [REAL_PAGE]: true }, '');
  saveVisit(start);
  window.location.assign(url);
}

/**
 * Loads the person's own app at `url`, in place of the sample page: Back must not lead to a thread
 * nobody has. `threadList` makes /chat open on the list of threads, not on the last one.
 */
export function leaveSampleSpace(url: string, options: { threadList?: boolean } = {}): void {
  session.removeItem(VISIT_KEY);
  if (options.threadList) local.removeItem(LAST_THREAD_KEY);
  window.location.replace(url);
}

/**
 * Notes a finished lesson for the real app to save. The sample space has no way to reach the
 * server, and this outlives the tab, so closing it on the last stop loses nothing.
 */
export function noteFinished(finished: FinishedLesson): void {
  const all = finishedLessons();
  if (all.some(f => f.lesson === finished.lesson && f.account === finished.account)) return;
  local.setItem(FINISHED_KEY, JSON.stringify([...all, finished]));
}

export function finishedLessons(): FinishedLesson[] {
  return parse<FinishedLesson[]>(local.getItem(FINISHED_KEY), []);
}

/** Drops the ones the server has saved. */
export function forgetFinished(saved: readonly FinishedLesson[]): void {
  const left = finishedLessons().filter(f => !saved.some(s => s.lesson === f.lesson && s.account === f.account));
  if (left.length) local.setItem(FINISHED_KEY, JSON.stringify(left));
  else local.removeItem(FINISHED_KEY);
}

/**
 * In the sample space, puts empty in-memory stores in place of the page's localStorage and
 * sessionStorage. Tokens, drafts, the last thread and every saved preference are then out of
 * reach, whatever gets clicked, sign out included. Runs before anything else in `main.ts`.
 */
export function isolateStorage(): void {
  // Back and Forward can bring a page back as it was left: make the mark match that page again.
  window.addEventListener('pageshow', event => {
    if (!event.persisted) return;
    entering = false;
    if (visitAtLoad && visit) saveVisit(visit);
    else session.removeItem(VISIT_KEY);
  });
  // Nothing in the sample space is worth a "Leave site?" question, and on the way in the app has already
  // asked. First in line, so the app's own listeners stay quiet.
  window.addEventListener('beforeunload', event => (entering || inSampleSpace()) && event.stopImmediatePropagation(), { capture: true });
  if (!inSampleSpace()) return;

  for (const type of ['click', 'auxclick'] as const) window.addEventListener(type, keepLinkHere, { capture: true });

  const pageLocal = new MemoryStorage();
  for (const key of CARRIED_KEYS) {
    const value = local.getItem(key);
    if (value !== null) pageLocal.setItem(key, value);
  }
  const pageSession = new MemoryStorage();
  pageSession.setItem('access_token', SAMPLE_TOKEN);
  Object.defineProperty(window, 'localStorage', { configurable: true, value: pageLocal });
  Object.defineProperty(window, 'sessionStorage', { configurable: true, value: pageSession });
}

/** A new tab would show the person's own app, so a link meant for one opens here. The guides are the same in both. */
function keepLinkHere(event: MouseEvent): void {
  const link = event.target instanceof Element ? event.target.closest<HTMLAnchorElement>('a[href]') : null;
  if (!event.isTrusted || !link || link.origin !== window.location.origin || link.pathname.startsWith('/guides')) return;
  if (event.button === 2 || !(event.ctrlKey || event.metaKey || event.shiftKey || event.button === 1 || link.target === '_blank')) return;
  event.preventDefault();
  event.stopImmediatePropagation();
  link.removeAttribute('target');
  link.click();
}

/** The Storage interface over a Map. */
export class MemoryStorage implements Storage {
  private readonly items = new Map<string, string>();

  get length(): number {
    return this.items.size;
  }

  clear(): void {
    this.items.clear();
  }

  getItem(key: string): string | null {
    return this.items.get(key) ?? null;
  }

  key(index: number): string | null {
    return [...this.items.keys()][index] ?? null;
  }

  removeItem(key: string): void {
    this.items.delete(key);
  }

  setItem(key: string, value: string): void {
    this.items.set(key, String(value));
  }
}

function parse<T>(json: string | null, fallback: T): T {
  try {
    return json ? (JSON.parse(json) as T) : fallback;
  } catch {
    return fallback;
  }
}
