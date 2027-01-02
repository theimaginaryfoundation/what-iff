import { TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { provideHttpClient, withXhr } from '@angular/common/http';
import { provideHttpClientTesting, HttpTestingController } from '@angular/common/http/testing';

import { MessageService } from './message.service';
import { ChatMessage } from '../models/message.model';

describe('MessageService', () => {
  let service: MessageService;
  let httpMock: HttpTestingController;

  const makeMessage = (overrides: Partial<ChatMessage> = {}): ChatMessage => ({
    id: 'msg-1',
    chat_id: 'chat-1',
    message: 'Hello',
    origin: 'User',
    read_status: 'read',
    sent_at: '2026-06-23T00:00:00Z',
    ...overrides,
  });

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [provideZonelessChangeDetection(), provideHttpClient(withXhr()), provideHttpClientTesting(), MessageService],
    });
    service = TestBed.inject(MessageService);
    httpMock = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    httpMock.verify();
  });

  it('starts with an empty message list', () => {
    expect(service.getMessages()).toEqual([]);
  });

  it('appends a new message to the list', () => {
    const message = makeMessage();
    service.addMessageToList(message);

    expect(service.getMessages()).toEqual([message]);
  });

  it('appends a second, distinct message rather than replacing the first', () => {
    const first = makeMessage({ id: 'msg-1', message: 'First' });
    const second = makeMessage({ id: 'msg-2', message: 'Second' });

    service.addMessageToList(first);
    service.addMessageToList(second);

    expect(service.getMessages()).toEqual([first, second]);
  });

  it('updates an existing message in place when adding by an id already in the list', () => {
    const original = makeMessage({ message: 'Original text' });
    const updated = makeMessage({ message: 'Updated text' });

    service.addMessageToList(original);
    service.addMessageToList(updated);

    const messages = service.getMessages();
    expect(messages.length).toBe(1);
    expect(messages[0].message).toBe('Updated text');
  });

  // Regression test for PR #236: two concurrent fetchers (e.g. a poller and a
  // streaming/socket update) delivering the same message id used to both push
  // onto the list with a naive append, producing a duplicate rendered message.
  // addMessageToList now looks up the id first and replaces in place instead
  // of always appending, so a "race" of two updates for the same id must
  // collapse to a single list entry with the content of the later update.
  it('dedupes by id when two updates for the same message race each other', () => {
    const chatId = 'chat-1';
    service.setCurrentChatId(chatId);

    const fetchA = makeMessage({ id: 'msg-race', chat_id: chatId, message: 'From fetch A' });
    const fetchB = makeMessage({ id: 'msg-race', chat_id: chatId, message: 'From fetch B (latest)' });

    // Simulate both fetchers delivering the same message id, one after another.
    service.addMessageToList(fetchA);
    service.addMessageToList(fetchB);

    const messages = service.getMessages();
    const matching = messages.filter(m => m.id === 'msg-race');

    expect(matching.length).toBe(1);
    expect(matching[0].message).toBe('From fetch B (latest)');
  });

  it('ignores messages for a chat other than the current active chat', () => {
    service.setCurrentChatId('chat-1');
    const otherChatMessage = makeMessage({ id: 'msg-other', chat_id: 'chat-2' });

    service.addMessageToList(otherChatMessage);

    expect(service.getMessages()).toEqual([]);
  });

  it('clears messages and resets typing state', () => {
    service.addMessageToList(makeMessage());
    service.setAssistantTyping(true);

    service.clearMessages();

    expect(service.getMessages()).toEqual([]);
    let isTyping = true;
    service.isAssistantTyping$.subscribe(v => (isTyping = v));
    expect(isTyping).toBe(false);
  });

  it.each([
    { failed: 'chat-1', typing: false },
    { failed: 'chat-2', typing: true },
  ])('after a failed send to $failed, typing in the open chat-1 is $typing', ({ failed, typing }) => {
    vi.spyOn(console, 'error').mockImplementation(() => {});
    let isTyping = false;
    service.isAssistantTyping$.subscribe(v => (isTyping = v));
    service.setCurrentChatId('chat-1');
    service.setAssistantTyping(true);
    service.sendMessage(failed, { message: 'hi', origin: 'User' }).subscribe({ error: () => {} });
    httpMock.expectOne(req => req.url.endsWith(`/${failed}/chat-message`)).flush({}, { status: 500, statusText: 'Error' });
    expect(isTyping).toBe(typing);
  });

  it('marks unread assistant messages in the chat as read', () => {
    const chatId = 'chat-1';
    const unreadAssistantMessage = makeMessage({
      id: 'msg-assistant',
      chat_id: chatId,
      origin: 'Assistant',
      read_status: 'unread',
    });
    service.addMessageToList(unreadAssistantMessage);

    service.markAssistantMessagesRead(chatId);

    const messages = service.getMessages();
    expect(messages[0].read_status).toBe('read');
  });

  it('initial page sends page (not cursor) and replaces the list newest-at-bottom', () => {
    // API returns newest-first; the service reverses so newest sits at the bottom.
    const newer = makeMessage({ id: 'msg-2', sent_at: '2026-06-23T00:00:02Z' });
    const older = makeMessage({ id: 'msg-1', sent_at: '2026-06-23T00:00:01Z' });

    service.listMessages('chat-1', 1, 50).subscribe();

    const req = httpMock.expectOne(r => r.url.endsWith('/chat-1/chat-message'));
    expect(req.request.params.get('page')).toBe('1');
    expect(req.request.params.get('cursor')).toBeNull();
    expect(req.request.params.get('include_total')).toBe('false');
    req.flush({ results: [newer, older], page: 1, total_count: 2, next_cursor: 'cursor-older' });

    expect(service.getMessages().map(m => m.id)).toEqual(['msg-1', 'msg-2']);
  });

  it('a cursor request sends cursor (not page) and prepends older messages', () => {
    service.listMessages('chat-1', 1, 50).subscribe();
    const initial = httpMock.expectOne(r => r.url.endsWith('/chat-1/chat-message'));
    initial.flush({
      results: [makeMessage({ id: 'msg-3', sent_at: '2026-06-23T00:00:03Z' })],
      page: 1,
      total_count: 3,
      next_cursor: 'cursor-older',
    });
    expect(service.getMessages().map(m => m.id)).toEqual(['msg-3']);

    // Older batch via the cursor: prepends ahead of what's already loaded.
    service.listMessages('chat-1', 1, 200, undefined, 'cursor-older').subscribe();
    const older = httpMock.expectOne(r => r.url.endsWith('/chat-1/chat-message'));
    expect(older.request.params.get('cursor')).toBe('cursor-older');
    expect(older.request.params.get('page')).toBeNull();
    expect(older.request.params.get('limit')).toBe('200');
    expect(older.request.params.get('include_total')).toBe('false');
    older.flush({
      results: [
        makeMessage({ id: 'msg-2', sent_at: '2026-06-23T00:00:02Z' }),
        makeMessage({ id: 'msg-1', sent_at: '2026-06-23T00:00:01Z' }),
      ],
      page: 1,
      total_count: 3,
      next_cursor: 'cursor-oldest',
    });

    expect(service.getMessages().map(m => m.id)).toEqual(['msg-1', 'msg-2', 'msg-3']);
  });

  describe('a page answered after another chat was opened', () => {
    const lateMessage = () => makeMessage({ id: 'late', chat_id: 'chat-1' });
    const shown = () => makeMessage({ id: 'shown', chat_id: 'chat-2' });

    beforeEach(() => service.setCurrentChatId('chat-1'));

    function openOtherChatThenAnswer(messages: ChatMessage[]): void {
      const req = httpMock.expectOne(r => r.url.endsWith('/chat-1/chat-message'));
      service.setCurrentChatId('chat-2');
      service.clearMessages();
      if (messages.length > 0) service.addMessageToList(messages[0]);
      req.flush({ results: [lateMessage()], page: 1, next_cursor: 'cursor-older' });
    }

    it('does not replace the open chat with the first page of the last one', () => {
      const answered = vi.fn();
      service.listMessages('chat-1', 1, 50).subscribe(answered);
      openOtherChatThenAnswer([shown()]);

      expect(service.getMessages().map(m => m.id)).toEqual(['shown']);
      expect(answered).toHaveBeenCalledTimes(1);
    });

    it('does not prepend an older page of the last chat', () => {
      service.listMessages('chat-1', 1, 50, undefined, 'cursor').subscribe();
      openOtherChatThenAnswer([shown()]);

      expect(service.getMessages().map(m => m.id)).toEqual(['shown']);
    });

    it('does not reconcile the last chat into the list the open one just cleared', () => {
      const answered = vi.fn();
      service.reconcileLatestPage('chat-1', 50).subscribe(answered);
      openOtherChatThenAnswer([]);

      expect(service.getMessages()).toEqual([]);
      expect(answered).toHaveBeenCalledWith({ appended: 0, gap: false });
    });
  });

  describe('listOriginalMessages', () => {
    it('puts the original thread’s messages above a fork’s, unless the fork was left', () => {
      service.setCurrentChatId('fork');
      service.addMessageToList(makeMessage({ id: 'copy', chat_id: 'fork' }));
      const original = (id: string) => makeMessage({ id, chat_id: 'original' });
      const ask = () => service.listOriginalMessages('fork', 'original', 50, 'cursor-1').subscribe();
      const answer = (...results: ChatMessage[]) =>
        httpMock
          .expectOne(r => r.url.endsWith('/original/chat-message') && r.params.get('cursor') === 'cursor-1')
          .flush({ results, page: 1 });

      ask();
      answer(original('b'), original('a'));
      expect(service.getMessages().map(m => m.id)).toEqual(['a', 'b', 'copy']);

      ask();
      service.setCurrentChatId('other');
      answer(original('z'));
      expect(service.getMessages().map(m => m.id)).toEqual(['a', 'b', 'copy']);
    });
  });

  describe('reconcileLatestPage', () => {
    const load = (...ids: string[]) => ids.forEach(id => service.addMessageToList(makeMessage({ id })));
    const reconcile = (...newestFirst: ChatMessage[]) => {
      const answered = vi.fn();
      service.reconcileLatestPage('chat-1', 50).subscribe(answered);
      httpMock.expectOne(r => r.url.endsWith('/chat-1/chat-message')).flush({ results: newestFirst, page: 1 });
      return answered;
    };

    it('updates loaded messages in place and appends new ones, keeping older pages', () => {
      load('old', 'msg-1');
      const answered = reconcile(makeMessage({ id: 'msg-2' }), makeMessage({ id: 'msg-1', message: 'Final text' }));

      expect(service.getMessages().map(m => m.id)).toEqual(['old', 'msg-1', 'msg-2']);
      expect(service.getMessages()[1].message).toBe('Final text');
      expect(answered).toHaveBeenCalledWith({ appended: 1, gap: false });
    });

    it('drops a reply that was re-run elsewhere, but not one that arrived while the page was on its way', () => {
      const reply = (id: string) => makeMessage({ id, origin: 'Assistant' });
      service.addMessageToList(reply('older-reply'));
      service.addMessageToList(makeMessage({ id: 'asked' }));
      service.addMessageToList(reply('replaced'));
      service.reconcileLatestPage('chat-1', 50).subscribe();
      service.addMessageToList(reply('just-arrived'));
      httpMock
        .expectOne(r => r.url.endsWith('/chat-1/chat-message'))
        .flush({ results: [reply('re-run'), makeMessage({ id: 'asked' })], page: 1 });

      expect(service.getMessages().map(m => m.id)).toEqual(['older-reply', 'asked', 'just-arrived', 're-run']);
    });

    it('reports a gap and leaves the list alone when nothing loaded is on the newest page', () => {
      load('old');
      const answered = reconcile(makeMessage({ id: 'msg-9' }));

      expect(service.getMessages().map(m => m.id)).toEqual(['old']);
      expect(answered).toHaveBeenCalledWith({ appended: 0, gap: true });
    });
  });

  describe('setBookmark', () => {
    const bookmarked = () => service.getMessages()[0].bookmarked;
    const requests = () => httpMock.match(r => r.url.endsWith('/chat-1/chat-message/msg-1/bookmark'));

    beforeEach(() => service.addMessageToList(makeMessage({ bookmarked: false })));

    it('shows the bookmark at once and takes it back when saving fails', () => {
      service.setBookmark('chat-1', 'msg-1', true).subscribe({ error: () => undefined });
      expect(bookmarked()).toBe(true);

      requests()[0].flush('no', { status: 500, statusText: 'Server Error' });
      expect(bookmarked()).toBe(false);
    });

    it('ignores the answer to a toggle that a newer one replaced', () => {
      service.setBookmark('chat-1', 'msg-1', true).subscribe();
      service.setBookmark('chat-1', 'msg-1', false).subscribe();
      const [first, second] = requests();

      second.flush(makeMessage({ bookmarked: false }));
      first.flush(makeMessage({ bookmarked: true }));
      expect(bookmarked()).toBe(false);
    });
  });
});
