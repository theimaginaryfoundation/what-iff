import { DOCUMENT } from '@angular/common';
import { ChangeDetectionStrategy, Component, DestroyRef, ElementRef, afterRenderEffect, computed, inject, input, output, signal, viewChild } from '@angular/core';

import { ChatMessage } from '../../../../core/models/message.model';
import {
  BookmarkIconComponent,
  CopyIconComponent,
  ForkIconComponent,
  LayersIconComponent,
  MoreHorizontalIconComponent,
  RefreshIconComponent,
  VolumeIconComponent,
} from '../../../../shared/ui/icons/icons';
import { TooltipDirective } from '../../../../shared/ui/tooltip/tooltip.directive';

/**
 * The icon row under a message: copy, read aloud, bookmark, context, fork and a "…" menu with the
 * message's date, model and re-run. Read-aloud uses the browser's speech synthesis and is handled
 * here; every other action is emitted to the parent.
 */
@Component({
  selector: 'app-message-actions',
  standalone: true,
  imports: [
    BookmarkIconComponent,
    CopyIconComponent,
    ForkIconComponent,
    LayersIconComponent,
    MoreHorizontalIconComponent,
    RefreshIconComponent,
    TooltipDirective,
    VolumeIconComponent,
  ],
  template: `
    <div class="bubble__meta" [class.bubble__meta--assistant]="message().origin === 'Assistant'">
      <button type="button" class="action bubble__copy" aria-label="Copy" uiTooltip="Copy" (click)="copy.emit(message())">
        <ui-copy-icon />
      </button>
      @if (canSpeak) {
        <button
          type="button"
          class="action bubble__voice"
          [class.action--on]="speaking()"
          [attr.aria-pressed]="speaking()"
          aria-label="Read aloud"
          [uiTooltip]="speaking() ? 'Stop reading' : 'Read aloud'"
          (click)="toggleSpeech()"
        >
          <ui-volume-icon />
        </button>
      }
      <button
        type="button"
        class="action bubble__bookmark"
        [class.bubble__bookmark--active]="message().bookmarked"
        [attr.aria-pressed]="!!message().bookmarked"
        [attr.aria-label]="message().bookmarked ? 'Remove bookmark' : 'Bookmark this message'"
        [uiTooltip]="message().bookmarked ? 'Remove bookmark' : 'Bookmark to jump back to this message later'"
        (click)="toggleBookmark.emit(message())"
      >
        <ui-bookmark-icon [filled]="!!message().bookmarked" />
      </button>
      @if (showContextAction()) {
        <button
          type="button"
          class="action bubble__context"
          aria-label="Context"
          uiTooltip="See what was sent to the model for this reply"
          (click)="showContext.emit(message())"
        >
          <ui-layers-icon />
        </button>
      }
      @if (threadActions()) {
        <button type="button" class="action bubble__fork" aria-label="Fork" uiTooltip="Fork a new thread from here" (click)="fork.emit(message())">
          <ui-fork-icon />
        </button>
      }
      <span
        class="more"
        (mouseenter)="menuOpen.set(true)"
        (mouseleave)="menuOpen.set(false)"
        (focusin)="menuOpen.set(true)"
        (focusout)="onFocusOut($event)"
        (keydown.escape)="menuOpen.set(false)"
      >
        <button
          type="button"
          class="action bubble__more"
          aria-label="More options"
          [attr.aria-expanded]="menuOpen()"
          (click)="menuOpen.set(true)"
        >
          <ui-more-horizontal-icon />
        </button>
        @if (menuOpen()) {
          <div class="more__anchor" [class.more__anchor--end]="alignEnd()">
            <div #panel class="more__panel" role="group" aria-label="Message details">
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
      color: var(--color-text-muted);
      display: flex;
      gap: 0.25rem;
      width: 100%;
    }

    .action {
      align-items: center;
      background: transparent;
      border: 0;
      border-radius: 0.4rem;
      color: inherit;
      cursor: pointer;
      display: inline-flex;
      height: 1.75rem;
      justify-content: center;
      transition: background 150ms ease, color 150ms ease;
      width: 1.75rem;
    }

    .action:hover,
    .action:focus-visible {
      background: color-mix(in srgb, var(--color-accent) 14%, transparent);
      color: var(--color-text-primary);
    }

    .action--on { color: var(--color-accent); }

    .bubble__bookmark--active,
    .bubble__bookmark--active:hover,
    .bubble__bookmark--active:focus-visible { color: var(--bookmark-gold, #e0a53a); }

    @media (pointer: coarse) {
      .action { height: 2.25rem; width: 2.25rem; }
    }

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

    .more__panel {
      background: var(--color-surface-raised, var(--color-surface-base));
      border: 1px solid var(--color-border-base);
      border-radius: 0.6rem;
      box-shadow: 0 12px 32px rgba(0, 0, 0, 0.28);
      display: grid;
      font-size: 0.75rem;
      gap: 0.3rem;
      max-width: min(24rem, calc(100vw - 5rem));
      width: max-content;
      padding: 0.5rem 0.65rem;
    }

    .bubble__hint { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 0.65rem; overflow-wrap: anywhere; }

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
  `],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class MessageActionsComponent {
  private readonly view = inject(DOCUMENT).defaultView;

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

  readonly menuOpen = signal(false);
  /** The menu opens rightward from the button, and flips to open leftward where that would leave the screen. */
  readonly alignEnd = signal(false);
  private readonly panel = viewChild<ElementRef<HTMLElement>>('panel');
  readonly speaking = signal(false);
  readonly canSpeak = !!this.view?.speechSynthesis;
  readonly sentAt = computed(() =>
    new Date(this.message().sent_at).toLocaleString([], { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' }),
  );

  constructor() {
    afterRenderEffect(() => {
      const panel = this.panel()?.nativeElement;
      if (!panel) {
        this.alignEnd.set(false);
        return;
      }
      if (!this.alignEnd() && panel.getBoundingClientRect().right > (this.view?.innerWidth ?? Infinity) - 8) {
        this.alignEnd.set(true);
      }
    });
    inject(DestroyRef).onDestroy(() => {
      if (this.speaking()) this.view?.speechSynthesis.cancel();
    });
  }

  toggleSpeech(): void {
    const synth = this.view?.speechSynthesis;
    if (!synth) return;
    const wasSpeaking = this.speaking();
    // Also stops whichever other message is being read.
    synth.cancel();
    this.speaking.set(false);
    if (wasSpeaking) return;

    const text = (this.spokenText() || this.message().message).replace(/[`*_#>]/g, '');
    const utterance = new this.view!.SpeechSynthesisUtterance(text);
    utterance.onend = utterance.onerror = () => this.speaking.set(false);
    this.speaking.set(true);
    synth.speak(utterance);
  }

  onRerun(): void {
    this.menuOpen.set(false);
    this.rerun.emit(this.message());
  }

  onFocusOut(event: FocusEvent): void {
    const host = event.currentTarget as HTMLElement;
    if (!host.contains(event.relatedTarget as Node | null)) this.menuOpen.set(false);
  }
}
