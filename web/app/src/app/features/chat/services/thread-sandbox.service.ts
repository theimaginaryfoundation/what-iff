import { Injectable, inject } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { ChatGroup, isSharedSandbox } from '../../../core/models/chat-group.model';
import { Chat, isSandboxed } from '../../../core/models/chat.model';
import { AnnouncerService } from '../../../core/services/announcer.service';
import { ChatGroupService } from '../../../core/services/chat-group.service';
import { ChatService } from '../../../core/services/chat.service';
import { ConfirmationService } from '../../../core/services/confirmation.service';
import { ThreadListService } from '../../../core/services/thread-list.service';
import { apiErrorMessage } from '../../../core/utils/api-error.helpers';
import { ContextPanelService } from './context-panel.service';

export type LeaveSandboxResult = { status: 'left' } | { status: 'cancelled' } | { status: 'failed'; message: string };

/**
 * The shared sandbox a thread is in: null for a thread that is sandboxed on its own or not at all, and
 * undefined while the folders are not loaded, when the two kinds can't be told apart.
 */
export function sharedSandboxOf(
  groups: Pick<ChatGroupService, 'get' | 'loaded'>,
  chat: Pick<Chat, 'context_scope' | 'group_id'> | null | undefined,
): ChatGroup | null | undefined {
  if (!isSandboxed(chat) || !chat?.group_id) return null;
  const group = groups.get(chat.group_id);
  if (!group) return groups.loaded() ? null : undefined;
  return isSharedSandbox(group) ? group : null;
}

/**
 * Takes a thread out of its sandbox, after the owner confirms. One place for the header chip and the
 * Memories panel, so both show the same confirmation. A thread can leave a sandbox but never enter
 * one (docs/ARCHITECTURE_SUMMARY.md), so there is no opposite call. The saved chat is published so the
 * header, the sidebar and the panel update together.
 */
@Injectable({ providedIn: 'root' })
export class ThreadSandboxService {
  private readonly chatService = inject(ChatService);
  private readonly confirmation = inject(ConfirmationService);
  private readonly announcer = inject(AnnouncerService);
  private readonly context = inject(ContextPanelService);
  private readonly threadList = inject(ThreadListService);
  private readonly groups = inject(ChatGroupService);

  async leave(chat: Chat | null | undefined): Promise<LeaveSandboxResult> {
    if (!chat || !isSandboxed(chat)) return { status: 'cancelled' };
    // What leaving does depends on the kind of sandbox, so the owner isn't asked before that is known.
    if (chat.group_id && !this.groups.get(chat.group_id)) {
      await this.groups.load();
      if (this.groups.error()) return { status: 'failed', message: 'Could not check which sandbox this thread is in. Please try again.' };
    }
    const shared = sharedSandboxOf(this.groups, chat) ?? null;
    const confirmed = await this.confirmation.confirm({
      title: 'Remove from sandbox?',
      message: leaveMessage(shared),
      confirmText: 'Remove from sandbox',
      type: 'warning',
    });
    if (!confirmed) return { status: 'cancelled' };
    try {
      const updated = await firstValueFrom(this.chatService.patchChat(chat.id, { context_scope: 'account' }));
      this.context.publishThreadUpdate(updated);
      // The sidebar and Thread Manager read their own list; without this the row keeps its shield.
      this.threadList.applyChatUpdate(updated);
      // That counts the threads of the shared sandbox again only for a thread on its list.
      if (shared && !this.threadList.loadedThreads().some(thread => thread.id === chat.id)) void this.groups.load();
      this.announcer.announce('Removed from the sandbox. This thread can now use your memories, conversations and files.');
      return { status: 'left' };
    } catch (error) {
      return { status: 'failed', message: apiErrorMessage(error, 'Failed to remove the thread from the sandbox') };
    }
  }
}

function leaveMessage(shared: ChatGroup | null): string {
  const scratchpad = shared
    ? `The shared notes stay in “${shared.name}” for its other threads, and what this thread has already read from them comes along with it. From now on it uses the personality's own scratchpad.`
    : "The scratchpad this thread kept for itself is deleted; it uses the personality's scratchpad from now on.";
  return [
    ...(shared ? [`This thread also leaves the shared sandbox “${shared.name}”.`] : []),
    `${shared ? 'It' : 'This thread'} will be able to read your memories, other conversations, scratchpad and account-wide files, jobs, skills and personalities, and will use the full tool set. Everything said in it so far, by anyone who could talk to it, becomes part of what your personality learns from.`,
    scratchpad,
    "This can't be undone: a thread can only be sandboxed when it is created.",
  ].join(' ');
}
