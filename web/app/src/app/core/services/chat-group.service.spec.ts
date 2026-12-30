import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideHttpClient } from '@angular/common/http';
import { provideZonelessChangeDetection } from '@angular/core';
import { TestBed } from '@angular/core/testing';

import { ChatGroup } from '../models/chat-group.model';
import { ChatGroupService } from './chat-group.service';

function makeGroup(overrides: Partial<ChatGroup> = {}): ChatGroup {
  return {
    id: 'g1',
    name: 'Garden',
    context_scope: 'account',
    thread_count: 0,
    archived_count: 0,
    hidden: false,
    created_at: '2026-04-01T00:00:00Z',
    updated_at: '2026-04-01T00:00:00Z',
    ...overrides,
  };
}

describe('ChatGroupService', () => {
  let service: ChatGroupService;
  let http: HttpTestingController;
  const list = () => http.expectOne(req => req.method === 'GET' && req.url.endsWith('/chat-groups'));

  beforeEach(() => {
    TestBed.configureTestingModule({ providers: [provideZonelessChangeDetection(), provideHttpClient(), provideHttpClientTesting()] });
    service = TestBed.inject(ChatGroupService);
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => http.verify());

  async function loadWith(...groups: ChatGroup[]): Promise<void> {
    const loading = service.load();
    list().flush({ results: groups });
    await loading;
  }

  it('tells folders from shared sandboxes and finds the one a thread is in', async () => {
    await loadWith(makeGroup(), makeGroup({ id: 'g2', name: 'Play test', context_scope: 'sandbox' }));

    expect(service.folders().map(g => g.id)).toEqual(['g1']);
    expect(service.sharedSandboxes().map(g => g.id)).toEqual(['g2']);
    expect(service.groupOf({ group_id: 'g1' })?.name).toBe('Garden');
    expect(service.sharedSandboxOf({ group_id: 'g1' })).toBeNull();
    expect(service.sharedSandboxOf({ group_id: 'g2' })?.name).toBe('Play test');
    expect(service.sharedSandboxOf({ group_id: null })).toBeNull();
    expect(service.groupOf({ group_id: 'elsewhere' })).toBeNull();
    // Made on another device since: which kind it is can't be told.
    expect(service.sharedSandboxOf({ group_id: 'elsewhere' })).toBeUndefined();
  });

  it('hides one without touching its name, and makes a shared sandbox around a thread', async () => {
    await loadWith(makeGroup());

    const hiding = service.setHidden('g1', true);
    const patch = http.expectOne(req => req.method === 'PATCH');
    expect(patch.request.body).toEqual({ hidden: true });
    patch.flush(makeGroup({ hidden: true }));
    await hiding;
    expect(service.get('g1')?.hidden).toBe(true);

    const making = service.createAround('c1', ' Voyage ');
    const post = http.expectOne(req => req.method === 'POST');
    expect(post.request.body).toEqual({ name: 'Voyage', context_scope: 'sandbox', from_chat_id: 'c1' });
    post.flush(makeGroup({ id: 'g2', name: 'Voyage', context_scope: 'sandbox' }));
    await making;
    expect(service.sharedSandboxes().map(g => g.id)).toEqual(['g2']);
  });

  it('keeps the list by name through creating, renaming and deleting', async () => {
    await loadWith(makeGroup());

    const creating = service.create('  Allotment ', 'account');
    const post = http.expectOne(req => req.method === 'POST');
    expect(post.request.body).toEqual({ name: 'Allotment', context_scope: 'account' });
    post.flush(makeGroup({ id: 'g3', name: 'Allotment' }));
    await creating;
    expect(service.groups().map(g => g.name)).toEqual(['Allotment', 'Garden']);

    const renaming = service.rename('g3', 'Orchard');
    http.expectOne(req => req.method === 'PATCH').flush(makeGroup({ id: 'g3', name: 'Orchard' }));
    await renaming;
    expect(service.groups().map(g => g.name)).toEqual(['Garden', 'Orchard']);

    const deleting = service.delete('g1');
    http.expectOne(req => req.method === 'DELETE').flush(null, { status: 204, statusText: 'No Content' });
    await deleting;
    expect(service.groups().map(g => g.name)).toEqual(['Orchard']);
  });

  it('does not let a load that started earlier bring back a deleted folder', async () => {
    await loadWith(makeGroup());

    const stale = service.load();
    const answer = list();
    const deleting = service.delete('g1');
    http.expectOne(req => req.method === 'DELETE').flush(null, { status: 204, statusText: 'No Content' });
    await deleting;
    answer.flush({ results: [makeGroup()] });
    await stale;

    expect(service.groups()).toEqual([]);
  });

  it('loads the other folders when one is made while the first load is under way', async () => {
    const first = service.load();
    const dropped = list();
    const creating = service.create('Allotment', 'account');
    http.expectOne(req => req.method === 'POST').flush(makeGroup({ id: 'g3', name: 'Allotment' }));
    await creating;
    expect(service.groups().map(g => g.id)).toEqual(['g3']);
    dropped.flush({ results: [makeGroup()] });
    await first;
    expect(service.settled()).toBe(false);

    list().flush({ results: [makeGroup(), makeGroup({ id: 'g3', name: 'Allotment' })] });
    await vi.waitFor(() => expect(service.settled()).toBe(true));
    expect(service.groups().map(g => g.id)).toEqual(['g3', 'g1']);
  });

  it('keeps the last list when a reload fails, and forgets it on logout', async () => {
    await loadWith(makeGroup());
    vi.spyOn(console, 'error').mockReturnValue(undefined);

    const failing = service.load();
    list().flush({ message: 'Down for a moment' }, { status: 503, statusText: 'Unavailable' });
    await failing;
    expect(service.groups().length).toBe(1);
    expect(service.error()).toBe('Down for a moment');

    service.clearCache();
    expect(service.groups()).toEqual([]);
    expect(service.loaded()).toBe(false);
  });
});
