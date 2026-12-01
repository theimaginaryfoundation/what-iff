import { ChangeDetectionStrategy, Component, computed, inject, input } from '@angular/core';

import { ChatMessage } from '../../../../core/models/message.model';
import { SpeechAutoplayService } from '../../../../core/services/speech-autoplay.service';
import { SpeechPlayerService } from '../../../../core/services/speech-player.service';
import { CHAT_PENDING_ASSISTANT_MESSAGE_ID } from '../../chat.constants';
import { TooltipDirective } from '../../../../shared/ui/tooltip/tooltip.directive';

/** Where a reply's audio is. */
export type SpeechStatus = 'generating' | 'playing' | 'failed';

/**
 * The state of a reply's audio, on the reply itself (ADR 0x052 §7): "Generating audio…" from the
 * moment it is asked for until it starts, "Playing audio" while it plays, and "Couldn't generate
 * audio" (why, in its tooltip) when it fails. Nothing once it is done. Shown however the audio
 * was asked for, Listen or autoplay, so a reply waiting to be read never looks like nothing is
 * happening; always visible, unlike the reply's actions, which show on hover.
 */
@Component({
  selector: 'app-speech-status',
  standalone: true,
  imports: [TooltipDirective],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    @switch (status()) {
      @case ('generating') {
        <span class="speech-status" role="status" data-testid="speech-status" data-state="generating">
          <span class="speech-status__pulse" aria-hidden="true"></span>Generating audio…
        </span>
      }
      @case ('playing') {
        <span class="speech-status speech-status--playing" role="status" data-testid="speech-status" data-state="playing">
          <span class="speech-status__bars" aria-hidden="true"><span></span><span></span><span></span></span>Playing audio
        </span>
      }
      @case ('failed') {
        <span
          class="speech-status speech-status--failed"
          role="alert"
          data-testid="speech-status"
          data-state="failed"
          [uiTooltip]="errorText() ?? ''"
          [attr.aria-label]="'Couldn\\'t generate audio: ' + errorText()"
        >
          Couldn't generate audio
        </span>
      }
    }
  `,
  styles: `
    :host {
      display: contents;
    }
    .speech-status {
      align-items: center;
      align-self: flex-start;
      border: 1px solid var(--border);
      border-radius: 999px;
      color: var(--text-secondary);
      display: inline-flex;
      font-size: 0.72rem;
      gap: 0.4rem;
      line-height: 1;
      margin-top: 0.35rem;
      padding: 0.25rem 0.55rem;
    }
    .speech-status--playing {
      color: var(--text-primary);
    }
    .speech-status--failed {
      border-color: var(--color-danger);
      color: var(--color-danger);
    }
    .speech-status__pulse {
      animation: speech-status-pulse 1.2s ease-in-out infinite;
      background: currentColor;
      border-radius: 50%;
      height: 0.45rem;
      width: 0.45rem;
    }
    .speech-status__bars {
      align-items: flex-end;
      display: inline-flex;
      gap: 0.12rem;
      height: 0.6rem;
    }
    .speech-status__bars span {
      animation: speech-status-bar 0.9s ease-in-out infinite;
      background: currentColor;
      border-radius: 1px;
      height: 100%;
      width: 0.14rem;
    }
    .speech-status__bars span:nth-child(2) {
      animation-delay: 0.15s;
    }
    .speech-status__bars span:nth-child(3) {
      animation-delay: 0.3s;
    }
    @keyframes speech-status-pulse {
      0%,
      100% {
        opacity: 0.35;
      }
      50% {
        opacity: 1;
      }
    }
    @keyframes speech-status-bar {
      0%,
      100% {
        transform: scaleY(0.35);
      }
      50% {
        transform: scaleY(1);
      }
    }
    @media (prefers-reduced-motion: reduce) {
      .speech-status__pulse,
      .speech-status__bars span {
        animation: none;
      }
    }
  `,
})
export class SpeechStatusComponent {
  private readonly player = inject(SpeechPlayerService);
  private readonly autoplay = inject(SpeechAutoplayService);

  readonly message = input.required<ChatMessage>();

  /**
   * The keys the player may know this reply's audio by: its id, and its turn's track until the
   * track knows its reply (autoplay plays a reply as it streams, before it is saved).
   */
  private readonly keys = computed(() => {
    const m = this.message();
    const streaming = m.id === CHAT_PENDING_ASSISTANT_MESSAGE_ID;
    const track = this.autoplay.trackKeyFor(m.chat_id, streaming ? null : m.id);
    return track ? [m.id, track] : [m.id];
  });

  readonly status = computed<SpeechStatus | null>(() => {
    if (this.message().origin !== 'Assistant') return null;
    const keys = this.keys();
    const has = (key: string | null) => key !== null && keys.includes(key);
    if (has(this.player.loading())) return 'generating';
    if (has(this.player.playing())) return 'playing';
    return this.errorText() !== null ? 'failed' : null;
  });

  readonly errorText = computed(() => {
    const e = this.player.error();
    return e && this.keys().includes(e.messageId) ? e.text : null;
  });
}
