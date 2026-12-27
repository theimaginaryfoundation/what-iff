import type { MockedObject } from 'vitest';
import { HttpErrorResponse } from '@angular/common/http';
import { TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { Subject, of, throwError } from 'rxjs';

import { ChatContext } from '../../../core/models/chat.model';
import { ChatService } from '../../../core/services/chat.service';
import { ScratchpadService, ScratchpadTarget } from './scratchpad.service';

type ChatServiceMock = Pick<MockedObject<ChatService>, 'getChatContext' | 'patchChatContext'>;

const CHAT_1: ScratchpadTarget = { chatId: 'chat-1', personalityId: 'x', sandboxed: false, groupId: null };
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

  it('sends nothing when nothing was typed, so an old text never replaces newer notes', async () => {
    await service.load(CHAT_1, true);
    await service.saveNow();

    expect(chatService.patchChatContext).not.toHaveBeenCalled();
    expect(service.status()).toBe('saved');
  });

  describe('refresh', () => {
    const answer = (text: string, summary = 'summary') => of({ chat_id: 'chat-1', active_scratchpad: text, summary } as ChatContext);

    it('asks for nothing before a scratchpad was opened', async () => {
      await service.refresh();
      expect(chatService.getChatContext).not.toHaveBeenCalled();
    });

    it('keeps the text on screen until the newer one is there', async () => {
      await service.load(CHAT_1, true);
      const reading = new Subject<ChatContext>();
      chatService.getChatContext.mockReturnValue(reading);
      const refresh = service.refresh();
      expect(service.loading()).toBe(false);
      expect(service.loaded()).toBe(true);
      expect(service.value()).toBe('initial note');

      reading.next({ chat_id: 'chat-1', active_scratchpad: 'initial note\n\nadded', summary: 'later' } as ChatContext);
      reading.complete();
      await refresh;
      expect(service.value()).toBe('initial note\n\nadded');
      expect(service.summary()).toBe('later');
    });

    it('leaves alone what the person starts typing meanwhile, even once that is saved', async () => {
      await service.load(CHAT_1, true);
      const reading = new Subject<ChatContext>();
      chatService.getChatContext.mockReturnValue(reading);
      const refresh = service.refresh();
      service.updateDraft('typed');
      chatService.patchChatContext.mockReturnValue(answer('typed'));
      await service.saveNow();
      reading.next({ chat_id: 'chat-1', active_scratchpad: 'read before the save', summary: '' } as ChatContext);
      reading.complete();
      await refresh;

      expect(service.value()).toBe('typed');
    });

    it('says nothing when it fails', async () => {
      await service.load(CHAT_1, true);
      chatService.getChatContext.mockReturnValue(throwError(() => new Error('offline')));
      await service.refresh();

      expect(service.value()).toBe('initial note');
      expect(service.error()).toBeNull();
    });

    it('loads a scratchpad that could not be loaded before', async () => {
      chatService.getChatContext.mockReturnValueOnce(throwError(() => new Error('offline')));
      await service.load(CHAT_1, true);
      await service.refresh();

      expect(service.loaded()).toBe(true);
      expect(service.error()).toBeNull();
    });
  });

  describe('in a sandbox, where other threads may write the same notes', () => {
    const SHARED: ScratchpadTarget = { ...CHAT_1, sandboxed: true, groupId: 'garden' };
    const context = (text: string): ChatContext => ({
      chat_id: 'chat-1',
      personality_id: 'x',
      context_scope: 'sandbox',
      active_scratchpad: text,
      summary: '',
    });
    const lastSave = () => {
      const body = chatService.patchChatContext.mock.lastCall![1];
      return { text: body.active_scratchpad, from: body.edited_from };
    };
    const refused = (message: string) =>
      throwError(() => new Error(message, { cause: new HttpErrorResponse({ status: 409, error: { message } }) }));

    beforeEach(async () => {
      chatService.getChatContext.mockReturnValue(of(context('facts')));
      await service.load(SHARED, true);
    });

    it('says what each save was edited from, and takes over what the server made of it', async () => {
      chatService.patchChatContext.mockReturnValue(of(context('facts!\n\nadded elsewhere')));
      service.updateDraft('facts!');
      await service.saveNow();
      expect(lastSave()).toEqual({ text: 'facts!', from: 'facts' });
      expect(service.value()).toBe('facts!\n\nadded elsewhere');
      expect(service.status()).toBe('saved');

      service.updateDraft('facts!\n\nadded elsewhere, and more');
      await service.saveNow();
      expect(lastSave().from).toBe('facts!\n\nadded elsewhere');
    });

    it('says so for empty notes too', async () => {
      chatService.getChatContext.mockReturnValue(of(context('')));
      await service.load({ ...SHARED, chatId: 'chat-2' }, true);
      service.updateDraft('first');
      await service.saveNow();
      expect(lastSave().from).toBe('');
    });

    it('keeps text typed during a save, as an edit of the text that save sent', async () => {
      const saving = new Subject<ChatContext>();
      chatService.patchChatContext.mockReturnValueOnce(saving);
      service.updateDraft('one');
      const save = service.saveNow();
      service.updateDraft('one two');
      saving.next(context('one\n\nadded elsewhere'));
      saving.complete();
      await save;
      expect(service.value()).toBe('one two');

      chatService.patchChatContext.mockReturnValue(of(context('one two\n\nadded elsewhere')));
      await vi.waitFor(() => expect(lastSave()).toEqual({ text: 'one two', from: 'one' }));
      expect(service.value()).toBe('one two\n\nadded elsewhere');
    });

    it('loads again when the thread loses its shared sandbox', async () => {
      chatService.getChatContext.mockReturnValue(of(context('its own copy')));
      await service.load({ ...SHARED, groupId: null }, true);
      expect(service.value()).toBe('its own copy');
    });

    it('sends an edit that failed to save again when the thread is left, for the server to judge', async () => {
      chatService.patchChatContext.mockReturnValueOnce(throwError(() => new Error('offline')));
      service.updateDraft('typed offline');
      await service.saveNow();
      chatService.getChatContext.mockReturnValue(of(context('facts\n\nadded elsewhere')));
      await service.load({ ...SHARED, chatId: 'chat-2' }, true);

      expect(chatService.patchChatContext).toHaveBeenCalledTimes(2);
      expect(lastSave()).toEqual({ text: 'typed offline', from: 'facts' });
      expect(service.error()).toBeNull();
    });

    describe('after a save that got no answer', () => {
      beforeEach(async () => {
        chatService.patchChatContext.mockReturnValueOnce(throwError(() => new Error('timed out')));
        service.updateDraft('one');
        await service.saveNow();
        service.updateDraft('one two');
        chatService.patchChatContext.mockReturnValue(of(context('one two')));
      });

      it.each([
        ['was stored', 'one', 'one'],
        ['was not stored', 'facts', 'facts'],
        ['was stored, and notes were added', 'one\n\nadded elsewhere', 'one'],
        ['was not stored, and notes were added', 'facts\n\nadded elsewhere', 'facts'],
        ['was not stored, and the notes were changed', 'one more fact', 'facts'],
      ])('says what the next one was edited from when it %s', async (_, stored, from) => {
        chatService.getChatContext.mockReturnValue(of(context(stored)));
        await service.saveNow();
        expect(lastSave()).toEqual({ text: 'one two', from });
        expect(service.status()).toBe('saved');

        chatService.getChatContext.mockClear();
        service.updateDraft('one two three');
        await service.saveNow();
        expect(chatService.getChatContext).not.toHaveBeenCalled();
        expect(lastSave().from).toBe('one two');
      });

      it.each([
        ['typed at the end', 'facts\nmore', 'facts\nmore\n\nadded elsewhere', 'facts\nmore'],
        ['typed at the end, not stored', 'facts\nmore', 'facts\n\nadded elsewhere', 'facts'],
        ['deleted at the end', 'fa', 'fa\n\nadded elsewhere', 'fa'],
        ['ending in a space', 'facts\nmore ', 'facts\nmore ', 'facts\nmore '],
        ['ending in a no-break space', 'facts\nmore\u00a0', 'facts\nmore\u00a0\n\nadded elsewhere', 'facts\nmore\u00a0'],
        ['blank lines that did not arrive', 'facts\n\n\n\n\n', 'facts\n\nadded elsewhere', 'facts'],
      ])('does not take text for a note that someone else added: %s', async (_, sent, stored, from) => {
        await service.load(null, true);
        chatService.getChatContext.mockReturnValue(of(context('facts')));
        await service.load(SHARED, true);
        chatService.patchChatContext.mockReturnValueOnce(throwError(() => new Error('timed out')));
        service.updateDraft(sent);
        await service.saveNow();
        chatService.getChatContext.mockReturnValue(of(context(stored)));
        service.updateDraft('rewritten');
        await service.saveNow();
        expect(lastSave()).toEqual({ text: 'rewritten', from });
      });

      it.each(['facts', 'facts\n\n\n\n\n\n\n\n\n\n\n'])(
        'keeps a deletion that did not arrive from coming back as an added note',
        async left => {
          await service.load(null, true);
          chatService.getChatContext.mockReturnValue(of(context('facts\n\nold note')));
          await service.load(SHARED, true);
          chatService.patchChatContext.mockReturnValueOnce(throwError(() => new Error('timed out')));
          service.updateDraft(left);
          await service.saveNow();
          service.updateDraft('facts!');
          await service.saveNow();
          expect(lastSave()).toEqual({ text: 'facts!', from: 'facts\n\nold note' });
        },
      );

      it('sends nothing while that can not be read, and finds out again on the next try', async () => {
        chatService.getChatContext.mockReturnValueOnce(throwError(() => new Error('offline')));
        await service.saveNow();
        expect(chatService.patchChatContext).toHaveBeenCalledTimes(1);
        expect(service.status()).toBe('error');
        expect(service.value()).toBe('one two');

        chatService.getChatContext.mockReturnValue(of(context('one')));
        await service.saveNow();
        expect(lastSave()).toEqual({ text: 'one two', from: 'one' });
      });
    });

    it('does not read the notes again after a save the server refused', async () => {
      const tooLong = new Error('Too long', { cause: new HttpErrorResponse({ status: 400 }) });
      chatService.patchChatContext.mockReturnValueOnce(throwError(() => tooLong));
      service.updateDraft('far too long');
      await service.saveNow();
      chatService.getChatContext.mockClear();

      service.updateDraft('shorter');
      await service.saveNow();
      expect(chatService.getChatContext).not.toHaveBeenCalled();
      expect(lastSave()).toEqual({ text: 'shorter', from: 'facts' });
    });

    describe('when the notes were changed elsewhere', () => {
      beforeEach(async () => {
        chatService.patchChatContext.mockReturnValue(refused('These notes were changed somewhere else'));
        service.updateDraft('my version');
        await service.saveNow();
        chatService.patchChatContext.mockClear();
      });

      it('keeps the typed text and does not try again by itself', async () => {
        expect(service.conflict()).toBe(true);
        expect(service.error()).toBe('These notes were changed somewhere else');

        service.updateDraft('my version, longer');
        await new Promise(resolve => setTimeout(resolve, 560));
        await service.refresh();
        await service.load(SHARED, true);

        expect(chatService.patchChatContext).not.toHaveBeenCalled();
        expect(service.value()).toBe('my version, longer');
        expect(service.error()).toBe('These notes were changed somewhere else');
      });

      it('shows the stored notes when asked, and saves edits of them again', async () => {
        chatService.getChatContext.mockReturnValue(of(context('their version')));
        await service.showStored();
        expect(service.value()).toBe('their version');
        expect(service.conflict()).toBe(false);
        expect(service.error()).toBeNull();

        chatService.patchChatContext.mockReturnValue(of(context('their version, and mine')));
        service.updateDraft('their version, and mine');
        await service.saveNow();
        expect(lastSave().from).toBe('their version');
      });

      it('keeps the typed text when the stored notes can not be read', async () => {
        chatService.getChatContext.mockReturnValue(throwError(() => new Error('offline')));
        await service.showStored();

        expect(service.value()).toBe('my version');
        expect(service.conflict()).toBe(true);
        expect(service.error()).toBe('offline');
      });

      it('says that the edit was lost when another thread is opened', async () => {
        chatService.getChatContext.mockReturnValue(of(context('their version')));
        await service.load({ ...SHARED, chatId: 'chat-2' }, true);

        expect(chatService.patchChatContext).not.toHaveBeenCalled();
        expect(service.value()).toBe('their version');
        expect(service.conflict()).toBe(false);
        expect(service.error()).toContain('could not be saved');
      });
    });

    it('does not send text typed while a save was on its way to being refused', async () => {
      const saving = new Subject<ChatContext>();
      chatService.patchChatContext.mockReturnValue(saving);
      service.updateDraft('one');
      const first = service.saveNow();
      service.updateDraft('one two');
      const second = service.saveNow();
      saving.error(new Error('changed', { cause: new HttpErrorResponse({ status: 409 }) }));
      await Promise.all([first, second]);

      expect(chatService.patchChatContext).toHaveBeenCalledTimes(1);
      expect(service.value()).toBe('one two');
      expect(service.conflict()).toBe(true);
    });
  });
});
