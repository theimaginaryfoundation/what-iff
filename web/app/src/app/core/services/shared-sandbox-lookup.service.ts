import { Injectable, Signal, effect, inject, signal, untracked } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { ChatGroup } from '../models/chat-group.model';
import { Chat } from '../models/chat.model';
import { ChatGroupService } from './chat-group.service';
import { ChatService } from './chat.service';

/**
 * Which shared sandbox (ADR 0x069) a thread is in, for screens that hold only the thread's id: a
 * channel's binding, a checkpoint. Threads are read through the list, by id: that finds archived ones
 * too and, unlike `getChat`, does not make one the open thread.
 */
@Injectable({ providedIn: 'root' })
export class SharedSandboxLookupService {
  private readonly chats = inject(ChatService);
  private readonly groups = inject(ChatGroupService);

  /** The group each read thread is in, null for none. */
  private readonly groupIds = signal<ReadonlyMap<string, string | null>>(new Map());

  /** Reads the threads named here, and any named later, once each. Call it in an injection context. */
  follow(threadIds: Signal<readonly string[]>): void {
    const asked = new Set<string>();
    effect(() => {
      const ids = [...new Set(threadIds())].filter(id => !asked.has(id));
      if (ids.length === 0) return;
      ids.forEach(id => asked.add(id));
      untracked(() => void this.read(ids));
    });
  }

  /** A followed thread's shared sandbox: null for none, undefined while that is not known (not read yet, or the read failed). */
  of(threadId: string): ChatGroup | null | undefined {
    const groupId = this.groupIds().get(threadId);
    if (groupId === undefined || (groupId && !this.groups.get(groupId) && !this.groups.loaded())) return undefined;
    return this.groups.sharedSandboxOf({ group_id: groupId });
  }

  /** Loads the folders and shared sandboxes when one of these threads is in one that is not known yet. */
  async loadGroupsOf(threads: readonly Pick<Chat, 'group_id'>[]): Promise<void> {
    if (threads.some(thread => thread.group_id && !this.groups.get(thread.group_id))) await this.groups.load();
  }

  private async read(ids: readonly string[]): Promise<void> {
    try {
      const { results } = await firstValueFrom(this.chats.listChatsPage(1, ids.length, { ids: ids.join(',') }));
      await this.loadGroupsOf(results ?? []);
      const found = new Map((results ?? []).map(thread => [thread.id, thread.group_id ?? null] as const));
      this.groupIds.update(known => new Map([...known, ...ids.map(id => [id, found.get(id) ?? null] as const)]));
    } catch {
      // Not known, which `of` says.
    }
  }
}
