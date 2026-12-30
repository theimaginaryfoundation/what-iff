import { ChangeDetectionStrategy, Component, computed, input, model } from '@angular/core';

import { ChatGroup } from '../../core/models/chat-group.model';
import { CheckboxComponent } from '../../shared/ui/checkbox/checkbox.component';
import { relayThreadRisk } from './relay-copy';
import { RELAY_UI } from './relay-ui';

/**
 * What the owner has to acknowledge before a channel is connected to a thread that opens more than
 * itself to the people there: one that is not sandboxed, or one in a shared sandbox.
 */
@Component({
  selector: 'app-relay-thread-warning',
  standalone: true,
  imports: [CheckboxComponent],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <div class="wrap-anywhere" [class]="ui.warningBox" role="alert" [attr.data-testid]="testId()">
      <p class="font-semibold">{{ risk().heading }}</p>
      <p class="mt-1">{{ risk().warning }} {{ sharedSandbox() ? '' : unsandboxedNote() }} A new sandboxed thread is safer.</p>
      <label class="mt-2 flex items-start gap-2">
        <ui-checkbox class="mt-0.5" [checked]="acknowledged()" (checkedChange)="acknowledged.set($event)" [testId]="ackTestId()" />
        <span>I understand: {{ risk().warning }}</span>
      </label>
    </div>
  `,
})
export class RelayThreadWarningComponent {
  /** The shared sandbox the thread is in; null when it is not sandboxed. */
  readonly sharedSandbox = input.required<ChatGroup | null>();
  /** What a thread that is not sandboxed exposes, in the relay's own words. */
  readonly unsandboxedWarning = input.required<string>();
  /** More about such a thread, not repeated in the acknowledgement. */
  readonly unsandboxedNote = input('');
  readonly subject = input<'This thread' | 'That thread'>('This thread');
  readonly testId = input.required<string>();
  readonly ackTestId = input.required<string>();
  readonly acknowledged = model.required<boolean>();

  readonly ui = RELAY_UI;
  readonly risk = computed(() => relayThreadRisk(this.sharedSandbox(), this.unsandboxedWarning(), this.subject()));
}
