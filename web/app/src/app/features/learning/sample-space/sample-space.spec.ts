import { HttpErrorResponse, HttpHandlerFn, HttpRequest, HttpResponse } from '@angular/common/http';
import { firstValueFrom } from 'rxjs';

import { environment } from '../../../../environments/environment';
import { SECTION_ORDER, SearchResponse } from '../../../core/models/search.model';
import { LESSONS } from '../lessons';
import { THREADS } from './cast';
import { SAMPLE_ROUTES } from './routes';
import { answer } from './sample-backend';
import { sampleSpaceInterceptor } from './sample-interceptor';
import { MemoryStorage, finishedLessons, forgetFinished, noteFinished } from './visit';

describe('the sample backend', () => {
  it('answers the calls every screen starts with', () => {
    for (const path of [
      '/user/profile',
      '/user/preferences',
      '/personality?page=1&limit=100',
      '/chat?limit=200',
      '/model',
      '/provider-access',
      '/chat-groups',
    ])
      expect(answer('GET', path, null).status, path).toBe(200);
  });

  it('has every thread, personality, job, skill and mode a tour opens', () => {
    const api: Record<string, string> = {
      chat: 'chat',
      personality: 'personality',
      'agent-jobs': 'agent-job',
      skills: 'ritual',
      mode: 'mood',
    };
    const opened = LESSONS.flatMap(lesson => lesson.stops)
      .map(stop => /^\/([\w-]+)\/([\w-]+)/.exec(stop.route))
      .filter(match => !!match);
    expect(opened.length).toBeGreaterThan(10);
    for (const [route, screen, id] of opened) expect(answer('GET', `/${api[screen]}/${id}`, null).status, route).toBe(200);
  });

  it('keeps folders for the visit, and their threads when one is deleted', () => {
    const { id } = answer('POST', '/chat-groups', { name: 'Trips' }).body as { id: string };
    answer('PATCH', `/chat/${THREADS.trip}`, { group_id: id });
    const inFolder = () => (answer('GET', `/chat?group_id=${id}`, null).body as { results: { id: string }[] }).results.map(c => c.id);
    expect(inFolder()).toEqual([THREADS.trip]);
    expect(answer('PATCH', `/chat-groups/${id}`, { hidden: true }).body).toMatchObject({ name: 'Trips', hidden: true, thread_count: 1 });

    answer('DELETE', `/chat-groups/${id}`, null);
    expect(inFolder()).toEqual([]);
    expect(answer('GET', `/chat/${THREADS.trip}`, null).status).toBe(200);
  });

  it('refuses what it has no answer for in a way no screen takes for a lost session', () => {
    expect(answer('GET', '/nothing-here', null).status).toBe(404);
    expect(answer('POST', '/nothing-here', {}).status).toBe(409);
  });

  it('hands out copies, so a screen cannot change the samples by accident', () => {
    const first = answer('GET', '/user/preferences', null).body as { default_model_id: string };
    first.default_model_id = 'changed';
    expect((answer('GET', '/user/preferences', null).body as { default_model_id: string }).default_model_id).not.toBe('changed');
  });

  it('finds things by the words in them, in the order the palette shows', () => {
    const found = answer('GET', '/search?query=KYOTO&limit_per_type=2', null).body as SearchResponse;
    expect(found.sections.map(section => section.type)).toEqual([...SECTION_ORDER]);
    const chats = found.sections[0].results;
    expect(chats.map(hit => hit.route)).toContain(`/chat/${THREADS.trip}`);
    expect(found.sections.every(section => section.results.length <= 2)).toBe(true);
  });

  it('writes its routes as "METHOD /path"', () => {
    for (const [route] of SAMPLE_ROUTES) expect(route).toMatch(/^(GET|POST|PUT|PATCH|DELETE) \/[\w/:-]+$/);
  });
});

describe('sampleSpaceInterceptor', () => {
  const next = vi.fn<HttpHandlerFn>();
  const send = (method: string, url: string) => firstValueFrom(sampleSpaceInterceptor(new HttpRequest<unknown>(method, url, null), next));

  beforeEach(() => next.mockReset());

  it('answers API calls itself and never passes one on', async () => {
    expect(await send('GET', `${environment.apiUrl}/user/profile`)).toBeInstanceOf(HttpResponse);
    await expect(send('GET', `${environment.apiUrl}/nothing-here`)).rejects.toBeInstanceOf(HttpErrorResponse);
    await expect(send('DELETE', `${environment.apiUrl}/account`)).rejects.toMatchObject({ status: 409 });
    expect(next).not.toHaveBeenCalled();
  });
});

describe('finished lessons', () => {
  afterEach(() => forgetFinished(finishedLessons()));

  it('are noted once per account and kept until the server has them', () => {
    noteFinished({ lesson: 'jobs', account: 'a' });
    noteFinished({ lesson: 'jobs', account: 'a' });
    noteFinished({ lesson: 'jobs', account: 'b' });
    expect(finishedLessons()).toHaveLength(2);
    forgetFinished([{ lesson: 'jobs', account: 'a' }]);
    expect(finishedLessons()).toEqual([{ lesson: 'jobs', account: 'b' }]);
  });
});

describe('MemoryStorage', () => {
  it('behaves like the real one', () => {
    const store = new MemoryStorage();
    store.setItem('a', '1');
    store.setItem('b', '2');
    expect([store.length, store.getItem('a'), store.key(1), store.key(5)]).toEqual([2, '1', 'b', null]);
    store.removeItem('a');
    expect(store.getItem('a')).toBeNull();
    store.clear();
    expect(store.length).toBe(0);
  });
});
