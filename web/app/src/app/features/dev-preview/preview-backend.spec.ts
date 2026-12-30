import { HttpRequest, HttpResponse } from '@angular/common/http';
import { firstValueFrom } from 'rxjs';

import { environment } from '../../../environments/environment';
import { ChatGroup } from '../../core/models/chat-group.model';
import { Chat } from '../../core/models/chat.model';
import { previewInterceptor } from './preview-backend';
import { FIRST_THREAD_ID, createPreviewThreads } from './preview-data';

/** What the preview answers, as the app would get it. */
async function ask<T>(method: 'GET' | 'POST' | 'PATCH' | 'DELETE', path: string, body: unknown = null): Promise<T> {
  const answer = await firstValueFrom(
    previewInterceptor(new HttpRequest<unknown>(method as 'POST', `${environment.apiUrl}${path}`, body), () => {
      throw new Error('a request left the preview');
    }),
  );
  return (answer as HttpResponse<T>).body as T;
}

const groups = () => ask<{ results: ChatGroup[] }>('GET', '/chat-groups').then(r => r.results);
const threads = (query = '') => ask<{ results: Chat[] }>('GET', `/chat${query}`).then(r => r.results);

describe('the UI preview’s folders and shared sandboxes', () => {
  beforeEach(() => {
    sessionStorage.clear();
    sessionStorage.setItem('whatiff-ui-preview', '1');
  });
  afterEach(() => sessionStorage.clear());

  it('has a folder and a shared sandbox with threads, counted', async () => {
    const [harbor, recipes, trips] = await groups();
    expect([harbor.name, harbor.context_scope, harbor.thread_count]).toEqual(['Harbor mystery', 'sandbox', 2]);
    expect([recipes.name, recipes.thread_count]).toEqual(['Recipes', 0]);
    expect([trips.name, trips.context_scope, trips.thread_count]).toEqual(['Trips', 'account', 2]);
    expect((await threads(`?group_id=${harbor.id}`)).every(t => t.context_scope === 'sandbox')).toBe(true);
    expect((await threads(`?group_id=${trips.id}`))[0].id).toBe(FIRST_THREAD_ID);
    expect(await threads('?group_id=none')).toHaveLength(2);
    expect(await threads()).toHaveLength(createPreviewThreads().length);
  });

  it('moves threads between folders and starts them in one', async () => {
    const [harbor, recipes, trips] = await groups();
    await ask('PATCH', `/chat/${FIRST_THREAD_ID}`, { group_id: recipes.id });
    expect((await threads(`?group_id=${recipes.id}`)).map(t => t.id)).toEqual([FIRST_THREAD_ID]);
    expect((await ask<Chat>('PATCH', `/chat/${FIRST_THREAD_ID}`, { group_id: '' })).group_id).toBeNull();

    const inFolder = await ask<Chat>('POST', '/chat', { name: 'Osaka', group_id: trips.id });
    expect([inFolder.group_id, inFolder.context_scope]).toEqual([trips.id, undefined]);
    const inSandbox = await ask<Chat>('POST', '/chat', { name: 'Session 3', group_id: harbor.id });
    expect(inSandbox.context_scope).toBe('sandbox');
    expect((await threads())[0].id).toBe(inSandbox.id);

    const left = await ask<Chat>('PATCH', `/chat/${inSandbox.id}`, { context_scope: 'account' });
    expect(left.group_id).toBeNull();
  });

  it('creates, renames and deletes one, keeping its threads', async () => {
    const created = await ask<ChatGroup>('POST', '/chat-groups', { name: 'Garden', context_scope: 'sandbox' });
    expect([created.context_scope, created.thread_count]).toEqual(['sandbox', 0]);
    await ask('PATCH', `/chat-groups/${created.id}`, { name: 'Orchard' });
    expect((await groups()).map(g => g.name)).toEqual(['Harbor mystery', 'Orchard', 'Recipes', 'Trips']);

    const harbor = (await groups())[0];
    const inside = (await threads(`?group_id=${harbor.id}`)).map(t => t.id);
    await ask('DELETE', `/chat-groups/${harbor.id}`);
    expect((await groups()).map(g => g.name)).toEqual(['Orchard', 'Recipes', 'Trips']);
    const kept = await threads(`?ids=${inside.join(',')}`);
    expect(kept.map(t => [t.group_id, t.context_scope])).toEqual([
      [null, 'sandbox'],
      [null, 'sandbox'],
    ]);
  });
});
