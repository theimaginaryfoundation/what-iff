import { provideZonelessChangeDetection } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { Router, provideRouter } from '@angular/router';

import type { Lesson, TourStop } from '../learning.model';
import { finishedLessons, forgetFinished } from '../sample-space/visit';
import { TourService } from './tour.service';

const stop = (id: string, extra: Partial<TourStop> = {}): TourStop => ({ id, route: '/', title: id, body: id, ...extra });
const lesson = (...stops: TourStop[]): Lesson => ({
  id: 'spec-lesson',
  chapter: 'basics',
  title: 'Spec',
  summary: '',
  minutes: 1,
  stops,
  tryIt: { label: 'Go', route: '/' },
});

describe('TourService', () => {
  let tour: TourService;
  let page: HTMLElement;

  /** Adds an element that counts as on screen: jsdom gives everything a size of zero. */
  function show(html: string): HTMLElement {
    page.insertAdjacentHTML('beforeend', html);
    const el = page.lastElementChild as HTMLElement;
    el.getBoundingClientRect = () => new DOMRect(0, 0, 100, 20);
    return el;
  }

  beforeEach(() => {
    TestBed.configureTestingModule({ providers: [provideZonelessChangeDetection(), provideRouter([])] });
    tour = TestBed.inject(TourService);
    page = document.body.appendChild(document.createElement('div'));
  });

  afterEach(() => {
    page.remove();
    sessionStorage.removeItem('whatiff-sample-space');
    forgetFinished(finishedLessons());
  });

  it('shows a stop with its target', async () => {
    const target = show('<p class="spec-target"></p>');
    await tour.begin(lesson(stop('one', { anchor: { css: '.spec-target' } })));
    expect(tour.phase()).toBe('showing');
    expect(tour.target()).toBe(target);
    expect(tour.missing()).toBe(false);
  });

  it('goes to the screen of the stop first', async () => {
    const go = vi.spyOn(TestBed.inject(Router), 'navigateByUrl').mockResolvedValue(true);
    await tour.begin(lesson(stop('one', { route: '/memories?scope=user' })));
    expect(go).toHaveBeenCalledWith('/memories?scope=user', { replaceUrl: true });
  });

  it('makes the bare thread list stay the list, instead of the last thread', async () => {
    vi.spyOn(TestBed.inject(Router), 'navigateByUrl').mockResolvedValue(true);
    localStorage.setItem('lastChatId', 'some-thread');
    await tour.begin(lesson(stop('one', { route: '/chat' })));
    expect(localStorage.getItem('lastChatId')).toBeNull();
  });

  it('closes the menu a phone shows over the page', async () => {
    const closed = vi.fn();
    await tour.begin(lesson(stop('one'), stop('two')));
    show('<div class="app-layout__sidebar-backdrop"></div>').addEventListener('click', closed);
    await tour.next();
    expect(closed).toHaveBeenCalledOnce();
  });

  it('clicks its way to a target that is not open yet, skipping what is open already', async () => {
    const clicked: string[] = [];
    // The menu is open already, so only the item inside it needs a click.
    show('<button class="spec-item"></button>').addEventListener('click', () => {
      clicked.push('item');
      show('<p class="spec-target"></p>');
    });
    show('<button class="spec-menu"></button>').addEventListener('click', () => clicked.push('menu'));
    await tour.begin(lesson(stop('one', { anchor: { css: '.spec-target' }, open: [{ css: '.spec-menu' }, { css: '.spec-item' }] })));
    expect(clicked).toEqual(['item']);
    expect(tour.target()?.className).toBe('spec-target');
  });

  it('closes what a stop opened when it moves on', async () => {
    const closed = vi.fn();
    show('<button class="spec-close"></button>').addEventListener('click', closed);
    await tour.begin(lesson(stop('one', { close: { css: '.spec-close' } }), stop('two')));
    expect(closed).not.toHaveBeenCalled();
    await tour.next();
    expect(closed).toHaveBeenCalledOnce();
    expect(tour.stop()?.id).toBe('two');
  });

  it('notes the lesson as finished after the last stop, and not before', async () => {
    await tour.begin(lesson(stop('one'), stop('two')));
    await tour.next();
    expect(finishedLessons()).toEqual([]);
    await tour.next();
    expect(tour.phase()).toBe('finished');
    expect(finishedLessons()).toEqual([{ lesson: 'spec-lesson', account: null }]);
  });

  it('comes back to the same stop after a pause', async () => {
    await tour.begin(lesson(stop('one'), stop('two')), 1);
    tour.pause();
    expect(tour.phase()).toBe('paused');
    await tour.carryOn();
    expect(tour.phase()).toBe('showing');
    expect(tour.stop()?.id).toBe('two');
  });

  it('lets a pause on the way to a stop win', async () => {
    const arriving = tour.begin(lesson(stop('one', { anchor: { css: '.spec-nowhere' } })));
    tour.pause();
    await arriving;
    expect(tour.phase()).toBe('paused');
  });
});
