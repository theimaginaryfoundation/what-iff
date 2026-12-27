import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';

import { ChatGroup, isSharedSandbox } from '../../../../core/models/chat-group.model';
import { FolderIconComponent } from '../../../../shared/ui/icons/icons';
import { TooltipDirective } from '../../../../shared/ui/tooltip/tooltip.directive';

/**
 * The line under a thread's title that says which folder it is in; choosing it asks to move the thread.
 * A shared sandbox is only named, because a thread can't be moved out of one.
 */
@Component({
  selector: 'app-thread-row-folder',
  standalone: true,
  imports: [FolderIconComponent, TooltipDirective],
  template: `
    @if (shared()) {
      <!-- Hidden from screen readers: the row's shield names the sandbox. -->
      <span class="folder folder--sandbox" data-testid="thread-row-shared-sandbox" aria-hidden="true">
        <ui-folder-icon class="folder__icon" [size]="12" [shielded]="true" />
        <span class="folder__name" [uiTooltip]="folder().name" truncatedOnly>{{ folder().name }}</span>
      </span>
    } @else {
      <button
        type="button"
        class="folder folder--button"
        data-testid="thread-row-folder"
        [attr.aria-label]="label()"
        [uiTooltip]="label()"
        (click)="move.emit()"
      >
        <ui-folder-icon class="folder__icon" [size]="12" />
        <span class="folder__name">{{ folder().name }}</span>
      </button>
    }
  `,
  styles: [
    `
      /* Takes the width the title gives the cell and asks for none itself, so a long folder name never widens the column. */
      :host {
        display: flex;
        min-width: 100%;
        width: 0;
      }

      .folder {
        align-items: center;
        color: var(--color-text-muted);
        display: inline-flex;
        font-size: var(--text-xs);
        gap: 0.25rem;
        max-width: 16rem;
        min-width: 0;
      }

      .folder--button {
        background: transparent;
        border: 0;
        border-radius: 0.25rem;
        cursor: pointer;
        font-family: inherit;
        min-height: 1.5rem;
        padding: 0;
        text-align: left;
      }

      .folder--button:hover {
        color: var(--color-text-primary);
        text-decoration: underline;
      }

      .folder--button:focus-visible {
        outline: 2px solid var(--color-accent);
        outline-offset: 1px;
      }

      .folder__icon {
        flex: none;
        line-height: 0;
      }

      .folder--sandbox .folder__icon {
        color: var(--color-warning);
      }

      .folder__name {
        min-width: 0;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }

      @media (max-width: 1023px) {
        .folder--button {
          min-height: 2rem;
        }
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ThreadRowFolderComponent {
  readonly folder = input.required<ChatGroup>();
  readonly move = output<void>();

  protected readonly shared = computed(() => isSharedSandbox(this.folder()));
  protected readonly label = computed(() => `In folder ${this.folder().name}. Move…`);
}
