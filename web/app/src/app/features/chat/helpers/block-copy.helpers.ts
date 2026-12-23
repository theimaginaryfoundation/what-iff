import { Marked, Token, Tokens } from 'marked';

import { latexMathExtension } from '../../../core/utils/latex-math.helpers';
import { MERMAID_CLASS } from '../../../core/utils/mermaid.helpers';
import { TABLE_SCROLL_FRAME_CLASS } from '../../../shared/ui/table-scroll/table-scroll.directive';

/**
 * Per-block copy buttons in rendered message markdown (#443): code blocks, blockquotes and tables
 * each get a small clipboard button that copies just that block, beside the whole-message Copy.
 *
 * - Code blocks copy their inner content only, without the fence or language tag, so a command
 *   pastes straight into a terminal. It is read from the rendered `<code>`, which holds exactly
 *   the code.
 * - Blockquotes and tables copy their raw markdown source (`>` prefixes, `|` pipes), found by
 *   lexing the message with marked and matching blocks to tokens in document order. If the counts
 *   do not match (raw HTML in the message, say) the markdown is rebuilt from the rendered block.
 *
 * Buttons are added to the DOM after ngx-markdown renders (as Mermaid and LaTeX are), so nothing
 * goes through the HTML sanitizer. They hold no text (an icon, with "Copied!" drawn by CSS), so
 * selecting and copying message text never picks them up.
 */

export type CopyBlockKind = 'code' | 'blockquote' | 'table';

export const BLOCK_COPY_WRAPPER_CLASS = 'md-copy-block';
export const BLOCK_COPY_BUTTON_CLASS = 'md-copy-block__button';
export const BLOCK_COPY_COPIED_CLASS = 'md-copy-block__button--copied';
export const BLOCK_COPY_FAILED_CLASS = 'md-copy-block__button--failed';
/** How long the button shows "Copied!" (or the failure) before returning to its icon. */
export const BLOCK_COPY_FEEDBACK_MS = 1800;

const LABELS: Record<CopyBlockKind, string> = {
  code: 'Copy code',
  blockquote: 'Copy quote as markdown',
  table: 'Copy table as markdown',
};

const SVG_NS = 'http://www.w3.org/2000/svg';
/** Icon shapes (constant markup, no message content): two overlapping sheets, and a tick. */
const COPY_ICON =
  '<rect x="9" y="9" width="13" height="13" rx="2"></rect><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"></path>';
const CHECK_ICON = '<polyline points="20 6 9 17 4 12"></polyline>';

export interface BlockCopyOptions {
  /** The markdown the blocks were rendered from, read when a button is clicked. */
  markdown: () => string;
  /** Writes text to the clipboard; resolves whether it worked. */
  copy: (text: string) => Promise<boolean>;
}

/**
 * Adds a copy button to every code block, outermost blockquote and table under `root` (the
 * rendered markdown) that does not have one yet. Each block is wrapped in a
 * `.md-copy-block` that positions its button.
 */
export function addBlockCopyButtons(root: HTMLElement, options: BlockCopyOptions): void {
  for (const { kind, element } of copyableBlocks(root)) {
    // A table sits in the frame it scrolls in, and the button belongs beside that.
    const block = element.closest(`.${TABLE_SCROLL_FRAME_CLASS}`) ?? element;
    if (block.parentElement?.classList.contains(BLOCK_COPY_WRAPPER_CLASS)) continue;
    const document = element.ownerDocument;
    const wrapper = document.createElement('div');
    wrapper.className = `${BLOCK_COPY_WRAPPER_CLASS} ${BLOCK_COPY_WRAPPER_CLASS}--${kind}`;
    block.before(wrapper);
    wrapper.append(
      block,
      copyButton(document, kind, () => blockSource(root, kind, element, options.markdown()), options.copy),
    );
  }
}

/**
 * Raw markdown of every blockquote and table in `markdown`, nested ones included, in document
 * order, read the way the message renderer reads it (common indentation trimmed, LaTeX blocks
 * recognised).
 */
export function markdownBlockSources(markdown: string): Record<'blockquote' | 'table', string[]> {
  const sources: Record<'blockquote' | 'table', string[]> = { blockquote: [], table: [] };
  const walk = (tokens: readonly Token[]): void => {
    for (const token of tokens) {
      if (token.type === 'blockquote' || token.type === 'table') {
        sources[token.type].push(trimBlock(token.raw));
      }
      if (token.type === 'list') {
        walk((token as Tokens.List).items);
      } else if (token.type !== 'table' && 'tokens' in token && Array.isArray(token.tokens)) {
        walk(token.tokens);
      }
    }
  };
  walk(markdownLexer().lexer(trimIndentation(markdown)));
  return sources;
}

/** What a block's button copies. */
export function blockSource(root: HTMLElement, kind: CopyBlockKind, element: HTMLElement, markdown: string): string {
  if (kind === 'code') {
    return (element.querySelector(':scope > code')?.textContent ?? element.textContent ?? '').replace(/\n$/, '');
  }
  const rendered = Array.from(root.querySelectorAll<HTMLElement>(kind));
  const sources = markdownBlockSources(markdown)[kind];
  const index = rendered.indexOf(element);
  if (index >= 0 && sources.length === rendered.length) {
    return sources[index];
  }
  return kind === 'table' ? tableMarkdownFromDom(element as HTMLTableElement) : blockquoteMarkdownFromDom(element);
}

/** A GFM table rebuilt from rendered cells (text only), for when the source cannot be matched. */
export function tableMarkdownFromDom(table: HTMLTableElement): string {
  const rows = Array.from(table.rows).map(row => Array.from(row.cells).map(cellText));
  if (!rows.length) return '';
  const width = Math.max(...rows.map(row => row.length));
  const line = (cells: string[]) => `| ${Array.from({ length: width }, (_, i) => cells[i] ?? '').join(' | ')} |`;
  return [line(rows[0]), line(Array<string>(width).fill('---')), ...rows.slice(1).map(line)].join('\n');
}

/** A `>` quote rebuilt from the rendered blockquote (text only), for when the source cannot be matched. */
export function blockquoteMarkdownFromDom(blockquote: HTMLElement): string {
  const paragraphs = Array.from(blockquote.children)
    .map(child => (child.textContent ?? '').trim())
    .filter(Boolean);
  const text = paragraphs.length ? paragraphs.join('\n\n') : (blockquote.textContent ?? '').trim();
  return text
    .split('\n')
    .map(line => (line ? `> ${line}` : '>'))
    .join('\n');
}

function copyableBlocks(root: HTMLElement): Array<{ kind: CopyBlockKind; element: HTMLElement }> {
  const blocks: Array<{ kind: CopyBlockKind; element: HTMLElement }> = [];
  for (const element of Array.from(root.querySelectorAll<HTMLElement>('pre, blockquote, table'))) {
    if (element.tagName === 'PRE') {
      // Mermaid placeholders keep their source in a bare <pre> and have their own Copy.
      if (!element.querySelector(':scope > code') || element.closest(`.${MERMAID_CLASS}`)) continue;
      blocks.push({ kind: 'code', element });
    } else if (element.tagName === 'BLOCKQUOTE') {
      // A quote inside a quote is copied with its outer quote.
      if (element.parentElement?.closest('blockquote')) continue;
      blocks.push({ kind: 'blockquote', element });
    } else {
      blocks.push({ kind: 'table', element });
    }
  }
  return blocks;
}

function copyButton(
  document: Document,
  kind: CopyBlockKind,
  source: () => string,
  copy: (text: string) => Promise<boolean>,
): HTMLButtonElement {
  const button = document.createElement('button');
  button.type = 'button';
  button.className = BLOCK_COPY_BUTTON_CLASS;
  button.title = LABELS[kind];
  button.setAttribute('aria-label', LABELS[kind]);
  button.append(icon(document, COPY_ICON));
  let reset: ReturnType<typeof setTimeout> | null = null;
  button.addEventListener('click', event => {
    event.preventDefault();
    event.stopPropagation();
    void copy(source()).then(copied => {
      if (reset) clearTimeout(reset);
      button.classList.toggle(BLOCK_COPY_COPIED_CLASS, copied);
      button.classList.toggle(BLOCK_COPY_FAILED_CLASS, !copied);
      button.setAttribute('aria-label', copied ? 'Copied' : 'Copy failed');
      button.replaceChildren(icon(document, copied ? CHECK_ICON : COPY_ICON));
      reset = setTimeout(() => {
        reset = null;
        button.classList.remove(BLOCK_COPY_COPIED_CLASS, BLOCK_COPY_FAILED_CLASS);
        button.setAttribute('aria-label', LABELS[kind]);
        button.replaceChildren(icon(document, COPY_ICON));
      }, BLOCK_COPY_FEEDBACK_MS);
    });
  });
  return button;
}

/** A 14px stroke icon drawing `shapes`. */
function icon(document: Document, shapes: string): SVGSVGElement {
  const svg = document.createElementNS(SVG_NS, 'svg');
  const attributes: Record<string, string> = {
    width: '14',
    height: '14',
    viewBox: '0 0 24 24',
    fill: 'none',
    stroke: 'currentColor',
    'stroke-width': '2',
    'stroke-linecap': 'round',
    'stroke-linejoin': 'round',
    'aria-hidden': 'true',
    focusable: 'false',
  };
  for (const [name, value] of Object.entries(attributes)) svg.setAttribute(name, value);
  svg.innerHTML = shapes;
  return svg;
}

function cellText(cell: HTMLTableCellElement): string {
  return (cell.textContent ?? '').replace(/\s+/g, ' ').trim().replace(/\|/g, '\\|');
}

function trimBlock(raw: string): string {
  return raw.replace(/\n+$/, '');
}

let lexerInstance: Marked | null = null;

/** A marked instance with the block syntax the message renderer adds (LaTeX `$$`/`\[`), for lexing only. */
function markdownLexer(): Marked {
  return (lexerInstance ??= new Marked(latexMathExtension()));
}

/** ngx-markdown's MarkdownService.trimIndentation (private there): drops the indentation every line shares. */
function trimIndentation(markdown: string): string {
  if (!markdown) return '';
  let indentStart: number | undefined;
  return markdown
    .split('\n')
    .map(line => {
      let lineIndentStart = indentStart;
      if (line.length > 0) {
        lineIndentStart =
          lineIndentStart === undefined || Number.isNaN(lineIndentStart)
            ? line.search(/\S|$/)
            : Math.min(line.search(/\S|$/), lineIndentStart);
      }
      if (indentStart === undefined || Number.isNaN(indentStart)) {
        indentStart = lineIndentStart;
      }
      return lineIndentStart ? line.substring(lineIndentStart) : line;
    })
    .join('\n');
}
