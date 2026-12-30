import { provideHttpClient, withXhr } from '@angular/common/http';
import { HttpTestingController, TestRequest, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { Router } from '@angular/router';
import type { Mock } from 'vitest';
import { environment } from '@environments/environment';

import { ChatGroup } from '../../../core/models/chat-group.model';
import { ContextScope } from '../../../core/models/chat.model';
import { makeTestPersonality } from '../../../core/models/personality.test-fixtures';
import { AnnouncerService } from '../../../core/services/announcer.service';
import { ChatGroupService } from '../../../core/services/chat-group.service';
import { ConfirmationService } from '../../../core/services/confirmation.service';
import { PersonalityService } from '../../../core/services/personality.service';
import { ThreadListService } from '../../../core/services/thread-list.service';
import { NewThreadForm, NewThreadStarterService } from './new-thread-starter.service';

const GROUPS_URL = `${environment.apiUrl}/chat-groups`;
const CHAT_URL = `${environment.apiUrl}/chat`;

function group(id: string, name: string, scope: ContextScope = 'account'): ChatGroup {
  return { id, name, context_scope: scope, thread_count: 0, archived_count: 0, hidden: false, created_at: '', updated_at: '' };
}

describe('NewThreadStarterService', () => {
  const vera = makeTestPersonality({ id: 'p-vera', name: 'Vera' });
  const garden = group('g-garden', 'Garden');
  const playTest = group('g-play', 'Play test', 'sandbox');

  let service: NewThreadStarterService;
  let http: HttpTestingController;
  let navigate: Mock;
  let addThread: Mock;
  let announce: Mock;
  let alert: Mock;

  beforeEach(() => {
    navigate = vi.fn().mockResolvedValue(true);
    TestBed.configureTestingModule({
      providers: [
        provideZonelessChangeDetection(),
        provideHttpClient(withXhr()),
        provideHttpClientTesting(),
        { provide: Router, useValue: { navigate, navigateByUrl: vi.fn() } },
      ],
    });
    http = TestBed.inject(HttpTestingController);
    TestBed.inject(ChatGroupService).loaded.set(true);
    service = TestBed.inject(NewThreadStarterService);
    addThread = vi.spyOn(TestBed.inject(ThreadListService), 'addThread').mockReturnValue(undefined) as unknown as Mock;
    announce = vi.spyOn(TestBed.inject(AnnouncerService), 'announce').mockReturnValue(undefined) as unknown as Mock;
    alert = vi.spyOn(TestBed.inject(ConfirmationService), 'alert').mockResolvedValue(undefined) as unknown as Mock;
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
  });

  afterEach(() => http.verify());

  function start(form: Partial<NewThreadForm>): Promise<boolean> {
    return service.start({ personality: vera, title: '', sandboxed: false, folder: { kind: 'none' }, ...form });
  }

  /** The request, once the step before it has settled. */
  async function request(method: string, url: string): Promise<TestRequest> {
    return await vi.waitFor(() => http.expectOne(req => req.method === method && req.url === url));
  }

  async function createChat(): Promise<TestRequest> {
    return await request('POST', CHAT_URL);
  }

  const chat = { id: 'c1', name: 'New thread', personality_id: 'p-vera' };

  it('starts a thread outside any folder', async () => {
    const started = start({ title: '  Q3 retro ' });
    const req = await createChat();
    expect(req.request.body).toEqual({ name: 'Q3 retro', personality_id: 'p-vera' });
    req.flush(chat);

    expect(await started).toBe(true);
    expect(addThread).toHaveBeenCalledWith(expect.objectContaining({ id: 'c1' }));
    expect(navigate).toHaveBeenCalledWith(['/chat', 'c1']);
    expect(announce).toHaveBeenCalledWith('Thread created');
  });

  it.each<[string, Partial<NewThreadForm>, object, string]>([
    [
      'an ordinary thread in a folder',
      { folder: { kind: 'existing', group: garden } },
      { group_id: 'g-garden' },
      'Thread created in Garden',
    ],
    [
      'a sandboxed thread in a folder',
      { sandboxed: true, folder: { kind: 'existing', group: garden } },
      { group_id: 'g-garden', context_scope: 'sandbox' },
      'Sandboxed thread created in Garden',
    ],
    [
      'a thread in a shared sandbox, which is sandboxed without asking for it',
      { sandboxed: true, folder: { kind: 'existing', group: playTest } },
      { group_id: 'g-play' },
      'Sandboxed thread created in Play test',
    ],
    ['a thread sandboxed on its own', { sandboxed: true }, { context_scope: 'sandbox' }, 'Sandboxed thread created'],
  ])('starts %s', async (_what, form, extra, announcement) => {
    const started = start(form);
    const req = await createChat();
    expect(req.request.body).toEqual({ name: 'New thread', personality_id: 'p-vera', ...extra });
    req.flush(chat);

    expect(await started).toBe(true);
    expect(announce).toHaveBeenCalledWith(announcement);
  });

  it('makes a new shared sandbox first and starts the thread in it', async () => {
    const started = start({ folder: { kind: 'new', scope: 'sandbox', name: ' Play test ' } });
    const make = await request('POST', GROUPS_URL);
    expect(make.request.body).toEqual({ name: 'Play test', context_scope: 'sandbox' });
    make.flush(playTest);
    const req = await createChat();
    expect(req.request.body).toEqual({ name: 'New thread', personality_id: 'p-vera', group_id: 'g-play' });
    req.flush(chat);

    expect(await started).toBe(true);
    expect(announce).toHaveBeenCalledWith('Sandboxed thread created in Play test');
  });

  it('starts nothing when the folder could not be made, and says why', async () => {
    const started = start({ folder: { kind: 'new', scope: 'account', name: 'Garden' } });
    (await request('POST', GROUPS_URL)).flush({ message: 'You have reached the limit' }, { status: 409, statusText: 'Conflict' });

    expect(await started).toBe(false);
    http.expectNone(CHAT_URL);
    expect(alert).toHaveBeenCalledWith(
      expect.objectContaining({
        title: 'Could not create the folder',
        message: expect.stringContaining('You have reached the limit'),
        type: 'danger',
      }),
    );
  });

  it('keeps a folder made for a thread that failed, and says that it is there', async () => {
    const started = start({ folder: { kind: 'new', scope: 'account', name: 'Garden' } });
    (await request('POST', GROUPS_URL)).flush(garden);
    (await createChat()).flush({ message: 'Failed to create chat' }, { status: 500, statusText: 'Server Error' });

    expect(await started).toBe(false);
    expect(TestBed.inject(ChatGroupService).folders()).toEqual([garden]);
    expect(alert).toHaveBeenCalledWith(
      expect.objectContaining({
        title: 'Could not start a chat with Vera',
        message: expect.stringMatching(/Failed to create chat[\s\S]*The folder “Garden” was created/),
      }),
    );
  });

  it('says that the folder no longer exists when that is what failed, and shows the folders there are', async () => {
    const started = start({ folder: { kind: 'existing', group: garden } });
    (await createChat()).flush({ message: 'Folder not found' }, { status: 404, statusText: 'Not Found' });
    (await request('GET', GROUPS_URL)).flush({ results: [playTest] });

    expect(await started).toBe(false);
    expect(TestBed.inject(ChatGroupService).groups()).toEqual([playTest]);
    expect(alert).toHaveBeenCalledWith(
      expect.objectContaining({ title: 'The folder no longer exists', message: expect.stringContaining('“Garden” was deleted') }),
    );
    expect(navigate).not.toHaveBeenCalled();
  });

  it('blames the personality, not the folder, when the folder is still there', async () => {
    const invalidate = vi.spyOn(TestBed.inject(PersonalityService), 'invalidate');
    const started = start({ folder: { kind: 'existing', group: garden } });
    (await createChat()).flush({ message: 'Personality not found' }, { status: 404, statusText: 'Not Found' });
    (await request('GET', GROUPS_URL)).flush({ results: [garden] });

    expect(await started).toBe(false);
    expect(invalidate).toHaveBeenCalled();
    expect(alert).toHaveBeenCalledWith(
      expect.objectContaining({ title: 'Could not start a chat with Vera', message: expect.stringContaining('Personality not found') }),
    );
  });
});
