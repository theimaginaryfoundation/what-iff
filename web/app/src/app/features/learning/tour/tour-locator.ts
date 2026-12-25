/** How a tour finds a thing on the screen: a CSS selector and, when that is not enough, its text. */
export interface AnchorTarget {
  readonly css: string;
  readonly text?: string;
}

const POLL_MS = 60;

/** The first element of the target that a person can see right now, or null. */
export function findVisible(root: ParentNode, target: AnchorTarget): HTMLElement | null {
  for (const el of root.querySelectorAll<HTMLElement>(target.css)) {
    if (target.text && !normalised(el.textContent).includes(normalised(target.text))) continue;
    if (isVisible(el)) return el;
  }
  return null;
}

function normalised(text: string | null): string {
  return (text ?? '').replace(/\s+/g, ' ').trim().toLowerCase();
}

/** Takes up room, is not hidden, and is not in a part of the page that is switched off. */
export function isVisible(el: HTMLElement): boolean {
  const rect = el.getBoundingClientRect();
  if (rect.width === 0 || rect.height === 0 || el.closest('[inert]')) return false;
  const style = el.ownerDocument.defaultView?.getComputedStyle(el);
  return style?.visibility !== 'hidden' && style?.display !== 'none';
}

/** Asks `find` again and again until it has an answer, time runs out (null) or the signal aborts (null). */
export async function waitFor<T>(find: () => T | null, timeoutMs: number, signal: AbortSignal): Promise<T | null> {
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    if (signal.aborted) return null;
    const found = find();
    if (found) return found;
    if (Date.now() >= deadline) return null;
    await new Promise(resolve => setTimeout(resolve, POLL_MS));
  }
}
