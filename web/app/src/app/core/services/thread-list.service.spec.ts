import type { MockedObject } from 'vitest';
import { TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { signal } from '@angular/core';
import { of, Subject, throwError } from 'rxjs';

import { AgentJobService } from './agent-job.service';
import { ChatGroupService } from './chat-group.service';
import { ChatService } from './chat.service';
import { ThreadListService } from './thread-list.service';
import { Chat, PatchChatRequest } from '../models/chat.model';
import { clearRecentOpenedThreadIds } from '../../features/chat/helpers/thread-list.helpers';

function makeChat(overrides: Partial<Chat> = {}): Chat {
  return {
    id: 'chat-id',
    user_id: 'user-1',
    name: 'Thread',
    created_at: '2026-04-01T00:00:00Z',
    updated_at: '2026-04-01T00:00:00Z',
    ...overrides,
  };
}

describe('ThreadListService', () => {
  let service: ThreadListService;
  let chatService: Pick<MockedObject<ChatService>, 'listAllChats' | 'patchChat' | 'deleteChat' | 'markAllChatsRead' | 'getChat'>;

  let agentJobService: { listAgentJobs: ReturnType<typeof vi.fn> };
  let chatGroups: { load: ReturnType<typeof vi.fn>; get: ReturnType<typeof vi.fn>; loaded: ReturnType<typeof vi.fn> };

  beforeEach(() => {
    clearRecentOpenedThreadIds();
    chatGroups = { load: vi.fn().mockResolvedValue(undefined), get: vi.fn().mockReturnValue(null), loaded: vi.fn().mockReturnValue(false) };
    agentJobService = { listAgentJobs: vi.fn().mockReturnValue(of({ results: [], total_count: 0, page: 1 })) };
    chatService = {
      listAllChats: vi.fn().mockName('ChatService.listAllChats'),
      patchChat: vi.fn().mockName('ChatService.patchChat'),
      deleteChat: vi.fn().mockName('ChatService.deleteChat'),
      markAllChatsRead: vi.fn().mockName('ChatService.markAllChatsRead'),
      getChat: vi.fn().mockName('ChatService.getChat'),
    } as unknown as Pick<MockedObject<ChatService>, 'listAllChats' | 'patchChat' | 'deleteChat' | 'markAllChatsRead' | 'getChat'>;
    chatService.listAllChats.mockReturnValue(
      of({
        chats: [makeChat({ id: 'a', name: 'Alpha' }), makeChat({ id: 'b', name: 'Bravo' })],
        truncated: false,
      }),
    );
    chatService.patchChat.mockImplementation((id: string, patch: PatchChatRequest) => of(makeChat({ id, ...(patch as Partial<Chat>) })));
    chatService.deleteChat.mockReturnValue(of(void 0));

    TestBed.configureTestingModule({
      providers: [
        provideZonelessChangeDetection(),
        ThreadListService,
        { provide: ChatService, useValue: chatService },
        { provide: AgentJobService, useValue: agentJobService },
        { provide: ChatGroupService, useValue: chatGroups },
      ],
    });
    service = TestBed.inject(ThreadListService);
  });

  it('debounces query-triggered refresh', async () => {
    service.setQuery('alp');
    expect(chatService.listAllChats).not.toHaveBeenCalled();
    await new Promise(resolve => setTimeout(resolve, 240));
    expect(chatService.listAllChats).toHaveBeenCalled();
  });

  it('keeps the newest refresh result when an earlier request resolves last', async () => {
    const older = new Subject<{ chats: Chat[]; truncated: boolean }>();
    const newer = new Subject<{ chats: Chat[]; truncated: boolean }>();
    chatService.listAllChats.mockReturnValueOnce(older).mockReturnValueOnce(newer);

    const olderRefresh = service.refresh();
    const newerRefresh = service.refresh();
    newer.next({ chats: [makeChat({ id: 'new', name: 'New result' })], truncated: false });
    newer.complete();
    await newerRefresh;

    older.next({ chats: [makeChat({ id: 'old', name: 'Stale result' })], truncated: false });
    older.complete();
    await olderRefresh;

    expect(service.filteredThreads().map(thread => thread.id)).toEqual(['new']);
    expect(service.loading()).toBe(false);
  });

  it('optimistically toggles pin and keeps server value', async () => {
    await service.refresh();
    const thread = service.filteredThreads()[0];

    await service.togglePinned(thread);

    expect(chatService.patchChat).toHaveBeenCalledWith(thread.id, { is_favorite: true });
    expect(service.filteredThreads()[0].is_favorite).toBe(true);
  });

  it('keeps the unread badge through a change, whose answer never counts unread messages', async () => {
    chatService.listAllChats.mockReturnValue(of({ chats: [makeChat({ id: 'a', unread_count: 3 })], truncated: false }));
    chatService.patchChat.mockReturnValue(of(makeChat({ id: 'a', is_favorite: true, unread_count: 0 })));
    await service.refresh();

    await service.togglePinned(service.loadedThreads()[0]);
    expect(service.loadedThreads()[0]).toMatchObject({ is_favorite: true, unread_count: 3 });
  });

  it('adopts a thread saved elsewhere, and never adds one it does not hold', async () => {
    await service.refresh();

    service.applyChatUpdate(makeChat({ id: 'a', name: 'Alpha', context_scope: 'account' }));
    service.applyChatUpdate(makeChat({ id: 'z', name: 'Not listed' }));

    expect(service.loadedThreads().find(t => t.id === 'a')?.context_scope).toBe('account');
    expect(service.loadedThreads().map(t => t.id)).toEqual(['a', 'b']);
  });

  describe('folders', () => {
    /** As the server keeps a chat: '' takes it out of its folder. */
    const saveChat = (id: string, patch: PatchChatRequest) =>
      of(makeChat({ id, ...(patch as Partial<Chat>), group_id: patch.group_id || null }));

    beforeEach(() => {
      chatService.patchChat.mockImplementation(saveChat);
    });

    it('moves threads in and out and counts the folders once', async () => {
      await service.refresh();
      chatGroups.load.mockClear();

      await service.bulkMove(service.loadedThreads(), 'garden');
      expect(chatService.patchChat).toHaveBeenCalledWith('a', { group_id: 'garden' });
      expect(service.loadedThreads().map(t => t.group_id)).toEqual(['garden', 'garden']);
      expect(chatGroups.load).toHaveBeenCalledTimes(1);

      await service.moveThread(service.loadedThreads()[0], null);
      expect(chatService.patchChat).toHaveBeenLastCalledWith('a', { group_id: '' });
      expect(service.loadedThreads().map(t => t.group_id)).toEqual([null, 'garden']);
      expect(chatGroups.load).toHaveBeenCalledTimes(2);
    });

    it('asks nothing of the server for a thread that is already there, so a move can be tried again', async () => {
      await service.refresh();
      chatService.patchChat.mockImplementation((id, patch) => (id === 'a' ? throwError(() => new Error('busy')) : saveChat(id, patch)));
      vi.spyOn(console, 'error').mockReturnValue(undefined);
      const threads = service.loadedThreads();

      await service.bulkMove(threads, 'garden');
      expect(service.actionError()).toBe('busy');
      expect(service.loadedThreads().map(t => t.group_id ?? null)).toEqual([null, 'garden']);

      chatService.patchChat.mockClear();
      chatService.patchChat.mockImplementation(saveChat);
      await service.bulkMove(threads, 'garden');
      expect(chatService.patchChat).toHaveBeenCalledTimes(1);
      expect(service.actionError()).toBeNull();
    });

    it('counts the folder that an opened archived thread moves to', async () => {
      await service.refresh();
      const archived = makeChat({ id: 'old', archived: true });
      service.rememberOpenedThread(archived);
      await service.bulkMove([archived], 'garden');
      expect(service.openedThreadsOutsideList()[0].group_id).toBe('garden');
      expect(chatGroups.load).toHaveBeenCalledTimes(1);

      chatService.patchChat.mockClear();
      await service.bulkMove([archived], 'garden');
      expect(chatService.patchChat).not.toHaveBeenCalled();
    });

    it('keeps the threads of a deleted folder, outside any', async () => {
      await service.refresh();
      await service.moveThread(service.loadedThreads()[0], 'garden');
      service.setGroupFilter('garden');

      service.forgetGroup('garden');

      expect(service.loadedThreads().map(t => [t.id, t.group_id ?? null])).toEqual([
        ['a', null],
        ['b', null],
      ]);
      expect(service.selectedGroupId()).toBeNull();
    });

    it('narrows the loaded list on screen, and asks the server only when the list is cut off', async () => {
      await service.refresh();
      chatService.listAllChats.mockClear();
      service.setGroupFilter('garden');
      expect(chatService.listAllChats).not.toHaveBeenCalled();

      // The sidebar reads the same list, so the folder's own threads come on top of the others.
      chatService.listAllChats.mockImplementation((_, filters) =>
        of(
          filters?.group_id
            ? { chats: [makeChat({ id: 'a', group_id: 'garden' }), makeChat({ id: 'old', group_id: 'garden' })], truncated: false }
            : { chats: [makeChat({ id: 'a', group_id: 'garden' }), makeChat({ id: 'b' })], truncated: true },
        ),
      );
      await service.refresh();
      expect(chatService.listAllChats).toHaveBeenLastCalledWith(200, { group_id: 'garden' });
      expect(service.loadedThreads().map(t => t.id)).toEqual(['a', 'b', 'old']);
      expect(service.listTruncated()).toBe(false);
      expect(service.loading()).toBe(false);

      service.setGroupFilter(null);
      await new Promise(resolve => setTimeout(resolve, 0));
      expect(chatService.listAllChats).toHaveBeenLastCalledWith(200, undefined);
    });

    it('asks for the threads of a folder that was chosen while a cut-off list was on its way', async () => {
      const list = new Subject<{ chats: Chat[]; truncated: boolean }>();
      chatService.listAllChats.mockReturnValueOnce(list);
      const refreshing = service.refresh();
      service.setGroupFilter('garden');
      chatService.listAllChats.mockReturnValue(of({ chats: [makeChat({ id: 'old', group_id: 'garden' })], truncated: false }));
      list.next({ chats: [makeChat({ id: 'a' })], truncated: true });
      list.complete();
      await refreshing;
      expect(chatService.listAllChats).toHaveBeenLastCalledWith(200, { group_id: 'garden' });
      expect(service.loadedThreads().map(t => t.id)).toEqual(['a', 'old']);
      expect(service.holdsAllActive()).toBe(false);

      // The threads with jobs are all there, so choosing among them asks for nothing.
      service.setScope('jobs');
      await vi.waitFor(() => expect(service.loading()).toBe(false));
      chatService.listAllChats.mockClear();
      service.setGroupFilter(null);
      expect(chatService.listAllChats).not.toHaveBeenCalled();
      expect(service.loading()).toBe(false);
    });

    it('loads the folders again for one made on another device', async () => {
      chatService.listAllChats.mockReturnValue(of({ chats: [makeChat({ id: 'a', group_id: 'elsewhere' })], truncated: false }));
      await service.refresh();
      expect(chatGroups.load).not.toHaveBeenCalled();

      chatGroups.loaded.mockReturnValue(true);
      await service.refresh();
      expect(chatGroups.load).toHaveBeenCalledTimes(1);

      chatGroups.get.mockReturnValue({ id: 'elsewhere' });
      await service.refresh();
      expect(chatGroups.load).toHaveBeenCalledTimes(1);
    });

    it('lists a thread that was just created, once', async () => {
      await service.refresh();
      service.addThread(makeChat({ id: 'c', group_id: 'garden' }));
      service.addThread(makeChat({ id: 'c', group_id: 'garden' }));
      expect(service.loadedThreads().map(t => t.id)).toEqual(['c', 'a', 'b']);
      expect(chatGroups.load).toHaveBeenCalledTimes(1);

      service.setScope('archived');
      service.addThread(makeChat({ id: 'd', group_id: 'garden' }));
      expect(service.loadedThreads().map(t => t.id)).not.toContain('d');
      expect(chatGroups.load).toHaveBeenCalledTimes(2);
    });
  });

  it('rolls back optimistic delete on failure', async () => {
    await service.refresh();
    chatService.deleteChat.mockReturnValue(throwError(() => new Error('boom')));
    const thread = service.filteredThreads()[0];
    vi.spyOn(console, 'error').mockReturnValue(undefined);

    const ok = await service.deleteThread(thread);

    expect(ok).toBe(false);
    expect(service.filteredThreads().length).toBe(2);
    expect(service.actionError()).toContain('boom');
    expect(console.error).toHaveBeenCalledWith(expect.stringMatching(/Failed to delete thread a/), expect.any(Error));
  });

  it('bulkDelete continues after a per-thread failure', async () => {
    await service.refresh();
    service.setAllSelected(['a', 'b'], true);
    chatService.deleteChat.mockImplementation((id: string) => {
      if (id === 'a') return throwError(() => new Error('delete a failed'));
      return of(void 0);
    });
    vi.spyOn(console, 'error').mockReturnValue(undefined);

    await service.bulkDelete(['a', 'b']);

    expect(chatService.deleteChat).toHaveBeenCalledWith('a');
    expect(chatService.deleteChat).toHaveBeenCalledWith('b');
    expect(service.filteredThreads().map(t => t.id)).toEqual(['a']);
    expect(service.selectedIds().size).toBe(0);
    expect(service.actionError()).toContain('delete a failed');
    expect(console.error).toHaveBeenCalledWith(expect.stringMatching(/Failed to delete thread a/), expect.any(Error));
  });

  it('bulkSetArchived continues after a per-thread failure', async () => {
    await service.refresh();
    service.setAllSelected(['a', 'b'], true);
    chatService.patchChat.mockImplementation((id: string, patch: PatchChatRequest) => {
      if (id === 'a') return throwError(() => new Error('archive a failed'));
      return of(makeChat({ id, ...(patch as Partial<Chat>) }));
    });
    vi.spyOn(console, 'error').mockReturnValue(undefined);

    await service.bulkSetArchived(['a', 'b'], true);

    expect(chatService.patchChat).toHaveBeenCalledWith('a', { archived: true });
    expect(chatService.patchChat).toHaveBeenCalledWith('b', { archived: true });
    expect(service.filteredThreads().map(t => t.id)).toEqual(['a']);
    expect(service.selectedIds().size).toBe(0);
    expect(service.actionError()).toContain('archive a failed');
    expect(console.error).toHaveBeenCalledWith(expect.stringMatching(/Failed to update archive for thread a/), expect.any(Error));
  });

  it('bulkAssignPersonality continues after a per-thread failure', async () => {
    await service.refresh();
    service.setAllSelected(['a', 'b'], true);
    chatService.patchChat.mockImplementation((id: string, patch: PatchChatRequest) => {
      if (id === 'a') return throwError(() => new Error('personality a failed'));
      return of(makeChat({ id, ...(patch as Partial<Chat>) }));
    });
    vi.spyOn(console, 'error').mockReturnValue(undefined);

    await service.bulkAssignPersonality(['a', 'b'], 'nova');

    expect(chatService.patchChat).toHaveBeenCalledWith('a', { personality_id: 'nova' });
    expect(chatService.patchChat).toHaveBeenCalledWith('b', { personality_id: 'nova' });
    expect(service.filteredThreads().find(t => t.id === 'b')?.personality_id).toBe('nova');
    expect(service.selectedIds().size).toBe(0);
    expect(service.actionError()).toContain('personality a failed');
    expect(console.error).toHaveBeenCalledWith(expect.stringMatching(/Failed to patch thread a/), expect.any(Error));
  });

  it('reports a failed change apart from a failed load, and clears it on the next change', async () => {
    await service.refresh();
    vi.spyOn(console, 'error').mockReturnValue(undefined);
    chatService.patchChat.mockReturnValueOnce(throwError(() => new Error('offline')));
    await service.togglePinned(service.filteredThreads()[0]);
    expect(service.actionError()).toBe('offline');
    expect(service.error()).toBeNull();

    await service.togglePinned(service.filteredThreads()[0]);
    expect(service.actionError()).toBeNull();
  });

  it('brings every thread back when a filter that was sent to the server is turned off', async () => {
    const all = [
      makeChat({ id: 'a', is_favorite: true, personality_id: 'x' }),
      makeChat({ id: 'b', personality_id: 'x' }),
      makeChat({ id: 'c', personality_id: 'y' }),
    ];
    chatService.listAllChats.mockImplementation((_limit?: number, filters?: { is_favorite?: boolean; personality_id?: string }) =>
      of({
        chats: all.filter(
          chat =>
            (!filters?.is_favorite || chat.is_favorite) && (!filters?.personality_id || chat.personality_id === filters.personality_id),
        ),
        truncated: false,
      }),
    );
    const settle = () => new Promise(resolve => setTimeout(resolve));
    const ids = () =>
      service
        .filteredThreads()
        .map(thread => thread.id)
        .sort();

    service.setPinnedOnly(true);
    await service.refresh();
    expect(ids()).toEqual(['a']);
    service.setPinnedOnly(false);
    await settle();
    expect(ids()).toEqual(['a', 'b', 'c']);

    service.setPersonalityFilter('x');
    await service.refresh();
    service.setPersonalityFilter('y');
    await settle();
    expect(ids()).toEqual(['c']);
    service.setPersonalityFilter(null);
    await settle();
    expect(ids()).toEqual(['a', 'b', 'c']);
  });

  it('returns false from setTags when patch fails', async () => {
    await service.refresh();
    chatService.patchChat.mockReturnValue(throwError(() => new Error('tag save failed')));
    const thread = service.filteredThreads()[0];
    vi.spyOn(console, 'error').mockReturnValue(undefined);

    const ok = await service.setTags(thread, ['a', 'b']);

    expect(ok).toBe(false);
    expect(service.actionError()).toContain('tag save failed');
    expect(console.error).toHaveBeenCalled();

    chatService.patchChat.mockImplementation((id: string, patch: PatchChatRequest) => of(makeChat({ id, ...(patch as Partial<Chat>) })));
  });

  it('records opened thread ids when active thread changes', () => {
    service.setActiveThreadId('a');
    expect(service.recentOpenedIds()).toEqual(['a']);
    service.setActiveThreadId('b');
    expect(service.recentOpenedIds()).toEqual(['b', 'a']);
  });

  describe('opened threads outside the loaded list', () => {
    it('keeps an opened archived thread, and ignores an active one the list already holds', async () => {
      await service.refresh();
      service.rememberOpenedThread(makeChat({ id: 'z', name: 'Zed', archived: true }));
      service.rememberOpenedThread(makeChat({ id: 'a', name: 'Alpha' }));

      expect(service.openedThreadsOutsideList().map(thread => thread.id)).toEqual(['z']);
    });

    it('keeps the thread listed after it is restored from the archive', async () => {
      service.rememberOpenedThread(makeChat({ id: 'z', name: 'Zed', archived: true }));
      service.rememberOpenedThread(makeChat({ id: 'z', name: 'Zed', archived: false }));

      expect(service.openedThreadsOutsideList()).toEqual([expect.objectContaining({ id: 'z', archived: false })]);
    });

    it('keeps a recently opened thread when it is archived from the manager', async () => {
      await service.refresh();
      service.setActiveThreadId('a');

      await service.setThreadArchived(service.filteredThreads()[0], true);

      expect(service.filteredThreads().map(thread => thread.id)).toEqual(['b']);
      expect(service.openedThreadsOutsideList().map(thread => thread.id)).toEqual(['a']);
    });

    it('does not keep an archived thread that was never opened', async () => {
      await service.refresh();

      await service.setThreadArchived(service.filteredThreads()[0], true);

      expect(service.openedThreadsOutsideList()).toEqual([]);
    });

    it('drops a deleted thread', async () => {
      service.rememberOpenedThread(makeChat({ id: 'z', name: 'Zed', archived: true }));

      await service.deleteThread(makeChat({ id: 'z' }));

      expect(service.openedThreadsOutsideList()).toEqual([]);
    });

    it('restores recently opened archived threads after a reload, once, and forgets ones that no longer load', async () => {
      service.setActiveThreadId('gone');
      service.setActiveThreadId('z');
      chatService.getChat.mockImplementation((id: string) =>
        id === 'z' ? of(makeChat({ id: 'z', name: 'Zed', archived: true })) : throwError(() => new Error('not found')),
      );

      await service.refresh();
      await vi.waitFor(() => expect(service.openedThreadsOutsideList().map(thread => thread.id)).toEqual(['z']));
      expect(service.recentOpenedIds()).toEqual(['z']);

      await service.refresh();
      expect(chatService.getChat).toHaveBeenCalledTimes(2);
    });
  });

  it('clearUnreadForThread zeroes unread_count locally', async () => {
    chatService.listAllChats.mockReturnValue(
      of({
        chats: [makeChat({ id: 'a', name: 'Alpha', unread_count: 3 }), makeChat({ id: 'b', name: 'Bravo', unread_count: 0 })],
        truncated: false,
      }),
    );
    await service.refresh();
    service.clearUnreadForThread('a');
    const alpha = service.filteredThreads().find(t => t.id === 'a');
    expect(alpha?.unread_count).toBe(0);
  });

  describe('markAllRead', () => {
    it('clears every unread badge in a large list with a single request', async () => {
      const many = Array.from({ length: 500 }, (_, i) => makeChat({ id: `t${i}`, name: `Thread ${i}`, unread_count: i % 3 }));
      chatService.listAllChats.mockReturnValue(of({ chats: many, truncated: false }));
      chatService.markAllChatsRead.mockReturnValue(of({ updated_count: 499 }));
      await service.refresh();
      expect(service.unreadThreadCount()).toBe(333);

      await expect(service.markAllRead()).resolves.toBe(499);

      expect(chatService.markAllChatsRead).toHaveBeenCalledTimes(1);
      expect(service.unreadThreadCount()).toBe(0);
      expect(service.loadedThreads().every(t => (t.unread_count ?? 0) === 0)).toBe(true);
    });

    it('leaves badges untouched and rejects when the server fails', async () => {
      chatService.listAllChats.mockReturnValue(
        of({
          chats: [makeChat({ id: 'a', unread_count: 2 }), makeChat({ id: 'b', unread_count: 1 })],
          truncated: false,
        }),
      );
      chatService.markAllChatsRead.mockReturnValue(throwError(() => new Error('offline')));
      await service.refresh();

      await expect(service.markAllRead()).rejects.toThrow('offline');

      expect(service.unreadThreadCount()).toBe(2);
    });
  });

  describe('jobs scope', () => {
    beforeEach(() => {
      agentJobService.listAgentJobs.mockReturnValue(
        of({
          results: [{ id: 'j1', chat_id: 'a', status: 'active' }],
          total_count: 1,
          page: 1,
        }),
      );
      chatService.listAllChats.mockReturnValue(
        of({
          chats: [makeChat({ id: 'a', name: 'Alpha', archived: true })],
          truncated: false,
        }),
      );
    });

    it('loads job threads by id and exposes their jobs', async () => {
      service.setScope('jobs');
      await vi.waitFor(() => expect(service.loadedThreads().length).toBe(1));

      expect(chatService.listAllChats).toHaveBeenLastCalledWith(200, expect.objectContaining({ ids: 'a' }));
      expect(service.jobsByChatId().get('a')?.primary.id).toBe('j1');
      expect(service.showArchivedOnly()).toBe(false);
    });

    it('keeps a thread in the list when it is restored or archived from the Jobs tab', async () => {
      service.setScope('jobs');
      await vi.waitFor(() => expect(service.loadedThreads().length).toBe(1));

      await service.setThreadArchived(service.loadedThreads()[0], false);

      expect(service.loadedThreads().map(t => t.id)).toEqual(['a']);
    });

    it('clears job summaries when switching back to active', async () => {
      service.setScope('jobs');
      await vi.waitFor(() => expect(service.jobsByChatId().size).toBe(1));
      chatService.listAllChats.mockReturnValue(of({ chats: [], truncated: false }));

      service.setScope('active');
      await vi.waitFor(() => expect(service.jobsByChatId().size).toBe(0));
    });
  });
});
