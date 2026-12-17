import { ChangeDetectionStrategy, Component, computed, inject, signal } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { RitualService } from '../../../core/services/ritual.service';
import { SpeechService } from '../../../core/services/speech.service';
import { TalkKeyService, clashesWithHotkey, formatTalkKey, talkKeyFromEvent } from '../../chat/components/dictation-button/talk-key';

/** Whether this device has a keyboard and a fine pointer: a talk key means nothing without one. */
function hasKeyboard(): boolean {
  return typeof matchMedia === 'function' && matchMedia('(any-hover: hover) and (any-pointer: fine)').matches;
}

/**
 * The hold-to-talk key (ADR 0x052 §10): held, it dictates until let go; tapped, until the next
 * press. Chosen per device, as which keys an OS leaves to the page differs, and refused when it
 * would type, or is a skill's hotkey. Shown where there is a microphone and a keyboard.
 *
 * Self-contained so any build's settings modal can place it.
 */
@Component({
  selector: 'app-talk-key-setting',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    @if (shown()) {
      <fieldset class="talk-key" data-testid="talk-key-setting">
        <legend>Hold to talk</legend>
        <small class="talk-key__hint">
          Hold the key to dictate, and let go to turn it into text. Tap it to keep dictating until you press it again. Kept on this device.
        </small>
        <div class="talk-key__row">
          <button
            type="button"
            class="talk-key__key"
            data-testid="talk-key-change"
            [class.talk-key__key--capturing]="capturing()"
            [attr.aria-label]="
              capturing() ? 'Press the keys to use, or Escape to keep ' + current() : 'Change the hold-to-talk key, now ' + current()
            "
            (click)="capture()"
            (keydown)="onKey($event)"
            (blur)="capturing.set(false)"
          >
            {{ capturing() ? 'Press the keys…' : current() }}
          </button>
          @if (!talkKey.isDefault()) {
            <button type="button" class="talk-key__reset" data-testid="talk-key-reset" (click)="reset()">Use {{ defaultLabel }}</button>
          }
        </div>
        @if (message()) {
          <p class="talk-key__note" role="alert" data-testid="talk-key-note">{{ message() }}</p>
        }
      </fieldset>
    }
  `,
  styles: `
    .talk-key {
      border: 1px solid var(--border);
      border-radius: 0.6rem;
      display: flex;
      flex-direction: column;
      gap: 0.5rem;
      margin: 0;
      padding: 0.75rem 1rem 1rem;
    }
    legend {
      color: var(--text-primary);
      font-weight: 600;
      padding: 0 0.25rem;
    }
    .talk-key__hint,
    .talk-key__note {
      color: var(--text-secondary);
      font-size: 0.78rem;
      margin: 0;
    }
    .talk-key__note {
      color: var(--color-danger);
    }
    .talk-key__row {
      align-items: center;
      display: flex;
      gap: 0.6rem;
    }
    .talk-key__key {
      background: var(--surface-elevated, transparent);
      border: 1px solid var(--border);
      border-radius: 0.4rem;
      color: var(--text-primary);
      cursor: pointer;
      font: inherit;
      font-size: 0.85rem;
      min-width: 7rem;
      padding: 0.3rem 0.6rem;
    }
    .talk-key__key--capturing {
      border-color: var(--accent, currentColor);
    }
    .talk-key__reset {
      background: none;
      border: 0;
      color: var(--text-secondary);
      cursor: pointer;
      font: inherit;
      font-size: 0.8rem;
      padding: 0;
      text-decoration: underline;
    }
  `,
})
export class TalkKeySettingComponent {
  readonly talkKey = inject(TalkKeyService);
  private readonly speech = inject(SpeechService);
  private readonly rituals = inject(RitualService);

  /** Stands in for the device in tests. */
  keyboard: () => boolean = hasKeyboard;

  readonly capturing = signal(false);
  readonly message = signal('');
  readonly shown = computed(() => !!this.speech.dictation()?.available && this.keyboard());
  readonly current = computed(() => this.talkKey.label(this.talkKey.key()));
  readonly defaultLabel = this.talkKey.label({ code: 'Space', ctrl: !this.talkKey.mac, alt: this.talkKey.mac, shift: false, meta: false });

  capture(): void {
    this.message.set('');
    this.capturing.set(true);
  }

  async onKey(event: KeyboardEvent): Promise<void> {
    if (!this.capturing()) return;
    if (event.key === 'Escape') {
      event.preventDefault();
      this.capturing.set(false);
      return;
    }
    // Holding the modifiers first: wait for the key they go with.
    if (['Control', 'Alt', 'Shift', 'Meta'].includes(event.key)) return;
    event.preventDefault();
    event.stopPropagation();
    const key = talkKeyFromEvent(event);
    if (!key) {
      this.message.set(`Use a key with ${this.talkKey.mac ? '⌃, ⌥ or ⌘' : 'Ctrl or Alt'}, or a function key: alone it would type.`);
      return;
    }
    this.capturing.set(false);
    const clash = await this.skillWithHotkey(key);
    if (clash) {
      this.message.set(`${formatTalkKey(key, this.talkKey.mac)} is the hotkey of the skill “${clash}”. Choose another.`);
      return;
    }
    this.talkKey.set(key);
  }

  reset(): void {
    this.message.set('');
    this.talkKey.reset();
  }

  /** The name of a skill whose hotkey is the key, if one is (the first hundred with hotkeys). */
  private async skillWithHotkey(key: Parameters<typeof clashesWithHotkey>[0]): Promise<string | null> {
    try {
      const page = await firstValueFrom(this.rituals.listRituals(1, 100, { has_hotkeys: true }));
      return (page.results ?? []).find(r => r.hotkeys && clashesWithHotkey(key, r.hotkeys))?.name ?? null;
    } catch {
      return null;
    }
  }
}
