import { TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection, signal } from '@angular/core';
import { of, throwError } from 'rxjs';

import { ChatGroup } from '../../../core/models/chat-group.model';
import { Chat } from '../../../core/models/chat.model';
import { AnnouncerService } from '../../../core/services/announcer.service';
import { ChatGroupService } from '../../../core/services/chat-group.service';
import { ChatService } from '../../../core/services/chat.service';
import { ConfirmationService } from '../../../core/services/confirmation.service';
import { ThreadListService } from '../../../core/services/thread-list.service';
import { ContextPanelService } from './context-panel.service';
import { ThreadSandboxService, sharedSandboxOf } from './thread-sandbox.service';

function chat(partial: Partial<Chat> = {}): Chat {
  return { id: 'c1', user_id: 'u', name: 'Trip', created_at: '', updated_at: '', context_scope: 'sandbox', ...partial };
}

function group(partial: Partial<ChatGroup> = {}): ChatGroup {
  return {
    id: 'g1',
    name: 'Garden',
    context_scope: 'sandbox',
    thread_count: 2,
    archived_count: 0,
    created_at: '',
    updated_at: '',
    ...partial,
  };
}

describe('sharedSandboxOf', () => {
  const groups = (known: ChatGroup[], loaded = true) => ({
    get: (id: string | null | undefined) => known.find(item => item.id === id) ?? null,
    loaded: signal(loaded),
  });

  it('is the shared sandbox of a thread in one', () => {
    const garden = group();
    expect(sharedSandboxOf(groups([garden]), chat({ group_id: 'g1' }))).toBe(garden);
  });

  it('is null for a thread in no group, in a folder, or in a group that is gone', () => {
    expect(sharedSandboxOf(groups([], false), chat())).toBeNull();
    expect(sharedSandboxOf(groups([group({ context_scope: 'account' })]), chat({ group_id: 'g1' }))).toBeNull();
    expect(sharedSandboxOf(groups([]), chat({ group_id: 'g1' }))).toBeNull();
  });

  it('is not known for a sandboxed thread before the groups are loaded', () => {
    expect(sharedSandboxOf(groups([], false), chat({ group_id: 'g1' }))).toBeUndefined();
    expect(sharedSandboxOf(groups([], false), chat({ group_id: 'g1', context_scope: 'account' }))).toBeNull();
  });
});

describe('ThreadSandboxService', () => {
  let service: ThreadSandboxService;
  const patchChat = vi.fn();
  const confirm = vi.fn();
  const publishThreadUpdate = vi.fn();
  const applyChatUpdate = vi.fn();
  const announce = vi.fn();
  let known: ChatGroup[];
  let listed: Chat[];
  const loadGroups = vi.fn();
  const groupsError = signal<string | null>(null);

  beforeEach(() => {
    vi.clearAllMocks();
    known = [];
    listed = [];
    groupsError.set(null);
    TestBed.configureTestingModule({
      providers: [
        provideZonelessChangeDetection(),
        { provide: ChatService, useValue: { patchChat } },
        { provide: ConfirmationService, useValue: { confirm } },
        { provide: ContextPanelService, useValue: { publishThreadUpdate } },
        { provide: ThreadListService, useValue: { applyChatUpdate, loadedThreads: () => listed } },
        {
          provide: ChatGroupService,
          useValue: {
            get: (id: string | null | undefined) => known.find(item => item.id === id) ?? null,
            loaded: () => true,
            error: groupsError,
            load: loadGroups,
          },
        },
        { provide: AnnouncerService, useValue: { announce } },
      ],
    });
    service = TestBed.inject(ThreadSandboxService);
  });

  it('does nothing for a missing or ordinary thread', async () => {
    expect(await service.leave(null)).toEqual({ status: 'cancelled' });
    expect(await service.leave(chat({ context_scope: 'account' }))).toEqual({ status: 'cancelled' });
    expect(confirm).not.toHaveBeenCalled();
  });

  it('saves nothing when the owner cancels', async () => {
    confirm.mockResolvedValue(false);

    expect(await service.leave(chat())).toEqual({ status: 'cancelled' });
    expect(patchChat).not.toHaveBeenCalled();
  });

  it('leaves the sandbox after confirmation and publishes the saved chat to the panel and the sidebar', async () => {
    confirm.mockResolvedValue(true);
    const saved = chat({ context_scope: 'account' });
    patchChat.mockReturnValue(of(saved));

    expect(await service.leave(chat())).toEqual({ status: 'left' });
    expect(patchChat).toHaveBeenCalledWith('c1', { context_scope: 'account' });
    expect(publishThreadUpdate).toHaveBeenCalledWith(saved);
    expect(applyChatUpdate).toHaveBeenCalledWith(saved);
    expect(announce).toHaveBeenCalled();
  });

  describe('for a thread in a shared sandbox', () => {
    const inGarden = chat({ group_id: 'g1' });

    beforeEach(() => {
      known = [group()];
      listed = [inGarden];
      confirm.mockResolvedValue(true);
      patchChat.mockReturnValue(of(chat({ context_scope: 'account', group_id: null })));
    });

    const message = () => confirm.mock.lastCall![0].message as string;

    it('says what stays behind and what comes along, not that a scratchpad is deleted', async () => {
      await service.leave(inGarden);

      expect(message()).toContain('leaves the shared sandbox “Garden”');
      expect(message()).toContain('The shared notes stay in “Garden” for its other threads');
      expect(message()).toContain('already read from them comes along');
      expect(message()).toContain("uses the personality's own scratchpad");
      expect(message()).toContain("can't be undone");
      expect(message()).not.toContain('deleted');
    });

    it('leaves counting its threads to the thread list, unless the thread is not on it', async () => {
      await service.leave(inGarden);
      expect(loadGroups).not.toHaveBeenCalled();

      listed = [];
      await service.leave(inGarden);
      expect(loadGroups).toHaveBeenCalledTimes(1);
    });

    it('finds out which sandbox it is before asking', async () => {
      known = [];
      loadGroups.mockImplementationOnce(async () => {
        known = [group()];
      });
      await service.leave(inGarden);
      expect(message()).toContain('“Garden”');
    });

    it('does not ask when that can not be found out', async () => {
      known = [];
      loadGroups.mockImplementationOnce(async () => groupsError.set('offline'));

      expect((await service.leave(inGarden)).status).toBe('failed');
      expect(confirm).not.toHaveBeenCalled();
      expect(patchChat).not.toHaveBeenCalled();
    });
  });

  it('says that the own scratchpad of a thread sandboxed on its own is deleted, in a folder too', async () => {
    known = [group({ context_scope: 'account', name: 'Work' })];
    confirm.mockResolvedValue(false);
    await service.leave(chat({ group_id: 'g1' }));

    expect(confirm.mock.lastCall![0].message).toContain('The scratchpad this thread kept for itself is deleted');
    expect(confirm.mock.lastCall![0].message).not.toContain('Work');
  });

  it('reports a failed save with a message and publishes nothing', async () => {
    confirm.mockResolvedValue(true);
    patchChat.mockReturnValue(throwError(() => new Error('boom')));

    const result = await service.leave(chat());

    expect(result.status).toBe('failed');
    expect(result.status === 'failed' && result.message).toBeTruthy();
    expect(publishThreadUpdate).not.toHaveBeenCalled();
    expect(applyChatUpdate).not.toHaveBeenCalled();
  });
});
