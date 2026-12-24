import type { MockedObject } from 'vitest';
import { TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { Subject, of, throwError } from 'rxjs';

import { ChatContext } from '../../../core/models/chat.model';
import { ChatService } from '../../../core/services/chat.service';
import { ScratchpadService, ScratchpadTarget } from './scratchpad.service';

type ChatServiceMock = Pick<MockedObject<ChatService>, 'getChatContext' | 'patchChatContext'>;

const CHAT_1: ScratchpadTarget = { chatId: 'chat-1', personalityId: 'x', sandboxed: false };
const CHAT_2: ScratchpadTarget = { ...CHAT_1, chatId: 'chat-2' };

describe('ScratchpadService', () => {
  let service: ScratchpadService;
  let chatService: ChatServiceMock;

  beforeEach(() => {
    chatService = {
      getChatContext: vi.fn().mockName('ChatService.getChatContext'),
      patchChatContext: vi.fn().mockName('ChatService.patchChatContext'),
    } as unknown as ChatServiceMock;
    chatService.getChatContext.mockReturnValue(
      of({
        chat_id: 'chat-1',
        active_scratchpad: 'initial note',
        summary: 'summary',
      }),
    );
    chatService.patchChatContext.mockReturnValue(
      of({
        chat_id: 'chat-1',
        active_scratchpad: 'saved',
        summary: 'summary',
      }),
    );

    TestBed.configureTestingModule({
      providers: [provideZonelessChangeDetection(), ScratchpadService, { provide: ChatService, useValue: chatService }],
    });
    service = TestBed.inject(ScratchpadService);
  });

  it('loads context for active chat', async () => {
    await service.load(CHAT_1, true);

    expect(chatService.getChatContext).toHaveBeenCalledWith('chat-1');
    expect(service.value()).toBe('initial note');
    expect(service.summary()).toBe('summary');
  });

  it('debounces save and patches context', async () => {
    await service.load(CHAT_1, true);
    service.updateDraft('new draft');
    await new Promise(resolve => setTimeout(resolve, 560));

    expect(chatService.patchChatContext).toHaveBeenCalledWith('chat-1', { active_scratchpad: 'new draft' });
    expect(service.status()).toBe('saved');
  });

  it('sends back whose scratchpad the text was loaded from', async () => {
    chatService.getChatContext.mockReturnValue(
      of({ chat_id: 'chat-1', personality_id: 'x', context_scope: 'account', active_scratchpad: 'note', summary: '' }),
    );
    await service.load(CHAT_1, true);
    service.updateDraft('edited');
    await service.saveNow();

    expect(chatService.patchChatContext).toHaveBeenCalledWith('chat-1', {
      active_scratchpad: 'edited',
      personality_id: 'x',
      context_scope: 'account',
    });
  });

  it('saves an edit still waiting for its timer before loading another thread', async () => {
    const calls: string[] = [];
    chatService.getChatContext.mockImplementation((id: string) => {
      calls.push(`load ${id}`);
      return of({ chat_id: id, active_scratchpad: `note of ${id}`, summary: '' });
    });
    chatService.patchChatContext.mockImplementation((id: string, body) => {
      calls.push(`save ${id}: ${body.active_scratchpad}`);
      return of({ chat_id: id, active_scratchpad: body.active_scratchpad, summary: '' });
    });
    await service.load(CHAT_1, true);
    service.updateDraft('typed just now');
    await service.load(CHAT_2, true);

    expect(calls).toEqual(['load chat-1', 'save chat-1: typed just now', 'load chat-2']);
    expect(service.value()).toBe('note of chat-2');
  });

  it('reads the next thread only once the save of the last one is answered', async () => {
    const saving = new Subject<ChatContext>();
    chatService.patchChatContext.mockReturnValue(saving);
    await service.load(CHAT_1, true);
    service.updateDraft('last words');

    const opening = service.load(CHAT_2, true);
    await vi.waitFor(() => expect(chatService.patchChatContext).toHaveBeenCalledWith('chat-1', { active_scratchpad: 'last words' }));
    // Both threads can show the same personality's scratchpad: reading first would show the old text.
    expect(chatService.getChatContext).not.toHaveBeenCalledWith('chat-2');

    chatService.getChatContext.mockReturnValue(of({ chat_id: 'chat-2', active_scratchpad: 'last words', summary: '' }));
    saving.next({ chat_id: 'chat-1', active_scratchpad: 'last words', summary: '' });
    saving.complete();
    await opening;
    expect(service.value()).toBe('last words');
    expect(service.status()).toBe('idle');
  });

  it('saves a waiting edit when the same thread is loaded again', async () => {
    await service.load(CHAT_1, true);
    service.updateDraft('typed just now');
    await service.load(CHAT_1, true);

    expect(chatService.patchChatContext).toHaveBeenCalledWith('chat-1', { active_scratchpad: 'typed just now' });
  });

  it('keeps an edit that could not be saved while the thread shows the same scratchpad', async () => {
    chatService.patchChatContext.mockReturnValue(throwError(() => new Error('offline')));
    await service.load(CHAT_1, true);
    service.updateDraft('typed just now');
    await service.load(CHAT_1, true);

    expect(service.value()).toBe('typed just now');
    expect(service.error()).toBe('offline');
    expect(service.status()).toBe('error');
    expect(service.loading()).toBe(false);
  });

  describe('after a save failed', () => {
    const answerWith = (text: string) =>
      chatService.getChatContext.mockImplementation((id: string) => of({ chat_id: id, active_scratchpad: text, summary: '' }));

    beforeEach(async () => {
      await service.load(CHAT_1, true);
      chatService.patchChatContext.mockReturnValueOnce(throwError(() => new Error('offline')));
      service.updateDraft('typed offline');
      await service.saveNow();
      chatService.patchChatContext.mockClear();
    });

    it('does not send the edit over newer notes by itself, but keeps it for the person to save', async () => {
      answerWith('newer notes');
      await service.load(CHAT_1, true);

      expect(chatService.patchChatContext).not.toHaveBeenCalled();
      expect(service.value()).toBe('typed offline');
      expect(service.error()).toBe('offline');
      expect(service.loading()).toBe(false);
      await service.saveNow();
      expect(chatService.patchChatContext).toHaveBeenCalledWith('chat-1', { active_scratchpad: 'typed offline' });
    });

    it('shows the newer notes on another thread, and says the edit was lost', async () => {
      answerWith('newer notes');
      await service.load(CHAT_2, true);

      expect(chatService.patchChatContext).not.toHaveBeenCalled();
      expect(service.value()).toBe('newer notes');
      expect(service.error()).toContain('could not be saved');
    });

    it('sends the edit again when the stored text has not changed', async () => {
      await service.load(CHAT_2, true);

      expect(chatService.patchChatContext).toHaveBeenCalledWith('chat-1', { active_scratchpad: 'typed offline' });
      expect(service.error()).toBeNull();
    });
  });

  it('never carries an edit over to another scratchpad, and says so when it is lost', async () => {
    chatService.patchChatContext.mockReturnValue(throwError(() => new Error('refused')));
    await service.load(CHAT_1, true);
    service.updateDraft('notes for x');
    chatService.getChatContext.mockReturnValue(of({ chat_id: 'chat-1', active_scratchpad: 'notes of y', summary: '' }));
    await service.load({ ...CHAT_1, personalityId: 'y' }, true);

    expect(service.value()).toBe('notes of y');
    expect(service.error()).toContain('could not be saved');
    expect(chatService.patchChatContext).toHaveBeenCalledTimes(1);
  });

  it('does not save over a thread whose scratchpad could not be loaded', async () => {
    await service.load(CHAT_1, true);
    chatService.getChatContext.mockReturnValue(throwError(() => new Error('offline')));
    await service.load(CHAT_2, true);

    expect(service.value()).toBe('');
    expect(service.loaded()).toBe(false);
    await service.saveNow();
    expect(chatService.patchChatContext).not.toHaveBeenCalled();
  });

  it('shows the newest load when an older one answers later', async () => {
    const slow = new Subject<ChatContext>();
    chatService.getChatContext.mockReturnValueOnce(slow);
    const first = service.load(CHAT_1, true);
    chatService.getChatContext.mockReturnValue(of({ chat_id: 'chat-1', active_scratchpad: 'notes of y', summary: '' }));
    await service.load({ ...CHAT_1, personalityId: 'y' }, true);
    slow.next({ chat_id: 'chat-1', active_scratchpad: 'notes of x', summary: '' });
    slow.complete();
    await first;

    expect(service.value()).toBe('notes of y');
  });

  it('still saves text typed while a save was running', async () => {
    await service.load(CHAT_1, true);
    const inFlight = new Subject<ChatContext>();
    chatService.patchChatContext.mockReturnValueOnce(inFlight);
    service.updateDraft('one');
    const save = service.saveNow();
    service.updateDraft('one two');
    inFlight.next({ chat_id: 'chat-1', active_scratchpad: 'one', summary: '' });
    inFlight.complete();
    await save;

    expect(service.status()).not.toBe('saved');
    chatService.getChatContext.mockClear();
    await service.refresh();
    expect(chatService.getChatContext).not.toHaveBeenCalled();
    expect(service.value()).toBe('one two');
    await new Promise(resolve => setTimeout(resolve, 560));
    expect(chatService.patchChatContext).toHaveBeenLastCalledWith('chat-1', { active_scratchpad: 'one two' });
    expect(service.status()).toBe('saved');
  });
});
