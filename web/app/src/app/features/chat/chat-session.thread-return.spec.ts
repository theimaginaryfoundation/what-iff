import { TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting, TestRequest } from '@angular/common/http/testing';
import { of } from 'rxjs';

import { ChatSessionService } from './chat-session.service';
import { ChatService } from '../../core/services/chat.service';
import { ThreadListService } from '../../core/services/thread-list.service';
import { ChatStreamingService } from '../../core/services/chat-streaming.service';
import { DraftMessageService } from '../../core/services/draft-message.service';
import { JobService } from '../../core/services/job.service';
import { MessageService } from '../../core/services/message.service';
import { ChatSendGate } from './services/chat-send-gate';
import { CHAT_ACTIVE_TURN_WATCH_INTERVAL_MS, CHAT_JOB_POLL_INTERVAL_MS } from './chat.constants';
import { Chat } from '../../core/models/chat.model';
import { ChatMessage } from '../../core/models/message.model';
import { environment } from '../../../environments/environment';

/**
 * Returning to a thread whose turn is still running, with the real JobService and
 * MessageService over HttpTestingController — the polling bookkeeping and message list are
 * the parts the unit spec mocks away.
 */
describe('ChatSessionService — returning to a thread with a running turn', () => {
  const api = environment.apiUrl;
  let service: ChatSessionService;
  let http: HttpTestingController;

  const chatFor = (id: string): Chat => ({ id, user_id: 'u', name: id, created_at: '', updated_at: '' });
  const userMsg = (id: string, chatId: string, sentAt: string): ChatMessage =>
    ({ id, chat_id: chatId, origin: 'User', message: 'hi', sent_at: sentAt }) as ChatMessage;
  const assistantMsg = (id: string, chatId: string, sentAt: string): ChatMessage =>
    ({ id, chat_id: chatId, origin: 'Assistant', message: 'reply', sent_at: sentAt }) as ChatMessage;

  beforeEach(() => {
    vi.useFakeTimers();
    TestBed.configureTestingModule({
      providers: [
        provideZonelessChangeDetection(),
        provideHttpClient(),
        provideHttpClientTesting(),
        ChatSessionService,
        {
          provide: ChatService,
          useValue: {
            getChat: vi.fn((id: string) => of(chatFor(id))),
            setLastChatId: vi.fn(),
            getLineage: () => of({ parent: null, branches: [] }),
            markChatRead: vi.fn(() => of({ updated_count: 0 })),
            patchChat: vi.fn(),
          },
        },
        { provide: ThreadListService, useValue: { clearUnreadForThread: vi.fn(), rememberOpenedThread: vi.fn() } },
        { provide: DraftMessageService, useValue: { getDraft: vi.fn(() => null), saveDraft: vi.fn(), clearDraft: vi.fn() } },
        { provide: ChatSendGate, useValue: { refresh: vi.fn() } },
        {
          provide: ChatStreamingService,
          useValue: {
            appendServerChunks: vi.fn(),
            clearMessageState: vi.fn(),
            completeStreaming: vi.fn(),
            configure: vi.fn(),
            destroy: vi.fn(),
            stopStreaming: vi.fn(),
            startStreaming: vi.fn(),
            setCompletionCallback: vi.fn(),
            getDisplayMessage: vi.fn(),
            getDisplayRevision: vi.fn(() => 0),
          },
        },
      ],
    });
    service = TestBed.inject(ChatSessionService);
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  function flushList(chatId: string, messages: ChatMessage[]): void {
    const req = http.expectOne(r => r.url === `${api}/chat/${chatId}/chat-message`);
    // API returns newest first.
    req.flush({ results: [...messages].reverse(), page: 1, total_count: messages.length });
  }

  /** The thread-level active-job lookup every (re)entry into a thread makes. */
  function activeJobLookup(chatId: string): TestRequest {
    return http.expectOne(`${api}/chat/${chatId}/active-job`);
  }

  function noActiveJob(chatId: string): void {
    activeJobLookup(chatId).flush(null, { status: 204, statusText: 'No Content' });
  }

  it('shows the pending turn again and resumes streaming after switching back', async () => {
    service.setActive('chat-B');
    flushList('chat-B', []);
    noActiveJob('chat-B');

    const send = service.sendMessage('slow question');
    http.expectOne(`${api}/chat/chat-B/chat-message`).flush({ id: 'user-B', job_id: 'job-B', type: 'chat_message' });
    await send;
    await vi.advanceTimersByTimeAsync(0);
    http.expectOne(`${api}/job/job-B`).flush({ id: 'job-B', status: 'processing', job_type: 'chat_message', reference: 'user-B' });
    expect(service.assistantJobPending()).toBe(true);

    service.setActive('chat-A');
    flushList('chat-A', []);
    noActiveJob('chat-A');
    expect(service.assistantJobPending()).toBe(false);

    service.setActive('chat-B');
    flushList('chat-B', [userMsg('user-B', 'chat-B', '2026-09-23T10:00:00Z')]);
    activeJobLookup('chat-B').flush({ job_id: 'job-B', status: 'processing', message_id: 'user-B' });

    expect(service.assistantJobPending()).toBe(true);
    await vi.advanceTimersByTimeAsync(0);
    http.expectOne(`${api}/job/job-B`).flush({
      id: 'job-B',
      status: 'processing',
      job_type: 'chat_message',
      reference: 'user-B',
      draft_deltas: ['Hel', 'lo'],
    });
    expect(service.pendingAssistantDraftText()).toBe('Hello');
  });

  it('picks up a turn sent from another tab when this one regains focus', async () => {
    const messages = TestBed.inject(MessageService);
    service.setActive('chat-B');
    flushList('chat-B', [userMsg('user-1', 'chat-B', '2026-09-23T10:00:00Z'), assistantMsg('asst-1', 'chat-B', '2026-09-23T10:00:05Z')]);
    noActiveJob('chat-B');

    // Another tab sends "user-2"; its turn is still running when the user comes back here.
    service.syncActiveThread(true);
    http
      .expectOne(r => r.url === `${api}/chat/chat-B/chat-message`)
      .flush({
        results: [
          userMsg('user-2', 'chat-B', '2026-09-23T10:01:00Z'),
          assistantMsg('asst-1', 'chat-B', '2026-09-23T10:00:05Z'),
          userMsg('user-1', 'chat-B', '2026-09-23T10:00:00Z'),
        ],
        page: 1,
        total_count: 3,
      });
    activeJobLookup('chat-B').flush({ job_id: 'job-2', status: 'processing', message_id: 'user-2' });

    expect(messages.getMessages().map(m => m.id)).toContain('user-2');
    expect(service.assistantJobPending()).toBe(true);
    await vi.advanceTimersByTimeAsync(0);
    http.expectOne(`${api}/job/job-2`).flush({ id: 'job-2', status: 'processing', job_type: 'chat_message', reference: 'user-2' });
  });

  it("runs a focus sync that arrived mid-turn once this tab's reply has landed", async () => {
    const messages = TestBed.inject(MessageService);
    const flushMessageFetches = () =>
      http
        .match(r => r.url.startsWith(`${api}/chat/chat-message/`))
        .forEach(r =>
          r.flush(
            r.request.url.endsWith('asst-1')
              ? assistantMsg('asst-1', 'chat-B', '2026-09-23T10:00:05Z')
              : userMsg('user-1', 'chat-B', '2026-09-23T10:00:00Z'),
          ),
        );
    service.setActive('chat-B');
    flushList('chat-B', []);
    noActiveJob('chat-B');

    const send = service.sendMessage('first');
    http.expectOne(`${api}/chat/chat-B/chat-message`).flush({ id: 'user-1', job_id: 'job-1', type: 'chat_message' });
    await send;
    await vi.advanceTimersByTimeAsync(0);
    http.expectOne(`${api}/job/job-1`).flush({ id: 'job-1', status: 'processing', job_type: 'chat_message', reference: 'user-1' });

    // Another tab sends "user-2" while this tab is still generating: hold the sync.
    service.syncActiveThread(true);
    http.expectNone(r => r.url === `${api}/chat/chat-B/chat-message`);

    // Reply lands; post-inference phases (expression, summarization) keep job-1 pending.
    await vi.advanceTimersByTimeAsync(CHAT_JOB_POLL_INTERVAL_MS);
    http.expectOne(`${api}/job/job-1`).flush({
      id: 'job-1',
      status: 'inference_complete',
      job_type: 'chat_message',
      reference: 'user-1',
      result_id: 'asst-1',
    });
    flushMessageFetches();
    TestBed.tick();
    // Still animating the reply in: keep holding.
    expect(service.isStreaming()).toBe(true);
    http.expectNone(r => r.url === `${api}/chat/chat-B/chat-message`);

    const streaming = TestBed.inject(ChatStreamingService) as unknown as { setCompletionCallback: ReturnType<typeof vi.fn> };
    const onStreamComplete = streaming.setCompletionCallback.mock.calls[0][0] as (id: string) => void;
    onStreamComplete(service.streamingMessageId()!);
    TestBed.tick();

    // job-1 is still in post-inference, which must not hold the sync or the resume.
    expect(service.assistantJobPending()).toBe(true);
    http
      .expectOne(r => r.url === `${api}/chat/chat-B/chat-message`)
      .flush({
        results: [
          userMsg('user-2', 'chat-B', '2026-09-23T10:01:00Z'),
          assistantMsg('asst-1', 'chat-B', '2026-09-23T10:00:05Z'),
          userMsg('user-1', 'chat-B', '2026-09-23T10:00:00Z'),
        ],
        page: 1,
        total_count: 3,
      });
    activeJobLookup('chat-B').flush({ job_id: 'job-2', status: 'processing', message_id: 'user-2' });

    expect(messages.getMessages().map(m => m.id)).toContain('user-2');
    await vi.advanceTimersByTimeAsync(0);
    http.expectOne(`${api}/job/job-2`).flush({
      id: 'job-2',
      status: 'processing',
      job_type: 'chat_message',
      reference: 'user-2',
      draft_deltas: ['Hel'],
    });
    expect(service.isGenerating()).toBe(true);
    expect(service.pendingAssistantDraftText()).toBe('Hel');

    // job-1 finishing its post-inference phases must not wipe job-2's in-progress draft.
    await vi.advanceTimersByTimeAsync(CHAT_JOB_POLL_INTERVAL_MS);
    http.expectOne(`${api}/job/job-1`).flush({
      id: 'job-1',
      status: 'complete',
      job_type: 'chat_message',
      reference: 'user-1',
      result_id: 'asst-1',
    });
    flushMessageFetches();
    http.expectOne(`${api}/job/job-2`).flush({
      id: 'job-2',
      status: 'processing',
      job_type: 'chat_message',
      reference: 'user-2',
      draft_deltas: ['Hel', 'lo'],
    });
    expect(service.pendingAssistantDraftText()).toBe('Hello');
    expect(service.isGenerating()).toBe(true);
  });

  it("surfaces the running turn's tool timeline from job progress, and drops it on switch", async () => {
    service.setActive('chat-B');
    flushList('chat-B', []);
    noActiveJob('chat-B');

    const send = service.sendMessage('look things up');
    http.expectOne(`${api}/chat/chat-B/chat-message`).flush({ id: 'user-1', job_id: 'job-1', type: 'chat_message' });
    await send;
    await vi.advanceTimersByTimeAsync(0);
    const progress = (calls: object[]) => JSON.stringify({ tool_calls: calls });
    http.expectOne(`${api}/job/job-1`).flush({
      id: 'job-1',
      status: 'processing',
      job_type: 'chat_message',
      reference: 'user-1',
      progress: progress([{ id: 'c1', name: 'recall_memories', status: 'running', round: 0, started_at: 't0' }]),
    });
    expect(service.liveToolCalls().map(c => [c.name, c.status])).toEqual([['recall_memories', 'running']]);

    // Only the progress changed: the poller must still deliver it.
    await vi.advanceTimersByTimeAsync(CHAT_JOB_POLL_INTERVAL_MS);
    http.expectOne(`${api}/job/job-1`).flush({
      id: 'job-1',
      status: 'processing',
      job_type: 'chat_message',
      reference: 'user-1',
      progress: progress([
        { id: 'c1', name: 'recall_memories', status: 'complete', output: '[]', round: 0, started_at: 't0', finished_at: 't1' },
        { id: 'c2', name: 'web_search', status: 'running', round: 1, started_at: 't2' },
      ]),
    });
    expect(service.liveToolCalls().map(c => [c.name, c.status])).toEqual([
      ['recall_memories', 'complete'],
      ['web_search', 'running'],
    ]);

    service.setActive('chat-A');
    flushList('chat-A', []);
    noActiveJob('chat-A');
    expect(service.liveToolCalls()).toEqual([]);
  });

  it("does not show the previous turn's tool rows while the next send is in flight", async () => {
    service.setActive('chat-B');
    flushList('chat-B', []);
    noActiveJob('chat-B');

    const first = service.sendMessage('first');
    http.expectOne(`${api}/chat/chat-B/chat-message`).flush({ id: 'user-1', job_id: 'job-1', type: 'chat_message' });
    await first;
    await vi.advanceTimersByTimeAsync(0);
    http.expectOne(`${api}/job/job-1`).flush({
      id: 'job-1',
      status: 'complete',
      job_type: 'chat_message',
      reference: 'user-1',
      result_id: 'asst-1',
      progress: JSON.stringify({ tool_calls: [{ id: 'c1', name: 'recall', status: 'complete', round: 0, started_at: 't0' }] }),
    });
    http
      .match(r => r.url.startsWith(`${api}/chat/chat-message/`))
      .forEach(r =>
        r.flush(
          r.request.url.endsWith('asst-1')
            ? assistantMsg('asst-1', 'chat-B', '2026-09-23T10:00:05Z')
            : userMsg('user-1', 'chat-B', '2026-09-23T10:00:00Z'),
        ),
      );
    expect(service.liveToolCalls()).toEqual([]);

    // Second send: its POST is still in flight, so the placeholder shows with no job yet.
    const second = service.sendMessage('second');
    expect(service.assistantJobPending()).toBe(true);
    expect(service.liveToolCalls()).toEqual([]);
    http.expectOne(`${api}/chat/chat-B/chat-message`).flush({ id: 'user-2', job_id: 'job-2', type: 'chat_message' });
    await second;
  });

  it('refills the tool timeline from job progress when returning to a thread mid-turn', async () => {
    service.setActive('chat-B');
    flushList('chat-B', []);
    noActiveJob('chat-B');
    const send = service.sendMessage('look things up');
    http.expectOne(`${api}/chat/chat-B/chat-message`).flush({ id: 'user-1', job_id: 'job-1', type: 'chat_message' });
    await send;
    await vi.advanceTimersByTimeAsync(0);
    http.expectOne(`${api}/job/job-1`).flush({ id: 'job-1', status: 'processing', job_type: 'chat_message', reference: 'user-1' });

    service.setActive('chat-A');
    flushList('chat-A', []);
    noActiveJob('chat-A');
    expect(service.liveToolCalls()).toEqual([]);

    service.setActive('chat-B');
    flushList('chat-B', [userMsg('user-1', 'chat-B', '2026-09-23T10:00:00Z')]);
    activeJobLookup('chat-B').flush({ job_id: 'job-1', status: 'processing', message_id: 'user-1' });
    await vi.advanceTimersByTimeAsync(0);
    http.expectOne(`${api}/job/job-1`).flush({
      id: 'job-1',
      status: 'processing',
      job_type: 'chat_message',
      reference: 'user-1',
      progress: JSON.stringify({
        tool_calls: [
          { id: 'c1', name: 'recall', status: 'complete', round: 0, started_at: 't0', finished_at: 't1' },
          { id: 'c2', name: 'list', status: 'running', round: 0, started_at: 't2' },
        ],
      }),
    });
    expect(service.liveToolCalls().map(c => [c.name, c.status])).toEqual([
      ['recall', 'complete'],
      ['list', 'running'],
    ]);
  });

  it('does not resume when nothing is running for the thread', () => {
    service.setActive('chat-B');
    flushList('chat-B', [userMsg('user-B', 'chat-B', '2026-09-23T10:00:00Z'), assistantMsg('asst-B', 'chat-B', '2026-09-23T10:00:05Z')]);
    noActiveJob('chat-B');
    expect(service.assistantJobPending()).toBe(false);
    http.expectNone(r => r.url.includes('/job/'));
  });

  it('leaves the open thread alone when the last one answers late', () => {
    const messages = TestBed.inject(MessageService);
    service.setActive('chat-A');
    const slow = http.expectOne(r => r.url === `${api}/chat/chat-A/chat-message`);
    service.setActive('chat-B');
    flushList('chat-B', [userMsg('user-B', 'chat-B', '2026-09-23T10:00:00Z')]);
    noActiveJob('chat-B');

    slow.flush({ results: [userMsg('user-A', 'chat-A', '2026-09-23T09:00:00Z')], page: 1 });

    expect(messages.getMessages().map(m => m.id)).toEqual(['user-B']);
    http.expectNone(`${api}/chat/chat-A/active-job`);
  });

  describe('a new turn while the last one is in its post-reply phases', () => {
    const firstReply = assistantMsg('asst-1', 'chat-B', '2026-09-23T10:00:05Z');
    const snapshot = (jobId: string, status: string, resultId?: string) =>
      http
        .expectOne(`${api}/job/${jobId}`)
        .flush({ id: jobId, status, job_type: 'chat_message', reference: 'user-1', result_id: resultId });
    const failedTurn = () => ({ ...userMsg('user-1', 'chat-B', '2026-09-23T10:00:00Z'), last_error_message: 'model unavailable' });
    const retryRequest = () => http.expectOne(`${api}/chat/chat-B/chat-message/user-1/retry`);

    /** job-1 has replied and is still picking an expression or summarizing. */
    async function openWithSettlingTurn(): Promise<void> {
      service.setActive('chat-B');
      flushList('chat-B', [failedTurn(), firstReply]);
      activeJobLookup('chat-B').flush({ job_id: 'job-1', status: 'inference_complete', message_id: 'user-1' });
      await vi.advanceTimersByTimeAsync(0);
      snapshot('job-1', 'inference_complete');
      expect(service.isGenerating()).toBe(false);
    }

    it('counts a send as in flight before its POST is answered', async () => {
      await openWithSettlingTurn();
      const send = service.sendMessage('next');

      expect(service.isGenerating()).toBe(true);
      expect(await service.sendMessage('again')).toEqual({ status: 'skipped' });
      // A focus sync now could add the sent message a second time.
      service.syncActiveThread(true);
      http.expectNone(r => r.url === `${api}/chat/chat-B/chat-message` && r.method === 'GET');

      http.expectOne(r => r.method === 'POST').flush({ id: 'user-2', job_id: 'job-2', type: 'chat_message' });
      await send;
    });

    it("still animates the new turn's reply when the old job finishes after it was sent", async () => {
      const messages = TestBed.inject(MessageService);
      const streaming = TestBed.inject(ChatStreamingService);
      await openWithSettlingTurn();
      const send = service.sendMessage('next');
      http.expectOne(r => r.method === 'POST').flush({ id: 'user-2', job_id: 'job-2', type: 'chat_message' });
      await send;
      await vi.advanceTimersByTimeAsync(0);
      snapshot('job-2', 'processing');
      await vi.advanceTimersByTimeAsync(CHAT_JOB_POLL_INTERVAL_MS);
      snapshot('job-1', 'complete', 'asst-1');
      http.expectOne(`${api}/chat/chat-message/asst-1`).flush(firstReply);
      snapshot('job-2', 'processing');

      const reply = assistantMsg('asst-2', 'chat-B', '2026-09-23T10:02:00Z');
      messages.addAssistantMessage(reply);

      expect(streaming.startStreaming).toHaveBeenCalledWith(reply);
    });

    it('counts a retry as in flight from the click, and stops it once its job is known', async () => {
      await openWithSettlingTurn();
      const retry = service.retryUserMessage(failedTurn());
      expect(service.isGenerating()).toBe(true);
      void service.retryUserMessage(failedTurn());
      const post = retryRequest();

      service.cancelGeneration();
      post.flush({ id: 'user-1', job_id: 'job-2', type: 'chat_message' });
      await retry;

      http.expectOne(`${api}/job/job-2/cancel`);
      expect(service.isGenerating()).toBe(false);
    });

    it('unlocks again when a retry fails', async () => {
      await openWithSettlingTurn();
      const retry = service.retryUserMessage(failedTurn());
      retryRequest().flush('no', { status: 500, statusText: 'Server Error' });
      await retry;

      expect(service.assistantJobPending()).toBe(false);
      expect(service.error()).toBeTruthy();
    });

    it('follows the running job when a retry is answered with it', async () => {
      await openWithSettlingTurn();
      const retry = service.retryUserMessage(failedTurn());
      retryRequest().flush({ id: 'user-1', job_id: 'job-1', type: 'chat_message' });
      await retry;
      await vi.advanceTimersByTimeAsync(CHAT_JOB_POLL_INTERVAL_MS);
      snapshot('job-1', 'complete', 'asst-1');

      expect(service.assistantJobPending()).toBe(false);
    });
  });

  describe("a scheduled job's run in the open thread (ADR 0x039)", () => {
    const openWithHistory = () => {
      service.setActive('chat-B');
      flushList('chat-B', [userMsg('user-1', 'chat-B', '2026-09-23T10:00:00Z'), assistantMsg('asst-1', 'chat-B', '2026-09-23T10:00:05Z')]);
      noActiveJob('chat-B');
    };
    const job = { agent_job_id: 'agent-job-1', title: 'Morning brief', prompt: 'Brief me.' };
    // The lookup names the agent job a scheduled run is for (ADR 0x040); other chat-keyed runs
    // (a webhook background run, the welcome) have none.
    const runLookup = (status = 'processing', jobRun: typeof job | null = job) =>
      activeJobLookup('chat-B').flush({ job_id: 'run-1', status, job_type: 'agent_job_run', job_run: jobRun });
    const runSnapshot = (extra: Record<string, unknown>) =>
      http.expectOne(`${api}/job/run-1`).flush({ id: 'run-1', job_type: 'agent_job_run', reference: 'chat-B', ...extra });

    it('notices a run that starts while the thread is open and streams it as a job', async () => {
      const messages = TestBed.inject(MessageService);
      const streaming = TestBed.inject(ChatStreamingService) as unknown as { completeStreaming: ReturnType<typeof vi.fn> };
      openWithHistory();
      expect(service.jobRun()).toBeNull();

      // Nothing started yet on the first watch tick; the run starts before the second.
      await vi.advanceTimersByTimeAsync(CHAT_ACTIVE_TURN_WATCH_INTERVAL_MS);
      noActiveJob('chat-B');
      await vi.advanceTimersByTimeAsync(CHAT_ACTIVE_TURN_WATCH_INTERVAL_MS);
      runLookup();

      expect(service.jobRun()).toEqual({ afterMessageId: 'asst-1', job });
      expect(service.jobRunActive()).toBe(true);
      expect(service.composerBusy()).toBe(true);
      await vi.advanceTimersByTimeAsync(0);
      runSnapshot({
        status: 'processing',
        draft_deltas: ['Good ', 'morning'],
        progress: JSON.stringify({ tool_calls: [{ id: 'c1', name: 'web_search', status: 'running', round: 0, started_at: 't0' }] }),
        job_run: job,
      });
      expect(service.pendingAssistantDraftText()).toBe('Good morning');
      expect(service.jobRun()).toEqual({ afterMessageId: 'asst-1', job });
      expect(service.liveToolCalls().map(c => c.name)).toEqual(['web_search']);

      // The earlier reply is still the newest message: it must not end the run's draft.
      messages.markAssistantMessagesRead('chat-B');
      expect(streaming.completeStreaming).not.toHaveBeenCalled();
      expect(service.pendingAssistantDraftText()).toBe('Good morning');

      // While the run generates, the watch leaves it alone.
      await vi.advanceTimersByTimeAsync(CHAT_JOB_POLL_INTERVAL_MS);
      runSnapshot({ status: 'processing', draft_deltas: ['Good ', 'morning'] });
      http.expectNone(`${api}/chat/chat-B/active-job`);

      // The ticket points at the reply once it is saved, as a user turn's job does.
      await vi.advanceTimersByTimeAsync(CHAT_JOB_POLL_INTERVAL_MS);
      runSnapshot({ status: 'complete', result_id: 'asst-2' });
      http.expectOne(`${api}/chat/chat-message/asst-2`).flush(assistantMsg('asst-2', 'chat-B', '2026-09-23T11:00:00Z'));
      TestBed.tick();

      expect(messages.getMessages().map(m => m.id)).toEqual(['user-1', 'asst-1', 'asst-2']);
      expect(streaming.completeStreaming).toHaveBeenCalled();
      expect(service.jobRun()).toBeNull();
      expect(service.jobRunActive()).toBe(false);
      expect(service.assistantJobPending()).toBe(false);
      expect(service.error()).toBeNull();
    });

    it('picks a running job up when the thread is opened mid-run', async () => {
      service.setActive('chat-B');
      flushList('chat-B', [userMsg('user-1', 'chat-B', '2026-09-23T10:00:00Z')]);
      runLookup();
      expect(service.jobRun()).toEqual({ afterMessageId: 'user-1', job });
      await vi.advanceTimersByTimeAsync(0);
      runSnapshot({ status: 'processing', draft_deltas: ['On it'] });
      expect(service.pendingAssistantDraftText()).toBe('On it');
      expect(service.jobRunActive()).toBe(true);
    });

    it("follows a run that is no job's (a webhook's, the welcome) as a plain pending reply", async () => {
      const messages = TestBed.inject(MessageService);
      openWithHistory();
      await vi.advanceTimersByTimeAsync(CHAT_ACTIVE_TURN_WATCH_INTERVAL_MS);
      runLookup('processing', null);

      // Placed by position like a job's run, but not presented as one.
      expect(service.jobRun()).toEqual({ afterMessageId: 'asst-1', job: null });
      expect(service.jobRunActive()).toBe(false);
      await vi.advanceTimersByTimeAsync(0);
      runSnapshot({ status: 'processing', draft_deltas: ['Welcome'] });
      expect(service.pendingAssistantDraftText()).toBe('Welcome');

      await vi.advanceTimersByTimeAsync(CHAT_JOB_POLL_INTERVAL_MS);
      runSnapshot({ status: 'complete', result_id: 'asst-2' });
      http.expectOne(`${api}/chat/chat-message/asst-2`).flush(assistantMsg('asst-2', 'chat-B', '2026-09-23T11:00:00Z'));
      TestBed.tick();
      expect(messages.getMessages().map(m => m.id)).toEqual(['user-1', 'asst-1', 'asst-2']);
      expect(service.jobRun()).toBeNull();
    });

    it('polls a run picked up after it replied as a plain turn', async () => {
      openWithHistory();
      await vi.advanceTimersByTimeAsync(CHAT_ACTIVE_TURN_WATCH_INTERVAL_MS);
      runLookup('inference_complete');
      expect(service.jobRun()).toBeNull();
      expect(service.jobRunActive()).toBe(false);
      await vi.advanceTimersByTimeAsync(0);
      runSnapshot({ status: 'inference_complete', result_id: 'asst-1' });
    });

    it("does not take over a turn the user sent while the run's lookup was out", async () => {
      openWithHistory();
      await vi.advanceTimersByTimeAsync(CHAT_ACTIVE_TURN_WATCH_INTERVAL_MS);
      const lookup = activeJobLookup('chat-B');
      const send = service.sendMessage('mine');
      lookup.flush({ job_id: 'run-1', status: 'processing', job_type: 'agent_job_run', job_run: job });

      expect(service.jobRun()).toBeNull();
      http.expectOne(r => r.method === 'POST').flush({ id: 'user-2', job_id: 'job-2', type: 'chat_message' });
      await send;
      expect(service.canSteer()).toBe(true);
    });

    it("does not call the user's retry a job's run while the run is finishing up", async () => {
      openWithHistory();
      await vi.advanceTimersByTimeAsync(CHAT_ACTIVE_TURN_WATCH_INTERVAL_MS);
      runLookup();
      await vi.advanceTimersByTimeAsync(0);
      runSnapshot({ status: 'inference_complete' });

      const retry = service.retryUserMessage(userMsg('user-1', 'chat-B', '2026-09-23T10:00:00Z'));
      http.expectOne(`${api}/chat/chat-B/chat-message/user-1/retry`).flush({ id: 'user-1', job_id: 'job-2', type: 'chat_message' });
      await retry;

      expect(service.jobRun()).toBeNull();
      expect(service.canSteer()).toBe(true);
    });

    it('stops watching once the session is destroyed', async () => {
      openWithHistory();
      service.ngOnDestroy();
      await vi.advanceTimersByTimeAsync(CHAT_ACTIVE_TURN_WATCH_INTERVAL_MS * 2);
      http.expectNone(`${api}/chat/chat-B/active-job`);
    });

    it('does not watch while the tab is hidden', async () => {
      openWithHistory();
      const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
      try {
        await vi.advanceTimersByTimeAsync(CHAT_ACTIVE_TURN_WATCH_INTERVAL_MS * 2);
        http.expectNone(`${api}/chat/chat-B/active-job`);
      } finally {
        visibility.mockRestore();
      }
    });
  });
});
