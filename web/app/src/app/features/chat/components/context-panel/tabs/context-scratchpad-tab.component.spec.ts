import type { Mock } from 'vitest';
import { HttpErrorResponse } from '@angular/common/http';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { of, throwError } from 'rxjs';

import { ChatGroup } from '../../../../../core/models/chat-group.model';
import { ChatService } from '../../../../../core/services/chat.service';
import { RightPanelService } from '../../../../../core/services/right-panel.service';
import { ContextPanelService } from '../../../services/context-panel.service';
import { ScratchpadService } from '../../../services/scratchpad.service';
import { ContextScratchpadTabComponent } from './context-scratchpad-tab.component';

describe('ContextScratchpadTabComponent', () => {
  let fixture: ComponentFixture<ContextScratchpadTabComponent>;
  let chatService: { getChatContext: Mock; patchChatContext: Mock };

  beforeEach(async () => {
    chatService = {
      getChatContext: vi.fn().mockName('ChatService.getChatContext'),
      patchChatContext: vi.fn().mockName('ChatService.patchChatContext'),
    };
    chatService.getChatContext.mockReturnValue(
      of({
        chat_id: 'chat-1',
        active_scratchpad: 'note',
        summary: 'summary',
      }),
    );
    chatService.patchChatContext.mockReturnValue(
      of({
        chat_id: 'chat-1',
        active_scratchpad: 'note',
        summary: 'summary',
      }),
    );

    await TestBed.configureTestingModule({
      imports: [ContextScratchpadTabComponent],
      providers: [
        provideZonelessChangeDetection(),
        ScratchpadService,
        ContextPanelService,
        {
          provide: RightPanelService,
          useValue: {
            setVisible: vi.fn().mockName('RightPanelService.setVisible'),
          },
        },
        { provide: ChatService, useValue: chatService },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(ContextScratchpadTabComponent);
    fixture.componentRef.setInput('chatId', 'chat-1');
    fixture.componentRef.setInput('canSave', true);
    fixture.componentRef.setInput('personalityId', 'x');
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();
  });

  it('renders scratchpad editor for active thread', () => {
    const textarea = fixture.nativeElement.querySelector('textarea') as HTMLTextAreaElement | null;
    expect(textarea).not.toBeNull();
  });

  it("shows a sandboxed thread's own scratchpad, saying it stays in the thread", async () => {
    fixture.componentRef.setInput('sandboxed', true);
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('textarea')).not.toBeNull();
    expect(fixture.nativeElement.querySelector('[data-testid=scratchpad-sandboxed]')?.textContent).toContain('keeps its own scratchpad');
    expect(fixture.nativeElement.querySelector('#scratchpad-help')?.textContent).toContain('Kept for this thread only');
  });

  it('does not mention the sandbox for an ordinary thread', () => {
    expect(fixture.nativeElement.querySelector('[data-testid=scratchpad-sandboxed]')).toBeNull();
    expect(fixture.nativeElement.querySelector('#scratchpad-help')?.textContent).toContain('Shared by every thread');
  });

  it('shows the active personality name in the scratchpad heading', () => {
    fixture.componentRef.setInput('personalityName', 'Aurex');
    fixture.detectChanges();

    const label = fixture.nativeElement.querySelector('label.label') as HTMLLabelElement | null;
    expect(label?.textContent?.trim()).toBe(`Aurex's Scratchpad`);
  });

  async function settle(): Promise<void> {
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();
  }

  const textarea = () => fixture.nativeElement.querySelector('textarea') as HTMLTextAreaElement;

  describe('opening another thread right after typing', () => {
    const type = (text: string) => {
      textarea().value = text;
      textarea().dispatchEvent(new Event('input'));
    };
    const openNextThread = async () => {
      fixture.componentRef.setInput('chatId', 'chat-2');
      fixture.detectChanges();
      await vi.waitFor(() => {
        fixture.detectChanges();
        expect(textarea()).not.toBeNull();
      });
    };

    it('keeps the box in place while typing goes on there', async () => {
      type('last words');
      // Both threads show the same personality's scratchpad, so the text is the same in the next one.
      chatService.getChatContext.mockReturnValue(of({ chat_id: 'chat-2', active_scratchpad: 'last words', summary: '' }));
      await openNextThread();
      const box = textarea();
      expect(box.value).toBe('last words');
      chatService.getChatContext.mockClear();
      chatService.patchChatContext.mockClear();

      type('last words, and more');
      fixture.detectChanges();

      expect(textarea()).toBe(box);
      expect(box.disabled).toBe(false);
      expect(chatService.getChatContext).not.toHaveBeenCalled();
      expect(chatService.patchChatContext).not.toHaveBeenCalled();
    });

    it('says so when that text could not be saved', async () => {
      chatService.patchChatContext.mockReturnValue(throwError(() => new Error('offline')));
      type('last words');
      await openNextThread();

      expect(textarea().value).toBe('note');
      expect(fixture.nativeElement.querySelector('[role="alert"]')?.textContent).toContain('could not be saved');
    });
  });

  it("shows the other personality's scratchpad when the thread changes personality", async () => {
    chatService.getChatContext.mockReturnValue(of({ chat_id: 'chat-1', active_scratchpad: 'notes of y', summary: '' }));
    fixture.componentRef.setInput('personalityId', 'y');
    await settle();

    expect(textarea().value).toBe('notes of y');
  });

  it("shows the personality's scratchpad when the thread leaves its sandbox", async () => {
    fixture.componentRef.setInput('sandboxed', true);
    await settle();
    chatService.getChatContext.mockReturnValue(of({ chat_id: 'chat-1', active_scratchpad: 'shared notes', summary: '' }));
    fixture.componentRef.setInput('sandboxed', false);
    await settle();

    expect(textarea().value).toBe('shared notes');
  });

  describe('in a shared sandbox', () => {
    const garden = { id: 'garden', name: 'Garden', context_scope: 'sandbox', thread_count: 1 } as ChatGroup;
    const context = (text: string) => of({ chat_id: 'chat-1', context_scope: 'sandbox', active_scratchpad: text, summary: '' });
    const text = (selector: string) => fixture.nativeElement.querySelector(selector)?.textContent.replace(/\s+/g, ' ').trim();

    beforeEach(async () => {
      document.body.appendChild(fixture.nativeElement);
      chatService.getChatContext.mockReturnValue(context('facts'));
      fixture.componentRef.setInput('sandboxed', true);
      fixture.componentRef.setInput('groupId', 'garden');
      fixture.componentRef.setInput('sharedSandbox', garden);
      await settle();
    });

    afterEach(() => fixture.nativeElement.remove());

    it('says which threads share the notes, and that they are not the personality’s own', () => {
      expect(text('[data-testid=scratchpad-shared-sandbox]')).toContain('threads in “Garden” with this personality share these notes');
      expect(text('[data-testid=scratchpad-shared-sandbox]')).toContain("not the personality's own scratchpad");
      expect(text('#scratchpad-help')).toBe('Autosaves. Shared by the threads in “Garden” with this personality.');
      expect(textarea().placeholder).toContain('“Garden”');
      expect(fixture.nativeElement.querySelector('[data-testid=scratchpad-sandboxed]')).toBeNull();
    });

    it('is not loaded again when the sandbox is renamed or its threads are counted', async () => {
      chatService.getChatContext.mockClear();
      fixture.componentRef.setInput('sharedSandbox', { ...garden, name: 'Yard', thread_count: 2 });
      await settle();

      expect(text('#scratchpad-help')).toContain('“Yard”');
      expect(chatService.getChatContext).not.toHaveBeenCalled();
    });

    it('is loaded again when the sandbox is gone', async () => {
      chatService.getChatContext.mockReturnValue(context('its own copy'));
      fixture.componentRef.setInput('sharedSandbox', null);
      await settle();
      expect(textarea().value).toBe('its own copy');
      expect(text('#scratchpad-help')).toContain('Kept for this thread only');
    });

    it('keeps the caret when notes from another thread arrive', async () => {
      textarea().focus();
      textarea().setSelectionRange(2, 2);
      chatService.getChatContext.mockReturnValue(context('facts\n\nadded elsewhere'));
      const box = textarea();
      await TestBed.inject(ScratchpadService).refresh();
      await settle();

      expect(textarea()).toBe(box);
      expect(box.value).toBe('facts\n\nadded elsewhere');
      expect(box.selectionStart).toBe(2);
      expect(document.activeElement).toBe(box);
    });

    it('offers the current notes after a refused save, and says what that costs', async () => {
      chatService.patchChatContext.mockReturnValue(
        throwError(() => new Error('Changed somewhere else', { cause: new HttpErrorResponse({ status: 409 }) })),
      );
      textarea().value = 'mine';
      textarea().dispatchEvent(new Event('input'));
      await fixture.componentInstance.saveNow();
      await settle();

      expect(textarea().value).toBe('mine');
      expect(text('[role=alert]')).toContain('Changed somewhere else');
      expect(text('[role=alert]')).toContain('Copy to composer');
      expect(text('.actions')).not.toContain('Save now');

      chatService.getChatContext.mockReturnValue(context('theirs'));
      (fixture.nativeElement.querySelector('[data-testid=scratchpad-show-current] button') as HTMLButtonElement).click();
      await settle();
      await settle();
      expect(textarea().value).toBe('theirs');
      expect(fixture.nativeElement.querySelector('[role=alert]')).toBeNull();
      expect(text('.actions')).toContain('Save now');
      expect(document.activeElement).toBe(fixture.nativeElement.querySelector('section'));
    });
  });

  it('does not say who shares the notes while that is not known, and loads a shared sandbox’s only once', async () => {
    fixture.componentRef.setInput('sandboxed', true);
    fixture.componentRef.setInput('groupId', 'garden');
    fixture.componentRef.setInput('sharedSandbox', undefined);
    await settle();
    expect(fixture.nativeElement.querySelector('[data-testid=scratchpad-sandboxed]')).toBeNull();
    expect(fixture.nativeElement.querySelector('#scratchpad-help')?.textContent.trim()).toBe('Autosaves.');

    chatService.getChatContext.mockClear();
    fixture.componentRef.setInput('sharedSandbox', { id: 'garden', name: 'Garden', context_scope: 'sandbox' } as ChatGroup);
    await settle();
    expect(chatService.getChatContext).not.toHaveBeenCalled();
  });

  it('cannot be edited after a failed load, and offers to try again', async () => {
    chatService.getChatContext.mockReturnValue(throwError(() => new Error('offline')));
    fixture.componentRef.setInput('chatId', 'chat-2');
    await settle();

    expect(textarea().disabled).toBe(true);
    expect(textarea().value).toBe('');
    const buttons = Array.from(fixture.nativeElement.querySelectorAll('button')) as HTMLButtonElement[];
    expect(buttons.some(button => button.textContent?.includes('Save now'))).toBe(false);

    chatService.getChatContext.mockReturnValue(of({ chat_id: 'chat-2', active_scratchpad: 'note 2', summary: '' }));
    buttons.find(button => button.textContent?.includes('Try again'))!.click();
    await settle();
    expect(textarea().disabled).toBe(false);
    expect(textarea().value).toBe('note 2');
  });
});
