import { writeTextToClipboard } from './clipboard.helpers';
import { replaceForTest } from './replace-property.test-fixtures';

/** A page served over plain http has no navigator.clipboard, only execCommand. */
describe('writeTextToClipboard without the Clipboard API', () => {
  let copied: string | null;

  beforeEach(() => {
    copied = null;
    replaceForTest(navigator, 'clipboard', { value: undefined });
    const execCommand = vi.fn(() => {
      const textarea = document.querySelector('textarea')!;
      // A browser can focus a textarea when it selects it; jsdom does not.
      textarea.focus();
      copied = textarea.value;
      return true;
    });
    replaceForTest(document, 'execCommand', { value: execCommand });
  });

  afterEach(() => {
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
