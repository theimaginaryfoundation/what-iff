import { ChangeDetectionStrategy, Component, computed, inject, input, output } from '@angular/core';

import { ChatGroup, chatGroupNoun, isSharedSandbox } from '../../../../core/models/chat-group.model';
import { NewThreadDialogService } from '../../../../core/services/new-thread-dialog.service';
import { ButtonComponent } from '../../../../shared/ui/button/button.component';
import { FolderIconComponent, PlusIconComponent } from '../../../../shared/ui/icons/icons';
import { ThreadFoldersService } from '../../services/thread-folders.service';

/** The folder or shared sandbox the Thread Manager shows: its whole name, and what can be done with it. */
@Component({
  selector: 'app-thread-folder-bar',
  standalone: true,
  imports: [ButtonComponent, FolderIconComponent, PlusIconComponent],
  template: `
    <div class="bar" role="group" data-testid="thread-folder-bar" [attr.aria-label]="label()">
      <h3 class="bar__title">
        <ui-folder-icon class="bar__icon" [class.bar__icon--sandbox]="shared()" [size]="18" [shielded]="shared()" />
        <span class="bar__name">{{ folder().name }}</span>
      </h3>
      <div class="bar__actions">
        <ui-button size="sm" data-testid="thread-folder-new-thread" (activate)="newThread.show(folder())">
          <ui-plus-icon button-leading [size]="14" />
          New thread here
        </ui-button>
        <ui-button
          variant="ghost"
          size="sm"
          data-testid="thread-folder-rename"
          [ariaLabel]="'Rename ' + noun() + ' ' + folder().name"
          (activate)="folders.openRename(folder())"
        >
          Rename
        </ui-button>
        <ui-button
          variant="ghost"
          size="sm"
          data-testid="thread-folder-delete"
          [ariaLabel]="'Delete ' + noun() + ' ' + folder().name"
          (activate)="remove.emit(folder())"
        >
          Delete
        </ui-button>
      </div>
      @if (shared()) {
        <p class="bar__note">
          Threads here are sandboxed, and those with the same personality share one scratchpad. Start new ones here; threads you already
          have can't be moved in.
        </p>
      }
    </div>
  `,
  styles: [
    `
      :host {
        display: block;
      }

      .bar {
        align-items: center;
        border-bottom: 1px solid var(--color-border-base);
        display: flex;
        flex-wrap: wrap;
        gap: 0.375rem 0.75rem;
        padding: 0.5rem 1.25rem;
      }

      .bar__title {
        align-items: center;
        color: var(--color-text-primary);
        display: flex;
        flex: 1 1 10rem;
        font-size: var(--text-sm);
        font-weight: 600;
        gap: 0.5rem;
        margin: 0;
        min-width: 0;
      }

      .bar__name {
        min-width: 0;
        overflow-wrap: anywhere;
      }

      .bar__icon {
        color: var(--color-text-secondary);
        flex: none;
        line-height: 0;
      }

      .bar__icon--sandbox {
        color: var(--color-warning);
      }

      .bar__actions {
        display: flex;
        flex-wrap: wrap;
        gap: 0.25rem;
      }

      .bar__note {
        color: var(--color-text-secondary);
        flex-basis: 100%;
        font-size: var(--text-xs);
        margin: 0;
      }

      @media (max-width: 767px) {
        .bar {
          padding-inline: 0.875rem;
        }
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ThreadFolderBarComponent {
  protected readonly folders = inject(ThreadFoldersService);
  protected readonly newThread = inject(NewThreadDialogService);

  readonly folder = input.required<ChatGroup>();
  /** Asks to delete the folder. The parent does it, because this bar is gone once it is. */
  readonly remove = output<ChatGroup>();

  protected readonly shared = computed(() => isSharedSandbox(this.folder()));
  protected readonly noun = computed(() => chatGroupNoun(this.folder()));
  protected readonly label = computed(() => `${this.shared() ? 'Shared sandbox' : 'Folder'} ${this.folder().name}`);
}
