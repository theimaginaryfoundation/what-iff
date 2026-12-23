import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { of, throwError } from 'rxjs';

import { Chat } from '../../../core/models/chat.model';
import { Memory } from '../../../core/models/memory.model';
import { ChatService } from '../../../core/services/chat.service';
import { MemoryService } from '../../../core/services/memory.service';
import { GLOBAL_SCOPE_LABEL } from '../helpers/memory-vm.helpers';
import { MemoryCreateDialogComponent, MemoryCreateLevel } from './memory-create-dialog.component';

const PERSONALITIES = [
  { id: 'persona-a', label: 'Nova' },
  { id: 'persona-b', label: 'Echo' },
];

function chat(id: string, partial: Partial<Chat> = {}): Chat {
  return {
    id,
    user_id: 'u-1',
    name: `Thread ${id}`,
    personality_id: 'persona-a',
    created_at: '2026-08-01T00:00:00Z',
    updated_at: '2026-08-01T00:00:00Z',
    ...partial,
  };
}

const CREATED: Memory = {
  id: 'm-new',
  content: 'Likes rain.',
  level: 'global',
  type: 'Context',
  status: 'active',
  confidence: 0.6,
  starred: false,
  created_at: '2026-08-28T00:00:00Z',
  updated_at: '2026-08-28T00:00:00Z',
};

describe('MemoryCreateDialogComponent', () => {
  let fixture: ComponentFixture<MemoryCreateDialogComponent>;
  let component: MemoryCreateDialogComponent;
  let createMemory: ReturnType<typeof vi.fn>;
  let listChatsPage: ReturnType<typeof vi.fn>;

  async function setup(
    options: { initialLevel?: MemoryCreateLevel; initialPersonalityId?: string | null; personalities?: typeof PERSONALITIES } = {},
  ): Promise<void> {
    TestBed.resetTestingModule();
    createMemory = vi.fn().mockReturnValue(of(CREATED));
    listChatsPage = vi
      .fn()
      .mockReturnValue(of({ results: [chat('chat-a', { personality_name: 'Nova' }), chat('chat-b')], total_count: 2, page: 1 }));
    await TestBed.configureTestingModule({
      imports: [MemoryCreateDialogComponent],
      providers: [
        provideZonelessChangeDetection(),
        { provide: MemoryService, useValue: { createMemory } },
        { provide: ChatService, useValue: { listChatsPage } },
      ],
    }).compileComponents();
    fixture = TestBed.createComponent(MemoryCreateDialogComponent);
    component = fixture.componentInstance;
    fixture.componentRef.setInput('personalities', options.personalities ?? PERSONALITIES);
    if (options.initialLevel) fixture.componentRef.setInput('initialLevel', options.initialLevel);
    if (options.initialPersonalityId !== undefined) fixture.componentRef.setInput('initialPersonalityId', options.initialPersonalityId);
    fixture.detectChanges();
    await fixture.whenStable();
  }

  function host(): HTMLElement {
    return fixture.nativeElement as HTMLElement;
  }

  function saveButton(): HTMLButtonElement {
    const buttons = Array.from(host().querySelectorAll('ui-button button')) as HTMLButtonElement[];
    return buttons.find(button => button.textContent?.includes('Save memory'))!;
  }

  function typeContent(text: string): void {
    const textarea = host().querySelector('textarea[name="memory-create-content"]') as HTMLTextAreaElement;
    textarea.value = text;
    textarea.dispatchEvent(new Event('input'));
    fixture.detectChanges();
  }

  afterEach(() => fixture?.destroy());

  it('opens on the user level, labelled with the shared scope label, and needs content to save', async () => {
    await setup();
    expect(component.level()).toBe('global');
    expect(host().textContent).toContain(GLOBAL_SCOPE_LABEL);
    expect(saveButton().disabled).toBe(true);

    typeContent('   ');
    expect(saveButton().disabled).toBe(true);
    typeContent('Likes rain.');
    expect(saveButton().disabled).toBe(false);
  });

  it('creates a user-level memory with trimmed content and emits it', async () => {
    await setup();
    const created = vi.fn();
    component.created.subscribe(created);

    typeContent('  Likes rain.  ');
    saveButton().click();

    expect(createMemory).toHaveBeenCalledWith({ content: 'Likes rain.', level: 'global', type: 'Context' });
    expect(created).toHaveBeenCalledWith(CREATED);
  });

  it('pins a personality memory, defaulting to the first personality', async () => {
    await setup();
    component.setLevel('personality');
    fixture.detectChanges();
    await fixture.whenStable();
    expect(component.personalityId()).toBe('persona-a');

    const select = host().querySelector('select[name="memory-create-personality"]') as HTMLSelectElement;
    select.value = select.options[1].value;
    select.dispatchEvent(new Event('change'));
    typeContent('Prefers short replies.');
    component.submit();

    expect(createMemory).toHaveBeenCalledWith({
      content: 'Prefers short replies.',
      level: 'personality',
      type: 'Context',
      pinned_personality_id: 'persona-b',
    });
  });

  it('starts on the personality the list is filtered to', async () => {
    await setup({ initialLevel: 'personality', initialPersonalityId: 'persona-b' });
    expect(component.level()).toBe('personality');
    expect(component.personalityId()).toBe('persona-b');
  });

  it('falls back to the user level for an unknown initial personality', async () => {
    await setup({ initialLevel: 'personality', initialPersonalityId: 'gone' });
    expect(component.level()).toBe('global');
  });

  it('disables the personality option when there are no personalities', async () => {
    await setup({ personalities: [] });
    const radio = host().querySelector('[data-testid="memory-create-level-personality"]') as HTMLInputElement;
    expect(radio.disabled).toBe(true);
  });

  it('loads threads only when the thread level is picked and requires one', async () => {
    await setup();
    expect(listChatsPage).not.toHaveBeenCalled();

    component.setLevel('thread');
    fixture.detectChanges();
    expect(listChatsPage).toHaveBeenCalledWith(1, 100);
    const options = Array.from((host().querySelector('select[name="memory-create-thread"]') as HTMLSelectElement).options).map(o =>
      o.textContent?.trim(),
    );
    expect(options).toEqual(['Choose a thread…', 'Thread chat-a · Nova', 'Thread chat-b']);

    typeContent('Budget is 5k.');
    expect(component.canSubmit()).toBe(false);
    component.threadId.set('chat-b');
    expect(component.canSubmit()).toBe(true);
    component.submit();

    expect(createMemory).toHaveBeenCalledWith({ content: 'Budget is 5k.', level: 'thread', type: 'Context', chat_id: 'chat-b' });

    component.setLevel('global');
    component.setLevel('thread');
    expect(listChatsPage).toHaveBeenCalledTimes(1);
  });

  it('shows the server error and stays open when saving fails', async () => {
    await setup();
    createMemory.mockReturnValue(throwError(() => new Error('Chat not found')));
    const created = vi.fn();
    component.created.subscribe(created);

    typeContent('Likes rain.');
    component.submit();
    fixture.detectChanges();

    expect(created).not.toHaveBeenCalled();
    expect(component.saving()).toBe(false);
    expect(host().querySelector('[role="alert"]')?.textContent).toContain('Chat not found');
  });

  it('ignores a backdrop click once something is typed, but closes on Escape or the close button', async () => {
    await setup();
    const cancel = vi.fn();
    component.cancel.subscribe(cancel);

    component.onDismiss('backdrop');
    expect(cancel).toHaveBeenCalledTimes(1);

    typeContent('Draft');
    component.onDismiss('backdrop');
    expect(cancel).toHaveBeenCalledTimes(1);
    component.onDismiss('escape');
    component.onDismiss('close-button');
    expect(cancel).toHaveBeenCalledTimes(3);
  });
});
