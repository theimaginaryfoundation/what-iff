import { DOCUMENT } from '@angular/common';
import { Injectable, computed, inject, signal } from '@angular/core';
import { Router } from '@angular/router';

import { ChatService } from '../../../core/services/chat.service';
import type { Lesson, StopTarget, TourStop } from '../learning.model';
import { LESSONS } from '../lessons';
import { noteFinished, sampleVisit, saveVisit } from '../sample-space/visit';
import { resolveAnchor } from './tour-anchors';
import { findVisible, waitFor } from './tour-locator';

/**
 * - `moving`: on the way to a stop, so the guide shows no target yet.
 * - `showing`: at a stop. `target` is null when the stop is about the whole screen or its target did not turn up.
 * - `paused`: the person is looking around on their own.
 * - `finished`: the last stop is behind them.
 */
export type TourPhase = 'idle' | 'moving' | 'showing' | 'paused' | 'finished';

/** On a phone the app's menu lies over the page until something closes it. */
const MENU_BACKDROP = { css: '.app-layout__sidebar-backdrop' };
/** Below this width the app uses its phone layout (AppLayoutComponent). */
const PHONE_QUERY = '(max-width: 1023px)';
const TARGET_TIMEOUT_MS = 6000;
/** How long an opener gets to bring its target up before the next one is tried. */
const OPEN_MS = 400;
/** Clicking Next closes the app's pop-overs. The next target is only looked for once they are gone. */
const SETTLE_MS = 60;

/** Walks a person through a lesson's stops in the sample space (ADR 0x068). */
@Injectable({ providedIn: 'root' })
export class TourService {
  private readonly router = inject(Router);
  private readonly chats = inject(ChatService);
  private readonly document = inject(DOCUMENT);

  readonly lesson = signal<Lesson | null>(null);
  readonly index = signal(0);
  readonly phase = signal<TourPhase>('idle');
  readonly target = signal<HTMLElement | null>(null);
  /** The stop has a target and it never appeared. The words still show; the walk test fails on it. */
  readonly missing = signal(false);

  readonly stop = computed<TourStop | null>(() => this.lesson()?.stops[this.index()] ?? null);
  readonly isLast = computed(() => this.index() === (this.lesson()?.stops.length ?? 0) - 1);

  private move: AbortController | null = null;

  /** Picks up the lesson this visit is for, at the stop it was on. */
  resume(): void {
    const visit = sampleVisit();
    // An unknown lesson can only be one from an older version of the app. The card is the way out, so there has to be one.
    const lesson = LESSONS.find(l => l.id === visit?.lesson) ?? LESSONS[0];
    void this.begin(lesson, visit?.stop);
  }

  begin(lesson: Lesson, stop = 0): Promise<void> {
    this.lesson.set(lesson);
    return this.goTo(Math.min(Math.max(stop, 0), lesson.stops.length - 1));
  }

  async next(): Promise<void> {
    if (!this.isLast()) return this.goTo(this.index() + 1);
    this.leaveStop();
    const lesson = this.lesson();
    if (lesson) noteFinished({ lesson: lesson.id, account: sampleVisit()?.account ?? null });
    this.phase.set('finished');
  }

  back(): Promise<void> {
    return this.index() > 0 ? this.goTo(this.index() - 1) : Promise.resolve();
  }

  pause(): void {
    this.move?.abort();
    this.target.set(null);
    this.phase.set('paused');
  }

  /** Back to the stop the person paused on, wherever they have wandered off to since. */
  carryOn(): Promise<void> {
    return this.goTo(this.index());
  }

  private async goTo(index: number): Promise<void> {
    if (this.phase() === 'showing' && index !== this.index()) this.leaveStop();
    this.move?.abort();
    const move = (this.move = new AbortController());
    this.phase.set('moving');
    this.target.set(null);
    this.missing.set(false);
    this.index.set(index);
    this.save();

    const stop = this.stop();
    if (!stop) return;
    findVisible(this.document, MENU_BACKDROP)?.click();
    // The bare thread list sends people on to the thread they had open last.
    if (stop.route === '/chat') this.chats.clearLastChatId();
    // Every stop takes the place of the last one, so Back leaves the tour instead of walking through it.
    if (this.router.url !== stop.route) await this.router.navigateByUrl(stop.route, { replaceUrl: true });
    await new Promise(done => setTimeout(done, SETTLE_MS));
    if (move.signal.aborted) return;
    const target = await this.reach(this.targetOf(stop), move.signal);
    if (move.signal.aborted) return;
    this.missing.set(!target && !!this.targetOf(stop).anchor);
    this.target.set(target);
    this.phase.set('showing');
  }

  /** Clicks through to the target the way a person would, one opener at a time. */
  private async reach(where: StopTarget, signal: AbortSignal): Promise<HTMLElement | null> {
    if (!where.anchor) return null;
    const anchor = resolveAnchor(where.anchor);
    const openers = (where.open ?? []).map(resolveAnchor);
    const target = (): HTMLElement | null => findVisible(this.document, anchor);
    // The screen may still be loading, and a target that turns up by itself needs no clicks.
    const already = openers.length ? await waitFor(target, OPEN_MS, signal) : null;
    if (already) return already;

    for (let next = 0; next < openers.length;) {
      // The furthest opener on screen: the earlier ones may have been clicked already.
      const step = await waitFor(
        () => {
          if (target()) return 'there';
          for (let at = openers.length - 1; at >= next; at--) {
            const button = findVisible(this.document, openers[at]);
            if (button) return { at, button };
          }
          return null;
        },
        TARGET_TIMEOUT_MS,
        signal,
      );
      if (step === null || step === 'there') break;
      step.button.click();
      next = step.at + 1;
      await waitFor(target, OPEN_MS, signal);
    }
    return waitFor(target, TARGET_TIMEOUT_MS, signal);
  }

  targetOf(stop: TourStop): StopTarget {
    return this.isPhone() && stop.phone ? stop.phone : stop;
  }

  isPhone(): boolean {
    return this.document.defaultView?.matchMedia?.(PHONE_QUERY).matches ?? false;
  }

  /** Closes what the stop opened, so the next one starts from a tidy screen. */
  private leaveStop(): void {
    const stop = this.stop();
    const close = stop && this.targetOf(stop).close;
    if (close) findVisible(this.document, resolveAnchor(close))?.click();
    this.target.set(null);
  }

  private save(): void {
    const lesson = this.lesson();
    if (lesson) saveVisit({ lesson: lesson.id, stop: this.index(), account: sampleVisit()?.account ?? null });
  }
}
