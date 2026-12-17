import { DOCUMENT } from '@angular/common';
import { ChangeDetectionStrategy, Component, DestroyRef, ElementRef, afterRenderEffect, computed, effect, inject, input, output, signal, viewChild } from '@angular/core';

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

/**
 * The icon row under a message: copy, read aloud, bookmark, context, fork and a "…" menu with the
 * message's date, model and re-run. Read-aloud is handled here (the personality's voice when it has
 * one, else the browser's speech synthesis); every other action is emitted to the parent.
 */
let nextPanelId = 0;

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
      [class.bubble__meta--assistant]="message().origin === 'Assistant'"
      (keydown)="onToolbarKeydown($event)"
      (focusin)="onToolbarFocus($event)"
    >
      <ui-icon-button class="action bubble__copy" size="xs" ariaLabel="Copy" uiTooltip="Copy" [tabIndex]="tab('bubble__copy')" (activate)="copy.emit(message())">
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
      @if (threadActions()) {
        <ui-icon-button class="action bubble__fork" size="xs" ariaLabel="Fork" uiTooltip="Fork a new thread from here" [tabIndex]="tab('bubble__fork')" (activate)="fork.emit(message())">
          <ui-fork-icon />
        </ui-icon-button>
      }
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
          <div class="more__anchor" [class.more__anchor--end]="alignEnd()" [class.more__anchor--below]="openBelow()">
            <div #panel class="more__panel" role="group" aria-label="Message details" [id]="panelId">
              <time class="bubble__timestamp" [attr.datetime]="message().sent_at">{{ sentAt() }}</time>
              @if (modelHint(); as hint) {
                <span class="bubble__hint" uiTooltip="Model and mode used for this reply">{{ hint }}</span>
              }
              @if (threadActions() && message().origin === 'Assistant') {
                <button type="button" class="more__item bubble__rerun" (click)="onRerun()">
                  <ui-refresh-icon [size]="14" />
                  <span>Re-run</span>
                </button>
              }
            </div>
          </div>
        }
      </span>
    </div>
  `,
  styles: [`
    :host { display: block; }

    .bubble__meta {
      align-items: center;
      display: flex;
      gap: 0.25rem;
      width: 100%;
    }

    .action--on ui-volume-icon { color: var(--color-accent); }

    /* The icon, not the button, carries the colour, so hover and focus styles don't override it. */
    .bubble__bookmark--active ui-bookmark-icon { color: var(--bookmark-gold); }

    .more { display: inline-flex; position: relative; }

    /* Padding rather than a margin, so the pointer can travel from the button to the panel. */
    .more__anchor {
      bottom: 100%;
      left: 0;
      padding-bottom: 0.25rem;
      position: absolute;
      z-index: 20;
    }

    /* Used only when opening rightward would run off the screen. */
    .more__anchor--end { left: auto; right: 0; }

    /* Used only when opening upward would run off the top of the list. */
    .more__anchor--below { bottom: auto; padding-bottom: 0; padding-top: 0.25rem; top: 100%; }

    .more__panel {
      background: var(--color-surface-elevated);
      border: 1px solid var(--color-border-base);
      border-radius: 0.6rem;
      box-shadow: 0 12px 32px color-mix(in srgb, black 28%, transparent);
      color: var(--color-text-secondary);
      display: grid;
      font-size: 0.75rem;
      gap: 0.3rem;
      max-width: min(24rem, calc(100vw - 5rem));
      width: max-content;
      padding: 0.5rem 0.65rem;
    }

    .bubble__hint { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 0.6875rem; overflow-wrap: anywhere; }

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
    .more__item:focus-visible { color: var(--color-accent); }
    .more__item:focus-visible { outline: 2px solid var(--color-focus-ring); outline-offset: 2px; }
  `],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class MessageActionsComponent {
  private readonly view = inject(DOCUMENT).defaultView;
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef).nativeElement;
  private readonly player = inject(SpeechPlayerService);

  readonly message = input.required<ChatMessage>();
  /** The text as shown, which is what gets read aloud. */
  readonly spokenText = input('');
  /** `[model:mode]` of an assistant reply. */
  readonly modelHint = input<string | null>(null);
  readonly showContextAction = input(false);
  /** Fork and re-run. Off unless the host can carry them out. */
  readonly threadActions = input(false);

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
  private readonly panel = viewChild<ElementRef<HTMLElement>>('panel');

  /** The one button that is a Tab stop; arrow keys move between the rest (a roving tabindex). */
  private readonly activeKey = signal('bubble__copy');

  private readonly browserSpeaking = signal(false);
  private speechRun = 0;
  /** A voiced personality reads from the server; otherwise the browser's own voice reads it. */
  private readonly serverVoice = computed(() => this.player.chatHasVoice(this.message().chat_id));
  readonly canSpeak = computed(() => this.serverVoice() || !!this.view?.speechSynthesis);
  readonly speaking = computed(() =>
    this.serverVoice()
      ? this.player.loading() === this.message().id || this.player.playing() === this.message().id
      : this.browserSpeaking(),
  );
  readonly sentAt = computed(() =>
    new Date(this.message().sent_at).toLocaleString([], { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' }),
  );

  constructor() {
    afterRenderEffect(() => {
      const panel = this.panel()?.nativeElement;
      if (!panel) {
        this.alignEnd.set(false);
        this.openBelow.set(false);
        return;
      }
      const box = panel.getBoundingClientRect();
      if (!this.alignEnd() && box.right > (this.view?.innerWidth ?? Infinity) - 8) this.alignEnd.set(true);
      if (!this.openBelow() && box.top < this.scrollTop() + 4) this.openBelow.set(true);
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
