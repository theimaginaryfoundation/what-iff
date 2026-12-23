import { provideZonelessChangeDetection } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { UrlTree, provideRouter } from '@angular/router';
import { Observable, firstValueFrom, of, throwError } from 'rxjs';

import { ChatService } from '../services/chat.service';
import { latestChatGuard } from './latest-chat.guard';

describe('latestChatGuard', () => {
  const listChatsPage = vi.fn();

  beforeEach(() => {
    listChatsPage.mockReset();
    TestBed.configureTestingModule({
      providers: [provideZonelessChangeDetection(), provideRouter([]), { provide: ChatService, useValue: { listChatsPage } }],
    });
  });

  async function visit(results: unknown[], queryParams = {}): Promise<string> {
    listChatsPage.mockReturnValueOnce(of({ results, total_count: results.length, page: 1 }));
    return run(queryParams);
  }

  async function run(queryParams = {}): Promise<string> {
    const tree = TestBed.runInInjectionContext(() => latestChatGuard({ queryParams } as never, {} as never)) as Observable<UrlTree>;
    return (await firstValueFrom(tree)).toString();
  }

  it('goes to the newest thread that is not archived, keeping the query', async () => {
    expect(await visit([{ id: 'new' }, { id: 'old' }], { file: 'f1' })).toBe('/chat/new?file=f1');
    expect(listChatsPage).toHaveBeenCalledWith(1, 20, { archived: false });
  });

  it('passes over sandboxed threads unless there is nothing else', async () => {
    expect(await visit([{ id: 'relay', context_scope: 'sandbox' }, { id: 'mine' }])).toBe('/chat/mine');
    expect(await visit([{ id: 'relay', context_scope: 'sandbox' }])).toBe('/chat/relay');
  });

  it('falls back to the chat page with no threads or when they cannot be read', async () => {
    expect(await visit([])).toBe('/chat');
    listChatsPage.mockReturnValueOnce(throwError(() => new Error('offline')));
    expect(await run()).toBe('/chat');
  });
});
