import { DOCUMENT } from '@angular/common';
import { ChangeDetectionStrategy, Component, DestroyRef, ElementRef, computed, effect, inject, signal, viewChild } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { NavigationEnd, Router } from '@angular/router';
import { filter, map } from 'rxjs';

import { ButtonComponent } from '../../../shared/ui/button/button.component';
import { IconButtonComponent } from '../../../shared/ui/icon-button/icon-button.component';
import { EyeIconComponent, StarIconComponent, XIconComponent } from '../../../shared/ui/icons/icons';
import { getFocusableElements } from '../../../shared/ui/helpers/focus-trap.helpers';
import { LESSONS } from '../lessons';
import { leaveSampleSpace } from '../sample-space/visit';
import { Box, Size, cardPosition, phoneEdge, spotlightBox } from './card-position';
import { isVisible } from './tour-locator';
import { TourService } from './tour.service';

/** Where things are on screen right now. */
interface Placement {
  readonly spot: Box | null;
  readonly card: { readonly top: number; readonly left: number } | null;
  /** On a phone the card spans the width at one end of the screen instead. */
  readonly edge: 'top' | 'bottom' | null;
}

/**
 * What a visit to the sample space looks like: a frame around the app, a light on the thing the
 * stop is about, and a card that says why it matters. Only the card takes clicks. The app
 * underneath stays usable the whole time, because poking at it is half the point (ADR 0x068).
 */
@Component({
  selector: 'app-tour-guide',
  standalone: true,
  imports: [ButtonComponent, IconButtonComponent, EyeIconComponent, StarIconComponent, XIconComponent],
  templateUrl: './tour-guide.component.html',
  styleUrl: './tour-guide.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TourGuideComponent {
  readonly tour = inject(TourService);
  private readonly router = inject(Router);
  private readonly document = inject(DOCUMENT);

  private readonly card = viewChild<ElementRef<HTMLElement>>('card');
  readonly placement = signal<Placement>({ spot: null, card: null, edge: null });

  readonly nextLesson = computed(() => {
    const at = LESSONS.findIndex(lesson => lesson.id === this.tour.lesson()?.id);
    return LESSONS[at + 1] ?? null;
  });
  /** The stop had something to point at and it is gone: closed, scrolled away, or left behind. */
  readonly lost = signal(false);

  readonly url = toSignal(
    this.router.events.pipe(
      filter(event => event instanceof NavigationEnd),
      map(event => event.urlAfterRedirects),
    ),
  );
  private frame = 0;
  /** Since when the target has been out of sight, how often it was brought back, and whether the person is scrolling. */
  private seeking = { since: 0, tries: 0, handsOff: false };

  constructor() {
    this.tour.resume();

    const follow = () => {
      this.follow();
      this.frame = requestAnimationFrame(follow);
    };
    follow();
    const listening = new AbortController();
    const handsOff = () => (this.seeking.handsOff = true);
    for (const type of ['wheel', 'touchmove', 'pointerdown', 'keydown'])
      this.document.addEventListener(type, handsOff, { capture: true, passive: true, signal: listening.signal });
    this.document.addEventListener('keydown', event => this.shareTab(event), { capture: true, signal: listening.signal });
    inject(DestroyRef).onDestroy(() => {
      cancelAnimationFrame(this.frame);
      listening.abort();
    });

    // Each stop is read out from its start, and Next stays one key press away. So does "Carry on".
    effect(() => {
      const phase = this.tour.phase();
      const card = this.card()?.nativeElement;
      if (!card || phase === 'moving') return;
      card.scrollTop = 0;
      card.focus({ preventScroll: true });
    });
    effect(() => {
      const target = this.tour.target();
      this.seeking = { since: 0, tries: 0, handsOff: false };
      this.lost.set(false);
      if (target) this.bringIntoView(target);
    });
    // Signing out of the sample space can only mean leaving it.
    effect(() => {
      if (this.url()?.startsWith('/auth')) this.leave();
    });
  }

  leave(): void {
    leaveSampleSpace('/learn');
  }

  tryItForReal(): void {
    const tryIt = this.tour.lesson()?.tryIt;
    if (!tryIt) return;
    leaveSampleSpace(this.router.serializeUrl(this.router.createUrlTree([tryIt.route], { queryParams: tryIt.queryParams })), tryIt);
  }

  startNext(): void {
    const next = this.nextLesson();
    if (next) void this.tour.begin(next);
  }

  /** Keeps the light and the card on the target while the app scrolls, animates and resizes. */
  private follow(): void {
    const view = { width: this.document.documentElement.clientWidth, height: window.innerHeight };
    const target = this.tour.phase() === 'showing' ? this.tour.target() : null;
    const box = target?.isConnected && isVisible(target) ? target.getBoundingClientRect() : null;
    const spot = box && spotlightBox(box, view);
    const phone = this.tour.isPhone();
    if (target) this.seek(target, !!spot);
    // On the way to a stop, or with its target out of sight, the card waits where it was.
    const waiting = this.tour.phase() === 'moving' || (target && !spot);
    if (waiting && (phone ? this.placement().edge : this.placement().card)) {
      if (this.placement().spot) this.placement.update(p => ({ ...p, spot: null }));
      return;
    }
    const size = this.cardSize();
    const placement: Placement = {
      spot,
      card: phone ? null : cardPosition(spot, size, view),
      edge: phone ? phoneEdge(spot, view) : null,
    };
    if (JSON.stringify(placement) !== JSON.stringify(this.placement())) this.placement.set(placement);
  }

  /**
   * Some screens scroll by themselves while they load, right after the tour did. Until the person
   * takes over, the target is brought back a few times; after that the card offers to.
   */
  private seek(target: HTMLElement, inSight: boolean): void {
    if (inSight) {
      this.seeking.since = 0;
      if (this.lost()) this.lost.set(false);
      return;
    }
    const now = performance.now();
    this.seeking.since ||= now;
    if (now - this.seeking.since < 400) return;
    if (this.seeking.handsOff || this.seeking.tries === 3) {
      if (!this.lost()) this.lost.set(true);
      return;
    }
    this.seeking.tries++;
    this.seeking.since = now;
    this.bringIntoView(target);
  }

  /**
   * A dialog of the app keeps the Tab key to itself, and the card is outside it. This puts the card
   * into the dialog's round, so both stay in reach of the keyboard.
   */
  private shareTab(event: KeyboardEvent): void {
    const card = this.card()?.nativeElement;
    if (event.key !== 'Tab' || !card) return;
    const dialog = Array.from(this.document.querySelectorAll<HTMLElement>('[aria-modal="true"]')).filter(isVisible).at(-1);
    if (!dialog) return;
    const active = this.document.activeElement;
    const inCard = card.contains(active);
    const here = getFocusableElements(inCard ? card : dialog);
    const there = getFocusableElements(inCard ? dialog : card);
    const leaving = active === (event.shiftKey ? here[0] : here.at(-1)) || (event.shiftKey && active === card);
    const next = event.shiftKey ? there.at(-1) : there[0];
    if (!leaving || !next) return;
    event.preventDefault();
    event.stopImmediatePropagation();
    next.focus();
  }

  private cardSize(): Size {
    const card = this.card()?.nativeElement;
    return { width: card?.offsetWidth ?? 0, height: card?.offsetHeight ?? 0 };
  }

  private bringIntoView(target: HTMLElement): void {
    const calm = window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    // The card covers one end of a phone screen, and something taller than the screen starts at its top.
    const top = this.tour.isPhone() || target.offsetHeight > window.innerHeight * 0.7;
    // Clear of the bars some screens keep at their top. Read when the scroll starts, so it need not stay.
    const margin = target.style.scrollMarginTop;
    target.style.scrollMarginTop = '4rem';
    target.scrollIntoView({ block: top ? 'start' : 'center', inline: 'nearest', behavior: calm ? 'auto' : 'smooth' });
    target.style.scrollMarginTop = margin;
  }
}
