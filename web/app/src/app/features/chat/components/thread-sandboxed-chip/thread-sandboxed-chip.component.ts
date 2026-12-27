import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';

import { ShieldIconComponent } from '../../../../shared/ui/icons/icons';
import { TooltipDirective } from '../../../../shared/ui/tooltip/tooltip.directive';

/**
 * Header shield (icon only, no label) shown only on a sandboxed thread (warning tone); click asks to remove the
 * thread from the sandbox. An ordinary thread shows nothing, and so does an unknown state (`null` / `undefined`).
 */
@Component({
  selector: 'app-thread-sandboxed-chip',
  standalone: true,
  imports: [ShieldIconComponent, TooltipDirective],
  template: `
    @if (sandboxed() === true) {
      <button type="button" class="chip" [attr.aria-label]="label()" [uiTooltip]="tooltip()" placement="bottom" (click)="remove.emit()">
        <ui-shield-icon [size]="14" />
      </button>
    }
  `,
  styles: [
    `
      :host {
        display: inline-flex;
      }

      .chip {
        align-items: center;
        background: color-mix(in srgb, var(--color-warning) 10%, transparent);
        border: 1px solid color-mix(in srgb, var(--color-warning) 40%, var(--color-border-base));
        border-radius: 999px;
        color: var(--color-warning);
        cursor: pointer;
        display: inline-flex;
        height: 1.75rem;
        justify-content: center;
        padding: 0;
        width: 1.75rem;
      }

      .chip:focus-visible {
        outline: 2px solid var(--color-accent);
        outline-offset: 2px;
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ThreadSandboxedChipComponent {
  readonly sandboxed = input<boolean | null | undefined>(null);
  /** The name of the shared sandbox the thread is in; null for a thread sandboxed on its own. */
  readonly sharedSandbox = input<string | null>(null);
  /** Asks to take the thread out of its sandbox; the parent confirms. */
  readonly remove = output<void>();

  readonly label = computed(() => {
    const name = this.sharedSandbox();
    return name === null
      ? 'Sandboxed thread. Remove from sandbox.'
      : `Sandboxed thread in “${name}”, sharing its scratchpad. Remove from sandbox.`;
  });
  readonly tooltip = computed(() => {
    const name = this.sharedSandbox();
    return name === null
      ? "Sandboxed: this thread can't read memories, conversations or files from outside itself. Click to remove it from the sandbox."
      : `In the shared sandbox “${name}”: this thread can't read memories, conversations or files from outside itself. It shares one scratchpad with the other threads there that have the same personality. Click to remove it from the sandbox.`;
  });
}
