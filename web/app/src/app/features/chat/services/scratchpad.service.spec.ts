import type { MockedObject } from 'vitest';
import { TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { Subject, of, throwError } from 'rxjs';

import { ChatContext } from '../../../core/models/chat.model';
import { ChatService } from '../../../core/services/chat.service';
import { ScratchpadService } from './scratchpad.service';

type ChatServiceMock = Pick<MockedObject<ChatService>, 'getChatContext' | 'patchChatContext'>;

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
    await service.load('chat-1', true);

    expect(chatService.getChatContext).toHaveBeenCalledWith('chat-1');
    expect(service.value()).toBe('initial note');
    expect(service.summary()).toBe('summary');
  });

  it('debounces save and patches context', async () => {
    await service.load('chat-1', true);
    service.updateDraft('new draft');
    await new Promise(resolve => setTimeout(resolve, 560));

    expect(chatService.patchChatContext).toHaveBeenCalledWith('chat-1', { active_scratchpad: 'new draft' });
    expect(service.status()).toBe('saved');
  });

  it('saves text typed just before another thread opens, and reads that thread only once it is saved', async () => {
    const saving = new Subject<ChatContext>();
    chatService.patchChatContext.mockReturnValue(saving);
    await service.load('chat-1', true);
    service.updateDraft('last words');

    const opening = service.load('chat-2', true);
    expect(chatService.patchChatContext).toHaveBeenCalledWith('chat-1', { active_scratchpad: 'last words' });
    // Both threads can show the same personality's scratchpad: reading first would show the old text.
    expect(chatService.getChatContext).not.toHaveBeenCalledWith('chat-2');

    chatService.getChatContext.mockReturnValue(of({ chat_id: 'chat-2', active_scratchpad: 'last words', summary: '' }));
    saving.next({ chat_id: 'chat-1', active_scratchpad: '', summary: '' });
    saving.complete();
    await opening;
    expect(service.value()).toBe('last words');
    expect(service.status()).toBe('idle');
  });

  it('keeps text typed while a save is in flight when a checkpoint refreshes the scratchpad', async () => {
    const saving = new Subject<ChatContext>();
    chatService.patchChatContext.mockReturnValue(saving);
    await service.load('chat-1', true);
    chatService.getChatContext.mockClear();
    service.updateDraft('one');
    const save = service.saveNow();
    service.updateDraft('one two');
    saving.next({ chat_id: 'chat-1', active_scratchpad: '', summary: '' });
    saving.complete();
    await save;

    await service.refresh();

    expect(chatService.getChatContext).not.toHaveBeenCalled();
    expect(service.value()).toBe('one two');
    expect(service.status()).toBe('idle');
    service.dispose();
  });

  it('keeps the text and shows the error when reopening the same thread finds the save failing', async () => {
    chatService.patchChatContext.mockReturnValue(throwError(() => new Error('offline')));
    await service.load('chat-1', true);
    service.updateDraft('only copy');

    await service.load('chat-1', true);

    expect(service.value()).toBe('only copy');
    expect(service.status()).toBe('error');
    expect(service.loading()).toBe(false);
  });
});
