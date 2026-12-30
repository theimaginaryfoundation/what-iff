import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { of, throwError } from 'rxjs';

import { ChatService } from './chat.service';
import { provideTestChatGroups } from './chat-groups.test-fixtures';
import { SharedSandboxLookupService } from './shared-sandbox-lookup.service';

async function settle(): Promise<void> {
  TestBed.tick();
  for (let i = 0; i < 3; i++) await new Promise(r => setTimeout(r, 0));
}

describe('SharedSandboxLookupService', () => {
  let listChatsPage: ReturnType<typeof vi.fn>;
  const threadIds = signal<readonly string[]>([]);

  function follow(): SharedSandboxLookupService {
    const lookup = TestBed.inject(SharedSandboxLookupService);
    TestBed.runInInjectionContext(() => lookup.follow(threadIds));
    return lookup;
  }

  beforeEach(() => {
    threadIds.set([]);
    listChatsPage = vi.fn(() =>
      of({
        results: [
          { id: 't-shared', group_id: 'g-shared' },
          { id: 't-folder', group_id: 'g-folder' },
          { id: 't-none', group_id: null },
        ],
      }),
    );
    TestBed.configureTestingModule({ providers: [provideTestChatGroups(), { provide: ChatService, useValue: { listChatsPage } }] });
  });

  it('finds the shared sandbox of each thread in one request, and only reads threads it has not read', async () => {
    const lookup = follow();
    await settle();
    expect(listChatsPage).not.toHaveBeenCalled();

    threadIds.set(['t-shared', 't-folder', 't-none', 't-shared', 't-deleted']);
    await settle();
    expect(listChatsPage).toHaveBeenCalledExactlyOnceWith(1, 4, { ids: 't-shared,t-folder,t-none,t-deleted' });
    expect(lookup.of('t-shared')?.name).toBe('Harbor');
    expect(lookup.of('t-folder')).toBeNull();
    expect(lookup.of('t-none')).toBeNull();
    expect(lookup.of('t-deleted')).toBeNull();

    threadIds.set(['t-shared', 't-new']);
    await settle();
    expect(listChatsPage).toHaveBeenLastCalledWith(1, 1, { ids: 't-new' });
  });

  it('does not claim that a thread it could not read is in none', async () => {
    listChatsPage.mockReturnValue(throwError(() => new Error('offline')));
    const lookup = follow();
    threadIds.set(['t-shared']);
    expect(lookup.of('t-shared')).toBeUndefined();
    await settle();
    expect(lookup.of('t-shared')).toBeUndefined();
  });
});
