import { DOCUMENT } from '@angular/common';
import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  afterRenderEffect,
  computed,
  effect,
  inject,
  input,
  output,
  signal,
  viewChild,
} from '@angular/core';

import { ChatMessage } from '../../../../core/models/message.model';
import { SpeechPlayerService } from '../../../../core/services/speech-player.service';
import {
  BookmarkIconComponent,
  CopyIconComponent,
  ForkIconComponent,
  LayersIconComponent,
  MoreHorizontalIconComponent,
  RefreshIconComponent,
  VolumeIconComponent,
} from '../../../../shared/ui/icons/icons';
import { IconButtonComponent } from '../../../../shared/ui/icon-button/icon-button.component';
import { speechChunks, toSpokenText } from '../../helpers/browser-speech.helpers';
import { TooltipDirective } from '../../../../shared/ui/tooltip/tooltip.directive';

let nextPanelId = 0;

/**
 * "DEC 15  2:48 PM" in the browser's time zone, written the way its language does (a 24-hour clock
 * where that is usual), with the year ("DEC 15, 2025  2:48 PM") when it is not this year. Empty if the
 * date can't be read. `now` and `locale` are only for tests.
 */
export function formatStamp(iso: string, now: Date = new Date(), locale?: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const year = d.getFullYear() === now.getFullYear() ? undefined : 'numeric';
  const date = d.toLocaleDateString(locale, { month: 'short', day: 'numeric', year }).toUpperCase();
  return `${date}  ${d.toLocaleTimeString(locale, { hour: 'numeric', minute: '2-digit' })}`;
}

/** The full date and time, down to the second and always with the year. Empty if it can't be read. */
export function formatFullStamp(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? '' : d.toLocaleString();
}

/**
 * The row under a message. Every message gets its date, copy and bookmark; a reply also gets read
 * aloud, context and a "…" menu with the full date, model, mode, fork and re-run. Read-aloud is handled here
 * (the personality's voice when it has one, else the browser's speech synthesis); every other action
 * is emitted to the parent.
 */
@Component({
  selector: 'app-message-actions',
  standalone: true,
  imports: [
    BookmarkIconComponent,
    IconButtonComponent,
    CopyIconComponent,
    ForkIconComponent,
    LayersIconComponent,
    MoreHorizontalIconComponent,
    RefreshIconComponent,
    TooltipDirective,
    VolumeIconComponent,
  ],
  template: `
    <div
      class="bubble__meta"
      role="toolbar"
      aria-label="Message actions"
      [class.bubble__meta--assistant]="isAssistant()"
      (keydown)="onToolbarKeydown($event)"
      (focusin)="onToolbarFocus($event)"
    >
      <time class="bubble__stamp" [attr.datetime]="message().sent_at" [uiTooltip]="stampTooltip()">{{ stamp() }}</time>
      <ui-icon-button
        class="action bubble__copy"
        size="xs"
        ariaLabel="Copy"
        uiTooltip="Copy"
        [tabIndex]="tab('bubble__copy')"
        (activate)="copy.emit(message())"
      >
        <ui-copy-icon />
      </ui-icon-button>
      @if (canSpeak()) {
        <ui-icon-button
          class="action bubble__voice"
          [class.action--on]="speaking()"
          size="xs"
          ariaLabel="Read aloud"
          [pressed]="speaking()"
          [uiTooltip]="speaking() ? 'Stop reading' : 'Read aloud'"
          [tabIndex]="tab('bubble__voice')"
          (activate)="toggleSpeech()"
        >
          <ui-volume-icon />
        </ui-icon-button>
      }
      <ui-icon-button
        class="action bubble__bookmark"
        [class.bubble__bookmark--active]="message().bookmarked"
        size="xs"
        [ariaLabel]="message().bookmarked ? 'Remove bookmark' : 'Bookmark this message'"
        [uiTooltip]="message().bookmarked ? 'Remove bookmark' : 'Bookmark to jump back to this message later'"
        [tabIndex]="tab('bubble__bookmark')"
        (activate)="toggleBookmark.emit(message())"
      >
        <ui-bookmark-icon [filled]="!!message().bookmarked" [edge]="message().bookmarked ? 'var(--bookmark-edge)' : null" />
      </ui-icon-button>
      @if (showContextAction()) {
        <ui-icon-button
          class="action bubble__context"
          size="xs"
          ariaLabel="Context"
          uiTooltip="See what was sent to the model for this reply"
          [tabIndex]="tab('bubble__context')"
          (activate)="showContext.emit(message())"
        >
          <ui-layers-icon />
        </ui-icon-button>
      }
      @if (isAssistant()) {
        <span
          class="more"
          (pointerenter)="onPointerEnter($event)"
          (pointerleave)="hovering.set(false)"
          (focusout)="onFocusOut($event)"
          (keydown.escape)="dismiss()"
        >
          <ui-icon-button
            class="action bubble__more"
            size="xs"
            ariaLabel="More options"
            [expanded]="menuOpen()"
            [controls]="panelId"
            [tabIndex]="tab('bubble__more')"
            (activate)="toggleMenu()"
          >
            <ui-more-horizontal-icon />
          </ui-icon-button>
          @if (menuOpen()) {
            <div
              class="more__anchor"
              [class.more__anchor--end]="alignEnd()"
              [class.more__anchor--below]="openBelow()"
              [style.transform]="shiftX() ? 'translateX(' + shiftX() + 'px)' : null"
            >
              <div #panel class="more__panel" role="group" aria-label="Message details" [id]="panelId" [style.max-height.px]="maxHeight()">
                @if (fullStamp() || model() || mode()) {
                  <dl class="more__details">
                    @if (fullStamp(); as value) {
                      <dt>Sent</dt>
                      <dd class="bubble__sent">{{ value }}</dd>
                    }
                    @if (model(); as value) {
                      <dt>Model</dt>
                      <dd class="bubble__model">{{ value }}</dd>
                    }
                    @if (mode(); as value) {
                      <dt>Mode</dt>
                      <dd class="bubble__mode">{{ value }}</dd>
                    }
                  </dl>
                }
                @if (threadActions()) {
                  <button type="button" class="more__item bubble__fork" (click)="onFork()">
                    <ui-fork-icon [size]="14" />
                    <span>Fork thread from here</span>
                  </button>
                  @if (canRerun()) {
                    <button type="button" class="more__item bubble__rerun" (click)="onRerun()">
                      <ui-refresh-icon [size]="14" />
                      <span>Re-run</span>
                    </button>
                  }
                }
              </div>
            </div>
          }
        </span>
      }
    </div>
  `,
  styles: [
    `
      :host {
        display: block;
      }

      .bubble__meta {
        align-items: center;
        display: flex;
        gap: 0.25rem;
        flex-wrap: wrap;
        min-height: calc(var(--message-actions-row, 2rem) - var(--message-actions-gap, 0.25rem));
        width: 100%;
      }

      /* Touch buttons are 36px wide already, so no gap between them; a very narrow phone wraps the row
       instead of letting it run past the bubble. */
      @media (pointer: coarse) {
        .bubble__meta {
          gap: 0;
        }
      }

      /* Your own message's row sits against the right edge, under its bubble. */
      .bubble__meta:not(.bubble__meta--assistant) {
        justify-content: flex-end;
      }

      /* Date of the message: first in the row, secondary text, never a Tab stop. */
      .bubble__stamp {
        color: var(--color-text-secondary);
        font-size: 0.6875rem;
        font-variant-numeric: tabular-nums;
        margin-right: 0.25rem;
        white-space: pre;
      }

      /* On a reply the date and the icons share one spot: the date sits over the start of the row. */
      .bubble__meta--assistant {
        position: relative;
      }

      .bubble__meta--assistant .bubble__stamp {
        left: 0;
        position: absolute;
        top: 50%;
        transform: translateY(-50%);
        visibility: var(--stamp-visibility, visible);
      }

      .bubble__meta--assistant > .action,
      .bubble__meta--assistant > .more {
        opacity: var(--icons-opacity, 1);
        pointer-events: var(--icons-events, auto);
        transition: opacity 150ms ease;
      }

      /* An open menu keeps its button and panel up, wherever the pointer has gone. */
      .bubble__meta--assistant > .more:has(.more__anchor) {
        opacity: 1;
        pointer-events: auto;
      }

      .action--on ui-volume-icon {
        color: var(--color-accent);
      }

      /* The icon, not the button, carries the colour, so hover and focus styles don't override it. */
      .bubble__bookmark--active ui-bookmark-icon {
        color: var(--bookmark-gold);
      }

      .more {
        display: inline-flex;
        position: relative;
      }

      /* Padding rather than a margin, so the pointer can travel from the button to the panel. */
      .more__anchor {
        bottom: 100%;
        left: 0;
        padding-bottom: 2px;
        position: absolute;
        z-index: 20;
      }

      /* Used only when opening rightward would run off the screen. */
      .more__anchor--end {
        left: auto;
        right: 0;
      }

      /* Used only when opening upward would run off the top of the list. */
      .more__anchor--below {
        bottom: auto;
        padding-bottom: 0;
        padding-top: 2px;
        top: 100%;
      }

      .more__panel {
        background: var(--color-surface-elevated);
        border: 1px solid var(--color-border-base);
        border-radius: 0.6rem;
        box-shadow:
          0 1px 3px color-mix(in srgb, black 35%, transparent),
          0 8px 24px color-mix(in srgb, black 40%, transparent);
        color: var(--color-text-secondary);
        display: grid;
        font-size: 0.75rem;
        gap: 0.3rem;
        max-width: min(24rem, calc(100vw - 1rem));
        overflow-y: auto;
        width: max-content;
        padding: 0.5rem 0.65rem;
      }

      .more__details {
        column-gap: 0.75rem;
        display: grid;
        grid-template-columns: auto minmax(0, 1fr);
        margin: 0;
        row-gap: 0.25rem;
      }
      .more__details dt {
        color: var(--color-text-muted);
        font-size: 0.6875rem;
      }
      .more__details dd {
        font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
        font-size: 0.6875rem;
        margin: 0;
        overflow-wrap: anywhere;
      }

      .more__item {
        align-items: center;
        background: transparent;
        border: 0;
        border-top: 1px solid var(--color-border-base);
        color: var(--color-text-primary);
        cursor: pointer;
        display: flex;
        gap: 0.4rem;
        padding-top: 0.4rem;
        text-align: left;
      }
      .more__item:hover,
      .more__item:focus-visible {
        color: var(--color-accent);
      }
      .more__item:focus-visible {
        outline: 2px solid var(--color-focus-ring);
        outline-offset: 2px;
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class MessageActionsComponent {
  private readonly view = inject(DOCUMENT).defaultView;
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef).nativeElement;
  private readonly player = inject(SpeechPlayerService);

  readonly message = input.required<ChatMessage>();
  /** The text as shown, which is what gets read aloud. */
  readonly spokenText = input('');
  /** The model and the mode (personality mood) an assistant reply was generated with. */
  readonly model = input<string | null>(null);
  readonly mode = input<string | null>(null);
  readonly showContextAction = input(false);
  /** Fork and re-run. Off unless the host can carry them out. */
  readonly threadActions = input(false);
  /** True on the one reply that can be run again: the latest turn's, once it has finished. */
  readonly canRerun = input(false);

  readonly copy = output<ChatMessage>();
  readonly toggleBookmark = output<ChatMessage>();
  readonly showContext = output<ChatMessage>();
  readonly fork = output<ChatMessage>();
  readonly rerun = output<ChatMessage>();

  readonly panelId = `message-details-${++nextPanelId}`;

  // The menu opens while a mouse is over it, or once it is clicked or activated from the keyboard.
  // Escape closes it for as long as the pointer stays, or until it is opened again.
  readonly hovering = signal(false);
  private readonly pinned = signal(false);
  private readonly dismissed = signal(false);
  readonly menuOpen = computed(() => !this.dismissed() && (this.hovering() || this.pinned()));
  /** The menu opens rightward from the button, and flips to open leftward where that would leave the screen. */
  readonly alignEnd = signal(false);
  /** It opens upward, and flips to open downward where that would leave the top of the list. */
  readonly openBelow = signal(false);
  /** Nudge, in px, that keeps the panel inside the screen after it has opened to the better side. */
  readonly shiftX = signal(0);
  /** Set only when the panel is taller than the room on the side it opens to; it then scrolls. */
  readonly maxHeight = signal<number | null>(null);
  private readonly panel = viewChild<ElementRef<HTMLElement>>('panel');

  /** The one button that is a Tab stop; arrow keys move between the rest (a roving tabindex). */
  private readonly activeKey = signal('bubble__copy');

  private readonly browserSpeaking = signal(false);
  private speechRun = 0;
  private appliedShift = 0;
  readonly isAssistant = computed(() => this.message().origin === 'Assistant');
  /** A voiced personality reads from the server; otherwise the browser's own voice reads it. */
  private readonly serverVoice = computed(() => this.player.chatHasVoice(this.message().chat_id));
  /** Reading aloud is for replies; the person's own messages have no Voice button. */
  readonly canSpeak = computed(() => this.isAssistant() && (this.serverVoice() || !!this.view?.speechSynthesis));
  readonly speaking = computed(() =>
    this.serverVoice()
      ? this.player.loading() === this.message().id || this.player.playing() === this.message().id
      : this.browserSpeaking(),
  );
  readonly stamp = computed(() => formatStamp(this.message().sent_at));
  /** In the menu of a reply; on your own message, its date's tooltip. */
  readonly fullStamp = computed(() => formatFullStamp(this.message().sent_at));
  /** None on a reply: its date gives way to the icons on hover, so a tooltip there could never open. */
  readonly stampTooltip = computed(() => (this.isAssistant() ? '' : this.fullStamp()));

  constructor() {
    // Keep the whole panel on screen. It opens upward and rightward from the button; where that would
    // leave the list or the screen it opens to the side with more room, is nudged back inside the
    // edges, and scrolls if neither side is tall enough.
    afterRenderEffect(() => {
      const panel = this.panel()?.nativeElement;
      if (!panel) {
        this.alignEnd.set(false);
        this.openBelow.set(false);
        this.shiftX.set(0);
        this.maxHeight.set(null);
        return;
      }
      const vw = this.view?.innerWidth ?? Infinity;
      const vh = this.view?.innerHeight ?? Infinity;
      const margin = 8;
      const box = panel.getBoundingClientRect();

      if (!this.alignEnd() && box.right > vw - margin) {
        this.alignEnd.set(true);
        return;
      }
      const shifted = box.left - this.appliedShift;
      const right = box.right - this.appliedShift;
      const dx = shifted < margin ? margin - shifted : right > vw - margin ? vw - margin - right : 0;
      if (dx !== this.appliedShift) {
        this.appliedShift = dx;
        this.shiftX.set(dx);
      }

      const button = this.host.querySelector<HTMLElement>('.bubble__more')?.getBoundingClientRect();
      if (!button) return;
      const height = panel.scrollHeight + 2;
      const above = button.top - Math.max(this.scrollTop(), 0) - margin;
      const below = vh - button.bottom - margin;
      const opensBelow = this.openBelow() || (height > above && below > above);
      if (opensBelow !== this.openBelow()) this.openBelow.set(opensBelow);
      const room = Math.floor((opensBelow ? below : above) - 2);
      const cap = height > room ? Math.max(room, 96) : null;
      if (cap !== this.maxHeight()) this.maxHeight.set(cap);
    });

    // While the menu is open, a press anywhere else closes it. A touch screen has no hover to end,
    // and Safari on iOS does not focus a tapped button, so focus-out alone would leave it open.
    effect(onCleanup => {
      if (!this.menuOpen()) return;
      const onPress = (event: Event) => {
        if (this.host.contains(event.target as Node)) return;
        this.hovering.set(false);
        this.pinned.set(false);
        this.dismissed.set(false);
      };
      const doc = this.host.ownerDocument;
      doc.addEventListener('pointerdown', onPress);
      onCleanup(() => doc.removeEventListener('pointerdown', onPress));
    });

    inject(DestroyRef).onDestroy(() => {
      if (this.browserSpeaking()) this.view?.speechSynthesis.cancel();
    });
  }

  /** Top edge of whatever scrolls this row, or of the window. */
  private scrollTop(): number {
    for (let el = this.host.parentElement; el; el = el.parentElement) {
      const overflow = this.view?.getComputedStyle(el).overflowY;
      if (overflow === 'auto' || overflow === 'scroll') return el.getBoundingClientRect().top;
    }
    return 0;
  }

  tab(key: string): number {
    return this.activeKey() === key ? 0 : -1;
  }

  onToolbarFocus(event: FocusEvent): void {
    const key = this.keyOf(event.target as HTMLElement);
    if (key) this.activeKey.set(key);
  }

  onToolbarKeydown(event: KeyboardEvent): void {
    const buttons = Array.from(this.host.querySelectorAll<HTMLElement>('ui-icon-button.action button'));
    const at = buttons.indexOf(event.target as HTMLElement);
    if (at < 0) return;
    const last = buttons.length - 1;
    const to = { ArrowRight: at === last ? 0 : at + 1, ArrowLeft: at === 0 ? last : at - 1, Home: 0, End: last }[event.key];
    if (to === undefined) return;
    event.preventDefault();
    buttons[to].focus();
  }

  private keyOf(el: HTMLElement): string | undefined {
    const action = el.closest('ui-icon-button.action');
    return action ? Array.from(action.classList).find(name => /^bubble__[a-z]+$/.test(name)) : undefined;
  }

  onPointerEnter(event: PointerEvent): void {
    if (event.pointerType !== 'mouse') return;
    this.hovering.set(true);
    this.dismissed.set(false);
  }

  /** A click pins the menu open, even if hovering already opened it; the next click closes it. */
  toggleMenu(): void {
    if (this.pinned()) {
      this.pinned.set(false);
      this.dismissed.set(true);
    } else {
      this.pinned.set(true);
      this.dismissed.set(false);
    }
  }

  /** Escape: closes the menu, and hands focus back to its button if it was inside the menu. */
  dismiss(): void {
    if (!this.menuOpen()) return;
    const inPanel = !!this.panel()?.nativeElement.contains(this.host.ownerDocument.activeElement);
    this.pinned.set(false);
    this.dismissed.set(true);
    if (inPanel) this.host.querySelector<HTMLElement>('.bubble__more button')?.focus();
  }

  onFocusOut(event: FocusEvent): void {
    const area = event.currentTarget as HTMLElement;
    if (area.contains(event.relatedTarget as Node | null)) return;
    this.pinned.set(false);
    this.dismissed.set(false);
  }

  onFork(): void {
    this.pinned.set(false);
    this.hovering.set(false);
    this.fork.emit(this.message());
  }

  onRerun(): void {
    this.pinned.set(false);
    this.hovering.set(false);
    this.rerun.emit(this.message());
  }

  toggleSpeech(): void {
    if (this.serverVoice()) {
      if (this.speaking()) this.player.stop();
      else void this.player.play(this.message().id);
      return;
    }
    const synth = this.view?.speechSynthesis;
    if (!synth) return;
    const wasSpeaking = this.browserSpeaking();
    const run = ++this.speechRun;
    // Also stops whichever other message is being read.
    synth.cancel();
    this.browserSpeaking.set(false);
    if (wasSpeaking) return;

    const chunks = speechChunks(toSpokenText(this.spokenText() || this.message().message));
    if (!chunks.length) return;
    const lang = this.view!.document.documentElement.lang || this.view!.navigator.language;
    let next = 0;
    const speakNext = (): void => {
      if (run !== this.speechRun) return;
      if (next >= chunks.length) {
        this.browserSpeaking.set(false);
        return;
      }
      const utterance = new this.view!.SpeechSynthesisUtterance(chunks[next++]);
      utterance.lang = lang;
      utterance.onend = speakNext;
      utterance.onerror = () => {
        if (run === this.speechRun) this.browserSpeaking.set(false);
      };
      synth.speak(utterance);
    };
    this.browserSpeaking.set(true);
    speakNext();
  }
}
