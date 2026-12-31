import { ChangeDetectionStrategy, Component, computed, inject, input, output, signal, viewChild } from '@angular/core';

import { ChatMessage } from '../../../../core/models/message.model';
import { ProviderKeysService } from '../../../../core/services/provider-keys.service';
import { ProfileSettingsModalService } from '../../../profile-settings/profile-settings-modal.service';
import { ToolCall } from '../../../../core/models/toolcall.model';
import { CHAT_PENDING_ASSISTANT_MESSAGE_ID } from '../../chat.constants';
import { CheckpointDetailsComponent } from '../checkpoint-details/checkpoint-details.component';
import { MessageAvatarComponent } from '../message-avatar/message-avatar.component';
import { MessageBubbleComponent } from '../message-bubble/message-bubble.component';
import { TooltipDirective } from '../../../../shared/ui/tooltip/tooltip.directive';

interface AssistantVisual {
  avatarUrl: string | null;
  accentColor: string | null;
  accentSurface: string | null;
  expressionsEnabled: boolean;
}

let nextCheckpointPanelId = 0;

@Component({
  selector: 'app-message-group',
  standalone: true,
  imports: [CheckpointDetailsComponent, MessageAvatarComponent, MessageBubbleComponent, TooltipDirective],
  template: `
    <section
      class="message-group"
      [class.message-group--user]="origin() === 'User'"
      [class.message-group--assistant]="origin() === 'Assistant'"
      [class.message-group--no-avatar]="origin() === 'Assistant' && !showAssistantAvatar()"
      [style.--assistant-accent]="assistantAccentColor() || 'var(--color-accent)'"
      [style.--assistant-accent-surface]="
        assistantAccentSurface() || 'color-mix(in oklab, var(--assistant-accent, var(--color-accent)) 14%, transparent)'
      "
      [attr.aria-label]="origin() + ' message group'"
    >
      @if (origin() === 'Assistant' && showAssistantAvatar()) {
        <div class="message-group__avatar-column">
          <app-message-avatar
            [name]="assistantLabel()"
            [expressionImageUrl]="expressionImageUrl()"
            [thumbnail]="assistantThumbnail()"
            [avatarUrl]="assistantAvatarUrl()"
            [expressionKey]="expressionKeySnippet()"
            [expressionLabel]="expressionMessage()?.generation_expression_label ?? null"
            [expressionReason]="expressionMessage()?.generation_expression_reasoning ?? null"
            [pending]="messages()[0]?.id === pendingMessageId"
          />
        </div>
      }
      <div class="message-group__items">
        @for (message of messages(); track message.id) {
          <app-message-bubble
            [attr.data-message-id]="message.id"
            [message]="message"
            [displayContent]="displayMessage(message)"
            (copy)="copy.emit($event)"
            (showContext)="showContext.emit($event)"
            (toggleBookmark)="toggleBookmark.emit($event)"
            (openToolCall)="openToolCall.emit($event)"
            [threadActions]="threadActions()"
            [rerunMessageId]="rerunMessageId()"
            (fork)="fork.emit($event)"
            (rerun)="rerun.emit($event)"
          />
        }
        @if (userGenerationError(); as errInfo) {
          <div class="message-group__gen-error message-group__gen-error--user" role="alert">
            <span class="message-group__gen-error-text">{{ errInfo.text }}</span>
            @if (errInfo.needsKey) {
              <button type="button" class="message-group__gen-error-retry" (click)="openProviderKeys()">Add key</button>
            }
            @if (errInfo.needsModel) {
              <button type="button" class="message-group__gen-error-retry" (click)="openModelChooser()">Choose models</button>
            }
            <button type="button" class="message-group__gen-error-retry" (click)="retryUserMessage.emit(errInfo.message)">Retry</button>
          </div>
        }
        @if (checkpointMessage()) {
          <div class="message-group__checkpoint">
            <span class="message-group__checkpoint-line" aria-hidden="true"></span>
            <button
              type="button"
              class="message-group__checkpoint-pill"
              [attr.aria-expanded]="checkpointOpen()"
              [attr.aria-controls]="checkpointLoaded() ? checkpointPanelId : null"
              uiTooltip="Checkpoint: notes about you refreshed, older turns folded into the summary. Select to see what changed."
              (click)="toggleCheckpoint()"
            >
              Scratchpad &amp; summary updated
              <span
                class="message-group__checkpoint-chevron"
                [class.message-group__checkpoint-chevron--open]="checkpointOpen()"
                aria-hidden="true"
              ></span>
            </button>
            <span class="message-group__checkpoint-line" aria-hidden="true"></span>
          </div>
        }
      </div>
    </section>
    <!-- Outside the group: inside it, the avatar (aligned to the group's bottom) would drop by the panel's height. -->
    @if (checkpointLoaded() && checkpointMessage(); as message) {
      <app-checkpoint-details
        class="message-group__checkpoint-panel"
        [id]="checkpointPanelId"
        [hidden]="!checkpointOpen()"
        [chatId]="message.chat_id"
        [messageId]="message.id"
      />
    }
  `,
  styles: [
    `
      .message-group {
        align-items: flex-end;
        display: flex;
        gap: 0.75rem;
        max-width: 100%;
        min-width: 0;
        padding: 0.125rem 0;
      }

      .message-group--user {
        justify-content: flex-end;
      }

      .message-group--assistant.message-group--no-avatar .message-group__items {
        max-width: min(96%, min(72rem, 100%));
      }

      .message-group--assistant:not(.message-group--no-avatar) .message-group__items {
        flex: 1 1 0;
        max-width: none;
        min-width: 0;
      }

      .message-group__header {
        align-items: center;
        color: var(--color-text-muted);
        display: flex;
        font-size: 0.625rem;
        font-weight: 600;
        gap: 0.3125rem;
        letter-spacing: 0.04em;
        margin-bottom: 0.125rem;
        text-transform: uppercase;
      }

      .message-group__avatar-column {
        align-items: center;
        display: flex;
        flex: 0 0 var(--avatar-w, 6.875rem);
        flex-direction: column;
        gap: 0.25rem;
        min-width: 0;
      }

      /*
     * The group aligns its children to the bottom, and the reply column ends with the icon row under
     * the last bubble (--message-actions-row, set once in tokens.scss). The avatar is lifted so it
     * hangs below the balloon by a share of its own height, capped at 1.5rem (24px, as the original
     * design did), so it scales down with a smaller avatar on a phone. A hang past the row's height
     * leaves it flush with the row's bottom, which is where it sits on touch screens.
     */

      /* The avatar keeps its original 6.875 x 9.125 proportions at every size: width follows height. */
      .message-group {
        --avatar-h: 9.125rem;
        --avatar-w: calc(var(--avatar-h) * 6.875 / 9.125);
      }

      .message-group--assistant {
        --avatar-hang: clamp(0.75rem, calc(var(--avatar-h) * 0.25), 1.5rem);
      }

      .message-group--assistant .message-group__avatar-column {
        margin-bottom: max(0px, calc(var(--message-actions-row, 2rem) - var(--avatar-hang)));
      }

      /* On touch screens the avatar hangs by the whole row, so its bottom is level with the row's. */
      @media (pointer: coarse) {
        .message-group--assistant {
          --avatar-hang: var(--message-actions-row, 2.25rem);
        }
      }

      .message-group__items {
        display: grid;
        gap: 0.75rem;
        max-width: min(92%, min(72rem, 100%));
        min-width: 0;
      }

      .message-group--user .message-group__items {
        justify-items: end;
      }

      .message-group__gen-error {
        align-items: center;
        border: 1px solid var(--color-border-base);
        border-radius: 0.5rem;
        color: var(--color-text-secondary);
        display: flex;
        flex-wrap: wrap;
        font-size: 0.6875rem;
        gap: 0.5rem;
        justify-content: space-between;
        line-height: 1.35;
        max-width: min(92%, min(72rem, 100%));
        padding: 0.4375rem 0.625rem;
        width: 100%;
      }

      .message-group__gen-error--user {
        background: color-mix(in srgb, var(--color-danger) 10%, var(--color-surface-muted));
        border-color: color-mix(in srgb, var(--color-danger) 35%, var(--color-border-base));
        color: color-mix(in srgb, var(--color-danger) 55%, var(--color-text-primary));
      }

      .message-group__gen-error-text {
        flex: 1;
        min-width: 8rem;
        white-space: pre-wrap;
        word-break: break-word;
      }

      .message-group__gen-error-retry {
        border-radius: 999px;
        border: 1px solid var(--color-border-base);
        color: var(--color-text-primary);
        flex-shrink: 0;
        font-size: 0.6875rem;
        font-weight: 600;
        padding: 0.25rem 0.625rem;
      }

      .message-group__gen-error-retry:hover,
      .message-group__gen-error-retry:focus-visible {
        border-color: var(--color-accent);
        color: var(--color-accent);
      }

      .message-group__checkpoint {
        align-items: center;
        display: flex;
        gap: 0.5rem;
        justify-self: center;
        margin-top: 0.25rem;
        width: 100%;
      }

      .message-group__checkpoint-line {
        background: var(--color-border-base);
        flex: 1;
        height: 1px;
        min-width: 0.75rem;
      }

      .message-group__checkpoint-pill {
        align-items: center;
        border-radius: 0.25rem;
        color: var(--color-text-muted);
        cursor: pointer;
        display: inline-flex;
        font-size: 0.6875rem;
        gap: 0.375rem;
        line-height: 1rem;
        position: relative;
        text-align: center;
        white-space: nowrap;
      }

      /* A 44px touch target around one line of text, without making the divider taller. */
      .message-group__checkpoint-pill::after {
        content: '';
        inset: -0.875rem -0.5rem;
        position: absolute;
      }

      .message-group__checkpoint-pill:hover,
      .message-group__checkpoint-pill[aria-expanded='true'] {
        color: var(--color-text-primary);
      }

      .message-group__checkpoint-pill:focus-visible {
        outline: 2px solid var(--color-accent);
        outline-offset: 1px;
      }

      .message-group__checkpoint-chevron {
        border-bottom: 1.5px solid currentcolor;
        border-right: 1.5px solid currentcolor;
        flex: 0 0 auto;
        height: 0.3125rem;
        transform: translateY(-25%) rotate(45deg);
        width: 0.3125rem;
      }

      .message-group__checkpoint-chevron--open {
        transform: translateY(25%) rotate(225deg);
      }

      .message-group__checkpoint-panel {
        margin-top: 0.75rem;
      }

      @media (max-width: 640px) {
        .message-group {
          --avatar-h: clamp(3.25rem, 38vw, 5.75rem);
          gap: 0.5rem;
        }

        .message-group__items {
          max-width: 100%;
        }

        .message-group--user .message-group__items {
          max-width: min(94%, 100%);
        }
      }

      @media (max-width: 420px) {
        .message-group {
          --avatar-h: clamp(2.75rem, 32vw, 4.25rem);
        }
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class MessageGroupComponent {
  readonly origin = input.required<ChatMessage['origin']>();
  readonly messages = input.required<readonly ChatMessage[]>();
  readonly assistantVisual = input<AssistantVisual | null>(null);
  readonly displayResolver = input<(message: ChatMessage) => string>(message => message.message);
  readonly copy = output<ChatMessage>();
  readonly showContext = output<ChatMessage>();
  readonly toggleBookmark = output<ChatMessage>();
  readonly retryUserMessage = output<ChatMessage>();
  readonly openToolCall = output<ToolCall>();
  readonly threadActions = input(false);
  readonly rerunMessageId = input<string | null>(null);
  readonly fork = output<ChatMessage>();
  readonly rerun = output<ChatMessage>();

  readonly pendingMessageId = CHAT_PENDING_ASSISTANT_MESSAGE_ID;

  /** When false, hide the entire assistant image column (expression, portrait, thinking). */
  readonly showAssistantAvatar = computed(() => this.assistantVisual()?.expressionsEnabled !== false);

  private readonly providerKeys = inject(ProviderKeysService);
  private readonly settings = inject(ProfileSettingsModalService);

  readonly userGenerationError = computed((): { text: string; message: ChatMessage; needsKey: boolean; needsModel: boolean } | null => {
    if (this.origin() !== 'User') {
      return null;
    }
    const target = this.messages().find(m => m.last_error_message?.trim());
    if (!target?.last_error_message?.trim()) {
      return null;
    }
    // A missing key is the account's to fix only where accounts bring their own keys.
    const needsKey = target.last_error_code === 'provider_not_configured' && this.providerKeys.accountsSupplyKeys();
    // No model yet (an install without a model catalog, ADR 0x027): say what to do, not only what happened.
    const needsModel = target.last_error_code === 'no_model_selected';
    const text = needsModel
      ? "No model to reply with yet. Choose which of your providers' models to chat with, then retry."
      : target.last_error_message.trim();
    return { text, message: target, needsKey, needsModel };
  });

  /** Opens Profile & Settings on the Providers tab. */
  openProviderKeys(): void {
    this.settings.open('providers');
  }

  /** Opens the model chooser for the account's first connection. */
  openModelChooser(): void {
    this.settings.openModelChooser();
  }

  /** The reply a finished checkpoint (scratchpad, memories, summary) ran after, when this group ends with one. */
  readonly checkpointMessage = computed((): ChatMessage | null => {
    if (this.origin() !== 'Assistant') return null;
    const last = this.messages().at(-1);
    return last?.checkpoint_completed_at?.trim() ? last : null;
  });

  readonly checkpointPanelId = `checkpoint-details-${++nextCheckpointPanelId}`;
  readonly checkpointOpen = signal(false);
  /** Set on first open and kept: closing only hides the details, so reopening has them at once. */
  readonly checkpointLoaded = signal(false);
  private readonly checkpointDetails = viewChild(CheckpointDetailsComponent);

  toggleCheckpoint(): void {
    this.checkpointLoaded.set(true);
    // Reopened: what it did may have been undone since. The first time, the details load themselves.
    if (!this.checkpointOpen()) this.checkpointDetails()?.load();
    this.checkpointOpen.update(open => !open);
  }

  displayMessage(message: ChatMessage): string {
    return this.displayResolver()(message);
  }

  assistantLabel(): string {
    return this.messages().find(message => message.generation_personality)?.generation_personality ?? 'Assistant';
  }

  assistantThumbnail(): string | null {
    return this.messages().find(message => message.generation_mood_thumbnail)?.generation_mood_thumbnail ?? null;
  }

  expressionImageUrl(): string | null {
    if (!this.showAssistantAvatar()) return null;
    return this.messages().find(message => message.generation_expression_image_url)?.generation_expression_image_url ?? null;
  }

  /** The message whose expression the avatar shows; its label and reason belong to that same pick. */
  readonly expressionMessage = computed((): ChatMessage | null => {
    if (!this.showAssistantAvatar()) return null;
    return this.messages().find(m => m.generation_expression_key?.trim()) ?? null;
  });

  expressionKeySnippet(): string | null {
    return this.expressionMessage()?.generation_expression_key?.trim() || null;
  }

  assistantAvatarUrl(): string | null {
    return this.assistantVisual()?.avatarUrl ?? null;
  }

  assistantAccentColor(): string | null {
    return this.assistantVisual()?.accentColor ?? null;
  }

  assistantAccentSurface(): string | null {
    return this.assistantVisual()?.accentSurface ?? null;
  }
}
