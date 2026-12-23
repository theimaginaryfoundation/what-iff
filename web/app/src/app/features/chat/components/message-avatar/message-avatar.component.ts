import { AsyncPipe, DOCUMENT, NgTemplateOutlet } from '@angular/common';
import { ChangeDetectionStrategy, Component, ElementRef, computed, effect, inject, input, signal, viewChild } from '@angular/core';

import { AuthImagePipe } from '../../../../core/pipes/auth-image.pipe';
import { TooltipDirective } from '../../../../shared/ui/tooltip/tooltip.directive';

/** Where the popout sits: fixed to the viewport beside the avatar, growing toward the side with more room. */
interface PopoutPosition {
  left: number;
  top: number | null;
  bottom: number | null;
  maxHeight: number;
}

/** Space kept between the popout and the viewport edge, in px. */
const POPOUT_GUTTER = 12;

let nextPopoutId = 0;

/**
 * The portrait beside an assistant reply, with the reply's expression name above it. Pointing at the
 * portrait shows a larger copy with the expression's label and why it was picked. When there is an
 * expression the portrait is a button, so a tap or the keyboard opens the same popout and keeps it
 * open; Escape, a press elsewhere or scrolling closes it. Sizes come from the group's --avatar-w and
 * --avatar-h.
 */
@Component({
  selector: 'app-message-avatar',
  standalone: true,
  imports: [AsyncPipe, AuthImagePipe, NgTemplateOutlet, TooltipDirective],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <!-- Resolved once for both copies, so opening the popout does not fetch the image again. -->
    @let portrait = thumbnailSrc() ?? (imageUrl() | authImage | async);
    @if (expressionKey(); as key) {
      <div class="message-avatar__key" [uiTooltip]="keyTooltip()">
        {{ key }}
      </div>
    }
    <div class="message-avatar" (pointerenter)="onPointerEnter($event)" (pointerleave)="hovered.set(false)">
      <ng-template #face>
        @if (portrait) {
          <img [src]="portrait" alt="" />
        } @else {
          {{ name().charAt(0) }}
        }
      </ng-template>
      @if (pickedKey(); as key) {
        <button
          #trigger
          type="button"
          class="message-avatar__main"
          [attr.aria-label]="'Why the ' + key + ' expression'"
          [attr.aria-expanded]="open()"
          [attr.aria-controls]="open() ? popoutId : null"
          (click)="toggle()"
        >
          <ng-container [ngTemplateOutlet]="face" />
        </button>
      } @else {
        <span class="message-avatar__main" aria-hidden="true"><ng-container [ngTemplateOutlet]="face" /></span>
      }
      @if (open()) {
        <div
          class="message-avatar__popout"
          [class.message-avatar__popout--no-portrait]="!portrait"
          role="group"
          [id]="popoutId"
          [attr.aria-label]="pickedKey() ? 'Expression details' : null"
          [attr.aria-hidden]="pickedKey() ? null : 'true'"
          [style.--popout-left.px]="position()?.left"
          [style.top.px]="position()?.top"
          [style.bottom.px]="position()?.bottom"
          [style.--popout-max-height.px]="position()?.maxHeight"
        >
          <div class="message-avatar__card">
            <span class="message-avatar__popout-image" aria-hidden="true">
              @if (portrait) {
                <img [src]="portrait" alt="" />
              } @else {
                {{ initials() }}
              }
            </span>
            <div class="message-avatar__popout-head">
              <p class="message-avatar__popout-name">{{ name() }}</p>
              @if (pickedKey(); as key) {
                <p class="message-avatar__popout-key">{{ key }}</p>
                @if (labelText(); as label) {
                  <p class="message-avatar__popout-label">{{ label }}</p>
                }
              }
            </div>
            @if (pickedKey()) {
              <div class="message-avatar__popout-why">
                @if (reasonText(); as reason) {
                  <p><strong>Why this one:</strong> {{ reason }}</p>
                } @else {
                  <p>No reason was recorded for this one.</p>
                }
                <p class="message-avatar__popout-note">Picked by a separate step after the reply was written.</p>
              </div>
            }
          </div>
        </div>
      }
    </div>
  `,
  styles: [
    `
      :host {
        align-items: center;
        display: flex;
        flex-direction: column;
        gap: 0.25rem;
        max-width: 100%;
        min-width: 0;
      }

      .message-avatar__key {
        color: var(--color-text-muted);
        font-family: ui-monospace, monospace;
        font-size: 0.5625rem;
        font-weight: 600;
        line-height: 1.2;
        max-width: var(--avatar-w, 6.875rem);
        overflow: hidden;
        text-align: center;
        text-overflow: ellipsis;
        white-space: nowrap;
        width: 100%;
      }

      .message-avatar {
        display: inline-flex;
        flex: 0 0 auto;
      }

      .message-avatar__main,
      .message-avatar__popout-image {
        align-items: center;
        background: var(--assistant-accent-surface);
        color: var(--assistant-accent, var(--color-accent));
        display: inline-flex;
        font-weight: 800;
        justify-content: center;
        overflow: hidden;
      }

      .message-avatar__main {
        border-radius: 0.75rem;
        font-size: 1.875rem;
        height: var(--avatar-h, 9.125rem);
        width: var(--avatar-w, 6.875rem);
      }

      button.message-avatar__main {
        cursor: pointer;
      }

      button.message-avatar__main:focus-visible {
        outline: 2px solid var(--assistant-accent, var(--color-accent));
        outline-offset: 2px;
      }

      img {
        height: 100%;
        object-fit: cover;
        object-position: center top;
        width: 100%;
      }

      /* The padding is the gap to the avatar: part of the popout, so the pointer can cross it. */
      .message-avatar__popout {
        animation: message-avatar-popout 140ms ease;
        left: var(--popout-left);
        max-width: calc(100vw - var(--popout-left) - 0.75rem);
        padding-left: 0.5rem;
        position: fixed;
        width: 28rem;
        z-index: 60;
      }

      .message-avatar__card {
        background: var(--color-surface-card);
        border: 1px solid color-mix(in srgb, var(--assistant-accent, var(--color-accent)) 55%, var(--color-border-base));
        border-radius: 0.75rem;
        box-shadow: 0 12px 40px rgb(0 0 0 / 0.35);
        color: var(--color-text-primary);
        column-gap: 0.875rem;
        display: grid;
        font-size: var(--text-compact);
        grid-template-areas: 'image head' 'image why';
        grid-template-columns: 9.375rem minmax(0, 1fr);
        grid-template-rows: auto 1fr;
        line-height: 1.45;
        max-height: var(--popout-max-height);
        overflow-wrap: anywhere;
        overflow-y: auto;
        padding: 0.75rem;
        row-gap: 0.625rem;
        text-align: left;
      }

      /* Nothing to say about the expression: just the larger portrait and the name. */
      .message-avatar__popout[aria-hidden] {
        pointer-events: none;
        width: auto;
      }

      .message-avatar__popout[aria-hidden] .message-avatar__card {
        grid-template-areas: 'image' 'head';
        grid-template-columns: 9.375rem;
        text-align: center;
      }

      .message-avatar__popout-image {
        align-self: start;
        border-radius: 0.5rem;
        font-size: 3.25rem;
        grid-area: image;
        height: 12.5rem;
        letter-spacing: -0.05em;
      }

      /* An initial does not get better by being bigger, so without a portrait the words get the room. */
      .message-avatar__popout--no-portrait:not([aria-hidden]) .message-avatar__card {
        grid-template-columns: 4.5rem minmax(0, 1fr);
      }

      .message-avatar__popout--no-portrait:not([aria-hidden]) .message-avatar__popout-image {
        font-size: 1.75rem;
        height: 6rem;
      }

      .message-avatar__popout-head {
        grid-area: head;
        min-width: 0;
      }

      .message-avatar__popout-name {
        font-size: var(--text-sm);
        font-weight: 700;
      }

      .message-avatar__popout-key {
        color: var(--color-text-secondary);
        font-family: ui-monospace, monospace;
        font-size: var(--text-xs);
        font-weight: 600;
      }

      .message-avatar__popout-label,
      .message-avatar__popout-note {
        color: var(--color-text-secondary);
        font-size: var(--text-xs);
      }

      .message-avatar__popout-why {
        display: grid;
        gap: 0.5rem;
        align-content: start;
        grid-area: why;
        min-width: 0;
      }

      @keyframes message-avatar-popout {
        from {
          opacity: 0;
        }
      }

      @media (prefers-reduced-motion: reduce) {
        .message-avatar__popout {
          animation: none;
        }
      }

      @media (max-width: 640px) {
        .message-avatar__main {
          border-radius: 0.5rem;
          font-size: clamp(0.875rem, 3.5vw, 1.25rem);
        }

        .message-avatar__key {
          font-size: 0.5rem;
        }

        /* Too narrow for two columns of any use: a small portrait beside the names, the reason below. */
        .message-avatar__popout:not([aria-hidden]) .message-avatar__card {
          grid-template-areas: 'image head' 'why why';
          grid-template-columns: 4.5rem minmax(0, 1fr);
          grid-template-rows: auto auto;
        }

        .message-avatar__popout:not([aria-hidden]) .message-avatar__popout-image {
          font-size: 1.75rem;
          height: 6rem;
        }
      }

      @media (max-width: 420px) {
        .message-avatar__main {
          font-size: 0.75rem;
        }
      }
    `,
  ],
})
export class MessageAvatarComponent {
  /** The personality's name. */
  readonly name = input.required<string>();
  readonly expressionImageUrl = input<string | null>(null);
  /** Base64 JPEG mood portrait, used when the reply has no expression image. */
  readonly thumbnail = input<string | null>(null);
  readonly avatarUrl = input<string | null>(null);
  readonly expressionKey = input<string | null>(null);
  readonly expressionLabel = input<string | null>(null);
  readonly expressionReason = input<string | null>(null);
  /** True while the reply is being written: its expression is a placeholder nothing picked, so there is no reason to show. */
  readonly pending = input(false);

  readonly popoutId = `message-avatar-popout-${++nextPopoutId}`;

  readonly pickedKey = computed(() => (this.pending() ? null : this.expressionKey()));
  readonly keyTooltip = computed(() =>
    this.pending()
      ? 'Shown while the reply is being written'
      : `Expression for this reply: ${this.expressionKey()}. A separate step picked it after the reply was written, not the personality.`,
  );
  readonly thumbnailSrc = computed(() => {
    const thumbnail = this.thumbnail();
    return !this.expressionImageUrl() && thumbnail ? `data:image/jpeg;base64,${thumbnail}` : null;
  });
  readonly imageUrl = computed(() => this.expressionImageUrl() ?? (this.thumbnail() ? null : this.avatarUrl()));
  readonly initials = computed(() =>
    this.name()
      .split(/\s+/)
      .map(part => part.charAt(0))
      .join('')
      .toUpperCase()
      .slice(0, 2),
  );
  /** The label, unless it only repeats the expression's name. */
  readonly labelText = computed(() => {
    const label = this.expressionLabel()?.trim();
    return label && label.toLowerCase() !== this.expressionKey()?.toLowerCase() ? label : null;
  });
  readonly reasonText = computed(() => this.expressionReason()?.trim() || null);

  readonly hovered = signal(false);
  /** Opened by a click, a tap or the keyboard: stays open when the pointer leaves. */
  readonly pinned = signal(false);
  readonly open = computed(() => this.hovered() || this.pinned());
  readonly position = signal<PopoutPosition | null>(null);

  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef).nativeElement;
  private readonly document = inject(DOCUMENT);
  private readonly trigger = viewChild<ElementRef<HTMLButtonElement>>('trigger');

  constructor() {
    effect(onCleanup => {
      if (!this.open()) return;
      const doc = this.document;
      const view = doc.defaultView;
      const onOutside = (event: Event) => {
        if (!this.host.contains(event.target as Node)) this.close();
      };
      const onKey = (event: KeyboardEvent) => {
        if (event.key !== 'Escape') return;
        // The popout is about to go; keep the keyboard where it was.
        if (this.host.contains(doc.activeElement)) this.trigger()?.nativeElement.focus();
        this.close();
      };
      const onResize = () => this.close();
      doc.addEventListener('pointerdown', onOutside);
      doc.addEventListener('focusin', onOutside);
      doc.addEventListener('keydown', onKey);
      // The popout is fixed, so a scroll of the thread would leave it behind.
      doc.addEventListener('scroll', onOutside, { capture: true, passive: true });
      view?.addEventListener('resize', onResize);
      onCleanup(() => {
        doc.removeEventListener('pointerdown', onOutside);
        doc.removeEventListener('focusin', onOutside);
        doc.removeEventListener('keydown', onKey);
        doc.removeEventListener('scroll', onOutside, { capture: true });
        view?.removeEventListener('resize', onResize);
      });
    });
  }

  /** Hover is for a mouse only: a tap also enters, and would leave the popout stuck open after a second tap. */
  onPointerEnter(event: PointerEvent): void {
    if (event.pointerType !== 'mouse') return;
    this.place();
    this.hovered.set(true);
  }

  toggle(): void {
    if (this.pinned()) {
      this.close();
      return;
    }
    this.place();
    this.pinned.set(true);
  }

  close(): void {
    this.hovered.set(false);
    this.pinned.set(false);
  }

  /** Level with the avatar's top when it is in the upper half of the screen, else with its bottom. */
  private place(): void {
    const rect = this.host.querySelector('.message-avatar')!.getBoundingClientRect();
    const height = this.document.defaultView?.innerHeight ?? 768;
    const growsDown = rect.top + rect.height / 2 < height / 2;
    const top = Math.max(rect.top, POPOUT_GUTTER);
    const bottom = Math.max(height - rect.bottom, POPOUT_GUTTER);
    this.position.set({
      left: rect.right,
      top: growsDown ? top : null,
      bottom: growsDown ? null : bottom,
      maxHeight: height - (growsDown ? top : bottom) - POPOUT_GUTTER,
    });
  }
}
