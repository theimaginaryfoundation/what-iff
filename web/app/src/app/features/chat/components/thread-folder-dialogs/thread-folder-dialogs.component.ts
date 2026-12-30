import { ChangeDetectionStrategy, Component, computed, effect, inject, signal, untracked } from '@angular/core';

import { CHAT_GROUP_NAME_MAX, chatGroupNoun } from '../../../../core/models/chat-group.model';
import { ContextScope } from '../../../../core/models/chat.model';
import { ChatGroupService } from '../../../../core/services/chat-group.service';
import { ButtonComponent } from '../../../../shared/ui/button/button.component';
import { FolderIconComponent } from '../../../../shared/ui/icons/icons';
import { ModalComponent } from '../../../../shared/ui/modal/modal.component';
import { RadioComponent } from '../../../../shared/ui/radio/radio.component';
import { ThreadFoldersService } from '../../services/thread-folders.service';

/** A choice in the move dialog: a folder's id, no folder, or one made on the way; undefined before one is made. */
type MoveChoice = string | null | 'new' | undefined;

/**
 * The dialogs for folders and shared sandboxes: name one (new or existing), and move threads to a
 * folder. Mounted once in the app layout; ThreadFoldersService opens them and does the work.
 */
@Component({
  selector: 'app-thread-folder-dialogs',
  standalone: true,
  imports: [ButtonComponent, FolderIconComponent, ModalComponent, RadioComponent],
  templateUrl: './thread-folder-dialogs.component.html',
  styleUrl: './thread-folder-dialogs.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ThreadFolderDialogsComponent {
  readonly service = inject(ThreadFoldersService);
  private readonly groups = inject(ChatGroupService);

  readonly nameMax = CHAT_GROUP_NAME_MAX;
  readonly folders = this.groups.folders;
  readonly hasSharedSandboxes = computed(() => this.groups.sharedSandboxes().length > 0);

  readonly name = signal('');
  readonly scope = signal<ContextScope>('account');
  readonly renaming = computed(() => this.service.nameDialog()?.group ?? null);
  /** The sandboxed thread a shared sandbox is being made around. */
  readonly around = computed(() => this.service.nameDialog()?.around ?? null);
  readonly nameTitle = computed(() => {
    const group = this.renaming();
    if (group) return `Rename ${chatGroupNoun(group)}`;
    return this.around() ? 'Make a shared sandbox' : 'New folder';
  });
  readonly canSaveName = computed(() => {
    const name = this.name().trim();
    return !!name && name !== this.renaming()?.name;
  });

  readonly movable = computed(() => (this.service.moving() ?? []).filter(thread => this.service.canMove(thread)));
  readonly stuckCount = computed(() => (this.service.moving()?.length ?? 0) - this.movable().length);
  readonly choice = signal<MoveChoice>(null);
  readonly newFolder = signal('');
  readonly moveTitle = computed(() => {
    const count = this.service.moving()?.length ?? 0;
    return count === 1 ? 'Move to folder' : `Move ${count} threads to a folder`;
  });
  readonly canMove = computed(() => {
    const choice = this.choice();
    if (choice === undefined) return false;
    if (choice === 'new') return !!this.newFolder().trim();
    return this.movable().some(thread => (thread.group_id ?? null) !== choice);
  });

  constructor() {
    effect(() => {
      const dialog = this.service.nameDialog();
      if (!dialog) return;
      untracked(() => {
        this.name.set(dialog.group?.name ?? dialog.around?.name.slice(0, CHAT_GROUP_NAME_MAX) ?? '');
        this.scope.set(dialog.scope);
      });
    });
    effect(() => {
      if (!this.service.moving()) return;
      untracked(() => {
        // Starts on where they all are; for threads from several places nothing is chosen yet.
        const current = new Set(this.movable().map(thread => thread.group_id ?? null));
        this.choice.set(current.size === 1 ? [...current][0] : undefined);
        this.newFolder.set('');
        void this.groups.load();
      });
    });
  }

  saveName(event?: Event): void {
    event?.preventDefault();
    if (this.canSaveName()) void this.service.submitName(this.name(), this.scope());
  }

  move(event?: Event): void {
    event?.preventDefault();
    const choice = this.choice();
    if (choice === undefined || !this.canMove()) return;
    void this.service.submitMove(choice === 'new' ? { newFolder: this.newFolder() } : { groupId: choice }, folder =>
      this.choice.set(folder.id),
    );
  }
}
