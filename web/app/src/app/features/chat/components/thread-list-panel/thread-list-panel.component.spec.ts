import type { MockedObject } from 'vitest';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { Router, provideRouter } from '@angular/router';
import { of, throwError } from 'rxjs';

import { ChatGroup } from '../../../../core/models/chat-group.model';
import { Chat, PatchChatRequest } from '../../../../core/models/chat.model';
import { AgentJob } from '../../../../core/models/agent-job.model';
import { AgentJobService } from '../../../../core/services/agent-job.service';
import { ChatGroupService } from '../../../../core/services/chat-group.service';
import { ChatService } from '../../../../core/services/chat.service';
import { ConfirmationService } from '../../../../core/services/confirmation.service';
import { ThreadListService } from '../../../../core/services/thread-list.service';
import { ThreadFoldersService } from '../../services/thread-folders.service';
import { ThreadListPanelComponent } from './thread-list-panel.component';

function makeChat(overrides: Partial<Chat> = {}): Chat {
  return {
    id: 'chat-id',
    user_id: 'user-1',
    name: 'Thread',
    created_at: '2026-04-01T15:40:00Z',
    updated_at: '2026-05-05T20:02:00Z',
    ...overrides,
  };
}

type ChatServiceMock = Pick<MockedObject<ChatService>, 'listAllChats' | 'patchChat' | 'deleteChat' | 'markAllChatsRead'>;
type ConfirmationServiceMock = Pick<MockedObject<ConfirmationService>, 'confirm'>;

describe('ThreadListPanelComponent', () => {
  let fixture: ComponentFixture<ThreadListPanelComponent>;
  let component: ThreadListPanelComponent;
  let service: ThreadListService;
  let chatService: ChatServiceMock;
  let confirmationSpy: ConfirmationServiceMock;
  let navigateSpy: ReturnType<typeof vi.spyOn>;
  let agentJobService: { listAgentJobs: ReturnType<typeof vi.fn> };

  beforeEach(async () => {
    agentJobService = {
      listAgentJobs: vi.fn().mockReturnValue(of({ results: [], total_count: 0, page: 1 })),
    };
    chatService = {
      listAllChats: vi.fn().mockName('ChatService.listAllChats'),
      patchChat: vi.fn().mockName('ChatService.patchChat'),
      deleteChat: vi.fn().mockName('ChatService.deleteChat'),
      markAllChatsRead: vi.fn().mockName('ChatService.markAllChatsRead'),
    } as unknown as ChatServiceMock;
    confirmationSpy = {
      confirm: vi.fn().mockName('ConfirmationService.confirm'),
    } as unknown as ConfirmationServiceMock;
    confirmationSpy.confirm.mockResolvedValue(true);
    const seedChats = [
      makeChat({
        id: 'phantom',
        name: 'The Lighthouse Draft',
        is_favorite: true,
        personality_id: 'phantom',
        personality_name: 'Phantom',
        tags: ['horror', 'scene'],
      }),
      makeChat({
        id: 'aster',
        name: 'Equity Resilience Readout',
        personality_id: 'aster',
        personality_name: 'Aster C.',
        tags: ['finance'],
      }),
    ];
    chatService.listAllChats.mockReturnValue(of({ chats: seedChats, truncated: false }));
    chatService.patchChat.mockImplementation((id: string, patch: PatchChatRequest) => of(makeChat({ id, ...(patch as Partial<Chat>) })));
    chatService.deleteChat.mockReturnValue(of(void 0));

    await TestBed.configureTestingModule({
      imports: [ThreadListPanelComponent],
      providers: [
        provideZonelessChangeDetection(),
        provideHttpClient(),
        provideHttpClientTesting(),
        ThreadListService,
        { provide: ChatService, useValue: chatService },
        { provide: AgentJobService, useValue: agentJobService },
        { provide: ConfirmationService, useValue: confirmationSpy },
        provideRouter([]),
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(ThreadListPanelComponent);
    component = fixture.componentInstance;
    service = TestBed.inject(ThreadListService);
    navigateSpy = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
    await service.refresh();
    fixture.detectChanges();
  });

  it('renders Concept D manager tabs and table headers', () => {
    const text = fixture.nativeElement.textContent;

    expect(text).toContain('Thread Manager');
    expect(text).toContain('Active');
    expect(text).toContain('Archived');
    expect(text).toContain('STARRED?');
    expect(text).toContain('PERSONALITY');
    expect(text).toContain('ARCHIVE?');
  });

  it('explains the Thread Manager and marks the starred filter as a toggle', () => {
    const hint = fixture.nativeElement.querySelector('h2 ui-help-hint button') as HTMLButtonElement;
    expect(hint.getAttribute('aria-label')).toBe('What is the Thread Manager?');

    const starredHeader = Array.from(fixture.nativeElement.querySelectorAll('th button') as NodeListOf<HTMLButtonElement>).find(button =>
      button.textContent?.includes('STARRED?'),
    )!;
    expect(starredHeader.getAttribute('aria-pressed')).toBe('false');
    starredHeader.click();
    fixture.detectChanges();
    expect(starredHeader.getAttribute('aria-pressed')).toBe('true');
  });

  describe('column sorting', () => {
    const sortChats = [
      makeChat({ id: 'b', name: 'Bravo', created_at: '2026-01-02T00:00:00Z', last_message_time: '2026-03-01T00:00:00Z' }),
      makeChat({ id: 'a', name: 'alpha', created_at: '2026-01-03T00:00:00Z', last_message_time: '2026-02-01T00:00:00Z' }),
      makeChat({ id: 'c', name: 'Charlie', created_at: '2026-01-01T00:00:00Z', last_message_time: '2026-04-01T00:00:00Z' }),
    ];
    const rowNames = () =>
      Array.from(fixture.nativeElement.querySelectorAll('.thread-row__name') as NodeListOf<HTMLElement>).map(el => el.textContent?.trim());
    const header = (label: string) =>
      Array.from(fixture.nativeElement.querySelectorAll('th') as NodeListOf<HTMLTableCellElement>).find(th =>
        th.textContent?.includes(label),
      )!;
    const clickHeader = (label: string) => {
      header(label).querySelector('button')!.click();
      fixture.detectChanges();
    };
    const indicator = (label: string) => header(label).querySelector('.panel__sort-indicator')!.textContent?.trim();

    beforeEach(async () => {
      chatService.listAllChats.mockReturnValue(of({ chats: sortChats, truncated: false }));
      await service.refresh();
      fixture.detectChanges();
    });

    it('starts on last activity, most recent first, and says so', () => {
      expect(rowNames()).toEqual(['Charlie', 'Bravo', 'alpha']);
      expect(header('UPDATED').getAttribute('aria-sort')).toBe('descending');
      expect(indicator('UPDATED')).toBe('▼');
      expect(header('TITLE').hasAttribute('aria-sort')).toBe(false);
      expect(header('CREATED').hasAttribute('aria-sort')).toBe(false);
      expect(indicator('TITLE')).toBe('⬍');
    });

    it('sorts by title A to Z, then Z to A on a second click', () => {
      clickHeader('TITLE');
      expect(rowNames()).toEqual(['alpha', 'Bravo', 'Charlie']);
      expect(header('TITLE').getAttribute('aria-sort')).toBe('ascending');
      expect(indicator('TITLE')).toBe('▲');
      expect(header('UPDATED').hasAttribute('aria-sort')).toBe(false);
      expect(indicator('UPDATED')).toBe('⬍');

      clickHeader('TITLE');
      expect(rowNames()).toEqual(['Charlie', 'Bravo', 'alpha']);
      expect(header('TITLE').getAttribute('aria-sort')).toBe('descending');
      expect(indicator('TITLE')).toBe('▼');
    });

    it('sorts by creation date newest first, then oldest first', () => {
      clickHeader('CREATED');
      expect(rowNames()).toEqual(['alpha', 'Bravo', 'Charlie']);
      expect(header('CREATED').getAttribute('aria-sort')).toBe('descending');

      clickHeader('CREATED');
      expect(rowNames()).toEqual(['Charlie', 'Bravo', 'alpha']);
      expect(header('CREATED').getAttribute('aria-sort')).toBe('ascending');
    });

    it('flips last activity to least recent first and back', () => {
      clickHeader('UPDATED');
      expect(rowNames()).toEqual(['alpha', 'Bravo', 'Charlie']);
      expect(header('UPDATED').getAttribute('aria-sort')).toBe('ascending');

      clickHeader('TITLE');
      clickHeader('UPDATED');
      expect(rowNames()).toEqual(['Charlie', 'Bravo', 'alpha']);
      expect(header('UPDATED').getAttribute('aria-sort')).toBe('descending');
    });

    it('keeps the starred filter out of sorting and shows it as a toggle', () => {
      const starred = header('STARRED?');
      const button = starred.querySelector('button')!;
      expect(starred.hasAttribute('aria-sort')).toBe(false);
      expect(starred.querySelector('.panel__sort-indicator')).toBeNull();
      expect(button.classList).not.toContain('panel__starred-filter--on');

      button.click();
      fixture.detectChanges();
      expect(button.getAttribute('aria-pressed')).toBe('true');
      expect(button.classList).toContain('panel__starred-filter--on');
      expect(service.sort()).toBe('recent');
    });
  });

  describe('personality filter', () => {
    const select = () => fixture.nativeElement.querySelector('select[aria-label="Filter by personality"]') as HTMLSelectElement;
    const pick = async (id: string) => {
      select().value = id;
      select().dispatchEvent(new Event('change'));
      await settle();
    };
    const settle = async () => {
      await new Promise(resolve => setTimeout(resolve));
      fixture.detectChanges();
    };

    beforeEach(async () => {
      const chats = [
        makeChat({ id: 'p', personality_id: 'phantom', personality_name: 'Phantom' }),
        makeChat({ id: 'a', personality_id: 'aster', personality_name: 'Aster C.' }),
      ];
      chatService.listAllChats.mockImplementation((_limit?: number, filters?: { personality_id?: string }) =>
        of({ chats: chats.filter(chat => !filters?.personality_id || chat.personality_id === filters.personality_id), truncated: false }),
      );
      fixture.componentRef.setInput('personalities', [
        { id: 'phantom', name: 'Phantom' },
        { id: 'aster', name: 'Aster C.' },
        { id: 'quiet', name: 'Quiet' },
      ]);
      await service.refresh();
      fixture.detectChanges();
    });

    it('goes straight from one personality to another and back to all', async () => {
      await pick('phantom');
      expect(component.visibleThreads().map(thread => thread.id)).toEqual(['p']);
      expect(Array.from(select().options).map(option => option.textContent?.trim())).toEqual(['All', 'Aster C.', 'Phantom', 'Quiet']);
      expect(select().value).toBe('phantom');

      await pick('aster');
      expect(component.visibleThreads().map(thread => thread.id)).toEqual(['a']);
      await pick('');
      expect(component.visibleThreads().length).toBe(2);
    });

    it('stays within reach when it leaves no threads', async () => {
      await pick('quiet');

      expect(fixture.nativeElement.textContent).toContain('No threads found');
      expect((fixture.nativeElement.querySelector('table') as HTMLTableElement).hidden).toBe(false);
      expect((fixture.nativeElement.querySelector('tbody') as HTMLElement).hidden).toBe(true);
    });
  });

  it('leaves arrow keys to the control they are pressed in', () => {
    const opened: string[] = [];
    component.selectThread.subscribe(id => opened.push(id));
    const controls = ['select[aria-label="Filter by personality"]', '.thread-row__main', '.thread-row__select'];

    for (const selector of controls) {
      const control = fixture.nativeElement.querySelector(selector) as HTMLElement;
      const press = new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true, cancelable: true });
      control.dispatchEvent(press);
      expect(press.defaultPrevented).toBe(false);
    }
    expect(opened).toEqual([]);
  });

  it('keeps the rows on screen when one change fails, with a notice that can be dismissed', async () => {
    vi.spyOn(console, 'error').mockReturnValue(undefined);
    chatService.patchChat.mockReturnValue(throwError(() => new Error('Connection lost')));
    await component.togglePin(service.filteredThreads()[0]);
    fixture.detectChanges();

    expect((fixture.nativeElement.querySelector('table') as HTMLTableElement).hidden).toBe(false);
    const notice = fixture.nativeElement.querySelector('.panel__notice') as HTMLElement;
    expect(notice.textContent).toContain('Connection lost');
    (notice.querySelector('button[aria-label="Dismiss"]') as HTMLButtonElement).click();
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('.panel__notice')).toBeNull();
  });

  it('loads archived threads when archived tab is selected', async () => {
    chatService.listAllChats.mockClear();

    const archivedTab = fixture.nativeElement.querySelectorAll('.panel__tabs button')[2] as HTMLButtonElement;
    archivedTab.click();
    fixture.detectChanges();

    await fixture.whenStable();
    fixture.detectChanges();
    await fixture.whenStable();

    expect(component.threadListTab()).toBe('archived');
    expect(chatService.listAllChats).toHaveBeenCalled();
    const lastArgs = vi.mocked(chatService.listAllChats).mock.lastCall;
    expect(lastArgs![1]).toEqual(expect.objectContaining({ archived: true }));
    expect(fixture.nativeElement.textContent).toContain('RESTORE?');
  });

  it('navigates to Import & Export when Import is clicked', () => {
    const importButton = fixture.nativeElement.querySelector('.panel__import-btn') as HTMLButtonElement;
    importButton.click();

    expect(navigateSpy).toHaveBeenCalledWith(['/data']);
    expect(fixture.nativeElement.querySelector('app-chat-import-modal')).toBeNull();
  });

  it('adds and removes tag chips from the search dropdown', () => {
    const input = fixture.nativeElement.querySelector('.panel__search input') as HTMLInputElement;
    input.value = 'hor';
    input.dispatchEvent(new Event('input'));
    input.dispatchEvent(new Event('focus'));
    fixture.detectChanges();

    const option = fixture.nativeElement.querySelector('.panel__tag-dropdown button') as HTMLButtonElement;
    option.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }));
    fixture.detectChanges();

    expect(component.selectedTagFilters()).toEqual(['horror']);
    expect(fixture.nativeElement.textContent).toContain('The Lighthouse Draft');
    expect(fixture.nativeElement.textContent).not.toContain('Equity Resilience Readout');

    const remove = fixture.nativeElement.querySelector('.panel__tag-chip button') as HTMLButtonElement;
    remove.click();
    fixture.detectChanges();

    expect(component.selectedTagFilters()).toEqual([]);
  });

  it('calls setThreadArchived when Archive is clicked', async () => {
    vi.spyOn(service, 'setThreadArchived').mockResolvedValue(true);

    const archiveButton = fixture.nativeElement.querySelector('.thread-row__archive') as HTMLButtonElement;
    archiveButton.click();
    await fixture.whenStable();

    expect(service.setThreadArchived).toHaveBeenCalledWith(expect.any(Object), true);
  });

  it('confirms and deletes a thread when delete is clicked', async () => {
    vi.spyOn(service, 'deleteThread').mockResolvedValue(true);

    const deleteButton = fixture.nativeElement.querySelector('.thread-row__delete') as HTMLButtonElement;
    expect(deleteButton, 'delete button').toBeTruthy();
    deleteButton.click();
    await fixture.whenStable();

    expect(confirmationSpy.confirm).toHaveBeenCalledWith(
      expect.objectContaining({
        title: 'Delete thread?',
        confirmText: 'Delete',
        type: 'danger',
      }),
    );
    expect(service.deleteThread).toHaveBeenCalled();
  });

  it('does not delete when confirmation is cancelled', async () => {
    confirmationSpy.confirm.mockResolvedValue(false);
    vi.spyOn(service, 'deleteThread').mockResolvedValue(true);

    const deleteButton = fixture.nativeElement.querySelector('.thread-row__delete') as HTMLButtonElement;
    deleteButton.click();
    await fixture.whenStable();

    expect(service.deleteThread).not.toHaveBeenCalled();
  });

  // An output named like a DOM event also binds that native event, and `select` bubbles from text inputs.
  it('does not open a thread when text in the rename box is selected', () => {
    const opened: unknown[] = [];
    component.selectThread.subscribe(id => opened.push(id));
    // Double-click the name to rename, as a user would.
    (fixture.nativeElement.querySelector('.thread-row__main') as HTMLButtonElement).dispatchEvent(
      new MouseEvent('dblclick', { bubbles: true }),
    );
    fixture.detectChanges();
    const input = fixture.nativeElement.querySelector('.thread-row__name-input') as HTMLInputElement;
    expect(input, 'rename input').toBeTruthy();

    input.dispatchEvent(new Event('select', { bubbles: true }));
    fixture.detectChanges();

    expect(opened).toEqual([]);
  });

  it('keeps star toggling wired to the thread service', () => {
    vi.spyOn(service, 'togglePinned').mockResolvedValue();

    const starButton = fixture.nativeElement.querySelector('.thread-row__star') as HTMLButtonElement;
    expect(starButton, 'star toggle button').toBeTruthy();
    starButton.click();

    expect(service.togglePinned).toHaveBeenCalled();
  });

  it('commits pending tag text when Save is clicked', async () => {
    const thread = makeChat({ id: 'phantom', tags: ['horror'] });
    vi.spyOn(service, 'setTags').mockResolvedValue(true);

    component.editTags(thread);
    component.tagInputValue.set('scene');
    fixture.detectChanges();

    await component.saveTagEdit();
    await fixture.whenStable();

    expect(service.setTags).toHaveBeenCalledWith(thread, expect.arrayContaining(['horror', 'scene']));
    expect(component.tagEditThread()).toBeNull();
  });

  it('does not save when pending tag text exceeds the length limit', async () => {
    const thread = makeChat({ id: 'phantom', tags: [] });
    vi.spyOn(service, 'setTags').mockResolvedValue(true);

    component.editTags(thread);
    component.tagInputValue.set('waytoolongtag');
    fixture.detectChanges();

    await component.saveTagEdit();
    await fixture.whenStable();

    expect(service.setTags).not.toHaveBeenCalled();
    expect(component.tagEditError()).toContain('10 characters');
    expect(component.tagEditThread()).not.toBeNull();
  });

  describe('bulk selection', () => {
    it('shows the bulk bar with a running count once rows are checked, and hides it when cleared', () => {
      expect(fixture.nativeElement.querySelector('ui-bulk-action-bar')).toBeNull();

      const checkboxes = fixture.nativeElement.querySelectorAll('.thread-row__select') as NodeListOf<HTMLInputElement>;
      checkboxes[0].click();
      fixture.detectChanges();

      const bar = fixture.nativeElement.querySelector('ui-bulk-action-bar') as HTMLElement;
      expect(bar, 'bulk bar').toBeTruthy();
      expect(bar.textContent).toContain('1 selected');

      const clearButton = fixture.nativeElement.querySelector('.ui-bulk-bar__clear') as HTMLButtonElement;
      clearButton.click();
      fixture.detectChanges();

      expect(fixture.nativeElement.querySelector('ui-bulk-action-bar')).toBeNull();
    });

    it('select-all header checkbox selects all visible rows and reflects indeterminate/all state', () => {
      const selectAll = fixture.nativeElement.querySelector('.ui-data-table__select-all') as HTMLInputElement;
      const rowCheckboxes = () => fixture.nativeElement.querySelectorAll('.thread-row__select') as NodeListOf<HTMLInputElement>;

      expect(selectAll.checked).toBe(false);
      expect(selectAll.indeterminate).toBe(false);

      rowCheckboxes()[0].click();
      fixture.detectChanges();
      expect(selectAll.indeterminate).toBe(true);

      selectAll.click();
      fixture.detectChanges();
      expect(selectAll.checked).toBe(true);
      expect(selectAll.indeterminate).toBe(false);
      rowCheckboxes().forEach(cb => expect(cb.checked).toBe(true));

      selectAll.click();
      fixture.detectChanges();
      expect(selectAll.checked).toBe(false);
      rowCheckboxes().forEach(cb => expect(cb.checked).toBe(false));
    });

    it('runs bulk archive on the selected threads via Choose action', async () => {
      vi.spyOn(service, 'bulkSetArchived').mockResolvedValue();

      const checkboxes = fixture.nativeElement.querySelectorAll('.thread-row__select') as NodeListOf<HTMLInputElement>;
      checkboxes[0].click();
      fixture.detectChanges();

      (fixture.nativeElement.querySelector('.ui-bulk-bar__action-btn') as HTMLButtonElement).click();
      fixture.detectChanges();

      const archiveOption = Array.from(fixture.nativeElement.querySelectorAll('.ui-bulk-bar__menu [role="option"]')).find(
        el => (el as HTMLElement).textContent?.trim() === 'Archive',
      ) as HTMLButtonElement;
      expect(archiveOption, 'Archive option').toBeTruthy();
      archiveOption.click();
      await fixture.whenStable();

      expect(service.bulkSetArchived).toHaveBeenCalledWith(['phantom'], true);
    });

    it('confirms and runs bulk delete on the selected threads', async () => {
      vi.spyOn(service, 'bulkDelete').mockResolvedValue();

      const checkboxes = fixture.nativeElement.querySelectorAll('.thread-row__select') as NodeListOf<HTMLInputElement>;
      checkboxes[0].click();
      checkboxes[1].click();
      fixture.detectChanges();

      (fixture.nativeElement.querySelector('.ui-bulk-bar__action-btn') as HTMLButtonElement).click();
      fixture.detectChanges();

      const deleteOption = Array.from(fixture.nativeElement.querySelectorAll('.ui-bulk-bar__menu [role="option"]')).find(
        el => (el as HTMLElement).textContent?.trim() === 'Delete',
      ) as HTMLButtonElement;
      deleteOption.click();
      await fixture.whenStable();

      expect(confirmationSpy.confirm).toHaveBeenCalledWith(
        expect.objectContaining({
          title: 'Delete threads?',
          confirmText: 'Delete',
          type: 'danger',
        }),
      );
      expect(service.bulkDelete).toHaveBeenCalledWith(['phantom', 'aster']);
    });

    it('skips bulk delete when the confirm dialog is dismissed', async () => {
      confirmationSpy.confirm.mockResolvedValue(false);
      vi.spyOn(service, 'bulkDelete').mockResolvedValue();

      const checkboxes = fixture.nativeElement.querySelectorAll('.thread-row__select') as NodeListOf<HTMLInputElement>;
      checkboxes[0].click();
      fixture.detectChanges();

      (fixture.nativeElement.querySelector('.ui-bulk-bar__action-btn') as HTMLButtonElement).click();
      fixture.detectChanges();

      const deleteOption = Array.from(fixture.nativeElement.querySelectorAll('.ui-bulk-bar__menu [role="option"]')).find(
        el => (el as HTMLElement).textContent?.trim() === 'Delete',
      ) as HTMLButtonElement;
      deleteOption.click();
      await fixture.whenStable();

      expect(service.bulkDelete).not.toHaveBeenCalled();
    });

    it('assigns the selected threads to a personality via the picker modal', async () => {
      vi.spyOn(service, 'bulkAssignPersonality').mockResolvedValue();
      fixture.componentRef.setInput('personalities', [
        { id: 'nova', name: 'Nova' },
        { id: 'phantom', name: 'Phantom' },
      ]);
      fixture.detectChanges();

      const checkboxes = fixture.nativeElement.querySelectorAll('.thread-row__select') as NodeListOf<HTMLInputElement>;
      checkboxes[0].click();
      fixture.detectChanges();

      (fixture.nativeElement.querySelector('.ui-bulk-bar__action-btn') as HTMLButtonElement).click();
      fixture.detectChanges();

      const assignOption = Array.from(fixture.nativeElement.querySelectorAll('.ui-bulk-bar__menu [role="option"]')).find(
        el => (el as HTMLElement).textContent?.trim() === 'Assign to personality…',
      ) as HTMLButtonElement;
      assignOption.click();
      fixture.detectChanges();

      expect(component.bulkPersonalityPickerOpen()).toBe(true);

      const novaOption = Array.from(fixture.nativeElement.querySelectorAll('.bulk-personality-picker [role="option"]')).find(
        el => (el as HTMLElement).textContent?.trim() === 'Nova',
      ) as HTMLButtonElement;
      expect(novaOption, 'Nova option').toBeTruthy();
      novaOption.click();
      await fixture.whenStable();

      expect(service.bulkAssignPersonality).toHaveBeenCalledWith(['phantom'], 'nova');
      expect(component.bulkPersonalityPickerOpen()).toBe(false);
    });

    it('clears selection when switching tabs', async () => {
      const checkboxes = fixture.nativeElement.querySelectorAll('.thread-row__select') as NodeListOf<HTMLInputElement>;
      checkboxes[0].click();
      fixture.detectChanges();
      expect(service.selectedCount()).toBe(1);

      const archivedTab = fixture.nativeElement.querySelectorAll('.panel__tabs button')[2] as HTMLButtonElement;
      archivedTab.click();
      fixture.detectChanges();
      await fixture.whenStable();

      expect(service.selectedCount()).toBe(0);
    });
  });

  describe('folders', () => {
    const GARDEN: ChatGroup = {
      id: 'garden',
      name: 'Garden',
      context_scope: 'account',
      thread_count: 1,
      archived_count: 0,
      hidden: false,
      created_at: '2026-04-01T00:00:00Z',
      updated_at: '2026-04-01T00:00:00Z',
    };
    const GAME: ChatGroup = { ...GARDEN, id: 'game', name: 'Play test', context_scope: 'sandbox', thread_count: 0 };
    const visibleIds = () => component.visibleThreads().map(thread => thread.id);
    const message = () => fixture.nativeElement.querySelector('.ui-data-table__message')?.textContent.trim();
    const bar = () => fixture.nativeElement.querySelector('[data-testid="thread-folder-bar"]') as HTMLElement | null;
    const chip = (name: string) =>
      Array.from(fixture.nativeElement.querySelectorAll('app-thread-folder-strip button') as NodeListOf<HTMLButtonElement>).find(button =>
        button.textContent?.includes(name),
      )!;
    const choose = (name: string) => {
      chip(name).click();
      fixture.detectChanges();
    };

    /** Answers every request for the folders that is under way, the panel's own on opening included. */
    async function answerFolders(...groups: ChatGroup[]): Promise<void> {
      const loading = TestBed.inject(ChatGroupService).load();
      for (const request of TestBed.inject(HttpTestingController).match(req => req.url.endsWith('/chat-groups'))) {
        request.flush({ results: groups });
      }
      await loading;
      fixture.detectChanges();
    }

    beforeEach(async () => {
      chatService.listAllChats.mockReturnValue(
        of({
          chats: [
            makeChat({ id: 'seeds', name: 'Seeds', group_id: 'garden', tags: ['spring'] }),
            makeChat({ id: 'loose', name: 'Loose', tags: ['autumn'] }),
          ],
          truncated: false,
        }),
      );
      await service.refresh();
      await answerFolders(GARDEN, GAME);
    });

    it('asks for the folders when it opens', () => {
      const other = TestBed.createComponent(ThreadListPanelComponent);
      other.detectChanges();
      expect(TestBed.inject(HttpTestingController).match(req => req.url.endsWith('/chat-groups')).length).toBe(1);
    });

    it('narrows the table and select-all to the chosen folder', () => {
      expect(visibleIds()).toEqual(expect.arrayContaining(['seeds', 'loose']));
      expect(bar()).toBeNull();

      choose('Garden');
      expect(visibleIds()).toEqual(['seeds']);
      expect(bar()?.textContent).toContain('Garden');

      (fixture.nativeElement.querySelector('.ui-data-table__select-all') as HTMLInputElement).click();
      expect([...service.selectedIds()]).toEqual(['seeds']);

      choose('All threads');
      expect(visibleIds().length).toBe(2);
      expect(bar()).toBeNull();
    });

    it('is still on the folder after going to a thread and back', () => {
      choose('Garden');
      fixture.destroy();
      fixture = TestBed.createComponent(ThreadListPanelComponent);
      component = fixture.componentInstance;
      fixture.detectChanges();

      expect(visibleIds()).toEqual(['seeds']);
      expect(chip('Garden').getAttribute('aria-pressed')).toBe('true');
    });

    it('shows all threads once the chosen folder is gone', async () => {
      choose('Garden');
      await answerFolders(GAME);

      expect(visibleIds().length).toBe(2);
      expect(service.selectedGroupId()).toBeNull();
    });

    it('goes back to the active threads when the sidebar opens a folder', async () => {
      component.onThreadListTab('archived');
      await vi.waitFor(() => expect(service.loading()).toBe(false));
      expect(component.threadListTab()).toBe('archived');

      service.setScope('active');
      service.setGroupFilter('garden');
      await vi.waitFor(() => expect(service.loading()).toBe(false));
      fixture.detectChanges();
      expect(fixture.nativeElement.querySelector('.panel__tabs [aria-selected="true"]').textContent.trim()).toBe('Active');
      expect(visibleIds()).toEqual(['seeds']);
    });

    it('says how many threads of an otherwise empty folder are archived', async () => {
      await answerFolders(GARDEN, { ...GAME, archived_count: 8 });
      choose('Play test');
      expect(message()).toBe('No active threads in “Play test” (8 archived).');
    });

    it('says which folder is empty, and leaves it open when another filter may be why', async () => {
      choose('Play test');
      expect(message()).toBe('No threads in “Play test” yet.');

      component.selectedTagFilters.set(['spring']);
      fixture.detectChanges();
      expect(message()).toBe('No threads found in “Play test”.');

      component.selectedTagFilters.set([]);
      chatService.listAllChats.mockReturnValue(of({ chats: [], truncated: false }));
      component.onThreadListTab('archived');
      await vi.waitFor(() => expect(service.loading()).toBe(false));
      fixture.detectChanges();
      expect(message()).toBe('No archived threads in “Play test”.');
    });

    it('moves a thread from the folder named in its row, and the selected ones from the bulk menu', () => {
      const folders = TestBed.inject(ThreadFoldersService);
      const moving = () => folders.moving()?.map(thread => thread.id);
      (fixture.nativeElement.querySelector('[data-testid="thread-row-folder"]') as HTMLButtonElement).click();
      expect(moving()).toEqual(['seeds']);
      folders.close();

      service.setAllSelected(['seeds', 'loose'], true);
      expect(component.bulkActions().map(action => action.label)).toEqual([
        'Archive',
        'Move to folder…',
        'Assign to personality…',
        'Delete',
      ]);
      component.onBulkAction('move');
      expect(moving()).toEqual(['seeds', 'loose']);
      expect(service.selectedCount()).toBe(2);
    });

    it('moves focus to the chips when the chosen folder is deleted', async () => {
      choose('Garden');
      const folders = TestBed.inject(ThreadFoldersService);
      vi.spyOn(folders, 'remove').mockImplementation(() => answerFolders(GAME));

      (bar()!.querySelector('[data-testid="thread-folder-delete"] button') as HTMLButtonElement).click();
      await vi.waitFor(() => expect(document.activeElement).toBe(chip('All threads')));
      expect(folders.remove).toHaveBeenCalledWith(GARDEN);
      expect(bar()).toBeNull();
    });
  });

  describe('Mark all read', () => {
    const markAllButton = () => fixture.nativeElement.querySelector('.panel__mark-read-btn') as HTMLButtonElement;

    async function reloadWithUnread(): Promise<void> {
      chatService.listAllChats.mockReturnValue(
        of({
          chats: [
            makeChat({ id: 'phantom', name: 'The Lighthouse Draft', unread_count: 3 }),
            makeChat({ id: 'aster', name: 'Equity Resilience Readout', unread_count: 1 }),
          ],
          truncated: false,
        }),
      );
      await service.refresh();
      fixture.detectChanges();
    }

    const badges = () => fixture.nativeElement.querySelectorAll('.thread-row__badge').length;

    it('is labelled and disabled when nothing is unread', () => {
      expect(markAllButton().getAttribute('aria-label')).toBe('Mark all threads as read');
      expect(markAllButton().disabled).toBe(true);
      expect(component.markAllReadTooltip()).toBe('No unread threads');
    });

    it('confirms, then clears every badge with one request', async () => {
      await reloadWithUnread();
      chatService.markAllChatsRead.mockReturnValue(of({ updated_count: 4 }));
      expect(badges()).toBe(2);
      expect(markAllButton().disabled).toBe(false);

      markAllButton().click();
      await fixture.whenStable();
      fixture.detectChanges();

      expect(confirmationSpy.confirm).toHaveBeenCalledWith(expect.objectContaining({ title: 'Mark all threads as read?' }));
      expect(chatService.markAllChatsRead).toHaveBeenCalledTimes(1);
      expect(badges()).toBe(0);
      expect(component.markAllReadStatus()).toBe('Marked 4 messages as read');
    });

    it('does nothing when the confirmation is cancelled', async () => {
      await reloadWithUnread();
      confirmationSpy.confirm.mockResolvedValue(false);

      markAllButton().click();
      await fixture.whenStable();
      fixture.detectChanges();

      expect(chatService.markAllChatsRead).not.toHaveBeenCalled();
      expect(badges()).toBe(2);
    });

    it('reports failure without clearing badges, and retries without re-confirming', async () => {
      await reloadWithUnread();
      chatService.markAllChatsRead.mockReturnValueOnce(throwError(() => new Error('Network down')));

      markAllButton().click();
      await fixture.whenStable();
      fixture.detectChanges();

      const alert = fixture.nativeElement.querySelector('.panel__notice--error') as HTMLElement;
      expect(alert.textContent).toContain('Could not mark threads as read (Network down)');
      expect(badges()).toBe(2);
      expect(component.markAllReadStatus()).toBe('');

      confirmationSpy.confirm.mockClear();
      chatService.markAllChatsRead.mockReturnValueOnce(of({ updated_count: 4 }));
      (Array.from(alert.querySelectorAll('button')) as HTMLButtonElement[]).find(b => b.textContent?.trim() === 'Retry')!.click();
      await fixture.whenStable();
      fixture.detectChanges();

      expect(confirmationSpy.confirm).not.toHaveBeenCalled();
      expect(fixture.nativeElement.querySelector('.panel__notice--error')).toBeNull();
      expect(badges()).toBe(0);
    });
  });

  describe('Jobs tab', () => {
    const tabs = () => Array.from(fixture.nativeElement.querySelectorAll('.panel__tabs [role="tab"]') as NodeListOf<HTMLButtonElement>);

    function job(overrides: Partial<AgentJob>): AgentJob {
      return {
        id: 'job',
        user_id: 'user-1',
        prompt: 'Summarize',
        schedule_input: 'every morning',
        schedule_type: 'cron',
        timezone: 'UTC',
        status: 'active',
        run_count: 1,
        created_at: '2026-04-01T00:00:00Z',
        updated_at: '2026-04-01T00:00:00Z',
        ...overrides,
      };
    }

    async function openJobsTab(): Promise<void> {
      tabs()[1].click();
      await vi.waitFor(() => expect(service.loading()).toBe(false));
      fixture.detectChanges();
    }

    it('sits between Active and Archived', () => {
      expect(tabs().map(tab => tab.textContent?.trim())).toEqual(['Active', 'Jobs', 'Archived']);
    });

    it('lists only job threads, fetched by id, with job status and next run', async () => {
      agentJobService.listAgentJobs.mockReturnValue(
        of({
          results: [
            job({ id: 'j1', chat_id: 'aster', title: 'Morning digest', next_run_at: '2026-10-01T09:00:00Z' }),
            job({ id: 'j2', chat_id: 'aster', title: 'Old one-off', status: 'complete', schedule_type: 'at' }),
            job({ id: 'j3', title: 'Never ran' }),
          ],
          total_count: 3,
          page: 1,
        }),
      );
      chatService.listAllChats.mockClear();
      chatService.listAllChats.mockReturnValue(
        of({
          chats: [makeChat({ id: 'aster', name: 'Equity Resilience Readout', archived: true })],
          truncated: false,
        }),
      );

      await openJobsTab();

      expect(component.threadListTab()).toBe('jobs');
      const filters = vi.mocked(chatService.listAllChats).mock.lastCall![1]!;
      expect(filters.ids).toBe('aster');
      expect(filters.archived).toBeUndefined();

      const text = fixture.nativeElement.textContent as string;
      expect(text).toContain('JOB');
      expect(text).toContain('Morning digest');
      expect(text).toContain('+1 more');
      expect(text).toContain('Next run');
      expect(text).not.toContain('The Lighthouse Draft');
      const link = fixture.nativeElement.querySelector('.thread-row__job-name') as HTMLAnchorElement;
      expect(link.getAttribute('href')).toBe('/agent-jobs/j1');
      // Archived job threads can be restored from the Jobs tab.
      expect(fixture.nativeElement.querySelector('.thread-row__archive--restore')).not.toBeNull();
    });

    it('shows an empty state when no job has a thread yet', async () => {
      agentJobService.listAgentJobs.mockReturnValue(of({ results: [job({ id: 'j3' })], total_count: 1, page: 1 }));
      chatService.listAllChats.mockClear();

      await openJobsTab();

      expect(chatService.listAllChats).not.toHaveBeenCalled();
      expect(fixture.nativeElement.textContent).toContain('No threads have a scheduled job yet');
    });

    it('shows an error when jobs fail to load', async () => {
      agentJobService.listAgentJobs.mockReturnValue(throwError(() => new Error('Jobs unavailable')));

      await openJobsTab();

      expect(fixture.nativeElement.querySelector('.ui-data-table__message--error')?.textContent).toContain('Jobs unavailable');
    });

    it('leaves the Active tab unchanged after visiting Jobs', async () => {
      await openJobsTab();
      chatService.listAllChats.mockClear();
      tabs()[0].click();
      await vi.waitFor(() => expect(service.loading()).toBe(false));
      fixture.detectChanges();

      const filters = vi.mocked(chatService.listAllChats).mock.lastCall?.[1];
      expect(filters?.ids).toBeUndefined();
      expect(filters?.archived).toBeUndefined();
      expect(fixture.nativeElement.textContent).not.toContain('JOB');
      expect(fixture.nativeElement.textContent).toContain('ARCHIVE?');
    });
  });
});
