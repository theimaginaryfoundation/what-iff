import { Marked } from 'marked';

import {
  BLOCK_COPY_BUTTON_CLASS,
  BLOCK_COPY_COPIED_CLASS,
  BLOCK_COPY_FAILED_CLASS,
  BLOCK_COPY_FEEDBACK_MS,
  addBlockCopyButtons,
  blockquoteMarkdownFromDom,
  markdownBlockSources,
  tableMarkdownFromDom,
} from './block-copy.helpers';

const MESSAGE = [
  'Run this:',
  '',
  '```bash',
  'npm ci',
  'npm test -- --watch=false',
  '```',
  '',
  '> **Note:** keep it short.',
  '> Second line.',
  '',
  '| Name | Value |',
  '| --- | ---: |',
  '| a | `1` |',
  '| b \\| c | 2 |',
  '',
  '- item',
  '',
  '  > nested quote in a list',
].join('\n');

function render(markdown: string): HTMLElement {
  const root = document.createElement('div');
  root.innerHTML = new Marked().parse(markdown) as string;
  document.body.append(root);
  return root;
}

function buttons(root: HTMLElement): HTMLButtonElement[] {
  return Array.from(root.querySelectorAll<HTMLButtonElement>(`.${BLOCK_COPY_BUTTON_CLASS}`));
}

describe('block-copy.helpers', () => {
  afterEach(() => {
    document.body.innerHTML = '';
    vi.useRealTimers();
  });

  it('reads blockquote and table sources in document order, nested ones included', () => {
    const sources = markdownBlockSources(MESSAGE);
    expect(sources.blockquote).toEqual(['> **Note:** keep it short.\n> Second line.', '> nested quote in a list']);
    expect(sources.table).toEqual(['| Name | Value |\n| --- | ---: |\n| a | `1` |\n| b \\| c | 2 |']);
  });

  it('adds one button per code block, outer blockquote and table', () => {
    const root = render(MESSAGE + '\n\n> outer\n>\n> > inner\n');
    addBlockCopyButtons(root, { markdown: () => MESSAGE, copy: vi.fn() });

    expect(buttons(root).map(b => b.getAttribute('aria-label'))).toEqual([
      'Copy code',
      'Copy quote as markdown',
      'Copy table as markdown',
      'Copy quote as markdown',
      'Copy quote as markdown',
    ]);
    // Re-running (another render pass) does not add a second set.
    addBlockCopyButtons(root, { markdown: () => MESSAGE, copy: vi.fn() });
    expect(buttons(root)).toHaveLength(5);
    // The buttons carry no text, so a text selection of the message never includes them.
    expect(buttons(root).every(b => b.textContent === '')).toBe(true);
  });

  it('copies code without its fence, and quotes and tables as raw markdown', async () => {
    const root = render(MESSAGE);
    const copy = vi.fn().mockResolvedValue(true);
    addBlockCopyButtons(root, { markdown: () => MESSAGE, copy });

    for (const button of buttons(root)) button.click();
    await vi.waitFor(() => expect(copy).toHaveBeenCalledTimes(4));

    expect(copy.mock.calls.map(call => call[0])).toEqual([
      'npm ci\nnpm test -- --watch=false',
      '> **Note:** keep it short.\n> Second line.',
      '| Name | Value |\n| --- | ---: |\n| a | `1` |\n| b \\| c | 2 |',
      '> nested quote in a list',
    ]);
  });

  it('shows Copied! briefly, then returns to the copy icon', async () => {
    vi.useFakeTimers();
    const root = render('```\nls\n```');
    addBlockCopyButtons(root, { markdown: () => '```\nls\n```', copy: () => Promise.resolve(true) });
    const [button] = buttons(root);

    button.click();
    await vi.advanceTimersByTimeAsync(0);
    expect(button.classList).toContain(BLOCK_COPY_COPIED_CLASS);
    expect(button.getAttribute('aria-label')).toBe('Copied');

    await vi.advanceTimersByTimeAsync(BLOCK_COPY_FEEDBACK_MS);
    expect(button.classList).not.toContain(BLOCK_COPY_COPIED_CLASS);
    expect(button.getAttribute('aria-label')).toBe('Copy code');
  });

  it('says so when the clipboard refuses', async () => {
    const root = render('```\nls\n```');
    addBlockCopyButtons(root, { markdown: () => '```\nls\n```', copy: () => Promise.resolve(false) });
    const [button] = buttons(root);

    button.click();
    await vi.waitFor(() => expect(button.classList).toContain(BLOCK_COPY_FAILED_CLASS));
    expect(button.getAttribute('aria-label')).toBe('Copy failed');
  });

  it('skips Mermaid placeholders, which have their own copy', () => {
    const root = document.createElement('div');
    root.innerHTML = '<div class="mermaid-diagram"><pre class="mermaid-diagram__source">graph TD; A--&gt;B</pre></div>';
    addBlockCopyButtons(root, { markdown: () => '', copy: vi.fn() });
    expect(buttons(root)).toHaveLength(0);
  });

  it('rebuilds markdown from the rendered block when the source cannot be matched', async () => {
    // Raw HTML tables render but are not markdown table tokens, so the counts differ.
    const markdown = '<table><tr><th>A</th></tr><tr><td>1</td></tr></table>\n\n| X | Y |\n| - | - |\n| 1 | 2 |';
    const root = render(markdown);
    const copy = vi.fn().mockResolvedValue(true);
    addBlockCopyButtons(root, { markdown: () => markdown, copy });

    buttons(root)[1].click();
    await vi.waitFor(() => expect(copy).toHaveBeenCalled());
    expect(copy).toHaveBeenCalledWith('| X | Y |\n| --- | --- |\n| 1 | 2 |');
  });

  it('formats fallbacks as GFM tables and > quotes', () => {
    const root = render('| A | B |\n| - | - |\n| x \\| y | z |\n\n> one\n>\n> two');
    expect(tableMarkdownFromDom(root.querySelector('table')!)).toBe('| A | B |\n| --- | --- |\n| x \\| y | z |');
    expect(blockquoteMarkdownFromDom(root.querySelector('blockquote')!)).toBe('> one\n>\n> two');
  });
});
