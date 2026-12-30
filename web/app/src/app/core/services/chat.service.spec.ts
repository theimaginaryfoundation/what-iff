import { TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { provideHttpClient, withXhr } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';

import { environment } from '@environments/environment';
import { ChatService, ListAllChatsResult } from './chat.service';

describe('ChatService', () => {
  let service: ChatService;
  let httpMock: HttpTestingController;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [provideZonelessChangeDetection(), provideHttpClient(withXhr()), provideHttpClientTesting(), ChatService],
    });
    service = TestBed.inject(ChatService);
    httpMock = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    vi.restoreAllMocks();
    httpMock.verify();
  });

  it('creates chats without auto-starring', () => {
    let responseChatId: string | null = null;
    service.createChat({ name: 'New Chat' }).subscribe(chat => {
      responseChatId = chat.id;
    });

    const req = httpMock.expectOne(`${environment.apiUrl}/chat`);
    expect(req.request.method).toBe('POST');
    expect(req.request.body).toEqual(expect.objectContaining({ name: 'New Chat' }));
    expect(req.request.body.is_favorite).toBeUndefined();
    req.flush({
      id: 'chat-1',
      user_id: 'user-1',
      name: 'New Chat',
      is_favorite: false,
      created_at: '2026-06-23T00:00:00Z',
      updated_at: '2026-06-23T00:00:00Z',
    });

    expect(responseChatId as string | null).toBe('chat-1');
    expect(service.getActiveChat()?.id).toBe('chat-1');
  });

  it('preserves an explicit favorite choice on create', () => {
    service.createChat({ name: 'Starred chat', is_favorite: true }).subscribe();

    const req = httpMock.expectOne(`${environment.apiUrl}/chat`);
    expect(req.request.method).toBe('POST');
    expect(req.request.body.is_favorite).toBe(true);
    req.flush({
      id: 'chat-2',
      user_id: 'user-1',
      name: 'Starred chat',
      is_favorite: true,
      created_at: '2026-06-23T00:00:00Z',
      updated_at: '2026-06-23T00:00:00Z',
    });
  });

  it("starts an imported thread's summary with a POST to the rehydrate endpoint", () => {
    let state: string | undefined;
    service.rehydrateChat('chat-1').subscribe(chat => {
      state = chat.rehydration_state;
    });

    const req = httpMock.expectOne(`${environment.apiUrl}/chat/chat-1/rehydrate`);
    expect(req.request.method).toBe('POST');
    req.flush({
      id: 'chat-1',
      user_id: 'user-1',
      name: 'Imported',
      rehydration_state: 'pending',
      created_at: '2026-06-23T00:00:00Z',
      updated_at: '2026-06-23T00:00:00Z',
    });

    expect(state).toBe('pending');
  });

  it.each([
    ['attachment; filename="My chat.zip"', 'My chat.zip'],
    [`attachment; filename="Caf_.zip"; filename*=UTF-8''Caf%C3%A9.zip`, 'Café.zip'],
    [null, 'chat-export.zip'],
  ])('saves an export under the name in %s', (header, expected) => {
    vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:test');
    vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => undefined);
    const names: string[] = [];
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      names.push(this.download);
    });

    service.exportChat('chat-1').subscribe();
    httpMock
      .expectOne(`${environment.apiUrl}/chat/chat-1/export`)
      .flush(new Blob(['zip']), { headers: header ? { 'Content-Disposition': header } : {} });

    expect(names).toEqual([expected]);
  });

  describe('listAllChats', () => {
    /** Answers page after page of an account with `total` threads. */
    function list(total: number): ListAllChatsResult {
      let result: ListAllChatsResult | undefined;
      service.listAllChats(200).subscribe(answer => (result = answer));
      for (let page = 1; !result; page++) {
        const request = httpMock.expectOne(req => req.url.endsWith('/chat') && req.params.get('page') === String(page));
        const length = Math.min(200, Math.max(0, total - (page - 1) * 200));
        request.flush({ results: Array.from({ length }, (_, i) => ({ id: `${page}-${i}` })), total_count: total, page });
      }
      return result;
    }

    it.each([
      [0, 0, false],
      [450, 450, false],
      [1000, 1000, false],
      [1001, 1000, true],
      [1400, 1000, true],
    ])('of %i threads gives %i, and says whether some are missing: %s', (total, given, truncated) => {
      const result = list(total);
      expect(result.chats.length).toBe(given);
      expect(result.truncated).toBe(truncated);
    });
  });

  describe('markAllChatsRead', () => {
    function seedActiveChatWithUnread(): void {
      service.createChat({ name: 'Unread chat' }).subscribe();
      httpMock.expectOne(`${environment.apiUrl}/chat`).flush({
        id: 'chat-3',
        user_id: 'user-1',
        name: 'Unread chat',
        unread_count: 4,
        created_at: '2026-06-23T00:00:00Z',
        updated_at: '2026-06-23T00:00:00Z',
      });
    }

    it('posts once and clears cached badges on success', () => {
      seedActiveChatWithUnread();
      let updated: number | undefined;
      service.markAllChatsRead().subscribe(res => (updated = res.updated_count));

      const req = httpMock.expectOne(`${environment.apiUrl}/chat/mark-all-read`);
      expect(req.request.method).toBe('POST');
      req.flush({ updated_count: 4 });

      expect(updated).toBe(4);
      expect(service.getActiveChat()?.unread_count).toBe(0);
    });

    it('keeps cached badges and errors when the server fails', () => {
      seedActiveChatWithUnread();
      let failed = false;
      service.markAllChatsRead().subscribe({ error: () => (failed = true) });

      httpMock.expectOne(`${environment.apiUrl}/chat/mark-all-read`).flush({ error: 'boom' }, { status: 500, statusText: 'Server Error' });

      expect(failed).toBe(true);
      expect(service.getActiveChat()?.unread_count).toBe(4);
    });
  });
});
