import { DestroyRef, Directive, ElementRef, Injectable, inject } from '@angular/core';
import { MarkdownComponent } from 'ngx-markdown';

export const TABLE_SCROLL_FRAME_CLASS = 'md-table';
const REGION_CLASS = 'md-table__scroll';
const MORE_BEFORE_CLASS = 'md-table--more-before';
const MORE_AFTER_CLASS = 'md-table--more-after';
/** A word longer than this (a link, an identifier) may break, so one cell cannot make a table endless. */
const LONGEST_WHOLE_WORD = 32;
/** How long tables that went away may come back in another element: long enough to fetch a saved reply. */
const HANDOVER_MS = 2000;

/** A table as last rendered, and how far it is scrolled. */
interface TableView {
  headings: string;
  cells: string[];
  left: number;
}

/**
 * Holds the tables of the last Markdown element to go away with one of them scrolled. A finished
 * reply is a new message, so it is drawn in a new element in place of the one it streamed into.
 */
@Injectable({ providedIn: 'root' })
export class TableScrollHandover {
  private tables: readonly TableView[] = [];
  private leftAt = 0;

  leave(tables: readonly TableView[]): void {
    if (!tables.some(table => table.left > 0)) return;
    this.tables = tables;
    this.leftAt = Date.now();
  }

  recent(): readonly TableView[] {
    if (Date.now() - this.leftAt > HANDOVER_MS) this.tables = [];
    return this.tables;
  }
}

/**
 * Lets the tables of rendered Markdown scroll sideways when they do not fit, instead of squeezing
 * their columns (#509). Each table is wrapped in a frame, which draws a shadow at a side that has
 * more to show, and a scroll region, which takes keyboard focus while there is something to scroll.
 * The looks are in `styles/_markdown-tables.scss`.
 */
@Directive({ selector: 'markdown[uiTableScroll]', standalone: true })
export class TableScrollDirective {
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef).nativeElement;
  private readonly handover = inject(TableScrollHandover);
  /** The tables of the last render, in order; null before the first. A streaming reply is rendered anew for every piece. */
  private tables: TableView[] | null = null;
  /** Regions not yet scrolled back to where they were. */
  private readonly toRestore = new Map<HTMLElement, number>();
  private readonly resizes = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(entries => this.onResize(entries));

  constructor() {
    const ready = inject(MarkdownComponent, { self: true }).ready.subscribe(() => this.wrapTables());
    inject(DestroyRef).onDestroy(() => {
      ready.unsubscribe();
      this.resizes?.disconnect();
      this.handover.leave(this.tables ?? []);
    });
  }

  private wrapTables(): void {
    this.resizes?.disconnect();
    this.toRestore.clear();
    const before = this.tables ?? this.handover.recent();
    this.tables = Array.from(this.host.querySelectorAll('table')).map((table, index) => {
      const region = regionOf(table) ?? wrap(table);
      const view = viewOf(table);
      if (before[index] && isSameTable(before[index], view)) view.left = before[index].left;
      region.onscroll = () => {
        view.left = region.scrollLeft;
        showWhatIsMore(region);
      };
      if (view.left) this.toRestore.set(region, view.left);
      // The observer reports once the text is laid out and before it is painted. By then whatever
      // else handles the rendered text has run too; moving the region would lose its scroll position.
      this.resizes?.observe(region);
      this.resizes?.observe(table);
      return view;
    });
  }

  private onResize(entries: ResizeObserverEntry[]): void {
    const regions = entries.map(({ target }) => (target instanceof HTMLTableElement ? regionOf(target) : (target as HTMLElement)));
    for (const region of new Set(regions)) {
      if (!region) continue;
      const before = this.toRestore.get(region);
      if (before && region.scrollWidth > region.clientWidth) {
        region.scrollLeft = before;
        this.toRestore.delete(region);
      }
      showWhatIsMore(region);
    }
  }
}

function regionOf(table: HTMLTableElement): HTMLElement | null {
  const parent = table.parentElement;
  return parent?.classList.contains(REGION_CLASS) ? parent : null;
}

function viewOf(table: HTMLTableElement): TableView {
  const texts = (selector: string) => Array.from(table.querySelectorAll(selector), cell => (cell.textContent ?? '').trim());
  const cells = texts('td');
  // A row still being written is filled up with empty cells.
  while (cells.length && !cells[cells.length - 1]) cells.pop();
  return { headings: texts('th').join('\n'), cells, left: 0 };
}

/**
 * Whether a table is the earlier one with more written, or with one place edited, rather than
 * another table with the same headings. The cells that match from the start and from the end may
 * leave out one: the cell that was being written or edited.
 */
function isSameTable(before: TableView, now: TableView): boolean {
  if (before.headings !== now.headings) return false;
  const [a, b] = [before.cells, now.cells];
  if (a.length <= 1) return true;
  const shorter = Math.min(a.length, b.length);
  let start = 0;
  while (start < shorter && a[start] === b[start]) start++;
  let end = 0;
  while (end < shorter - start && a[a.length - 1 - end] === b[b.length - 1 - end]) end++;
  return start + end >= Math.max(1, shorter - 1);
}

function wrap(table: HTMLTableElement): HTMLElement {
  const document = table.ownerDocument;
  const frame = document.createElement('div');
  frame.className = TABLE_SCROLL_FRAME_CLASS;
  const region = document.createElement('div');
  region.className = REGION_CLASS;
  table.before(frame);
  frame.append(region);
  region.append(table);
  for (const cell of Array.from(table.querySelectorAll<HTMLElement>('th, td'))) {
    const text = (cell.textContent ?? '').trim();
    // Short text gets the room it needs; longer text wraps, but not below a readable width.
    cell.style.setProperty('--md-cell-chars', String(text.length));
    if (text.split(/\s+/).some(word => word.length > LONGEST_WHOLE_WORD)) cell.classList.add('md-table__cell--breaks');
  }
  return region;
}

/** Marks the sides with more to show, and makes the region a tab stop only while it scrolls. */
function showWhatIsMore(region: HTMLElement): void {
  const hidden = region.scrollWidth - region.clientWidth;
  const frame = region.parentElement;
  frame?.classList.toggle(MORE_BEFORE_CLASS, hidden > 1 && region.scrollLeft > 1);
  frame?.classList.toggle(MORE_AFTER_CLASS, hidden > 1 && region.scrollLeft < hidden - 1);
  if (hidden > 1) {
    region.tabIndex = 0;
    region.setAttribute('role', 'region');
    region.setAttribute('aria-label', regionLabel(region));
  } else {
    for (const name of ['tabindex', 'role', 'aria-label']) region.removeAttribute(name);
  }
}

function regionLabel(region: HTMLElement): string {
  const headings = Array.from(region.querySelectorAll('th'), th => (th.textContent ?? '').trim()).filter(Boolean);
  return headings.length ? `Table, scrolls sideways: ${headings.join(', ').slice(0, 100)}` : 'Table, scrolls sideways';
}
