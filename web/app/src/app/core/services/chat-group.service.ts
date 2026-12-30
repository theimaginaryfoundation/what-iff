import { HttpClient } from '@angular/common/http';
import { Injectable, computed, inject, signal } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { environment } from '../../../environments/environment';
import { ChatGroup, isSharedSandbox } from '../models/chat-group.model';
import { Chat, ContextScope } from '../models/chat.model';
import { apiErrorMessage } from '../utils/api-error.helpers';

/**
 * The account's folders and shared sandboxes (`/chat-groups`, ADR 0x069), kept once for every screen
 * that shows them. Which threads are in one is on the threads themselves (`Chat.group_id`); moving
 * them is ThreadListService's, and the dialogs are ThreadFoldersService's.
 */
@Injectable({ providedIn: 'root' })
export class ChatGroupService {
  private readonly http = inject(HttpClient);
  private readonly apiUrl = `${environment.apiUrl}/chat-groups`;

  private readonly list = signal<readonly ChatGroup[]>([]);
  /** Folders and shared sandboxes together, by name. */
  readonly groups = this.list.asReadonly();
  readonly folders = computed(() => this.list().filter(group => !isSharedSandbox(group)));
  readonly sharedSandboxes = computed(() => this.list().filter(isSharedSandbox));
  /** Whether the list was loaded at least once; until then a thread's group is not known to be gone. */
  readonly loaded = signal(false);
  /** Why the last load failed. A list loaded earlier stays. */
  readonly error = signal<string | null>(null);
  /** Whether the first load is over, however it went. */
  readonly settled = computed(() => this.loaded() || this.error() !== null);
  private readonly byId = computed(() => new Map(this.list().map(group => [group.id, group] as const)));

  /** Only the newest load's answer counts, so a slow older one cannot bring back a deleted folder. */
  private loadToken = 0;

  async load(): Promise<void> {
    const token = ++this.loadToken;
    try {
      const { results } = await firstValueFrom(this.http.get<{ results: ChatGroup[] }>(this.apiUrl));
      if (token !== this.loadToken) return;
      this.show(results ?? []);
      this.loaded.set(true);
      this.error.set(null);
    } catch (error) {
      if (token !== this.loadToken) return;
      console.error('[ChatGroups] Failed to load folders', error);
      this.error.set(apiErrorMessage(error, 'Failed to load folders'));
    }
  }

  get(id: string | null | undefined): ChatGroup | null {
    return (id && this.byId().get(id)) || null;
  }

  /** The folder or shared sandbox a thread is in; null for none, or for one that is not loaded. */
  groupOf(chat: Pick<Chat, 'group_id'> | null | undefined): ChatGroup | null {
    return this.get(chat?.group_id);
  }

  /**
   * The shared sandbox a thread is in: null for a thread in none, one sandboxed on its own included, and
   * undefined while the group it is in is not on the list, when the two can't be told apart.
   */
  sharedSandboxOf(chat: Pick<Chat, 'group_id'> | null | undefined): ChatGroup | null | undefined {
    if (!chat?.group_id) return null;
    const group = this.get(chat.group_id);
    if (!group) return undefined;
    return isSharedSandbox(group) ? group : null;
  }

  async create(name: string, scope: ContextScope): Promise<ChatGroup> {
    const created = await firstValueFrom(this.http.post<ChatGroup>(this.apiUrl, { name: name.trim(), context_scope: scope }));
    this.change([...this.list(), created]);
    return created;
  }

  /** Makes a shared sandbox around a sandboxed thread that is on its own; its notes become the shared ones. */
  async createAround(threadId: string, name: string): Promise<ChatGroup> {
    const body = { name: name.trim(), context_scope: 'sandbox', from_chat_id: threadId };
    const created = await firstValueFrom(this.http.post<ChatGroup>(this.apiUrl, body));
    this.change([...this.list(), created]);
    return created;
  }

  rename(id: string, name: string): Promise<ChatGroup> {
    return this.patch(id, { name: name.trim() });
  }

  /** Takes a folder or shared sandbox out of the sidebar, or puts it back, on every device. */
  setHidden(id: string, hidden: boolean): Promise<ChatGroup> {
    return this.patch(id, { hidden });
  }

  async delete(id: string): Promise<void> {
    await firstValueFrom(this.http.delete<void>(`${this.apiUrl}/${id}`));
    this.change(this.list().filter(group => group.id !== id));
  }

  /** On logout, so the next account never sees these. */
  clearCache(): void {
    this.loadToken++;
    this.list.set([]);
    this.loaded.set(false);
    this.error.set(null);
  }

  private async patch(id: string, patch: { name?: string; hidden?: boolean }): Promise<ChatGroup> {
    const updated = await firstValueFrom(this.http.patch<ChatGroup>(`${this.apiUrl}/${id}`, patch));
    this.change(this.list().map(group => (group.id === id ? updated : group)));
    return updated;
  }

  /** Shows a change made here, which is newer than any load still under way: that one's answer is dropped. */
  private change(groups: readonly ChatGroup[]): void {
    this.loadToken++;
    this.show(groups);
    // The dropped one was the first, so all the other folders are still missing.
    if (!this.loaded()) void this.load();
  }

  private show(groups: readonly ChatGroup[]): void {
    this.list.set([...groups].sort((a, b) => a.name.localeCompare(b.name, undefined, { sensitivity: 'base', numeric: true })));
  }
}
