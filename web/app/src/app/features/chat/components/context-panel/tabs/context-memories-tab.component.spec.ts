import type { MockedObject } from 'vitest';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { Router } from '@angular/router';
import { Subject, of, throwError } from 'rxjs';

import { PaginatedResponse } from '../../../../../core/models/common.model';
import { Memory, MemoryFilters } from '../../../../../core/models/memory.model';
import { ConfirmationService } from '../../../../../core/services/confirmation.service';
import { MemoryService } from '../../../../../core/services/memory.service';
import { parseQueryParams, toApiFilters } from '../../../../memory/helpers/memory-filter.helpers';
import { ContextMemoriesTabComponent } from './context-memories-tab.component';

describe('ContextMemoriesTabComponent', () => {
  type MemoryServiceMock = Pick<MockedObject<MemoryService>, 'getMemories' | 'createMemory' | 'patchMemory' | 'deleteMemory'>;

  let fixture: ComponentFixture<ContextMemoriesTabComponent>;
  let memoryService: MemoryServiceMock;
  let confirmationService: Pick<MockedObject<ConfirmationService>, 'confirm'>;

  beforeEach(async () => {
    confirmationService = { confirm: vi.fn().mockName('ConfirmationService.confirm') } as unknown as Pick<
      MockedObject<ConfirmationService>,
      'confirm'
    >;
    memoryService = {
      getMemories: vi.fn().mockName('MemoryService.getMemories'),
      createMemory: vi.fn().mockName('MemoryService.createMemory'),
      patchMemory: vi.fn().mockName('MemoryService.patchMemory'),
      deleteMemory: vi.fn().mockName('MemoryService.deleteMemory'),
    } as unknown as MemoryServiceMock;
    memoryService.getMemories.mockImplementation((_page?: number, _limit?: number, filters?: MemoryFilters) => {
      let results: Memory[] = [];
      if (filters?.level === 'thread') results = [memory({ id: 'thread-1', content: 'thread memory', level: 'thread' })];
      if (filters?.level === 'global') results = [memory({ id: 'global-1', content: 'global memory', level: 'global' })];
      if (filters?.pinned_personality_id) results = [memory({ id: 'persona-1', content: 'persona memory', pinned_personality_id: 'p1' })];
      return of({ results, total_count: results.length, page: 1 });
    });
    memoryService.createMemory.mockReturnValue(
      of({
        id: 'mem-2',
        chat_id: 'chat-1',
        content: 'created',
        level: 'thread',
        type: 'Context',
        status: 'active',
        confidence: 0.6,
        starred: false,
        created_at: '',
        updated_at: '',
      }),
    );
    memoryService.deleteMemory.mockReturnValue(of(void 0));
    memoryService.patchMemory.mockReturnValue(
      of({
        id: 'mem-1',
        chat_id: 'chat-1',
        content: 'updated',
        level: 'thread',
        type: 'Context',
        status: 'active',
        confidence: 0.6,
        starred: false,
        created_at: '',
        updated_at: '',
      }),
    );

    await TestBed.configureTestingModule({
      imports: [ContextMemoriesTabComponent],
      providers: [
        provideZonelessChangeDetection(),
        { provide: MemoryService, useValue: memoryService },
        { provide: ConfirmationService, useValue: confirmationService },
        {
          provide: Router,
          useValue: {
            navigate: vi.fn().mockName('Router.navigate'),
          },
        },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(ContextMemoriesTabComponent);
    fixture.componentRef.setInput('chatId', 'chat-1');
    fixture.componentRef.setInput('personalityId', 'p1');
    fixture.detectChanges();
    await fixture.whenStable();
    await new Promise(resolve => setTimeout(resolve));
    fixture.detectChanges();
  });

  it('renders memory scope tabs and defaults to thread memories', () => {
    expect(memoryService.getMemories).toHaveBeenCalled();
    expect(fixture.nativeElement.textContent).toContain('This thread');
    expect(fixture.nativeElement.textContent).toContain('User');
    expect(fixture.nativeElement.textContent).toContain('thread memory');
    expect(fixture.nativeElement.textContent).not.toContain('global memory');
  });

  it('switches to global and personality memories', () => {
    const globalTab = fixture.nativeElement.querySelectorAll('.context-tabs button')[1] as HTMLButtonElement;
    globalTab.click();
    fixture.detectChanges();

    expect(fixture.nativeElement.textContent).toContain('global memory');
    expect(fixture.nativeElement.textContent).toContain('persona memory');
    expect(fixture.nativeElement.textContent).not.toContain('thread memory');
  });

  it('renders memory actions in the bottom action section', () => {
    const actions = fixture.nativeElement.querySelector('.memory-actions') as HTMLElement;

    expect(actions).toBeTruthy();
    expect(actions.textContent).toContain('Add memory');
    expect(actions.textContent).toContain('Manage all memories');
  });

  it("opens the memory list on this thread's memories", () => {
    fixture.componentInstance.goToMemoryList();
    expect(TestBed.inject(Router).navigate).toHaveBeenCalledWith(['/memories'], { queryParams: { chat: 'chat-1', scope: 'chat' } });
  });

  it('creates a thread memory with the thread level and Context type', async () => {
    fixture.componentInstance.openCreateModal();
    fixture.componentInstance.draft.set('new fact');
    await fixture.componentInstance.saveEditor();

    expect(memoryService.createMemory).toHaveBeenCalledWith({
      chat_id: 'chat-1',
      content: 'new fact',
      level: 'thread',
      type: 'Context',
    });
  });

  it('saves edited content for an existing memory', async () => {
    fixture.componentInstance.openEditModal(memory({ id: 'thread-1', content: 'thread memory' }));
    fixture.componentInstance.draft.set('edited');
    await fixture.componentInstance.saveEditor();

    expect(memoryService.patchMemory).toHaveBeenCalledWith('thread-1', { content: 'edited' });
  });

  const settle = async () => {
    fixture.detectChanges();
    await new Promise(resolve => setTimeout(resolve));
    fixture.detectChanges();
  };

  it("does not show the last thread's memories when they arrive after switching threads", async () => {
    const page = (id: string) => ({ results: [memory({ id, content: id })], total_count: 1, page: 1 });
    const slow = new Subject<PaginatedResponse<Memory>>();
    memoryService.getMemories.mockImplementation((_page?: number, _limit?: number, filters?: MemoryFilters) => {
      if (filters?.chat_id === 'chat-2') return slow;
      return of(page(filters?.chat_id ? `memory of ${filters.chat_id}` : 'user memory'));
    });
    fixture.componentRef.setInput('chatId', 'chat-2');
    await settle();
    fixture.componentRef.setInput('chatId', 'chat-3');
    await settle();
    slow.next(page('memory of chat-2'));
    slow.complete();
    await settle();

    expect(fixture.nativeElement.textContent).toContain('memory of chat-3');
    expect(fixture.nativeElement.textContent).not.toContain('memory of chat-2');
  });

  it('saves a memory once however often Save is clicked', async () => {
    const answer = new Subject<Memory>();
    memoryService.createMemory.mockReturnValue(answer);
    const tab = fixture.componentInstance;
    tab.openCreateModal();
    tab.draft.set('new fact');
    const first = tab.saveEditor();
    const second = tab.saveEditor();
    answer.next(memory({}));
    answer.complete();
    await Promise.all([first, second]);

    expect(memoryService.createMemory).toHaveBeenCalledTimes(1);
    expect(tab.editorOpen()).toBe(false);
  });

  it('saves a new memory to the thread it was written for', async () => {
    fixture.componentInstance.openCreateModal();
    fixture.componentInstance.draft.set('about chat 1');
    fixture.componentRef.setInput('chatId', 'chat-2');
    await settle();
    await fixture.componentInstance.saveEditor();

    expect(memoryService.createMemory).toHaveBeenCalledWith(expect.objectContaining({ chat_id: 'chat-1', content: 'about chat 1' }));
  });

  it('shows a failed save in the editor, keeping the text and the list', async () => {
    memoryService.createMemory.mockReturnValue(throwError(() => new Error('offline')));
    const tab = fixture.componentInstance;
    tab.openCreateModal();
    tab.draft.set('new fact');
    await tab.saveEditor();
    fixture.detectChanges();

    expect(tab.editorOpen()).toBe(true);
    expect(tab.draft()).toBe('new fact');
    expect(tab.editorError()).toBe('offline');
    expect(tab.error()).toBeNull();
    expect(tab.saving()).toBe(false);
  });

  it('leaves an editor opened during a save alone when that save finishes or fails', async () => {
    const tab = fixture.componentInstance;
    const finish: ((answer: Subject<Memory>) => void)[] = [
      answer => {
        answer.next(memory({}));
        answer.complete();
      },
      answer => answer.error(new Error('offline')),
    ];
    for (const settleSave of finish) {
      const answer = new Subject<Memory>();
      memoryService.createMemory.mockReturnValue(answer);
      tab.openCreateModal();
      tab.draft.set('first');
      const save = tab.saveEditor();
      tab.closeEditor();
      tab.openCreateModal();
      tab.draft.set('second');
      settleSave(answer);
      await save;

      expect(tab.editorOpen()).toBe(true);
      expect(tab.draft()).toBe('second');
      expect(tab.editorError()).toBeNull();
    }
  });

  describe('Manage all memories', () => {
    /** What the Memory Manager asks the server for after the link. */
    const listedByManager = () => {
      const buttons = [...fixture.nativeElement.querySelectorAll('.memory-actions button')] as HTMLButtonElement[];
      buttons.find(button => button.textContent?.trim() === 'Manage all memories')!.click();
      const navigate = TestBed.inject(Router).navigate as ReturnType<typeof vi.fn>;
      const [path, extras] = navigate.mock.calls.at(-1)!;
      expect(path).toEqual(['/memories']);
      return toApiFilters(parseQueryParams(extras.queryParams));
    };

    it("opens this thread's memories from the This thread list", () => {
      const filters = listedByManager();
      expect(filters).toMatchObject({ chat_id: 'chat-1', level: 'thread' });
      // Thread memories are neither User memories nor pinned to a personality.
      expect(filters.scope).toBeUndefined();
      expect(filters.pinned_personality_ids).toBeUndefined();
    });

    it('opens User memories, whatever the thread, from the User list', () => {
      fixture.componentInstance.activeMemoryTab.set('global');
      const filters = listedByManager();
      expect(filters.scope).toBe('User');
      expect(filters.chat_id).toBeUndefined();
      expect(filters.level).toBeUndefined();
      expect(filters.pinned_personality_ids).toBeUndefined();
    });

    it("opens a sandboxed thread's own memories even when the User list was chosen before", () => {
      fixture.componentInstance.activeMemoryTab.set('global');
      fixture.componentRef.setInput('sandboxed', true);
      expect(listedByManager()).toMatchObject({ chat_id: 'chat-1', level: 'thread' });
    });
  });

  it('says when there are more memories than it lists', async () => {
    expect(fixture.nativeElement.textContent).not.toContain('Showing');
    memoryService.getMemories.mockReturnValue(of({ results: [memory({})], total_count: 34, page: 1 }));
    await fixture.componentInstance.refresh();
    fixture.detectChanges();

    expect(fixture.nativeElement.textContent).toContain('Showing 1 of 34');
  });

  describe('when the thread is sandboxed', () => {
    beforeEach(async () => {
      memoryService.getMemories.mockClear();
      fixture.componentRef.setInput('sandboxed', true);
      fixture.detectChanges();
      await fixture.whenStable();
      await new Promise(resolve => setTimeout(resolve));
      fixture.detectChanges();
    });

    it('says it only shows memories created in this thread', () => {
      expect(fixture.nativeElement.querySelector('.sandbox-note')?.textContent).toContain('only memories created in this thread');
    });

    it('hides the scope tabs and lists only thread memories', () => {
      expect(fixture.nativeElement.querySelector('.context-tabs')).toBeNull();
      expect(fixture.nativeElement.textContent).toContain('thread memory');
      expect(fixture.nativeElement.textContent).not.toContain('global memory');
      expect(fixture.nativeElement.textContent).not.toContain('persona memory');
    });

    it('does not load global or personality memories', () => {
      const filters = memoryService.getMemories.mock.calls.map(call => call[2]);
      expect(filters).toEqual([{ chat_id: 'chat-1', level: 'thread' }]);
    });
  });

  it('does not show the sandbox note when the thread is not sandboxed', () => {
    expect(fixture.nativeElement.querySelector('.sandbox-note')).toBeNull();
  });

  const clickDelete = async () => {
    const buttons = fixture.nativeElement.querySelectorAll('.memory-meta button') as NodeListOf<HTMLButtonElement>;
    const deleteButton = Array.from(buttons).find((button): button is HTMLButtonElement => button.textContent?.trim() === 'delete');
    deleteButton?.click();
    await fixture.whenStable();
  };

  it('deletes memories through the memory service after ConfirmationService agrees', async () => {
    const nativeConfirm = vi.spyOn(window, 'confirm');
    confirmationService.confirm.mockResolvedValue(true);

    await clickDelete();

    expect(confirmationService.confirm).toHaveBeenCalledWith(expect.objectContaining({ type: 'danger' }));
    expect(nativeConfirm).not.toHaveBeenCalled();
    expect(memoryService.deleteMemory).toHaveBeenCalledWith('thread-1');
  });

  it('does not delete when the confirmation is declined', async () => {
    confirmationService.confirm.mockResolvedValue(false);

    await clickDelete();

    expect(memoryService.deleteMemory).not.toHaveBeenCalled();
  });
});

function memory(overrides: Partial<Memory>): Memory {
  return {
    id: 'mem-1',
    chat_id: 'chat-1',
    content: 'remember this',
    level: 'thread',
    type: 'Context',
    status: 'active',
    confidence: 0.6,
    starred: false,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    ...overrides,
  };
}
