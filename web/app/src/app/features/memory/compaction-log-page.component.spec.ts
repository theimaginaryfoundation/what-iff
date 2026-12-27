import type { MockedObject } from 'vitest';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { provideRouter, Router } from '@angular/router';
import { of, Subject, throwError } from 'rxjs';

import { ChatService } from '../../core/services/chat.service';
import { ConfirmationService } from '../../core/services/confirmation.service';
import { MemoryService } from '../../core/services/memory.service';
import { PersonalityService } from '../../core/services/personality.service';
import { CompactionEvent } from '../../core/models/memory.model';
import { Personality, PersonalityPromptChange } from '../../core/models/personality.model';
import { provideTestChatGroups } from '../../core/services/chat-groups.test-fixtures';
import { CompactionLogPageComponent } from './compaction-log-page.component';

describe('CompactionLogPageComponent', () => {
  let component: CompactionLogPageComponent;
  let fixture: ComponentFixture<CompactionLogPageComponent>;
  let personalityService: {
    listAllPersonalities: ReturnType<typeof vi.fn>;
    listPromptChanges: ReturnType<typeof vi.fn>;
    revertPromptChange: ReturnType<typeof vi.fn>;
  };
  let confirmation: { confirm: ReturnType<typeof vi.fn> };
  let listChatsPage: ReturnType<typeof vi.fn>;

  const event: CompactionEvent = {
    id: 'checkpoint-1',
    chat_id: 'chat-1',
    chat_name: 'A long-running project conversation',
    reason: 'assistant_messages_since_checkpoint (20) >= 20',
    loaded_memories: [{ memory_id: 'memory-1', content: 'User prefers concise updates.', scope: 'global' }],
    created_at: '2026-08-11T12:00:00Z',
    updated_at: '2026-08-11T12:00:00Z',
  };

  const personality: Personality = {
    id: 'personality-9',
    name: 'Vera',
    system_prompt: 'Current prompt',
    auto_pin_memories: false,
    cover_image_id: null,
    cover_image_url: null,
    expressions_enabled: true,
    image_style: 'auto',
    created_at: '2026-08-11T00:00:00Z',
    updated_at: '2026-08-11T00:00:00Z',
    stats: { chat_count: 1, last_used_at: null },
  };

  const promptChange: PersonalityPromptChange = {
    id: 'change-1',
    user_id: 'user-1',
    personality_id: 'personality-9',
    old_prompt: 'Old prompt text',
    new_prompt: 'New prompt text',
    action: 'edit',
    created_at: '2026-08-12T12:00:00Z',
  };

  beforeEach(async () => {
    const memoryService = {
      listCompactionEvents: vi.fn().mockName('MemoryService.listCompactionEvents'),
      revertSnapshot: vi.fn().mockName('MemoryService.revertSnapshot'),
    };
    memoryService.listCompactionEvents.mockReturnValue(of({ results: [event], total_count: 1, page: 1 }));

    listChatsPage = vi.fn().mockName('ChatService.listChatsPage');
    listChatsPage.mockReturnValue(of({ results: [{ id: 'chat-1', group_id: null }], total_count: 1, page: 1 }));
    const chatService = {
      listAllChats: vi.fn().mockName('ChatService.listAllChats'),
      listChatsPage,
    };
    chatService.listAllChats.mockReturnValue(of({ chats: [], truncated: false }));

    personalityService = {
      listAllPersonalities: vi.fn().mockName('PersonalityService.listAllPersonalities'),
      listPromptChanges: vi.fn().mockName('PersonalityService.listPromptChanges'),
      revertPromptChange: vi.fn().mockName('PersonalityService.revertPromptChange'),
    };
    personalityService.listAllPersonalities.mockReturnValue(of([personality]));
    personalityService.listPromptChanges.mockReturnValue(of([promptChange]));
    personalityService.revertPromptChange.mockReturnValue(of({ ...promptChange, id: 'change-2', action: 'revert' }));

    confirmation = { confirm: vi.fn().mockName('ConfirmationService.confirm') };
    confirmation.confirm.mockResolvedValue(true);

    await TestBed.configureTestingModule({
      imports: [CompactionLogPageComponent],
      providers: [
        provideZonelessChangeDetection(),
        provideRouter([]),
        provideTestChatGroups(),
        { provide: MemoryService, useValue: memoryService },
        { provide: ChatService, useValue: chatService },
        { provide: PersonalityService, useValue: personalityService },
        { provide: ConfirmationService, useValue: confirmation },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(CompactionLogPageComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
    component.toggleExpanded(event);
    fixture.detectChanges();
  });

  it('shows labeled, human-readable status chips', () => {
    const text = fixture.nativeElement.textContent;
    expect(text).toContain('Thread');
    expect(text).toContain('A long-running project conversation');
    expect(text).toContain('Checkpoint');
    expect(text).toContain('Turn limit reached');
    expect(text).toContain('Memory changes');
    expect(text).not.toContain('(20) >= 20');
  });

  it('keeps personality prompt audit details collapsed by default so the checkpoint feed stays visible', () => {
    const toggle = fixture.nativeElement.querySelector('[data-testid="prompt-change-toggle"]') as HTMLButtonElement | null;
    expect(personalityService.listPromptChanges).toHaveBeenCalledWith('personality-9');
    expect(toggle).not.toBeNull();
    expect(toggle?.getAttribute('aria-expanded')).toBe('false');
    expect(fixture.nativeElement.textContent).toContain('Personality prompt changes');
    expect(fixture.nativeElement.textContent).toContain('A long-running project conversation');
    expect(fixture.nativeElement.textContent).not.toContain('Old prompt text');
    expect(fixture.nativeElement.textContent).not.toContain('New prompt text');

    component.togglePromptChanges();
    fixture.detectChanges();

    expect(toggle?.getAttribute('aria-expanded')).toBe('true');
    expect(fixture.nativeElement.textContent).toContain('Vera');
    expect(fixture.nativeElement.textContent).toContain('Old prompt text');
    expect(fixture.nativeElement.textContent).toContain('New prompt text');
    expect(fixture.nativeElement.textContent).toContain('Restore previous');
  });

  it('restores a historical personality prompt through the audit entry', async () => {
    personalityService.listPromptChanges.mockClear();
    await component.revertPromptChange({ ...promptChange, personality_name: 'Vera' });

    expect(confirmation.confirm).toHaveBeenCalled();
    expect(personalityService.revertPromptChange).toHaveBeenCalledWith('personality-9', 'change-1');
    expect(personalityService.listPromptChanges).toHaveBeenCalledWith('personality-9');
    expect(component.notice()).toBe('Prompt restored for Vera.');
  });

  it('keeps the other prompt changes when one personality fails to load', () => {
    component.personalities.set([personality, { ...personality, id: 'personality-10', name: 'Milo' }]);
    personalityService.listPromptChanges.mockImplementation((id: string) =>
      id === 'personality-10' ? throwError(() => new Error('boom')) : of([promptChange]),
    );

    component.updateFilters('', '');
    component.togglePromptChanges();
    fixture.detectChanges();

    const text = fixture.nativeElement.textContent;
    expect(text).toContain('Old prompt text');
    expect(text).toContain("Couldn't load prompt changes for 1 of 2 personalities");
  });

  it('loads prompt changes a few personalities at a time, and all of them', () => {
    const pending: Subject<PersonalityPromptChange[]>[] = [];
    component.personalities.set(Array.from({ length: 20 }, (_, i) => ({ ...personality, id: `personality-${i}` })));
    personalityService.listPromptChanges.mockClear();
    personalityService.listPromptChanges.mockImplementation(() => {
      const request = new Subject<PersonalityPromptChange[]>();
      pending.push(request);
      return request;
    });

    component.updateFilters('', '');
    expect(personalityService.listPromptChanges).toHaveBeenCalledTimes(6);

    for (let i = 0; i < 20; i++) {
      pending[i].next([{ ...promptChange, id: `change-${i}` }]);
      pending[i].complete();
    }
    expect(personalityService.listPromptChanges).toHaveBeenCalledTimes(20);
    expect(component.promptChanges()).toHaveLength(20);
    expect(component.promptChangesLoading()).toBe(false);
  });

  it('collapses and expands the loaded memories segment', () => {
    const toggle = fixture.nativeElement.querySelector('.loaded-memories-toggle') as HTMLButtonElement | null;
    expect(toggle, 'loaded memories toggle').not.toBeNull();
    expect(toggle?.getAttribute('aria-expanded')).toBe('true');
    expect(toggle?.querySelector('.compaction-toggle__chevron')).not.toBeNull();
    expect(component.isLoadedMemoriesCollapsed(event)).toBe(false);
    expect(fixture.nativeElement.textContent).toContain('User prefers concise updates.');

    component.toggleLoadedMemories(event);
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('.loaded-memories-toggle')?.getAttribute('aria-expanded')).toBe('false');
    expect(component.isLoadedMemoriesCollapsed(event)).toBe(true);
    expect(fixture.nativeElement.textContent).not.toContain('User prefers concise updates.');

    component.toggleLoadedMemories(event);
    expect(component.isLoadedMemoriesCollapsed(event)).toBe(false);
  });

  it('shows no other-context section for a checkpoint recorded before loaded context existed', () => {
    expect(fixture.nativeElement.textContent).not.toContain('Other loaded context');
    expect(component.loadedContextGroups(event)).toEqual([]);
  });

  it('lists the non-memory context a segment loaded, grouped by type', () => {
    const withContext: CompactionEvent = {
      ...event,
      id: 'checkpoint-ctx',
      loaded_context: [
        { type: 'file', ref: 'file:f1', name: 'notes/journal.md', via: 'agent_file_read', content: 'Tuesday: rain' },
        { type: 'entity', ref: 'entity:alex', via: 'retrieved', content: '- entity "Alex": runs the book club' },
        { type: 'thread', name: 'Trip planning', via: 'find_context', content: 'user: where to?' },
        { type: 'summary', ref: 'summary:c9', name: 'Rome', via: 'find_context', content: 'went to Rome' },
        { type: 'entity', ref: 'entity:sam', name: 'Sam', via: 'entity_get', content: 'Sam is a neighbour' },
      ],
    };
    component.events.set([withContext]);
    fixture.detectChanges();
    component.toggleExpanded(withContext);
    fixture.detectChanges();

    // A fixed order: entities, summaries, files, then conversation excerpts.
    expect(component.loadedContextGroups(withContext).map(g => [g.type, g.items.length])).toEqual([
      ['entity', 2],
      ['summary', 1],
      ['file', 1],
      ['thread', 1],
    ]);
    const text = fixture.nativeElement.textContent;
    expect(text).toContain('Other loaded context (5)');
    expect(text).toContain('Entities (2)');
    expect(text).toContain('Conversation summaries (1)');
    expect(text).toContain('Files (1)');
    expect(text).toContain('Conversation excerpts (1)');
    expect(text).toContain('notes/journal.md');
    expect(text).toContain('entity:alex'); // no name: the ref stands in
    expect(text).toContain('Fetched before the turn');
    expect(text).toContain('Read with agent_file_read');
    expect(text).toContain('Tuesday: rain');
  });

  it('collapses the other-context segment', () => {
    const withContext: CompactionEvent = {
      ...event,
      id: 'checkpoint-ctx-2',
      loaded_context: [{ type: 'entity', ref: 'entity:alex', name: 'Alex', via: 'retrieved', content: 'runs the book club' }],
    };
    component.events.set([withContext]);
    fixture.detectChanges();
    component.toggleExpanded(withContext);
    fixture.detectChanges();
    expect(fixture.nativeElement.textContent).toContain('runs the book club');

    component.toggleLoadedContext(withContext);
    fixture.detectChanges();
    expect(component.isLoadedContextCollapsed(withContext)).toBe(true);
    expect(fixture.nativeElement.textContent).toContain('Other loaded context (1)');
    expect(fixture.nativeElement.textContent).not.toContain('runs the book club');
  });

  it('renders created memories from a checkpoint', () => {
    const withCreated: CompactionEvent = {
      ...event,
      id: 'checkpoint-2',
      created_memories: [{ memory_id: 'memory-2', content: 'User is allergic to shellfish.', scope: 'global' }],
    };
    component.events.set([withCreated]);
    fixture.detectChanges();
    component.toggleExpanded(withCreated);
    fixture.detectChanges();

    const text = fixture.nativeElement.textContent;
    expect(text).toContain('New memories (1)');
    expect(text).toContain('User is allergic to shellfish.');
  });

  const snapshot = (id: string, content: string, chatId: string | null) => ({
    id,
    kind: 'scratchpad' as const,
    chat_id: chatId,
    personality_id: 'personality-9',
    content,
    created_at: '2026-08-11T12:00:00Z',
  });

  async function show(checkpoint: CompactionEvent): Promise<void> {
    component.events.set([checkpoint]);
    fixture.detectChanges();
    for (let i = 0; i < 3; i++) await new Promise(r => setTimeout(r, 0));
    component.toggleExpanded(checkpoint);
    fixture.detectChanges();
  }

  it.each([
    ['a shared sandbox', 'g-shared', '(shared sandbox “Harbor”)', 'every thread with this personality in the shared sandbox “Harbor”'],
    ['a folder', 'g-folder', '(this thread only)', "this sandboxed thread's own scratchpad"],
    ['no folder', null, '(this thread only)', "this sandboxed thread's own scratchpad"],
  ])('says whose notes restoring a scratchpad changes, for a sandboxed thread in %s', async (_where, groupId, label, message) => {
    listChatsPage.mockReturnValue(of({ results: [{ id: 'chat-2', group_id: groupId }], total_count: 1, page: 1 }));
    const revertSnapshot = (TestBed.inject(MemoryService) as MockedObject<MemoryService>).revertSnapshot;
    revertSnapshot.mockReturnValue(of(snapshot('s1', 'old', 'chat-2')));
    const old = snapshot('s1', 'old', 'chat-2');
    await show({ ...event, id: 'checkpoint-9', chat_id: 'chat-2', old_scratchpad: old, new_scratchpad: snapshot('s2', 'new', 'chat-2') });
    expect(fixture.nativeElement.textContent).toContain(label);

    await component.revert(old);
    expect(confirmation.confirm).toHaveBeenCalledWith(expect.objectContaining({ message: expect.stringContaining(message) }));
    expect(revertSnapshot).toHaveBeenCalledWith('s1');
  });

  it('does not say a restore touches one thread while it is not known whether others share the sandbox', async () => {
    listChatsPage.mockReturnValue(throwError(() => new Error('offline')));
    const old = snapshot('s1', 'old', 'chat-3');
    await show({ ...event, id: 'checkpoint-9', old_scratchpad: old, new_scratchpad: snapshot('s2', 'new', 'chat-3') });
    expect(fixture.nativeElement.textContent).not.toContain('(this thread only)');

    confirmation.confirm.mockResolvedValue(false);
    await component.revert(old);
    expect(confirmation.confirm).toHaveBeenCalledWith(
      expect.objectContaining({ message: expect.stringContaining('If other threads share that sandbox, it changes for them too.') }),
    );
  });

  it("labels a sandboxed thread's own scratchpad as this thread only", async () => {
    const shared: CompactionEvent = {
      ...event,
      id: 'checkpoint-3',
      old_scratchpad: snapshot('s1', 'old', null),
      new_scratchpad: snapshot('s2', 'new', null),
    };
    const sandboxed: CompactionEvent = {
      ...event,
      id: 'checkpoint-4',
      old_scratchpad: snapshot('s3', 'old', 'chat-1'),
      new_scratchpad: snapshot('s4', 'new', 'chat-1'),
    };
    for (const [ev, label] of [
      [shared, '(personality-wide)'],
      [sandboxed, '(this thread only)'],
    ] as const) {
      await show(ev);
      expect(fixture.nativeElement.textContent).toContain(label);
    }
  });

  it('maps checkpoint reason codes to human-readable labels', () => {
    expect(component.checkpointReasonLabel('last_input_tokens (12000) >= 12000')).toBe('Input size limit reached');
    expect(component.checkpointReasonLabel('estimated_context_tokens (900000) >= 900000')).toBe('Conversation size limit reached');
    expect(component.checkpointReasonLabel(null)).toBe('Checkpoint created');
  });

  it('narrows results by thread and personality filters', () => {
    const memoryService = TestBed.inject(MemoryService) as MockedObject<MemoryService>;
    memoryService.listCompactionEvents.mockClear();
    personalityService.listPromptChanges.mockClear();

    component.updateFilters('chat-42', 'personality-9');

    expect(component.selectedChatID()).toBe('chat-42');
    expect(component.selectedPersonalityID()).toBe('personality-9');
    expect(memoryService.listCompactionEvents).toHaveBeenCalledWith(1, 20, {
      chat_id: 'chat-42',
      personality_id: 'personality-9',
    });
    expect(personalityService.listPromptChanges).toHaveBeenCalledWith('personality-9');
  });

  it('collapses and expands the summaries section', () => {
    expect(component.isSectionCollapsed(event, 'summary')).toBe(false);
    expect(fixture.nativeElement.textContent).toContain('Thread summary');

    component.toggleSection(event, 'summary');
    fixture.detectChanges();
    expect(component.isSectionCollapsed(event, 'summary')).toBe(true);
    expect(fixture.nativeElement.textContent).not.toContain('Thread summary');

    component.toggleSection(event, 'summary');
    fixture.detectChanges();
    expect(component.isSectionCollapsed(event, 'summary')).toBe(false);
    expect(fixture.nativeElement.textContent).toContain('Thread summary');
  });

  it('opened from a thread (?chat=), filters to it and expands its newest checkpoint', async () => {
    const memoryService = TestBed.inject(MemoryService) as MockedObject<MemoryService>;
    memoryService.listCompactionEvents.mockClear();
    const older: CompactionEvent = { ...event, id: 'checkpoint-0', created_at: '2026-08-10T12:00:00Z' };
    memoryService.listCompactionEvents.mockReturnValue(of({ results: [event, older], total_count: 2, page: 1 }));
    await TestBed.inject(Router).navigate([], { queryParams: { chat: 'chat-1' } });

    const linked = TestBed.createComponent(CompactionLogPageComponent);
    linked.detectChanges();

    expect(linked.componentInstance.selectedChatID()).toBe('chat-1');
    expect(memoryService.listCompactionEvents).toHaveBeenCalledWith(1, 20, { chat_id: 'chat-1', personality_id: undefined });
    expect(linked.componentInstance.isExpanded(event)).toBe(true);
    expect(linked.componentInstance.isExpanded(older)).toBe(false);

    linked.componentInstance.load(1);
    linked.componentInstance.toggleExpanded(event);
    linked.componentInstance.load(1);
    expect(linked.componentInstance.isExpanded(event)).toBe(false);
  });

  it('opened from one checkpoint (&event=), expands that one, looking through later pages for it', async () => {
    const memoryService = TestBed.inject(MemoryService) as MockedObject<MemoryService>;
    memoryService.listCompactionEvents.mockClear();
    const wanted: CompactionEvent = { ...event, id: 'checkpoint-old' };
    memoryService.listCompactionEvents.mockImplementation((page = 1) =>
      of({ results: page === 2 ? [wanted] : [event], total_count: 21, page }),
    );
    const scroll = vi.fn();
    Element.prototype.scrollIntoView = scroll;
    await TestBed.inject(Router).navigate([], { queryParams: { chat: 'chat-1', event: 'checkpoint-old' } });

    const linked = TestBed.createComponent(CompactionLogPageComponent);
    await linked.whenStable();
    expect(linked.componentInstance.page()).toBe(2);
    expect([...linked.componentInstance.expandedIds()]).toEqual(['checkpoint-old']);
    expect(scroll).toHaveBeenCalled();
  });

  it('goes back to the first page when the linked checkpoint is not there', async () => {
    const memoryService = TestBed.inject(MemoryService) as MockedObject<MemoryService>;
    memoryService.listCompactionEvents.mockImplementation((page = 1) => of({ results: [event], total_count: 21, page }));
    await TestBed.inject(Router).navigate([], { queryParams: { chat: 'chat-1', event: 'gone' } });

    const linked = TestBed.createComponent(CompactionLogPageComponent);
    await linked.whenStable();
    expect(linked.componentInstance.page()).toBe(1);
    expect(linked.componentInstance.expandedIds().size).toBe(0);
  });

  it('opens the originating thread at the checkpoint message', () => {
    const router = TestBed.inject(Router);
    const navigateSpy = vi.spyOn(router, 'navigate').mockResolvedValue(true);

    const withMessage: CompactionEvent = { ...event, assistant_message_id: 'msg-77' };
    component.openThread(withMessage);
    expect(navigateSpy).toHaveBeenCalledWith(['/chat', 'chat-1'], { queryParams: { checkpoint: 'msg-77' } });

    navigateSpy.mockClear();
    component.openThread(event);
    expect(navigateSpy).toHaveBeenCalledWith(['/chat', 'chat-1'], { queryParams: undefined });
  });
});
