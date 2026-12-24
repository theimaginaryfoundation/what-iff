/**
 * Writes plain text to the system clipboard: the async Clipboard API where the browser allows it,
 * otherwise a hidden textarea and `execCommand('copy')` (older browsers, insecure origins). That
 * takes the focus for a moment and gives it back, so a dialog's key handling keeps working.
 *
 * @returns whether the text was copied
 */
export async function writeTextToClipboard(document: Document, text: string): Promise<boolean> {
  const navigator = document.defaultView?.navigator;
  if (!text || !navigator) return false;

  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // Fall back to the execCommand path below.
  }

  const body = document.body;
  if (!body) return false;
  const focused = document.activeElement;
  const textarea = document.createElement('textarea');
  textarea.value = text;
  textarea.setAttribute('readonly', '');
  textarea.style.position = 'fixed';
  textarea.style.top = '-9999px';
  textarea.style.left = '-9999px';
  body.appendChild(textarea);
  textarea.select();
  textarea.setSelectionRange(0, textarea.value.length);
  let copied = false;
  try {
    copied = document.execCommand('copy');
  } catch {
    copied = false;
  } finally {
    body.removeChild(textarea);
    if (focused instanceof HTMLElement) focused.focus({ preventScroll: true });
  }
  return copied;
}
