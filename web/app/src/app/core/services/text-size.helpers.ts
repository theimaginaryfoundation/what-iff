/**
 * Pure helpers backing TextSizeService.
 *
 * The text size preference scales the root font size, so everything sized in
 * `rem` (the whole type ramp in `styles/typography.scss`, plus Tailwind's
 * `text-*` utilities) grows with it. Media queries stay in `px`, so a larger
 * text size does NOT push a tablet into the phone layout the way browser zoom
 * does.
 *
 * The preference is stored per device (localStorage only, never synced to the
 * backend): someone who needs larger text on an iPad usually doesn't want it
 * on their desktop monitor too.
 */

export type TextSize = 'default' | 'large' | 'larger';

export const TEXT_SIZE_STORAGE_KEY = 'userTextSize';

/** Attribute on <html> that `styles/typography.scss` keys the root font size off. */
export const TEXT_SIZE_ATTRIBUTE = 'data-text-size';

export const TEXT_SIZES: readonly TextSize[] = ['default', 'large', 'larger'];

export function isTextSize(value: unknown): value is TextSize {
  return typeof value === 'string' && (TEXT_SIZES as readonly string[]).includes(value);
}

/** Applies the text size to <html>. `default` removes the attribute so the browser default stands. */
export function applyTextSizeAttribute(doc: Document, size: TextSize): void {
  const root = doc.documentElement;
  if (size === 'default') {
    root.removeAttribute(TEXT_SIZE_ATTRIBUTE);
  } else {
    root.setAttribute(TEXT_SIZE_ATTRIBUTE, size);
  }
}

/** Reads the stored text size; null on missing/invalid/unavailable storage. */
export function readStoredTextSize(storage: Storage | null): TextSize | null {
  if (!storage) {
    return null;
  }
  try {
    const stored = storage.getItem(TEXT_SIZE_STORAGE_KEY);
    return isTextSize(stored) ? stored : null;
  } catch {
    // Storage may throw in private mode / disabled cookies; treat as missing.
    return null;
  }
}

/** Persists the text size; `default` clears the entry. No-ops when storage is unavailable. */
export function writeStoredTextSize(storage: Storage | null, size: TextSize): void {
  if (!storage) {
    return;
  }
  try {
    if (size === 'default') {
      storage.removeItem(TEXT_SIZE_STORAGE_KEY);
    } else {
      storage.setItem(TEXT_SIZE_STORAGE_KEY, size);
    }
  } catch {
    // Quota or access errors are non-fatal; we only lose persistence.
  }
}
