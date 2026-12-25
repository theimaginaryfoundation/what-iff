import { ChangeDetectionStrategy, Component, computed, effect, inject, input, signal, untracked } from '@angular/core';

import { apiErrorMessage } from '../../../../core/utils/api-error.helpers';
import { BadgeComponent } from '../../../../shared/ui/badge/badge.component';
import { ButtonComponent } from '../../../../shared/ui/button/button.component';
import { ContextPanelService } from '../../services/context-panel.service';
import { ThreadDoorService } from '../../services/thread-door.service';
import { ThreadDoorDialogComponent } from './thread-door-dialog.component';

/**
 * The door in a sandboxed thread's wall (ADR 0x067), as a line in the sandbox card: whether any of the
 * account's memories can come in, how many wait for the owner, and the way into the dialog that sets
 * the rule.
 */
@Component({
  selector: 'app-thread-door',
  standalone: true,
  imports: [BadgeComponent, ButtonComponent, ThreadDoorDialogComponent],
  template: `
    <div class="door" data-testid="thread-door">
      <p class="door__state">
        {{ state() }}
        @if (service.waiting().length; as n) {
          <ui-badge intent="warning" data-testid="thread-door-waiting">{{ n }} waiting for you</ui-badge>
        }
      </p>
      @if (service.door(); as door) {
        <ui-button size="sm" variant="secondary" (activate)="dialogFor.set(chatId())" data-testid="thread-door-edit">
          {{ door.rule ? 'Change what may come in…' : 'Let some memories in…' }}
        </ui-button>
      }
      @if (error(); as message) {
        <p class="door__error" role="alert">{{ message }}</p>
        <ui-button size="sm" variant="secondary" (activate)="load(chatId())" data-testid="thread-door-retry">Try again</ui-button>
      }
    </div>
    @if (dialogFor() === chatId()) {
      <app-thread-door-dialog [chatId]="chatId()" (closed)="dialogFor.set(null)" />
    }
  `,
  styles: [
    `
      :host {
        display: block;
        min-width: 0;
      }

      .door {
        display: grid;
        gap: 0.375rem;
        grid-template-columns: minmax(0, 1fr);
        justify-items: start;
      }

      .door__state,
      .door__error {
        font-size: var(--text-xs);
        margin: 0;
      }

      .door__state {
        color: var(--color-text-secondary);
      }

      .door__error {
        color: var(--color-danger);
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ThreadDoorComponent {
  readonly service = inject(ThreadDoorService);
  private readonly context = inject(ContextPanelService);

  readonly chatId = input.required<string>();
  /** The thread the dialog was opened for. The panel stays while the person moves to another thread, and a rule belongs to one. */
  readonly dialogFor = signal<string | null>(null);
  readonly error = signal<string | null>(null);

  readonly state = computed(() => {
    const door = this.service.door();
    if (!door) return this.service.failed() ? "What may come in isn't known right now." : 'Checking what may come in…';
    if (!door.rule) return 'Nothing from your account comes in.';
    return door.open ? 'Memories your rule allows can come in.' : 'The door is closed: nothing comes in.';
  });

  constructor() {
    effect(() => {
      const chatId = this.chatId();
      this.context.filesVersion(); // a reply landed: something may be waiting now
      untracked(() => {
        if (this.dialogFor() !== chatId) this.dialogFor.set(null);
        void this.load(chatId);
      });
    });
  }

  async load(chatId: string): Promise<void> {
    this.error.set(null);
    try {
      await this.service.load(chatId);
    } catch (error) {
      if (chatId === this.chatId()) this.error.set(apiErrorMessage(error, 'Failed to load what may come in'));
    }
  }
}
