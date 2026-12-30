import { ChangeDetectionStrategy, Component, computed, inject, input, output } from '@angular/core';

import { CheckboxComponent } from '../../shared/ui/checkbox/checkbox.component';
import { relayThreadRisk } from './relay-copy';
import { RelaySandboxBinding, RelayThreadsService } from './relay-threads.service';
import { RELAY_TONE_CLASS, RELAY_UI } from './relay-ui';

/** On a connected channel: whether its thread is sandboxed and, if it needs the owner's acknowledgement, whether it has it. */
@Component({
  selector: 'app-relay-sandbox-pill',
  standalone: true,
  host: { class: 'contents' },
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    @let b = binding();
    @if (b.chat_sandboxed === true) {
      <span [class]="ui.chip + ' ' + tone.good" [attr.data-testid]="testIdPrefix() + '-sandboxed'">Sandboxed thread</span>
    } @else if (b.chat_sandboxed === false) {
      <span
        [class]="ui.chip + ' ' + tone.warn"
        [attr.data-testid]="testIdPrefix() + (sharedSandbox() ? '-shared-sandbox' : '-unsandboxed')"
      >
        {{ sharedSandbox() ? 'Shared sandbox' : 'Not sandboxed' }}{{ b.allow_unrestricted ? ' (acknowledged)' : ': paused' }}
      </span>
    }
  `,
})
export class RelaySandboxPillComponent {
  private readonly threads = inject(RelayThreadsService);

  readonly binding = input.required<RelaySandboxBinding>();
  /** The prefix of the data-testid ("discord-binding" gives "discord-binding-sandboxed"). */
  readonly testIdPrefix = input.required<string>();

  readonly ui = RELAY_UI;
  readonly tone = RELAY_TONE_CLASS;
  readonly sharedSandbox = computed(() => this.threads.sharedSandboxOfBinding(this.binding()));
}

/** On a connected channel whose thread needs it: the owner's acknowledgement, and what it is for. */
@Component({
  selector: 'app-relay-binding-ack',
  standalone: true,
  host: { class: 'block' },
  imports: [CheckboxComponent],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    @if (binding().chat_sandboxed === false) {
      <label class="mt-2 flex max-w-xl items-start gap-2 text-xs text-amber-900 dark:text-amber-200">
        <ui-checkbox
          class="mt-0.5"
          [checked]="binding().allow_unrestricted"
          [disabled]="disabled()"
          (change)="toggled.emit($any($event.target))"
          [testId]="testIdPrefix() + '-ack'"
        />
        <span class="min-w-0 wrap-anywhere">
          {{ risk().heading }} {{ risk().warning }} Until this is ticked, {{ triggers() }} here are not answered. Or move the channel to a
          new sandboxed thread.
        </span>
      </label>
    }
  `,
})
export class RelayBindingAckComponent {
  private readonly threads = inject(RelayThreadsService);

  readonly binding = input.required<RelaySandboxBinding>();
  /** What a thread that is not sandboxed exposes, in the relay's own words. */
  readonly unsandboxedWarning = input.required<string>();
  /** What goes unanswered without it: "tags" or "mentions". */
  readonly triggers = input.required<string>();
  readonly testIdPrefix = input.required<string>();
  readonly disabled = input(false);
  /** The box that was ticked or unticked, for `saveCheckbox`. */
  readonly toggled = output<HTMLInputElement>();

  readonly risk = computed(() => relayThreadRisk(this.threads.sharedSandboxOfBinding(this.binding()), this.unsandboxedWarning()));
}
