import { Component, provideZonelessChangeDetection, signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { MarkdownModule, provideMarkdown } from 'ngx-markdown';

import { TableScrollDirective } from './table-scroll.directive';

const TABLE =
  '| Plan | Notes |\n|---|---|\n| Guesthouse | Breakfast and quiet side streets |\n| Link | https://example.com/a/long/path/without/any/space |';

@Component({
  imports: [MarkdownModule, TableScrollDirective],
  template: `<markdown uiTableScroll [data]="text()"></markdown>`,
})
class HostComponent {
  readonly text = signal(TABLE);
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

  afterEach(() => vi.unstubAllGlobals());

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
});
