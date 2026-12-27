import type { Mock } from 'vitest';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { of, throwError } from 'rxjs';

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
