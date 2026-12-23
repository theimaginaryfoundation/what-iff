import { Component, provideZonelessChangeDetection, signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { MarkdownModule, provideMarkdown } from 'ngx-markdown';

import { TableScrollDirective } from './table-scroll.directive';

const TABLE =
  '| Plan | Notes |\n|---|---|\n| Guesthouse | Breakfast and quiet side streets |\n| Link | https://example.com/a/long/path/without/any/space |';

@Component({
  imports: [MarkdownModule, TableScrollDirective],
  template: `
    @for (id of ids(); track id) {
      <markdown uiTableScroll [data]="text()"></markdown>
    }
  `,
})
class HostComponent {
  readonly text = signal(TABLE);
  /** A new id draws the text in a new element, as a chat does when the saved reply takes the draft's place. */
  readonly ids = signal(['draft']);
}

/** Stands in for the browser's observer: the test says when layout has happened. */
class FakeResizeObserver {
  static latest: FakeResizeObserver;
  readonly targets = new Set<Element>();
  constructor(private readonly callback: (entries: { target: Element }[]) => void) {
    FakeResizeObserver.latest = this;
  }
  observe(target: Element): void {
    this.targets.add(target);
  }
  disconnect(): void {
    this.targets.clear();
  }
  report(): void {
    this.callback([...this.targets].map(target => ({ target })));
  }
}

describe('TableScrollDirective', () => {
  let fixture: ComponentFixture<HostComponent>;

  beforeEach(async () => {
    vi.stubGlobal('ResizeObserver', FakeResizeObserver);
    TestBed.configureTestingModule({ imports: [HostComponent], providers: [provideZonelessChangeDetection(), provideMarkdown()] });
    fixture = TestBed.createComponent(HostComponent);
    await vi.waitFor(() => expect(region()).not.toBeNull());
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  const region = () => (fixture.nativeElement as HTMLElement).querySelector<HTMLElement>('.md-table__scroll');

  /** Gives the region a width in jsdom, which lays nothing out, and reports it. */
  function layOut(shown: number, whole: number): HTMLElement {
    const el = region()!;
    Object.defineProperty(el, 'clientWidth', { configurable: true, value: shown });
    Object.defineProperty(el, 'scrollWidth', { configurable: true, value: whole });
    FakeResizeObserver.latest.report();
    return el;
  }

  function scrollTo(el: HTMLElement, left: number): void {
    el.scrollLeft = left;
    el.dispatchEvent(new Event('scroll'));
  }

  it('leaves a table that fits out of the tab order and unmarked', () => {
    const el = layOut(300, 300);
    expect(el.hasAttribute('tabindex')).toBe(false);
    expect(el.hasAttribute('role')).toBe(false);
    expect(el.parentElement!.className).toBe('md-table');
  });

  it('makes a table that does not fit a named, focusable region, and drops that once it fits', () => {
    const el = layOut(300, 600);
    expect(el.tabIndex).toBe(0);
    expect(el.getAttribute('role')).toBe('region');
    expect(el.getAttribute('aria-label')).toBe('Table, scrolls sideways: Plan, Notes');
    layOut(600, 600);
    expect(el.hasAttribute('tabindex')).toBe(false);
    expect(el.hasAttribute('aria-label')).toBe(false);
  });

  it('marks the sides that have more to show', () => {
    const el = layOut(300, 600);
    const marks = () => ['before', 'after'].filter(side => el.parentElement!.classList.contains(`md-table--more-${side}`));
    expect(marks()).toEqual(['after']);
    scrollTo(el, 100);
    expect(marks()).toEqual(['before', 'after']);
    scrollTo(el, 300);
    expect(marks()).toEqual(['before']);
  });

  it('only lets a cell with a very long word break it', () => {
    const cells = Array.from(region()!.querySelectorAll('td'));
    expect(cells.map(cell => cell.classList.contains('md-table__cell--breaks'))).toEqual([false, false, false, true]);
    expect(cells[0].style.getPropertyValue('--md-cell-chars')).toBe('10');
  });

  it('keeps the place in a table while a reply streams in, but not in another table', async () => {
    const first = layOut(300, 600);
    scrollTo(first, 120);
    fixture.componentInstance.text.set(`${TABLE}\n| Hotel | Late`);
    await vi.waitFor(() => expect(region()).not.toBe(first));
    const second = layOut(300, 600);
    expect(second.scrollLeft).toBe(120);
    fixture.componentInstance.text.set(TABLE.replace('Plan', 'Other'));
    await vi.waitFor(() => expect(region()).not.toBe(second));
    expect(layOut(300, 600).scrollLeft).toBe(0);
  });

  /** Shows other text and returns how far its table is scrolled once it is laid out. */
  async function leftAfter(change: (host: HostComponent) => void): Promise<number> {
    const old = region();
    change(fixture.componentInstance);
    await vi.waitFor(() => {
      expect(region()).not.toBeNull();
      expect(region()).not.toBe(old);
    });
    return layOut(300, 600).scrollLeft;
  }

  it('starts another table with the same headings from the left', async () => {
    scrollTo(layOut(300, 600), 120);
    const other = '| Plan | Notes |\n|---|---|\n| Train | Two changes |\n| Bus | Direct, but slow |\n| Car | Parking is extra |';
    expect(await leftAfter(host => host.text.set(other))).toBe(0);
  });

  it('keeps the place in a table while one of its cells is edited', async () => {
    scrollTo(layOut(300, 600), 120);
    expect(await leftAfter(host => host.text.set(TABLE.replace('quiet', 'very quiet')))).toBe(120);
  });

  it('keeps the place when the finished reply is drawn in a new element', async () => {
    scrollTo(layOut(300, 600), 120);
    const finished = (host: HostComponent) => {
      host.text.set(`${TABLE}\n| Hotel | Late check-in |`);
      host.ids.set(['saved']);
    };
    expect(await leftAfter(finished)).toBe(120);
  });

  it('does not carry the place to another table in a new element', async () => {
    scrollTo(layOut(300, 600), 120);
    const other = (host: HostComponent) => {
      host.text.set('| Plan | Notes |\n|---|---|\n| Train | Two changes |\n| Bus | Direct |');
      host.ids.set(['other']);
    };
    expect(await leftAfter(other)).toBe(0);
  });

  it('does not carry the place to the same table opened again later', async () => {
    scrollTo(layOut(300, 600), 120);
    fixture.componentInstance.ids.set([]);
    await vi.waitFor(() => expect(region()).toBeNull());
    vi.spyOn(Date, 'now').mockReturnValue(Date.now() + 5000);
    expect(await leftAfter(host => host.ids.set(['reopened']))).toBe(0);
  });
});
