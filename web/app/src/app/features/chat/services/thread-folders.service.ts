import { Injectable, inject, signal } from '@angular/core';

import { ChatGroup, chatGroupNoun, isSharedSandbox } from '../../../core/models/chat-group.model';
import { Chat, ContextScope, isSandboxed } from '../../../core/models/chat.model';
import { AnnouncerService } from '../../../core/services/announcer.service';
import { ChatGroupService } from '../../../core/services/chat-group.service';
import { ConfirmationService } from '../../../core/services/confirmation.service';
import { ThreadListService } from '../../../core/services/thread-list.service';
import { apiErrorMessage } from '../../../core/utils/api-error.helpers';
import { ContextPanelService } from './context-panel.service';

/**
 * The name dialog: a new folder or shared sandbox, a new name for `group`, or a shared sandbox made
 * around the sandboxed thread `around`.
 */
export interface FolderNameDialog {
  group: ChatGroup | null;
  around?: Chat;
  scope: ContextScope;
  onCreated?: (group: ChatGroup) => void;
}

/** Where a move sends threads: a folder, out of their folder (null), or a folder that is made for them. */
export type FolderMoveTarget = { groupId: string | null } | { newFolder: string };

/**
 * What a person can do with folders and shared sandboxes: make, rename and delete them and move
 * threads. The sidebar, the Thread Manager and the thread menus all call this, so each action has one
 * dialog and one wording wherever it starts. `app-thread-folder-dialogs`, mounted once in the app
 * layout, shows the dialogs this opens.
 */
@Injectable({ providedIn: 'root' })
export class ThreadFoldersService {
  private readonly groups = inject(ChatGroupService);
  private readonly threads = inject(ThreadListService);
  private readonly context = inject(ContextPanelService);
  private readonly confirmation = inject(ConfirmationService);
  private readonly announcer = inject(AnnouncerService);

  readonly nameDialog = signal<FolderNameDialog | null>(null);
  /** The threads being moved while the move dialog is open. */
  readonly moving = signal<readonly Chat[] | null>(null);
  /** The thread being dragged from the sidebar: a drop target can't read it from the drag until the drop. */
  readonly dragged = signal<Chat | null>(null);
  readonly busy = signal(false);
  /** Why the open dialog's last attempt failed. */
  readonly error = signal<string | null>(null);

  openCreate(scope: ContextScope = 'account', onCreated?: (group: ChatGroup) => void): void {
    this.error.set(null);
    this.nameDialog.set({ group: null, scope, onCreated });
  }

  openRename(group: ChatGroup): void {
    this.error.set(null);
    this.nameDialog.set({ group, scope: group.context_scope });
  }

  /** Whether a thread is sandboxed on its own, so a shared sandbox can be made around it. */
  canShareSandbox(thread: Chat): boolean {
    return isSandboxed(thread) && this.groups.sharedSandboxOf(thread) === null;
  }

  /** Asks for the name of a shared sandbox to make around a sandboxed thread. */
  openShareSandbox(thread: Chat): void {
    if (!this.canShareSandbox(thread)) return;
    this.error.set(null);
    this.nameDialog.set({ group: null, around: thread, scope: 'sandbox' });
  }

  /** Whether the thread being dragged can be dropped on this group: only folders take threads. */
  canDropOn(group: ChatGroup): boolean {
    const thread = this.dragged();
    return !!thread && !isSharedSandbox(group) && thread.group_id !== group.id && this.canMove(thread);
  }

  /** Moves the dragged thread to the folder it was dropped on. */
  async dropOn(group: ChatGroup): Promise<void> {
    const thread = this.dragged();
    const allowed = this.canDropOn(group);
    // The row goes to another place in the list, so its own dragend may never come.
    this.dragged.set(null);
    if (!thread || !allowed) return;
    try {
      await this.moveThreads([thread], group);
    } catch (error) {
      await this.confirmation.alert({
        title: `Couldn't move “${thread.name}”`,
        message: apiErrorMessage(error, 'Please try again.'),
        type: 'danger',
      });
    }
  }

  /** Takes a folder or shared sandbox out of the sidebar, or puts it back. */
  async setHidden(group: ChatGroup, hidden: boolean): Promise<void> {
    try {
      await this.groups.setHidden(group.id, hidden);
      this.announcer.announce(hidden ? `Hid ${group.name} from the sidebar` : `${group.name} is back in the sidebar`);
    } catch (error) {
      await this.confirmation.alert({
        title: `Couldn't ${hidden ? 'hide' : 'show'} the ${chatGroupNoun(group)}`,
        message: apiErrorMessage(error, 'Please try again.'),
        type: 'danger',
      });
    }
  }

  /** Whether a thread can change folders. One in a shared sandbox stays there until it leaves the sandbox. */
  canMove(thread: Chat): boolean {
    return !this.groups.sharedSandboxOf(thread);
  }

  /** Opens the move dialog for the threads that can be moved; it says how many can't. */
  openMove(threads: readonly Chat[]): void {
    if (threads.length === 0) return;
    this.error.set(null);
    this.moving.set(threads);
  }

  close(): void {
    if (this.busy()) return;
    this.nameDialog.set(null);
    this.moving.set(null);
  }

  /** Closes everything whatever it is doing, on logout: the next account must not see it. */
  reset(): void {
    this.nameDialog.set(null);
    this.moving.set(null);
    this.dragged.set(null);
    this.error.set(null);
  }

  /** Saves the name dialog and closes it; a failure stays in the dialog. */
  async submitName(name: string, scope: ContextScope): Promise<void> {
    const dialog = this.nameDialog();
    if (!dialog || !name.trim()) return;
    await this.run('Could not save the name', async () => {
      if (dialog.group) {
        const renamed = await this.groups.rename(dialog.group.id, name);
        this.announcer.announce(`Renamed to ${renamed.name}`);
      } else if (dialog.around) {
        const created = await this.groups.createAround(dialog.around.id, name);
        this.threads.applyChatUpdate({ ...dialog.around, group_id: created.id });
        if (dialog.around.id === this.context.activeChatId()) this.publishActiveGroup(created.id);
        this.announcer.announce(`Created the shared sandbox ${created.name}`);
      } else {
        const created = await this.groups.create(name, scope);
        this.announcer.announce(`Created the ${chatGroupNoun(created)} ${created.name}`);
        dialog.onCreated?.(created);
      }
      this.nameDialog.set(null);
    });
  }

  /**
   * Moves the dialog's threads and closes it; a failure stays in the dialog, and trying again is safe.
   * `onCreated` gets the folder made on the way before anything moves, so another try can go to that one.
   */
  async submitMove(target: FolderMoveTarget, onCreated?: (folder: ChatGroup) => void): Promise<void> {
    const threads = this.moving()?.filter(thread => this.canMove(thread)) ?? [];
    if (threads.length === 0) return;
    await this.run('Could not move', async () => {
      let folder: ChatGroup | null;
      if ('newFolder' in target) {
        folder = await this.groups.create(target.newFolder, 'account');
        onCreated?.(folder);
      } else {
        folder = this.groups.get(target.groupId);
        if (target.groupId && !folder) throw new Error('That folder no longer exists.');
      }
      await this.moveThreads(threads, folder);
      this.moving.set(null);
    });
  }

  /** Deletes a folder or shared sandbox after the owner confirms. Its threads stay. */
  async remove(group: ChatGroup): Promise<void> {
    const confirmed = await this.confirmation.confirm({
      title: `Delete ${chatGroupNoun(group)}?`,
      message: deleteMessage(group),
      confirmText: `Delete ${chatGroupNoun(group)}`,
      cancelText: 'Cancel',
      type: 'danger',
    });
    if (!confirmed) return;
    try {
      await this.groups.delete(group.id);
    } catch (error) {
      // Deleted elsewhere, for one: show what is there now.
      void this.groups.load();
      await this.confirmation.alert({
        title: `Couldn't delete the ${chatGroupNoun(group)}`,
        message: apiErrorMessage(error, 'Please try again.'),
        type: 'danger',
      });
      return;
    }
    this.threads.forgetGroup(group.id);
    if (this.context.activeChat()?.group_id === group.id) this.publishActiveGroup(null);
    this.announcer.announce(`Deleted the ${chatGroupNoun(group)} ${group.name}`);
  }

  private async moveThreads(threads: readonly Chat[], folder: ChatGroup | null): Promise<void> {
    await this.threads.bulkMove(threads, folder?.id ?? null);
    const failure = this.threads.actionError();
    if (failure) {
      // Said by the dialog that asked for the move, so not a second time behind it.
      this.threads.actionError.set(null);
      throw new Error(failure);
    }
    if (threads.some(thread => thread.id === this.context.activeChatId())) this.publishActiveGroup(folder?.id ?? null);
    const what = threads.length === 1 ? threads[0].name : `${threads.length} threads`;
    this.announcer.announce(folder ? `Moved ${what} to ${folder.name}` : `Took ${what} out of the folder`);
  }

  /** The open thread has its own copy of itself, which the thread list doesn't change. */
  private publishActiveGroup(groupId: string | null): void {
    const active = this.context.activeChat();
    if (active) this.context.publishThreadUpdate({ ...active, group_id: groupId });
  }

  private async run(fallback: string, action: () => Promise<void>): Promise<void> {
    if (this.busy()) return;
    this.busy.set(true);
    this.error.set(null);
    try {
      await action();
    } catch (error) {
      this.error.set(apiErrorMessage(error, fallback));
    } finally {
      this.busy.set(false);
    }
  }
}

function deleteMessage(group: ChatGroup): string {
  const count = group.thread_count + group.archived_count;
  if (count === 0) return `Delete “${group.name}”? There are no threads in it.`;
  const threads = count === 1 ? 'The thread in it stays' : `The ${count} threads in it stay`;
  if (!isSharedSandbox(group)) return `Delete “${group.name}”? ${threads}, outside any folder.`;
  if (count === 1) return `Delete “${group.name}”? ${threads}. It stays sandboxed and keeps a copy of the shared notes.`;
  const alone =
    'They stay sandboxed, but each on its own: every thread keeps a copy of the shared notes, and what one writes down after that no longer reaches the others.';
  return `Delete “${group.name}”? ${threads}. ${alone} This can't be undone: the threads can't be brought back together.`;
}
