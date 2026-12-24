import { writeTextToClipboard } from './clipboard.helpers';

/** A page served over plain http has no navigator.clipboard, only execCommand. */
describe('writeTextToClipboard without the Clipboard API', () => {
  const original = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
  let copied: string | null;

  beforeEach(() => {
    copied = null;
    Object.defineProperty(navigator, 'clipboard', { value: undefined, configurable: true });
    document.execCommand = vi.fn(() => {
      const textarea = document.querySelector('textarea')!;
      // A browser can focus a textarea when it selects it; jsdom does not.
      textarea.focus();
      copied = textarea.value;
      return true;
    });
  });

  afterEach(() => {
    if (original) Object.defineProperty(navigator, 'clipboard', original);
    else delete (navigator as { clipboard?: unknown }).clipboard;
    delete (document as { execCommand?: unknown }).execCommand;
    document.body.replaceChildren();
  });

  it('copies through a textarea it takes away again', async () => {
    await expect(writeTextToClipboard(document, 'line one\nline two')).resolves.toBe(true);
    expect(copied).toBe('line one\nline two');
    expect(document.querySelector('textarea')).toBeNull();
  });

  it('gives the focus back to the button that was pressed', async () => {
    const button = document.body.appendChild(document.createElement('button'));
    button.focus();
    await writeTextToClipboard(document, 'text');
    expect(document.activeElement).toBe(button);
  });

  it('reports a copy the browser refused', async () => {
    vi.mocked(document.execCommand).mockReturnValue(false);
    await expect(writeTextToClipboard(document, 'text')).resolves.toBe(false);
  });
});
