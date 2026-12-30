import { Injectable, OnDestroy, computed, inject, signal } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { Chat, ChatFilters, PatchChatRequest } from '../models/chat.model';
import { apiErrorMessage } from '../utils/api-error.helpers';
import { AgentJobService } from './agent-job.service';
import { ChatGroupService } from './chat-group.service';
import { ChatService } from './chat.service';
import { ThreadAutomation, ThreadAutomationSource } from './thread-automation-source';
import {
  PersonalityOption,
  ThreadFilterState,
  ThreadGroup,
  ThreadSort,
  ThreadSortDirection,
  applyThreadFilters,
  defaultThreadSortDirection,
  buildThreadGroups,
  SIDEBAR_RECENT_THREAD_LIMIT,
  forgetRecentOpenedThreadId,
  loadRecentOpenedThreadIds,
  recordRecentOpenedThreadId,
  uniquePersonalityOptions,
  uniqueTags,
} from '../../features/chat/helpers/thread-list.helpers';
import { ThreadJobSummary, loadThreadsWithJobs } from '../../features/chat/helpers/thread-jobs.helpers';
import { SelectionModel, SelectionState } from '../../shared/ui/helpers/selection-model';

/** Which threads {@link ThreadListService.refresh} loads (Thread Manager tabs). */
export type ThreadListScope = 'active' | 'archived' | 'jobs';

const QUERY_DEBOUNCE_MS = 220;
const LIST_PAGE_SIZE = 200;

@Injectable({ providedIn: 'root' })
export class ThreadListService implements OnDestroy {
  private readonly chatService = inject(ChatService);
  private readonly agentJobService = inject(AgentJobService);
  private readonly automationSource = inject(ThreadAutomationSource);
  private readonly chatGroups = inject(ChatGroupService);

  private readonly allThreads = signal<Chat[]>([]);
  /** Every loaded thread, ignoring the Thread Manager's search/tag filters (used by pickers). */
  readonly loadedThreads = this.allThreads.asReadonly();
  /** True when {@link ChatService.listAllChats} hit client-side total/page caps. */
  readonly listTruncated = signal(false);
  readonly loading = signal(false);
  /** Why the list could not be loaded, shown in place of the rows. */
  readonly error = signal<string | null>(null);
  /**
   * Why the last change to a thread failed; the loaded list is still good, so it is shown beside it.
   * Single-thread ops set a specific cause; bulk ops keep that when exactly one item fails,
   * and replace it with an aggregate count when multiple items fail.
   */
  readonly actionError = signal<string | null>(null);

  readonly query = signal('');
  readonly pinnedOnly = signal(false);
  readonly selectedTag = signal<string | null>(null);
  readonly selectedPersonalityId = signal<string | null>(null);
  /** The folder or shared sandbox the Thread Manager shows, null for all threads; see {@link setGroupFilter}. */
  readonly selectedGroupId = signal<string | null>(null);
  /** Mirrors app-sidebar personality filter chips (thread manager + list API). */
  readonly sidebarPersonalityFilterIds = signal<readonly string[]>([]);
  readonly sort = signal<ThreadSort>('recent');
  readonly sortDirection = signal<ThreadSortDirection>('desc');
  readonly activeThreadId = signal<string | null>(null);
  readonly recentOpenedIds = signal<string[]>(loadRecentOpenedThreadIds());
  /**
   * Opened threads the loaded list may not hold: the list covers one tab, so an archived thread the
   * user opened is not in it. The sidebar's recent list shows these too.
   */
  private readonly openedOutsideList = signal<ReadonlyMap<string, Chat>>(new Map());
  /** {@link openedOutsideList} entries that the loaded list does not already hold. */
  readonly openedThreadsOutsideList = computed(() => {
    const loaded = new Set(this.allThreads().map(thread => thread.id));
    return [...this.openedOutsideList().values()].filter(thread => !loaded.has(thread.id));
  });
  private restoredOpenedThreads = false;
  /** Which threads {@link refresh} loads: active, archived, or those with a scheduled job (either state). */
  readonly scope = signal<ThreadListScope>('active');
  /** True on the Thread Manager archived tab. */
  readonly showArchivedOnly = computed(() => this.scope() === 'archived');
  /** Scheduled jobs per thread id; populated only while {@link scope} is `jobs`. */
  readonly jobsByChatId = signal<ReadonlyMap<string, ThreadJobSummary>>(new Map());
  /** Non-job automations per thread id (see ThreadAutomationSource); populated only while {@link scope} is `jobs`. */
  readonly automationsByChatId = signal<ReadonlyMap<string, readonly ThreadAutomation[]>>(new Map());
  /** Thread Manager bulk-selection: ids checked in the table. */
  private readonly selection = new SelectionModel<string>();
  readonly selectedIds = this.selection.selectedIds;
  readonly selectedCount = this.selection.count;

  private queryTimer: ReturnType<typeof setTimeout> | null = null;
  /** Monotonically increases so a slow prior list request cannot overwrite a newer filter result. */
  private refreshGeneration = 0;
  /** The account has more threads than the list holds, so a folder's may be missing from it. */
  private readonly listIsPartial = signal(false);
  /** Whether the list holds every active thread the filters let through, so that one it lacks doesn't match them. */
  readonly holdsAllActive = computed(() => this.scope() === 'active' && !this.listIsPartial());
  /** A bulk change is running: its threads' folders are counted once, at its end. */
  private countsHeld = false;

  readonly tags = computed(() => uniqueTags(this.allThreads()));
  readonly personalities = computed<PersonalityOption[]>(() => uniquePersonalityOptions(this.allThreads()));

  readonly filteredThreads = computed(() => applyThreadFilters(this.allThreads(), this.filterState()));

  /** Loaded threads (current tab, ignoring filters) that still show an unread badge. */
  readonly unreadThreadCount = computed(() => this.allThreads().filter(thread => (thread.unread_count ?? 0) > 0).length);

  readonly groups = computed<ThreadGroup[]>(() => buildThreadGroups(this.filteredThreads()));
  readonly pinnedThreads = computed(() => this.filteredThreads().filter(thread => !!thread.is_favorite && !!thread.id));

  setActiveThreadId(threadId: string | null): void {
    this.activeThreadId.set(threadId);
    if (threadId) {
      this.recentOpenedIds.set(recordRecentOpenedThreadId(threadId));
    }
  }

  /**
   * Adopts a copy of a thread saved elsewhere (for example a sandbox change from the context panel),
   * so the sidebar and the Thread Manager show it without a reload. Only replaces a thread that is
   * already here; it never adds one, so it cannot put a thread on a tab it does not belong to.
   */
  applyChatUpdate(chat: Chat): void {
    if (!chat.id) return;
    const known = this.allThreads().find(item => item.id === chat.id);
    if (known) {
      this.allThreads.set(this.allThreads().map(item => (item.id === chat.id ? { ...item, ...chat } : item)));
    }
    const outside = this.openedOutsideList();
    if (outside.has(chat.id)) this.openedOutsideList.set(new Map(outside).set(chat.id, chat));
    if (!known || (known.group_id ?? null) !== (chat.group_id ?? null)) this.countGroups(chat, known ?? {});
  }

  /** Puts a thread that was just created on the list, so its folder and the sidebar show it at once. */
  addThread(chat: Chat): void {
    if (!chat.id || this.allThreads().some(item => item.id === chat.id)) return;
    this.countGroups(chat);
    if (this.scope() === 'active') this.allThreads.set([chat, ...this.allThreads()]);
  }

  /**
   * After a folder or shared sandbox was deleted: its threads are still there, in no group. Those of a
   * shared sandbox stay sandboxed.
   */
  forgetGroup(groupId: string): void {
    const ungroup = (chat: Chat): Chat => (chat.group_id === groupId ? { ...chat, group_id: null } : chat);
    this.allThreads.set(this.allThreads().map(ungroup));
    this.openedOutsideList.set(new Map([...this.openedOutsideList()].map(([id, chat]) => [id, ungroup(chat)])));
    if (this.selectedGroupId() === groupId) this.setGroupFilter(null);
  }

  /**
   * Keeps an opened archived thread (or one restored from the archive after being opened) for the
   * sidebar's recent list. Other threads come from the loaded list.
   */
  rememberOpenedThread(chat: Chat): void {
    if (!chat.id) return;
    const known = this.openedOutsideList();
    if (!chat.archived && !known.has(chat.id)) return;
    this.openedOutsideList.set(new Map(known).set(chat.id, chat));
  }

  /**
   * After a reload the opened archived threads are not in memory, but their ids are still in the
   * recent-opened list. Fetches the ones the recent list would show (once per session) that the
   * loaded list lacks; a thread that no longer loads is dropped from the recent-opened ids.
   */
  private async restoreOpenedThreads(): Promise<void> {
    if (this.restoredOpenedThreads) return;
    this.restoredOpenedThreads = true;
    const loaded = new Set(this.allThreads().map(thread => thread.id));
    const missing = this.recentOpenedIds()
      .slice(0, SIDEBAR_RECENT_THREAD_LIMIT)
      .filter(id => !loaded.has(id) && !this.openedOutsideList().has(id));
    await Promise.all(
      missing.map(async id => {
        try {
          this.rememberOpenedThread(await firstValueFrom(this.chatService.getChat(id)));
        } catch {
          this.recentOpenedIds.set(forgetRecentOpenedThreadId(id));
        }
      }),
    );
  }

  /** Switches list API scope between active and archived threads and reloads. */
  setArchivedPanelOnly(archived: boolean): void {
    this.setScope(archived ? 'archived' : 'active');
  }

  /** Switches which threads the list loads (Thread Manager tab) and reloads. */
  setScope(scope: ThreadListScope): void {
    this.clearSelection();
    if (this.scope() === scope) {
      return;
    }
    this.scope.set(scope);
    void this.refresh();
  }

  toggleSelected(id: string): void {
    this.selection.toggle(id);
  }

  setAllSelected(ids: readonly string[], selected: boolean): void {
    this.selection.setAll(ids, selected);
  }

  clearSelection(): void {
    this.selection.clear();
  }

  /** Selection state of the given (visible) ids, for the header select-all checkbox. */
  selectionState(ids: readonly string[]): SelectionState {
    return this.selection.stateOf(ids);
  }

  /**
   * Marks every thread the user owns as read (archived included) in one server call.
   * The server update is all-or-nothing, so badges are cleared only after it succeeds;
   * on failure the error propagates and every badge is left as it was.
   * @returns how many messages the server flipped from unread to read
   */
  async markAllRead(): Promise<number> {
    const response = await firstValueFrom(this.chatService.markAllChatsRead());
    this.allThreads.update(threads => threads.map(t => ((t.unread_count ?? 0) > 0 ? { ...t, unread_count: 0 } : t)));
    return response.updated_count;
  }

  /** Clears local unread badge for a thread (e.g. after mark-read); does not hit the API. */
  clearUnreadForThread(threadId: string): void {
    this.allThreads.update(threads => threads.map(t => (t.id === threadId ? { ...t, unread_count: 0 } : t)));
  }

  /**
   * Thread Manager column header click: picking the active column flips its direction, picking
   * another column sorts by it in that column's default direction. Sorting is client-side over the
   * loaded list, so it needs no reload.
   */
  toggleSort(sort: ThreadSort): void {
    if (this.sort() === sort) {
      this.sortDirection.update(direction => (direction === 'asc' ? 'desc' : 'asc'));
      return;
    }
    this.sort.set(sort);
    this.sortDirection.set(defaultThreadSortDirection(sort));
  }

  setQuery(query: string): void {
    this.query.set(query);
    if (this.queryTimer) clearTimeout(this.queryTimer);
    this.queryTimer = setTimeout(() => {
      this.queryTimer = null;
      void this.refresh();
    }, QUERY_DEBOUNCE_MS);
  }

  /** Shows starred threads only, or all again. The list holds what the server returned for the filters, so it reloads. */
  setPinnedOnly(pinnedOnly: boolean): void {
    this.pinnedOnly.set(pinnedOnly);
    void this.refresh();
  }

  /** Shows one personality's threads, or everyone's with null. Reloads, as {@link setPinnedOnly} does. */
  setPersonalityFilter(personalityId: string | null): void {
    this.selectedPersonalityId.set(personalityId);
    void this.refresh();
  }

  /**
   * Shows one folder's or shared sandbox's threads in the Thread Manager, or all with null. The loaded
   * list is narrowed on screen, because the sidebar's folders read the same list; only when the list
   * does not hold every thread is the server asked for the folder's too.
   */
  setGroupFilter(groupId: string | null): void {
    if (this.selectedGroupId() === groupId) return;
    this.clearSelection();
    this.selectedGroupId.set(groupId);
    if (this.listIsPartial()) void this.refresh();
  }

  clearFilters(): void {
    this.query.set('');
    this.selectedGroupId.set(null);
    this.pinnedOnly.set(false);
    this.selectedTag.set(null);
    this.selectedPersonalityId.set(null);
    this.sidebarPersonalityFilterIds.set([]);
    this.sort.set('recent');
    this.sortDirection.set(defaultThreadSortDirection('recent'));
    this.clearSelection();
    void this.refresh();
  }

  /** Synced from the left sidebar personality filter while browsing threads. */
  setSidebarPersonalityFilter(ids: readonly string[]): void {
    const normalized = [...ids];
    this.sidebarPersonalityFilterIds.set(normalized);
    const tableFilter = normalized.length === 1 ? normalized[0] : null;
    const tableChanged = this.selectedPersonalityId() !== tableFilter;
    if (tableChanged) {
      this.selectedPersonalityId.set(tableFilter);
    }
    if (tableChanged || normalized.length !== 1) {
      void this.refresh();
    }
  }

  /**
   * Reloads threads for the current filters. Older in-flight requests are
   * discarded so slower responses cannot replace newer filter results.
   */
  async refresh(): Promise<void> {
    const generation = ++this.refreshGeneration;
    this.clearSelection();
    this.loading.set(true);
    this.error.set(null);
    this.actionError.set(null);
    try {
      const query = this.query().trim();
      const filters: ChatFilters = {};
      if (query) filters.search = query;
      if (this.selectedTag()) filters.tag = this.selectedTag()!;
      if (this.selectedPersonalityId()) filters.personality_id = this.selectedPersonalityId()!;
      if (this.pinnedOnly()) filters.is_favorite = true;
      if (this.scope() === 'jobs') {
        const result = await loadThreadsWithJobs(
          {
            listAgentJobs: (page, limit) => this.agentJobService.listAgentJobs(page, limit),
            listAllChats: (limit, chatFilters) => this.chatService.listAllChats(limit, chatFilters),
            listAutomations: () => this.automationSource.list(),
          },
          filters,
        );
        if (generation !== this.refreshGeneration) return;
        this.jobsByChatId.set(result.jobsByChatId);
        this.automationsByChatId.set(result.automationsByChatId);
        this.allThreads.set(result.chats);
        this.listTruncated.set(result.truncated);
        // These are asked for by id, so none of a folder's is missing.
        this.listIsPartial.set(false);
        return;
      }
      if (this.showArchivedOnly()) filters.archived = true;
      const response = await firstValueFrom(
        this.chatService.listAllChats(LIST_PAGE_SIZE, Object.keys(filters).length ? filters : undefined),
      );
      if (generation !== this.refreshGeneration) return;
      let { chats, truncated } = response;
      this.listIsPartial.set(truncated);
      // Read only now: a folder chosen while the list was on its way did not ask for its own.
      const groupId = this.selectedGroupId();
      if (truncated && groupId) {
        // The folder on screen may have threads beyond what the list holds, so its own are added. The rest
        // stays, because the sidebar's folders read the same list.
        const folder = await firstValueFrom(this.chatService.listAllChats(LIST_PAGE_SIZE, { ...filters, group_id: groupId }));
        if (generation !== this.refreshGeneration) return;
        chats = [...new Map([...chats, ...folder.chats].map(chat => [chat.id, chat] as const)).values()];
        truncated = folder.truncated;
      }
      this.jobsByChatId.set(new Map());
      this.automationsByChatId.set(new Map());
      this.allThreads.set(chats);
      this.listTruncated.set(truncated);
      if (this.scope() === 'active' && Object.keys(filters).length === 0) {
        void this.restoreOpenedThreads();
      }
    } catch (error) {
      if (generation !== this.refreshGeneration) return;
      this.error.set(apiErrorMessage(error, 'Failed to load threads'));
    } finally {
      if (generation === this.refreshGeneration) {
        this.loading.set(false);
        this.loadUnknownGroups();
      }
    }
  }

  async renameThread(thread: Chat, name: string): Promise<void> {
    const trimmedName = name.trim();
    if (!trimmedName || trimmedName === thread.name) return;
    await this.optimisticPatch(thread, { name: trimmedName });
  }

  async togglePinned(thread: Chat): Promise<void> {
    await this.optimisticPatch(thread, { is_favorite: !thread.is_favorite });
  }

  /** @returns whether the server accepted the patch */
  async setTags(thread: Chat, tags: string[]): Promise<boolean> {
    return this.optimisticPatch(thread, { tags });
  }

  /**
   * Moves a thread to a folder, or out of its folder with null. The server refuses a shared sandbox,
   * which a thread can be neither moved into nor out of.
   * @returns whether the server accepted the move
   */
  async moveThread(thread: Chat, groupId: string | null): Promise<boolean> {
    const current = this.threadsById([thread.id])[0] ?? thread;
    if ((current.group_id ?? null) === groupId) return true;
    if (!(await this.optimisticPatch(thread, { group_id: groupId ?? '' }))) return false;
    this.countGroups(thread, { group_id: groupId });
    return true;
  }

  /** @returns whether the server accepted the archive change */
  async setThreadArchived(thread: Chat, archived: boolean): Promise<boolean> {
    this.actionError.set(null);
    const snapshot = this.allThreads();
    const scope = this.scope();
    // The Jobs tab lists threads in either state, so archiving there only flips the flag.
    const removeFromList = (scope === 'active' && archived) || (scope === 'archived' && !archived);
    if (removeFromList) {
      this.allThreads.set(snapshot.filter(item => item.id !== thread.id));
    } else {
      this.allThreads.set(
        snapshot.map(item => (item.id === thread.id ? { ...item, archived, updated_at: new Date().toISOString() } : item)),
      );
    }
    try {
      const updated = await firstValueFrom(this.chatService.patchChat(thread.id, { archived }));
      if (!removeFromList) {
        this.allThreads.set(this.allThreads().map(item => (item.id === updated.id ? updated : item)));
      }
      // A recently opened thread stays in the sidebar's recent list when it moves in or out of the archive.
      if (this.recentOpenedIds().includes(updated.id)) this.rememberOpenedThread(updated);
      this.countGroups(thread);
      return true;
    } catch (error) {
      this.allThreads.set(snapshot);
      this.actionError.set(apiErrorMessage(error, 'Failed to update thread'));
      console.error(`[ThreadList] Failed to update archive for thread ${thread.id}`, error);
      return false;
    }
  }

  /** @returns whether the server accepted the delete */
  async deleteThread(thread: Chat): Promise<boolean> {
    this.actionError.set(null);
    const snapshot = this.allThreads();
    this.allThreads.set(snapshot.filter(item => item.id !== thread.id));
    try {
      await firstValueFrom(this.chatService.deleteChat(thread.id));
      if (this.openedOutsideList().has(thread.id)) {
        const next = new Map(this.openedOutsideList());
        next.delete(thread.id);
        this.openedOutsideList.set(next);
      }
      this.countGroups(thread);
      return true;
    } catch (error) {
      this.allThreads.set(snapshot);
      this.actionError.set(apiErrorMessage(error, 'Failed to delete thread'));
      console.error(`[ThreadList] Failed to delete thread ${thread.id}`, error);
      return false;
    }
  }

  /**
   * Best-effort bulk delete: sequential (avoids optimistic-list races).
   * Per-thread failures are logged in {@link deleteThread}; processing continues.
   * Leaves the specific {@link actionError} when one item fails; sets an aggregate count when several fail.
   */
  async bulkDelete(ids: readonly string[]): Promise<void> {
    await this.changeEach(ids, 'delete', thread => this.deleteThread(thread));
  }

  /**
   * Best-effort bulk archive/restore: sequential for optimistic-list safety.
   * Per-thread failures are logged in {@link setThreadArchived}; processing continues.
   * Leaves the specific {@link actionError} when one item fails; sets an aggregate count when several fail.
   */
  async bulkSetArchived(ids: readonly string[], archived: boolean): Promise<void> {
    await this.changeEach(ids, archived ? 'archive' : 'restore', thread => this.setThreadArchived(thread, archived));
  }

  /**
   * Best-effort bulk personality assign: sequential for optimistic-list safety.
   * Per-thread failures are logged in {@link optimisticPatch}; processing continues.
   * Leaves the specific {@link actionError} when one item fails; sets an aggregate count when several fail.
   */
  async bulkAssignPersonality(ids: readonly string[], personalityId: string): Promise<void> {
    await this.changeEach(ids, 'update personality on', thread => this.optimisticPatch(thread, { personality_id: personalityId }));
  }

  /**
   * Best-effort move of threads to a folder (null: out of their folders), like {@link bulkAssignPersonality}.
   * Takes the threads themselves, because the sidebar also moves opened threads the loaded list lacks.
   */
  async bulkMove(threads: readonly Chat[], groupId: string | null): Promise<void> {
    await this.changeThreads(threads, 'move', thread => this.moveThread(thread, groupId));
  }

  /** Runs one change per thread. Each change clears {@link actionError}, so the outcome is set once all have run. */
  private async changeEach(ids: readonly string[], action: string, change: (thread: Chat) => Promise<boolean>): Promise<void> {
    await this.changeThreads(this.threadsById(ids), action, change);
  }

  private async changeThreads(threads: readonly Chat[], action: string, change: (thread: Chat) => Promise<boolean>): Promise<void> {
    let failed = 0;
    let cause: string | null = null;
    this.actionError.set(null);
    this.countsHeld = true;
    for (const thread of threads) {
      if (await change(thread)) continue;
      failed++;
      cause = this.actionError();
    }
    this.countsHeld = false;
    const ids = threads.map(thread => thread.id);
    this.countGroups(...threads, ...this.threadsById(ids));
    this.actionError.set(failed > 1 ? `Failed to ${action} ${failed} of ${threads.length} threads` : cause);
    this.setAllSelected(ids, false);
  }

  /** Loads the folders again when a listed thread is in one made elsewhere since, on another device for example. */
  private loadUnknownGroups(): void {
    if (!this.chatGroups.loaded()) return;
    if (this.allThreads().some(thread => thread.group_id && !this.chatGroups.get(thread.group_id))) void this.chatGroups.load();
  }

  /** Counts the folders again after a change to these threads, when any of them is in one. */
  private countGroups(...threads: Pick<Chat, 'group_id'>[]): void {
    if (!this.countsHeld && threads.some(thread => thread.group_id)) void this.chatGroups.load();
  }

  /** The threads as they are now, opened ones the loaded list lacks included. */
  private threadsById(ids: readonly string[]): Chat[] {
    const byId = new Map([...this.openedOutsideList().values(), ...this.allThreads()].map(thread => [thread.id, thread] as const));
    return ids.map(id => byId.get(id)).filter((thread): thread is Chat => !!thread);
  }

  async unpinAll(): Promise<void> {
    const pinned = this.pinnedThreads();
    for (const thread of pinned) {
      if (!thread.is_favorite) continue;
      await this.optimisticPatch(thread, { is_favorite: false });
    }
  }

  ngOnDestroy(): void {
    if (this.queryTimer) clearTimeout(this.queryTimer);
  }

  private filterState(): ThreadFilterState {
    return {
      query: this.query(),
      pinnedOnly: this.pinnedOnly(),
      selectedTag: this.selectedTag(),
      selectedPersonalityId: this.selectedPersonalityId(),
      sidebarPersonalityIds: this.sidebarPersonalityFilterIds(),
      sort: this.sort(),
      sortDirection: this.sortDirection(),
      activeThreadId: this.activeThreadId(),
    };
  }

  private async optimisticPatch(thread: Chat, patch: PatchChatRequest): Promise<boolean> {
    this.actionError.set(null);
    const snapshot = this.allThreads();
    const optimistic = mergePatch(thread, patch);
    this.allThreads.set(snapshot.map(item => (item.id === thread.id ? optimistic : item)));
    try {
      const saved = await firstValueFrom(this.chatService.patchChat(thread.id, patch));
      // The answer to a change doesn't count unread messages: it always says 0.
      const withUnread = (known: Chat): Chat => ({ ...saved, unread_count: known.unread_count });
      this.allThreads.set(this.allThreads().map(item => (item.id === saved.id ? withUnread(item) : item)));
      const opened = this.openedOutsideList().get(saved.id);
      if (opened) this.rememberOpenedThread(withUnread(opened));
      return true;
    } catch (error) {
      this.allThreads.set(snapshot);
      this.actionError.set(apiErrorMessage(error, 'Failed to update thread'));
      console.error(`[ThreadList] Failed to patch thread ${thread.id}`, error);
      return false;
    }
  }
}

function mergePatch(thread: Chat, patch: PatchChatRequest): Chat {
  return {
    ...thread,
    ...(patch.name !== undefined ? { name: patch.name } : {}),
    ...(patch.tags !== undefined ? { tags: patch.tags } : {}),
    ...(patch.is_favorite !== undefined ? { is_favorite: patch.is_favorite } : {}),
    ...(patch.archived !== undefined ? { archived: patch.archived } : {}),
    ...(patch.group_id !== undefined ? { group_id: patch.group_id || null } : {}),
    updated_at: new Date().toISOString(),
  };
}
