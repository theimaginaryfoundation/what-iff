import type { MockedObject } from 'vitest';
import { HttpErrorResponse } from '@angular/common/http';
import { TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { BehaviorSubject, Subject, of, throwError } from 'rxjs';

import { ChatSessionService } from './chat-session.service';
import { isChatSendFailed, isChatSendSucceeded } from './chat-send-result';
import { ChatService } from '../../core/services/chat.service';
import { ThreadListService } from '../../core/services/thread-list.service';
import { ChatStreamingService } from '../../core/services/chat-streaming.service';
import { DraftMessageService } from '../../core/services/draft-message.service';
import { JobService } from '../../core/services/job.service';
import { MessageService } from '../../core/services/message.service';
import { Chat, ThreadLineage } from '../../core/models/chat.model';
import { Job } from '../../core/models/job.model';
import { ChatMessage } from '../../core/models/message.model';
import { ChatSendGate } from './services/chat-send-gate';
import { CHAT_JOB_POLL_INTERVAL_MS, CHAT_PENDING_ASSISTANT_MESSAGE_ID, MESSAGE_JUMP_PAGE_SIZE } from './chat.constants';

describe('ChatSessionService', () => {
  type ChatServiceMock = Pick<
    MockedObject<ChatService>,
    'createChat' | 'getChat' | 'patchChat' | 'setLastChatId' | 'markChatRead' | 'getLineage'
  >;
  type ThreadListServiceMock = Pick<MockedObject<ThreadListService>, 'clearUnreadForThread' | 'applyChatUpdate'>;
  type MessageServiceMock = Pick<
    MockedObject<MessageService>,
    | 'clearMessages'
    | 'listMessages'
    | 'reconcileLatestPage'
    | 'sendMessage'
    | 'retryUserMessage'
    | 'regenerateReply'
    | 'removeMessageById'
    | 'listOriginalMessages'
    | 'setCurrentChatId'
    | 'markAssistantMessagesRead'
    | 'getMessage'
    | 'addMessageToList'
    | 'messages$'
  >;
  type ChatStreamingServiceMock = Pick<
    MockedObject<ChatStreamingService>,
    | 'appendServerChunks'
    | 'clearMessageState'
    | 'completeStreaming'
    | 'configure'
    | 'destroy'
    | 'getDisplayMessage'
    | 'getDisplayRevision'
    | 'setCompletionCallback'
    | 'startStreaming'
    | 'stopStreaming'
  >;
  type DraftMessageServiceMock = Pick<MockedObject<DraftMessageService>, 'clearDraft' | 'getDraft' | 'saveDraft'>;
  type JobServiceMock = Pick<MockedObject<JobService>, 'pollJob' | 'getActiveChatJob' | 'isJobBeingPolled' | 'cancelJob'>;
  type ChatSendGateMock = Pick<MockedObject<ChatSendGate>, 'refresh'>;

  let service: ChatSessionService;
  let chatService: ChatServiceMock;
  let threadList: ThreadListServiceMock;
  let messageService: MessageServiceMock;
  let streamingService: ChatStreamingServiceMock;
  let draftService: DraftMessageServiceMock;
  let jobService: JobServiceMock;
  let sendGate: ChatSendGateMock;
  let messages$: BehaviorSubject<ChatMessage[]>;

  /** An assistant row arriving now is not treated as the reply to a pending turn. */
  function expectLateAssistantNotStreamed(): void {
    streamingService.startStreaming.mockClear();
    messages$.next([message('late-assistant', 'Assistant')]);
    expect(streamingService.startStreaming).not.toHaveBeenCalled();
  }

  const chat: Chat = {
    id: 'chat-1',
    user_id: 'user-1',
    name: 'Test Chat',
    created_at: '2024-01-01T00:00:00Z',
    updated_at: '2024-01-01T00:00:00Z',
  };
  const secondChat: Chat = {
    id: 'chat-2',
    user_id: 'user-1',
    name: 'Second Chat',
    created_at: '2024-01-01T00:00:00Z',
    updated_at: '2024-01-01T00:00:00Z',
  };

  beforeEach(() => {
    messages$ = new BehaviorSubject<ChatMessage[]>([]);
    chatService = {
      createChat: vi.fn().mockName('ChatService.createChat'),
      getChat: vi.fn().mockName('ChatService.getChat'),
      patchChat: vi.fn().mockName('ChatService.patchChat'),
      setLastChatId: vi.fn().mockName('ChatService.setLastChatId'),
      markChatRead: vi.fn().mockName('ChatService.markChatRead'),
      getLineage: vi.fn().mockName('ChatService.getLineage'),
    } as unknown as ChatServiceMock;
    threadList = {
      clearUnreadForThread: vi.fn().mockName('ThreadListService.clearUnreadForThread'),
      rememberOpenedThread: vi.fn().mockName('ThreadListService.rememberOpenedThread'),
      applyChatUpdate: vi.fn().mockName('ThreadListService.applyChatUpdate'),
    } as unknown as ThreadListServiceMock;
    messageService = {
      clearMessages: vi.fn().mockName('MessageService.clearMessages'),
      listMessages: vi.fn().mockName('MessageService.listMessages'),
      reconcileLatestPage: vi.fn().mockName('MessageService.reconcileLatestPage'),
      sendMessage: vi.fn().mockName('MessageService.sendMessage'),
      retryUserMessage: vi.fn().mockName('MessageService.retryUserMessage'),
      regenerateReply: vi.fn().mockName('MessageService.regenerateReply'),
      removeMessageById: vi.fn().mockName('MessageService.removeMessageById'),
      listOriginalMessages: vi.fn().mockName('MessageService.listOriginalMessages'),
      setCurrentChatId: vi.fn().mockName('MessageService.setCurrentChatId'),
      markAssistantMessagesRead: vi.fn().mockName('MessageService.markAssistantMessagesRead'),
      getMessage: vi.fn().mockName('MessageService.getMessage'),
      addMessageToList: vi.fn().mockName('MessageService.addMessageToList'),
      messages$: messages$.asObservable(),
    } as unknown as MessageServiceMock;
    streamingService = {
      appendServerChunks: vi.fn().mockName('ChatStreamingService.appendServerChunks'),
      clearMessageState: vi.fn().mockName('ChatStreamingService.clearMessageState'),
      completeStreaming: vi.fn().mockName('ChatStreamingService.completeStreaming'),
      configure: vi.fn().mockName('ChatStreamingService.configure'),
      destroy: vi.fn().mockName('ChatStreamingService.destroy'),
      getDisplayMessage: vi.fn().mockName('ChatStreamingService.getDisplayMessage'),
      getDisplayRevision: vi.fn().mockName('ChatStreamingService.getDisplayRevision'),
      setCompletionCallback: vi.fn().mockName('ChatStreamingService.setCompletionCallback'),
      startStreaming: vi.fn().mockName('ChatStreamingService.startStreaming'),
      stopStreaming: vi.fn().mockName('ChatStreamingService.stopStreaming'),
    } as unknown as ChatStreamingServiceMock;
    draftService = {
      clearDraft: vi.fn().mockName('DraftMessageService.clearDraft'),
      getDraft: vi.fn().mockName('DraftMessageService.getDraft'),
      saveDraft: vi.fn().mockName('DraftMessageService.saveDraft'),
    } as unknown as DraftMessageServiceMock;
    jobService = {
      pollJob: vi.fn().mockName('JobService.pollJob'),
      getActiveChatJob: vi.fn().mockName('JobService.getActiveChatJob'),
      isJobBeingPolled: vi.fn().mockName('JobService.isJobBeingPolled'),
      cancelJob: vi.fn().mockName('JobService.cancelJob'),
    } as unknown as JobServiceMock;
    jobService.isJobBeingPolled.mockReturnValue(false);
    jobService.getActiveChatJob.mockReturnValue(of(null));
    jobService.cancelJob.mockReturnValue(
      of({
        id: 'job-1',
        user_id: 'user-1',
        status: 'processing',
        job_type: 'chat_message',
        reference: 'user-msg',
        created_at: '',
        updated_at: '',
      }),
    );
    sendGate = {
      refresh: vi.fn().mockName('ChatSendGate.refresh'),
    } as unknown as ChatSendGateMock;

    chatService.getChat.mockReturnValue(of(chat));
    chatService.patchChat.mockReturnValue(of(chat));
    chatService.createChat.mockReturnValue(of(chat));
    chatService.markChatRead.mockReturnValue(of({ updated_count: 0 }));
    chatService.getLineage.mockReturnValue(of({ parent: null, branches: [] }));
    messageService.listMessages.mockReturnValue(of({ results: [], page: 1, total_count: 0 }));
    messageService.reconcileLatestPage.mockReturnValue(of({ appended: 0, gap: false }));
    messageService.sendMessage.mockReturnValue(of({ id: 'user-msg', job_id: 'job-1', type: 'chat_message' }));
    messageService.retryUserMessage.mockReturnValue(of({ id: 'user-msg', job_id: 'job-2', type: 'chat_message' }));
    draftService.getDraft.mockReturnValue({ chatId: 'chat-1', message: 'saved draft', timestamp: Date.now() });
    jobService.pollJob.mockReturnValue(
      of({
        id: 'job-1',
        user_id: 'user-1',
        status: 'complete',
        job_type: 'chat',
        reference: 'chat-1',
        created_at: '',
        updated_at: '',
      }),
    );
    streamingService.getDisplayMessage.mockImplementation((message: ChatMessage) => message.message);
    streamingService.getDisplayRevision.mockReturnValue(0);

    TestBed.configureTestingModule({
      providers: [
        provideZonelessChangeDetection(),
        ChatSessionService,
        { provide: ChatService, useValue: chatService },
        { provide: ThreadListService, useValue: threadList },
        { provide: MessageService, useValue: messageService },
        { provide: ChatStreamingService, useValue: streamingService },
        { provide: DraftMessageService, useValue: draftService },
        { provide: JobService, useValue: jobService },
        { provide: ChatSendGate, useValue: sendGate },
      ],
    });
    service = TestBed.inject(ChatSessionService);
  });

  it('loads chat, messages and draft when active thread changes', () => {
    service.setActive('chat-1');

    expect(messageService.setCurrentChatId).toHaveBeenCalledWith('chat-1');
    expect(chatService.getChat).toHaveBeenCalledWith('chat-1');
    expect(messageService.listMessages).toHaveBeenCalledWith('chat-1', 1, expect.any(Number));
    expect(chatService.markChatRead).toHaveBeenCalledWith('chat-1');
    expect(messageService.markAssistantMessagesRead).toHaveBeenCalledWith('chat-1');
    expect(threadList.clearUnreadForThread).toHaveBeenCalledWith('chat-1');
    expect(service.thread()).toEqual(chat);
    expect(service.draft()).toBe('saved draft');
  });

  describe('leaving a thread before the draft autosave runs', () => {
    beforeEach(() => {
      service.setActive('chat-1');
      draftService.saveDraft.mockClear();
      draftService.clearDraft.mockClear();
      service.draft.set('half a thought');
      TestBed.tick();
    });

    it.each([
      ['switching threads', () => service.setActive('chat-2')],
      ['closing the thread', () => service.clearActive()],
      ['leaving the page', () => service.ngOnDestroy()],
    ])('keeps the text when %s', (_how, leave) => {
      leave();
      expect(draftService.saveDraft.mock.calls).toEqual([['chat-1', 'half a thought']]);
    });

    it('does not bring a sent message back as a draft', async () => {
      await service.sendMessage('half a thought');
      service.setActive('chat-2');
      expect(draftService.saveDraft).not.toHaveBeenCalled();
      expect(draftService.clearDraft).toHaveBeenCalledWith('chat-1');
    });
  });

  it('leaves the stored draft alone when nothing was typed', () => {
    draftService.getDraft.mockReturnValue({ chatId: 'chat-1', message: 'stored', timestamp: 1 });
    service.setActive('chat-1');
    service.setActive('chat-2');
    expect(draftService.saveDraft).not.toHaveBeenCalled();
  });

  it('refreshes the send gate when a chat job finishes', async () => {
    service.setActive('chat-1');
    await service.sendMessage('hello');
    expect(sendGate.refresh).toHaveBeenCalled();
  });

  it('refetches the thread when a chat job finishes, so turn-side changes reach the header and picker', async () => {
    service.setActive('chat-1');
    // The turn generated a title and a mode switch moved the thread to another model.
    chatService.getChat.mockReturnValue(of({ ...chat, name: 'Lighthouse story', model_id: 'model-9' }) as any);

    await service.sendMessage('hello');

    expect(service.thread()?.name).toBe('Lighthouse story');
    expect(service.thread()?.model_id).toBe('model-9');
  });

  it('stops expecting a reply when job polling finalizes without assistant message', async () => {
    service.setActive('chat-1');
    await service.sendMessage('hello');
    expectLateAssistantNotStreamed();
  });

  it('sends a message and starts job polling', async () => {
    service.setActive('chat-1');
    const result = await service.sendMessage(' hello ');

    expect(isChatSendSucceeded(result)).toBe(true);
    expect(messageService.sendMessage).toHaveBeenCalledWith(
      'chat-1',
      expect.objectContaining({
        message: 'hello',
        origin: 'User',
      }),
    );
    expect(jobService.pollJob).toHaveBeenCalledWith('job-1', 'chat-1', CHAT_JOB_POLL_INTERVAL_MS);
  });

  it('streams the next assistant message after a send', async () => {
    const activeJob$ = new Subject<unknown>();
    jobService.pollJob.mockReturnValue(activeJob$ as any);
    service.setActive('chat-1');
    const result = await service.sendMessage('hello');
    expect(isChatSendSucceeded(result)).toBe(true);
    const user = message('user-msg', 'User');
    const assistant = message('assistant-1', 'Assistant');

    messages$.next([user, assistant]);

    expect(streamingService.startStreaming).toHaveBeenCalledWith(assistant);
    expect(service.streamingMessageId()).toBe('assistant-1');
  });

  it('does not re-stream prior assistant message while waiting for new user turn message insertion', async () => {
    const activeJob$ = new Subject<unknown>();
    jobService.pollJob.mockReturnValue(activeJob$ as any);
    service.setActive('chat-1');

    const priorAssistant = message('assistant-old', 'Assistant');
    messages$.next([priorAssistant]);

    const result = await service.sendMessage('hello');
    expect(isChatSendSucceeded(result)).toBe(true);
    expect(streamingService.startStreaming).not.toHaveBeenCalled();

    const user = message('user-msg', 'User');
    const nextAssistant = message('assistant-new', 'Assistant');
    messages$.next([priorAssistant, user, nextAssistant]);

    expect(streamingService.startStreaming).toHaveBeenCalledWith(nextAssistant);
  });

  it('does not force animate option when appending server draft deltas', async () => {
    const activeJob$ = new Subject<any>();
    jobService.pollJob.mockReturnValue(activeJob$ as any);
    service.setActive('chat-1');

    const result = await service.sendMessage('hello');
    expect(isChatSendSucceeded(result)).toBe(true);

    activeJob$.next({
      id: 'job-1',
      user_id: 'user-1',
      status: 'processing',
      job_type: 'chat_message',
      reference: 'user-msg',
      draft_deltas: ['Part 1'],
      created_at: '',
      updated_at: '',
    });

    expect(streamingService.appendServerChunks).toHaveBeenCalledWith(CHAT_PENDING_ASSISTANT_MESSAGE_ID, ['Part 1']);
  });

  it('mirrors live draft reasoning wholesale per snapshot, including a server reset', async () => {
    const activeJob$ = new Subject<any>();
    jobService.pollJob.mockReturnValue(activeJob$ as any);
    service.setActive('chat-1');

    const result = await service.sendMessage('hello');
    expect(isChatSendSucceeded(result)).toBe(true);

    const snapshot = (status: string, draft_reasoning?: string[]) => ({
      id: 'job-1',
      user_id: 'user-1',
      status,
      job_type: 'chat_message',
      reference: 'user-msg',
      draft_reasoning,
      created_at: '',
      updated_at: '',
    });

    activeJob$.next(snapshot('processing', ['Let me ', 'think']));
    expect(service.pendingAssistantDraftReasoning()).toBe('Let me think');

    // Truncated attempt discarded server-side: the array restarts, and so does the draft.
    activeJob$.next(snapshot('processing', ['Fresh start']));
    expect(service.pendingAssistantDraftReasoning()).toBe('Fresh start');

    // Past processing the server has cleared the draft; the last snapshot stays up
    // until the saved message replaces the placeholder.
    activeJob$.next({ ...snapshot('inference_complete'), result_id: 'assistant-1' });
    expect(service.pendingAssistantDraftReasoning()).toBe('Fresh start');
  });

  it('sends a follow-up to the running turn and keeps following it (ADR 0x042)', async () => {
    const activeJob$ = new Subject<any>();
    jobService.pollJob.mockReturnValue(activeJob$ as any);
    service.setActive('chat-1');
    expect(isChatSendSucceeded(await service.sendMessage('research this'))).toBe(true);
    activeJob$.next({
      id: 'job-1',
      user_id: 'user-1',
      status: 'processing',
      job_type: 'chat_message',
      reference: 'user-msg',
      created_at: '',
      updated_at: '',
    });
    expect(service.canSteer()).toBe(true);

    messageService.sendMessage.mockClear();
    jobService.pollJob.mockClear();
    const result = await service.sendMessage('also check the 2025 numbers');

    expect(isChatSendSucceeded(result)).toBe(true);
    expect(messageService.sendMessage).toHaveBeenCalledWith(
      'chat-1',
      expect.objectContaining({ message: 'also check the 2025 numbers', steer: true }),
    );
    expect(jobService.pollJob).not.toHaveBeenCalled();
    expect(service.isGenerating()).toBe(true);
    expect(service.draft()).toBe('');

    // Files wait for the reply to finish.
    expect((await service.sendMessage('see file', [{ id: 'f', name: 'a.png' } as never])).status).toBe('skipped');
    activeJob$.complete();
  });

  it('stops reporting generating once core inference completes, before post-inference phases', async () => {
    const activeJob$ = new Subject<any>();
    jobService.pollJob.mockReturnValue(activeJob$ as any);
    service.setActive('chat-1');

    const result = await service.sendMessage('hello');
    expect(isChatSendSucceeded(result)).toBe(true);

    activeJob$.next({
      id: 'job-1',
      user_id: 'user-1',
      status: 'processing',
      job_type: 'chat_message',
      reference: 'user-msg',
      created_at: '',
      updated_at: '',
    });
    expect(service.isGenerating()).toBe(true);

    // Core inference done: expression + summarization still run in the background,
    // but the stop button / composer lock must release now.
    activeJob$.next({
      id: 'job-1',
      user_id: 'user-1',
      status: 'inference_complete',
      job_type: 'chat_message',
      reference: 'user-msg',
      result_id: 'assistant-1',
      created_at: '',
      updated_at: '',
    });

    expect(service.assistantJobPending()).toBe(true);
    expect(service.isGenerating()).toBe(false);
    activeJob$.complete();
  });

  it('clears pending placeholder stream cache when starting a new polled job', () => {
    service.setActive('chat-1');
    service.startAssistantJobPolling('job-1', 'chat-1');

    expect(streamingService.clearMessageState).toHaveBeenCalledWith(CHAT_PENDING_ASSISTANT_MESSAGE_ID);
  });

  it('cancels active streaming', () => {
    service.setActive('chat-1');
    jobService.pollJob.mockReturnValue(new Subject<any>() as any);
    service.startAssistantJobPolling('job-1', 'chat-1');
    messages$.next([message('assistant-1', 'Assistant')]);

    service.cancelStreaming();

    expect(streamingService.stopStreaming).toHaveBeenCalledWith('assistant-1', undefined, false);
    expect(service.streamingMessageId()).toBeNull();
  });

  it('requests backend cancellation for an active job', () => {
    const activeJob$ = new Subject<any>();
    jobService.pollJob.mockReturnValue(activeJob$ as any);
    service.setActive('chat-1');
    service.startAssistantJobPolling('job-1', 'chat-1');

    service.cancelGeneration();

    expect(jobService.cancelJob).toHaveBeenCalledWith('job-1');
    expect(service.assistantJobPending()).toBe(true);
    expect(service.isGenerating()).toBe(false);
    activeJob$.complete();
  });

  it('keeps pending draft text when cancelling placeholder streaming', () => {
    const activeJob$ = new Subject<any>();
    jobService.pollJob.mockReturnValue(activeJob$ as any);
    service.setActive('chat-1');
    service.startAssistantJobPolling('job-1', 'chat-1');

    activeJob$.next({
      id: 'job-1',
      user_id: 'user-1',
      status: 'processing',
      job_type: 'chat_message',
      reference: 'user-msg',
      draft_deltas: ['Part 1'],
      created_at: '',
      updated_at: '',
    });
    expect(service.pendingAssistantDraftText()).toBe('Part 1');

    service.cancelGeneration();

    expect(streamingService.stopStreaming).toHaveBeenCalledWith(CHAT_PENDING_ASSISTANT_MESSAGE_ID, 'Part 1', false);
    expect(service.pendingAssistantDraftText()).toBe('Part 1');
    activeJob$.complete();
  });

  it('requests cancel after pending-send resolves to a real job id', async () => {
    const activeJob$ = new Subject<any>();
    jobService.pollJob.mockReturnValue(activeJob$ as any);
    messageService.sendMessage.mockReturnValue(of({ id: 'user-msg', job_id: 'job-9', type: 'chat_message' }));
    service.setActive('chat-1');

    const sendPromise = service.sendMessage('hello');
    service.cancelGeneration();
    await sendPromise;

    expect(jobService.cancelJob).toHaveBeenCalledWith('job-9');
    activeJob$.complete();
  });

  it("keeps a stopped job's late text out of the next turn's placeholder", async () => {
    const stopped$ = new Subject<any>();
    const next$ = new Subject<any>();
    jobService.pollJob.mockImplementation(((jobId: string) => (jobId === 'job-1' ? stopped$ : next$)) as any);
    messageService.sendMessage.mockReturnValue(of({ id: 'user-msg-2', job_id: 'job-2', type: 'chat_message' }));
    service.setActive('chat-1');
    service.startAssistantJobPolling('job-1', 'chat-1');
    const snapshot = (id: string, draft_deltas: string[]) => ({
      id,
      user_id: 'user-1',
      status: 'processing',
      job_type: 'chat_message',
      reference: `${id}-user`,
      draft_deltas,
      created_at: '',
      updated_at: '',
    });
    stopped$.next(snapshot('job-1', ['Part 1']));

    // Stop, then send again before job-1 reaches a terminal status.
    service.cancelGeneration();
    await service.sendMessage('again');

    // The worker streamed a little more before honouring the cancel: that tail is job-1's.
    stopped$.next(snapshot('job-1', ['Part 1', ' and a late tail']));
    expect(service.pendingAssistantDraftText()).toBe('');

    next$.next(snapshot('job-2', ['New reply']));
    expect(service.pendingAssistantDraftText()).toBe('New reply');
    stopped$.complete();
    next$.complete();
  });

  it('falls back to stopping local streaming when no active job id exists', () => {
    // The reply is still animating in after its job's bookkeeping was already cleared.
    const job$ = new Subject<any>();
    jobService.pollJob.mockReturnValue(job$ as any);
    service.setActive('chat-1');
    service.startAssistantJobPolling('job-1', 'chat-1');
    messages$.next([message('assistant-1', 'Assistant')]);
    job$.complete();
    expect(service.assistantJobPending()).toBe(false);
    streamingService.stopStreaming.mockClear();

    service.cancelGeneration();

    expect(streamingService.stopStreaming).toHaveBeenCalledWith('assistant-1', undefined, false);
    expect(jobService.cancelJob).not.toHaveBeenCalled();
  });

  it('does not resume polling for terminal active-job snapshots', () => {
    messages$.next([message('user-1', 'User')]);
    jobService.getActiveChatJob.mockReturnValue(of({ job_id: 'job-1', status: 'cancelled', message_id: 'user-1' }));
    service.setActive('chat-1');

    expect(jobService.getActiveChatJob).toHaveBeenCalledWith('chat-1');
    expect(jobService.pollJob).not.toHaveBeenCalled();
    expect(service.assistantJobPending()).toBe(false);
  });

  it('does not resume polling when the server reports no running turn for the thread', () => {
    // The server is authoritative: a list that "looks" unanswered (or misordered) does not
    // start a poll on its own.
    messages$.next([message('user-1', 'User')]);
    jobService.getActiveChatJob.mockReturnValue(of(null));

    service.setActive('chat-1');

    expect(jobService.getActiveChatJob).toHaveBeenCalledWith('chat-1');
    expect(jobService.pollJob).not.toHaveBeenCalled();
    expect(service.assistantJobPending()).toBe(false);
  });

  it('resumes a running turn even when the loaded page already ends in an assistant message', () => {
    // e.g. a webhook/assistant-mode message landed after the user's turn; the old
    // "newest user turn has no reply" heuristic would have skipped this running job.
    messageService.listMessages.mockImplementation(() => {
      messages$.next([message('user-1', 'User'), message('assistant-webhook', 'Assistant')]);
      return of({ results: [], page: 1, total_count: 2 });
    });
    jobService.getActiveChatJob.mockReturnValue(of({ job_id: 'job-1', status: 'processing', message_id: 'user-1' }));
    jobService.pollJob.mockReturnValue(new Subject<any>() as any);

    service.setActive('chat-1');

    expect(jobService.pollJob).toHaveBeenCalledWith('job-1', 'chat-1', CHAT_JOB_POLL_INTERVAL_MS);
    expect(service.assistantJobPending()).toBe(true);
    expect(messageService.getMessage).not.toHaveBeenCalled();
  });

  it("loads the running turn's user message when it is missing from the page", () => {
    // Sent from another tab/device after this page was loaded.
    messageService.listMessages.mockImplementation(() => {
      messages$.next([message('user-old', 'User'), message('assistant-old', 'Assistant')]);
      return of({ results: [], page: 1, total_count: 2 });
    });
    const newTurn = message('user-new', 'User');
    messageService.getMessage.mockReturnValue(of(newTurn));
    jobService.getActiveChatJob.mockReturnValue(of({ job_id: 'job-2', status: 'pending', message_id: 'user-new' }));
    jobService.pollJob.mockReturnValue(new Subject<any>() as any);

    service.setActive('chat-1');

    expect(messageService.getMessage).toHaveBeenCalledWith('user-new');
    expect(messageService.addMessageToList).toHaveBeenCalledWith(newTurn);
    expect(jobService.pollJob).toHaveBeenCalledWith('job-2', 'chat-1', CHAT_JOB_POLL_INTERVAL_MS);
  });

  it("does not look up the thread's job again while this tab is already polling one", async () => {
    service.setActive('chat-1');
    jobService.pollJob.mockReturnValue(new Subject<any>() as any);
    await service.sendMessage('hello');
    jobService.getActiveChatJob.mockClear();

    service.syncActiveThread(true);

    expect(jobService.getActiveChatJob).not.toHaveBeenCalled();
  });

  it('ignores a failed active-job lookup', () => {
    jobService.getActiveChatJob.mockReturnValue(throwError(() => new Error('offline')));

    service.setActive('chat-1');

    expect(jobService.pollJob).not.toHaveBeenCalled();
    expect(service.error()).toBeNull();
  });

  it('bumps the context checkpoint token when a checkpoint lands after load', () => {
    service.setActive('chat-1');
    expect(service.contextCheckpointToken()).toBe(0);

    messages$.next([message('assistant-1', 'Assistant', { checkpoint_completed_at: '2024-01-02T00:00:00Z' })]);

    expect(service.contextCheckpointToken()).toBe(1);
  });

  it('does not bump the checkpoint token for checkpoints already present at load', () => {
    messages$.next([message('assistant-1', 'Assistant', { checkpoint_completed_at: '2024-01-02T00:00:00Z' })]);
    service.setActive('chat-1');
    expect(service.contextCheckpointToken()).toBe(0);

    // Only a newer checkpoint should trigger a refresh.
    messages$.next([message('assistant-2', 'Assistant', { checkpoint_completed_at: '2024-01-03T00:00:00Z' })]);
    expect(service.contextCheckpointToken()).toBe(1);
  });

  it('reconciles the active thread messages on return to the app', () => {
    service.setActive('chat-1');
    messageService.reconcileLatestPage.mockClear();

    service.syncActiveThread(true);

    expect(messageService.reconcileLatestPage).toHaveBeenCalledWith('chat-1', expect.any(Number));
  });

  it('does not reconcile the active thread while a job is in flight', () => {
    const activeJob$ = new Subject<any>();
    jobService.pollJob.mockReturnValue(activeJob$ as any);
    service.setActive('chat-1');
    service.startAssistantJobPolling('job-1', 'chat-1');
    messageService.reconcileLatestPage.mockClear();

    service.syncActiveThread(true);

    expect(messageService.reconcileLatestPage).not.toHaveBeenCalled();
    activeJob$.complete();
  });

  it('patches model changes onto the active chat', () => {
    service.setActive('chat-1');
    service.setModel({ id: 'model-1', name: 'm', display_name: 'Model', description: '', tool_support: true });

    expect(chatService.patchChat).toHaveBeenCalledWith('chat-1', { model_id: 'model-1' });
    expect(service.thread()?.model_id).toBe('model-1');
    // The overlay only lives while the PATCH is in flight; afterwards the thread is the truth.
    expect(service.model()).toBeNull();
  });

  it('shows the pick while the PATCH is in flight, then follows the thread', () => {
    const patch$ = new Subject<any>();
    chatService.patchChat.mockReturnValue(patch$ as any);
    service.setActive('chat-1');
    service.setModel({ id: 'model-1', name: 'm', display_name: 'Model', description: '', tool_support: true });
    expect(service.model()?.id).toBe('model-1');

    patch$.next({ ...chat, model_id: 'model-1', model_name: 'm' });
    expect(service.model()).toBeNull();

    // A later server-side change (e.g. a mode switch moved the thread to its recommended model)
    // must reach the picker instead of being masked by the user's earlier pick.
    chatService.getChat.mockReturnValue(of({ ...chat, model_id: 'model-9', model_name: 'm9' }) as any);
    service.syncActiveThread(true);
    expect(service.model()?.id ?? service.thread()?.model_id).toBe('model-9');
  });

  it('does not patch the previous thread while the next one is still loading', () => {
    service.setActive('chat-1');
    chatService.getChat.mockReturnValue(new Subject<any>() as any);
    service.setActive('chat-2');
    chatService.patchChat.mockClear();

    service.setModel({ id: 'model-1', name: 'm', display_name: 'Model', description: '', tool_support: true });

    expect(chatService.patchChat).not.toHaveBeenCalled();
  });

  it('resets the optimistic model selection when switching threads', () => {
    const patch$ = new Subject<any>();
    chatService.patchChat.mockReturnValue(patch$ as any);
    service.setActive('chat-1');
    service.setModel({ id: 'model-1', name: 'm', display_name: 'Model', description: '', tool_support: true });
    expect(service.model()?.id).toBe('model-1');

    // Switching to another thread must not carry model-1 over as the displayed pick.
    service.setActive('chat-2');
    expect(service.model()).toBeNull();
  });

  it('rolls back model selection when patch fails', () => {
    service.setActive('chat-1');
    service.setModel({ id: 'model-1', name: 'm1', display_name: 'Model 1', description: '', tool_support: true });
    chatService.patchChat.mockReturnValue(throwError(() => new Error('model patch failed')));

    service.setModel({ id: 'model-2', name: 'glm-5.2', display_name: 'GLM-5.2', description: '', tool_support: true });

    expect(service.error()).toBe('Failed to update model. Please try again.');
    expect(service.model()).toBeNull();
    expect(service.thread()?.model_id).toBe('model-1');
  });

  it('patches turn settings onto the active thread, sending an empty string to clear', () => {
    const patch$ = new Subject<any>();
    chatService.patchChat.mockReturnValue(patch$ as any);
    service.setActive('chat-1');

    service.setReasoningEffort('high');
    expect(chatService.patchChat).toHaveBeenCalledWith('chat-1', { reasoning_effort: 'high' });
    expect(service.thread()?.reasoning_effort).toBe('high');

    // A second change while the first PATCH is in flight survives the first response, and is sent after it.
    service.setAgentLoop('advanced');
    expect(chatService.patchChat).toHaveBeenCalledTimes(1);
    patch$.next({ ...chat, reasoning_effort: 'high', agent_loop: null });
    expect(chatService.patchChat).toHaveBeenLastCalledWith('chat-1', { agent_loop: 'advanced' });
    expect(service.thread()?.agent_loop).toBe('advanced');

    service.setReasoningEffort(null);
    patch$.next({ ...chat, reasoning_effort: 'high', agent_loop: 'advanced' });
    expect(chatService.patchChat).toHaveBeenLastCalledWith('chat-1', { reasoning_effort: '' });
    expect(service.thread()?.reasoning_effort).toBeNull();
  });

  it('rolls back a turn setting when its PATCH fails', () => {
    service.setActive('chat-1');
    chatService.patchChat.mockReturnValue(throwError(() => new Error('patch failed')));

    service.setAgentLoop('advanced');

    expect(service.thread()?.agent_loop ?? null).toBeNull();
    expect(service.error()).toBeTruthy();
  });

  it('keeps a later turn-setting change when an earlier PATCH fails', () => {
    const first$ = new Subject<any>();
    const second$ = new Subject<any>();
    chatService.patchChat.mockReturnValueOnce(first$ as any).mockReturnValueOnce(second$ as any);
    service.setActive('chat-1');

    service.setReasoningEffort('high');
    service.setReasoningEffort('low');
    first$.error(new Error('first failed'));

    expect(service.thread()?.reasoning_effort).toBe('low');
    expect(service.error()).toBeTruthy();
  });

  describe('changing two settings of a thread at once', () => {
    const model = { id: 'model-1', name: 'm', display_name: 'Model', description: '', tool_support: true };
    let answers: Subject<Chat>[];

    beforeEach(() => {
      answers = [];
      chatService.patchChat.mockImplementation(() => {
        const answer = new Subject<Chat>();
        answers.push(answer);
        return answer;
      });
      service.setActive('chat-1');
    });

    it('sends the second once the first is saved, and shows both throughout', () => {
      service.setModel(model);
      service.setReasoningEffort('high');
      expect(answers.length).toBe(1);

      answers[0].next({ ...chat, model_id: 'model-1', model_name: 'm', reasoning_effort: 'low' });
      expect(service.thread()).toMatchObject({ model_id: 'model-1', reasoning_effort: 'high' });

      answers[1].next({ ...chat, model_id: 'model-1', model_name: 'm', reasoning_effort: 'high' });
      expect(service.thread()).toMatchObject({ model_id: 'model-1', reasoning_effort: 'high' });
      expect(service.model()).toBeNull();
    });

    it('takes back only the change that failed', () => {
      service.setReasoningEffort('high');
      service.setModel(model);
      service.setReasoningEffort('low');

      answers[0].next({ ...chat, reasoning_effort: 'high' });
      answers[1].error(new Error('no such model'));
      expect(service.thread()).toMatchObject({ reasoning_effort: 'low' });
      expect(service.thread()?.model_id).toBeUndefined();

      answers[2].error(new Error('offline'));
      expect(service.thread()?.reasoning_effort).toBe('high');
    });

    it("adopts what the server changed along with a setting, such as a new personality's mode", () => {
      service.setPersonality('riven');
      service.setAgentLoop('advanced');
      answers[0].next({ ...chat, personality_id: 'riven', active_mood_id: null, is_auto_mood: true });
      expect(service.thread()).toMatchObject({ personality_id: 'riven', is_auto_mood: true, agent_loop: 'advanced' });
    });

    it('keeps an unsaved pick when the thread is refetched meanwhile', () => {
      service.setReasoningEffort('high');
      service.syncActiveThread(true);
      expect(service.thread()?.reasoning_effort).toBe('high');
    });

    it.each([
      ['a message', () => service.sendMessage('hi'), () => messageService.sendMessage],
      ['a retry', () => service.retryUserMessage(message('user-msg', 'User')), () => messageService.retryUserMessage],
    ])('sends %s only once the changes made before it are saved', async (_what, send, request) => {
      service.setReasoningEffort('high');
      service.setModel(model);
      const sending = send();
      expect(service.isGenerating()).toBe(true);

      answers[0].next({ ...chat, reasoning_effort: 'high' });
      await Promise.resolve();
      expect(request()).not.toHaveBeenCalled();

      answers[1].error(new Error('no such model'));
      await sending;
      expect(request()).toHaveBeenCalledTimes(1);
      expect(service.error()).toBe('Failed to update model. Please try again.');
    });

    it('still saves a waiting change after the user moved on', () => {
      chatService.getChat.mockImplementation(id => of(id === 'chat-2' ? secondChat : chat));
      service.setModel(model);
      service.setReasoningEffort('high');
      service.setActive('chat-2');
      service.ngOnDestroy();

      answers[0].next({ ...chat, model_id: 'model-1' });

      expect(chatService.patchChat).toHaveBeenLastCalledWith('chat-1', { reasoning_effort: 'high' });
      expect(service.thread()).toEqual(secondChat);
    });
  });

  describe('renaming a thread', () => {
    it('shows the new name in the sidebar once saved, even if another thread is open by then', () => {
      const saving = new Subject<Chat>();
      chatService.patchChat.mockReturnValue(saving);
      chatService.getChat.mockImplementation(id => of(id === 'chat-2' ? secondChat : chat));
      service.setActive('chat-1');
      service.setThreadName(' Garden plans ');
      expect(service.thread()?.name).toBe('Garden plans');
      expect(threadList.applyChatUpdate).not.toHaveBeenCalled();

      service.setActive('chat-2');
      const saved = { ...chat, name: 'Garden plans' };
      saving.next(saved);

      expect(threadList.applyChatUpdate).toHaveBeenCalledWith(saved);
      expect(service.thread()).toEqual(secondChat);
    });

    it('puts the old name back and says so when it could not be saved', () => {
      chatService.patchChat.mockReturnValue(throwError(() => new Error('name is taken')));
      service.setActive('chat-1');
      service.setThreadName('Garden plans');

      expect(service.thread()?.name).toBe(chat.name);
      expect(service.error()).toBe('name is taken');
      expect(threadList.applyChatUpdate).not.toHaveBeenCalled();
    });
  });

  it('ignores an empty turn-settings patch', () => {
    service.setActive('chat-1');
    chatService.patchChat.mockClear();
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => undefined);

    (service as unknown as { setTurnSettings(values: object): void }).setTurnSettings({});

    expect(chatService.patchChat).not.toHaveBeenCalled();
    expect(consoleError).toHaveBeenCalled();
    consoleError.mockRestore();
  });

  it('does not patch an unchanged turn setting', () => {
    service.setActive('chat-1');
    chatService.patchChat.mockClear();
    service.setAgentLoop(null);
    expect(chatService.patchChat).not.toHaveBeenCalled();
  });

  it('patches the context depth, keeps it across a turn-setting response, and clears with an empty string', () => {
    const patch$ = new Subject<any>();
    chatService.patchChat.mockReturnValue(patch$ as any);
    service.setActive('chat-1');

    service.setContextDepth('extended');
    expect(chatService.patchChat).toHaveBeenCalledWith('chat-1', { context_depth: 'extended' });
    expect(service.thread()?.context_depth).toBe('extended');

    service.setAgentLoop('advanced');
    patch$.next({ ...chat, agent_loop: 'advanced', context_depth: null });
    expect(service.thread()?.context_depth).toBe('extended');

    service.setContextDepth(null);
    patch$.next({ ...chat, agent_loop: 'advanced', context_depth: 'extended' });
    expect(chatService.patchChat).toHaveBeenLastCalledWith('chat-1', { context_depth: '' });
    expect(service.thread()?.context_depth).toBeNull();
  });

  it('rolls back the context depth when its PATCH fails', () => {
    service.setActive('chat-1');
    chatService.patchChat.mockReturnValue(throwError(() => new Error('patch failed')));

    service.setContextDepth('extended');

    expect(service.thread()?.context_depth ?? null).toBeNull();
    expect(service.error()).toBeTruthy();
  });

  it('patches active mode onto the active chat', () => {
    service.setActive('chat-1');
    service.setActiveMood('mood-1');

    expect(chatService.patchChat).toHaveBeenCalledWith('chat-1', {
      active_mood_id: 'mood-1',
      is_auto_mood: false,
    });
  });

  it('clears active mode when set to null', () => {
    service.setActive('chat-1');
    service.setActiveMood(null);

    expect(chatService.patchChat).toHaveBeenCalledWith('chat-1', { clear_active_mood: true });
  });

  it('surfaces an error when active mode patch fails', () => {
    service.setActive('chat-1');
    chatService.patchChat.mockReturnValue(throwError(() => new Error('mode patch failed')));

    service.setActiveMood('mood-1');

    expect(service.error()).toBe('mode patch failed');
    expect(service.thread()).toEqual(chat);
  });

  describe('adoptThreadUpdate', () => {
    it('replaces the active thread with the newer server copy', () => {
      service.setActive('chat-1');

      service.adoptThreadUpdate({ ...chat, context_scope: 'sandbox' });

      expect(service.thread()?.context_scope).toBe('sandbox');
    });

    it('can still undo a setting that was waiting to be saved when the update came', () => {
      const saving = new Subject<Chat>();
      chatService.patchChat.mockReturnValue(saving);
      service.setActive('chat-1');
      service.setContextDepth('extended');

      service.adoptThreadUpdate({ ...service.thread()!, disabled_tools: ['web_search'] });
      expect(service.thread()).toMatchObject({ context_depth: 'extended', disabled_tools: ['web_search'] });

      saving.error(new Error('offline'));
      expect(service.thread()?.context_depth ?? null).toBeNull();
      expect(service.thread()?.disabled_tools).toEqual(['web_search']);
    });

    it('ignores an update for a thread that is no longer active', () => {
      service.setActive('chat-1');

      service.adoptThreadUpdate({ ...chat, id: 'chat-other', context_scope: 'sandbox' });

      expect(service.thread()?.context_scope).toBeUndefined();
    });
  });

  it('ignores stale load errors after switching threads', () => {
    const firstChat$ = new Subject<Chat>();
    const firstMessages$ = new Subject<{
      results: ChatMessage[];
      page: number;
      total_count: number;
    }>();
    const secondMessages$ = new Subject<{
      results: ChatMessage[];
      page: number;
      total_count: number;
    }>();
    chatService.getChat.mockImplementation(id => (id === 'chat-1' ? firstChat$ : of(secondChat)));
    messageService.listMessages.mockImplementation(id => (id === 'chat-1' ? firstMessages$ : secondMessages$));
    draftService.getDraft.mockReturnValue(null);

    service.setActive('chat-1');
    service.setActive('chat-2');
    firstChat$.error(new Error('old chat failed'));
    firstMessages$.next({ results: [], page: 1, total_count: 0 });

    expect(service.thread()).toEqual(secondChat);
    expect(service.error()).toBeNull();
    expect(service.loading()).toBe(true);
  });

  it('walks the keyset cursor with the jump batch until the bookmark target loads', async () => {
    const target = message('target', 'User');
    // Initial load: no messages yet, but a total and a continuation cursor mean there is
    // history to walk back through.
    messageService.listMessages.mockReturnValueOnce(of({ results: [], page: 1, total_count: 100, next_cursor: 'cursor-1' }));
    // Older batch: the target now appears in the shared message stream.
    messageService.listMessages.mockImplementationOnce(() => {
      messages$.next([target]);
      return of({ results: [target], page: 1, total_count: 100, next_cursor: 'cursor-2' });
    });

    service.setActive('chat-1');
    const found = await service.loadOlderMessagesUntil('target');

    expect(found).toBe(true);
    // The older fetch used the larger jump batch and the cursor from the initial response —
    // not a page number.
    expect(messageService.listMessages).toHaveBeenLastCalledWith('chat-1', 1, MESSAGE_JUMP_PAGE_SIZE, undefined, 'cursor-1');
  });

  it('stops walking and reports not-found when the cursor runs out before the target', async () => {
    messageService.listMessages.mockReturnValueOnce(of({ results: [], page: 1, total_count: 100, next_cursor: 'cursor-1' }));
    // Older batch returns no continuation cursor: the oldest message is loaded, target absent.
    messageService.listMessages.mockReturnValueOnce(of({ results: [], page: 1, total_count: 100, next_cursor: '' }));

    service.setActive('chat-1');
    const found = await service.loadOlderMessagesUntil('missing');

    expect(found).toBe(false);
  });

  it('has older messages exactly when the page carries a next_cursor, whatever the total', () => {
    // The API was asked to skip the count (total_count 0), yet the cursor says older history exists.
    messageService.listMessages.mockReturnValueOnce(of({ results: [], page: 1, total_count: 0, next_cursor: 'cursor-1' }));
    service.setActive('chat-1');
    expect(service.hasMoreOlderMessages()).toBe(true);

    // No cursor means the oldest message is loaded, even if a total is present.
    messageService.listMessages.mockReturnValueOnce(of({ results: [], page: 1, total_count: 100 }));
    service.setActive('chat-2');
    expect(service.hasMoreOlderMessages()).toBe(false);
  });

  describe('scrolling back past the start of a fork', () => {
    const page = (next_cursor?: string) => of({ results: [], page: 1, total_count: 0, next_cursor });
    const forkOf = (id: string, earlier_messages_cursor?: string) =>
      of({ parent: { id, name: id, deleted: false, earlier_messages_cursor }, branches: [] });

    it('carries on into the thread it came from, and into the one before that', () => {
      chatService.getLineage.mockImplementation(id =>
        id === 'chat-1'
          ? forkOf('parent', 'p-start')
          : id === 'parent'
            ? forkOf('original', 'o-start')
            : of({ parent: null, branches: [] }),
      );
      messageService.listMessages.mockReturnValueOnce(page('own-2')).mockReturnValueOnce(page());
      messageService.listOriginalMessages.mockReturnValueOnce(page('p-2')).mockReturnValueOnce(page()).mockReturnValueOnce(page());

      service.setActive('chat-1');
      while (service.hasMoreOlderMessages()) service.loadOlderMessages();

      expect(messageService.listMessages).toHaveBeenCalledTimes(2);
      expect(messageService.listOriginalMessages.mock.calls.map(([, id, , cursor]) => `${id}:${cursor}`)).toEqual([
        'parent:p-start',
        'parent:p-2',
        'original:o-start',
      ]);
      expect(service.loadingOlderMessages()).toBe(false);
    });

    it('offers it once the lineage arrives, and not after the thread was left', () => {
      const lineage$ = new Subject<ThreadLineage>();
      chatService.getLineage.mockReturnValueOnce(lineage$);
      service.setActive('chat-1');
      expect(service.hasMoreOlderMessages()).toBe(false);
      lineage$.next({ parent: { id: 'parent', deleted: false, earlier_messages_cursor: 'p-start' }, branches: [] });
      expect(service.hasMoreOlderMessages()).toBe(true);

      const late$ = new Subject<ThreadLineage>();
      chatService.getLineage.mockReturnValueOnce(late$);
      service.setActive('chat-2');
      service.setActive('chat-3');
      late$.next({ parent: { id: 'parent', deleted: false, earlier_messages_cursor: 'p-start' }, branches: [] });
      expect(service.hasMoreOlderMessages()).toBe(false);
      expect(service.lineage()?.parent).toBeNull();
    });

    it('does not look for one of the fork’s own messages in the original', async () => {
      chatService.getLineage.mockReturnValue(forkOf('parent', 'p-start'));
      service.setActive('chat-1');
      expect(await service.loadOlderMessagesUntil('gone')).toBe(false);
      expect(messageService.listOriginalMessages).not.toHaveBeenCalled();
    });
  });

  describe('re-running the latest reply', () => {
    const asked = message('asked', 'User');
    const reply = message('reply', 'Assistant');
    beforeEach(() => {
      messageService.removeMessageById.mockImplementation(id => messages$.next(messages$.value.filter(m => m.id !== id)));
      messageService.addMessageToList.mockImplementation(m => messages$.next([...messages$.value, m]));
      service.setActive('chat-1');
      messages$.next([asked, reply]);
    });

    it('takes the old reply out and follows the new run', async () => {
      const run$ = new Subject<Job>();
      jobService.pollJob.mockReturnValue(run$);
      messageService.regenerateReply.mockReturnValue(of({ id: 'asked', job_id: 'job-9', type: 'chat_message' }));
      expect(service.rerunnableReply()?.id).toBe('reply');

      await service.rerunReply(reply);

      expect(messageService.regenerateReply).toHaveBeenCalledWith('chat-1', 'asked');
      expect(messages$.value).toEqual([asked]);
      expect(jobService.pollJob).toHaveBeenCalledWith('job-9', 'chat-1', CHAT_JOB_POLL_INTERVAL_MS);
      expect(streamingService.startStreaming).not.toHaveBeenCalled();
      expect(service.rerunnableReply()).toBeNull();

      messages$.next([asked, message('new-reply', 'Assistant')]);
      expect(streamingService.startStreaming).toHaveBeenCalledWith(expect.objectContaining({ id: 'new-reply' }));
    });

    it('puts the old reply back, without typing it out again, when the request fails', async () => {
      messageService.regenerateReply.mockReturnValue(throwError(() => new HttpErrorResponse({ status: 500 })));
      await service.rerunReply(reply);
      expect(messages$.value).toEqual([asked, reply]);
      expect(service.error()).toBe('Could not re-run the reply');
      expect(service.isGenerating()).toBe(false);
      expect(streamingService.startStreaming).not.toHaveBeenCalled();
    });

    it('shows the thread as it is now when it moved on elsewhere', async () => {
      messageService.regenerateReply.mockReturnValue(throwError(() => new HttpErrorResponse({ status: 409 })));
      messageService.listMessages.mockClear();
      await service.rerunReply(reply);
      expect(messageService.listMessages).toHaveBeenCalledOnce();
      expect(messageService.addMessageToList).not.toHaveBeenCalled();
    });

    it('leaves any other message alone', async () => {
      await service.rerunReply(asked);
      expect(messageService.regenerateReply).not.toHaveBeenCalled();
    });
  });

  it('restores draft and error state when send fails', async () => {
    service.setActive('chat-1');
    service.draft.set('hello');
    messageService.sendMessage.mockReturnValue(throwError(() => new Error('network down')));

    const result = await service.sendMessage('hello');
    expect(isChatSendFailed(result)).toBe(true);
    if (isChatSendFailed(result)) {
      expect(result.error).toEqual(expect.any(Error));
    }
    messages$.next([message('assistant-1', 'Assistant')]);

    expect(service.draft()).toBe('hello');
    expect(service.error()).toBe('network down');
    expect(draftService.saveDraft).toHaveBeenCalledWith('chat-1', 'hello');
    expect(jobService.pollJob).not.toHaveBeenCalled();
    expect(streamingService.startStreaming).not.toHaveBeenCalled();
  });

  describe('sendComment (ADR 0x046)', () => {
    const comment = { file_id: 'f1', thread_id: 't1', comment_id: 'c1', quote: 'plan', earlier: [] };
    const ref = { file_id: 'f1', file_name: 'plan.md', thread_id: 't1', comment_id: 'c1', quote: 'plan' };

    it('sends the comment as a message with its thread, leaving the draft alone', async () => {
      service.setActive('chat-1');
      service.draft.set('half typed');

      expect(await service.sendComment('chat-1', ' @Scribe why? ', comment, ref)).toEqual({ status: 'sent' });
      expect(messageService.sendMessage).toHaveBeenCalledWith('chat-1', { message: '@Scribe why?', origin: 'User', comment }, ref);
      expect(jobService.pollJob).toHaveBeenCalledWith('job-1', 'chat-1', CHAT_JOB_POLL_INTERVAL_MS);
      expect(service.draft()).toBe('half typed');
    });

    it('is a follow-up while a reply is running', async () => {
      const activeJob$ = new Subject<any>();
      jobService.pollJob.mockReturnValue(activeJob$ as any);
      service.setActive('chat-1');
      await service.sendMessage('research this');
      activeJob$.next({
        id: 'job-1',
        user_id: 'user-1',
        status: 'processing',
        job_type: 'chat_message',
        reference: 'user-msg',
        created_at: '',
        updated_at: '',
      });
      messageService.sendMessage.mockClear();
      jobService.pollJob.mockClear();

      expect(await service.sendComment('chat-1', '@Scribe also this', comment, ref)).toEqual({ status: 'sent' });
      expect(messageService.sendMessage).toHaveBeenCalledWith('chat-1', expect.objectContaining({ comment, steer: true }), ref);
      expect(jobService.pollJob).not.toHaveBeenCalled();
      expect(service.isGenerating()).toBe(true);
      activeJob$.complete();
    });

    it('shows why a failed send failed and keeps the draft', async () => {
      service.setActive('chat-1');
      service.draft.set('half typed');
      messageService.sendMessage.mockReturnValue(throwError(() => new Error('network down')));

      expect((await service.sendComment('chat-1', '@Scribe why?', comment, ref)).status).toBe('failed');
      expect(service.error()).toBe('network down');
      expect(service.draft()).toBe('half typed');
      expect(service.isGenerating()).toBe(false);
    });

    it('sends nothing without text', async () => {
      service.setActive('chat-1');
      expect((await service.sendComment('chat-1', '   ', comment, ref)).status).toBe('skipped');
      expect(messageService.sendMessage).not.toHaveBeenCalled();
    });

    it('sends a comment posted in another chat to that chat, leaving this one as it is', async () => {
      service.setActive('chat-1');
      expect(await service.sendComment('chat-0', '@Scribe why?', comment, ref)).toEqual({ status: 'sent' });
      expect(messageService.sendMessage).toHaveBeenCalledWith('chat-0', { message: '@Scribe why?', origin: 'User', comment }, ref);
      expect(jobService.pollJob).not.toHaveBeenCalled();
      expect(service.isGenerating()).toBe(false);
    });
  });

  it('prepends the context prefix to the payload only, never to the saved/restored draft', async () => {
    const prefix =
      '[Referenced thread "A" — read it with find_context mode="conversation" target="11111111-1111-4111-8111-111111111111"]\n';
    service.setActive('chat-1');
    service.draft.set('hello');
    messageService.sendMessage.mockReturnValue(throwError(() => new Error('network down')));

    const result = await service.sendMessage(' hello ', [], [], { contextPrefix: prefix });

    expect(isChatSendFailed(result)).toBe(true);
    expect(messageService.sendMessage).toHaveBeenCalledWith(
      'chat-1',
      expect.objectContaining({
        message: `${prefix}hello`,
      }),
    );
    expect(draftService.saveDraft).toHaveBeenCalledWith('chat-1', 'hello');
    expect(service.draft()).toBe('hello');
  });

  it('puts a failed send back in front of a follow-up typed while it was in flight', async () => {
    service.setActive('chat-1');
    const post$ = new Subject<any>();
    messageService.sendMessage.mockReturnValue(post$ as any);

    const pending = service.sendMessage('first');
    expect(service.composerBusy()).toBe(true);
    expect(service.draft()).toBe('');
    service.draft.set('follow-up');
    post$.error(new Error('network down'));
    const result = await pending;

    expect(isChatSendFailed(result)).toBe(true);
    expect(service.draft()).toBe('first\n\nfollow-up');
    expect(draftService.saveDraft).toHaveBeenCalledWith('chat-1', 'first\n\nfollow-up');
    expect(service.composerBusy()).toBe(false);
  });

  it('surfaces an error and resets polling state when job polling errors', async () => {
    jobService.pollJob.mockReturnValue(throwError(() => new Error('poll failed')));
    service.setActive('chat-1');

    const result = await service.sendMessage('hello');
    expect(isChatSendSucceeded(result)).toBe(true);
    expect(service.error()).toBe('poll failed');
    expect(service.assistantJobPending()).toBe(false);
    expectLateAssistantNotStreamed();
  });

  describe('thread switch while a job is in flight (#144)', () => {
    // Thread A = "Riven" (chat-1, e.g. an imported thread whose turn is stalled
    // behind the rehydration gate); thread B = "Maggie" (chat-2).
    let jobA$: Subject<any>;
    let jobB$: Subject<any>;

    function jobSnapshot(id: string, overrides: Record<string, unknown> = {}) {
      return {
        id,
        user_id: 'user-1',
        status: 'processing',
        job_type: 'chat_message',
        reference: `${id}-user`,
        created_at: '',
        updated_at: '',
        ...overrides,
      };
    }

    beforeEach(() => {
      jobA$ = new Subject<any>();
      jobB$ = new Subject<any>();
      chatService.getChat.mockImplementation(id => of(id === 'chat-2' ? secondChat : chat));
      draftService.getDraft.mockReturnValue(null);
      jobService.pollJob.mockImplementation(jobId => (jobId === 'job-A' ? jobA$ : jobB$) as any);
      messageService.sendMessage.mockImplementation(chatId =>
        of(
          chatId === 'chat-2'
            ? { id: 'user-B', job_id: 'job-B', type: 'chat_message' }
            : { id: 'user-A', job_id: 'job-A', type: 'chat_message' },
        ),
      );
    });

    it("does not render the previous thread's reply into the newly active thread's pending bubble", async () => {
      service.setActive('chat-1');
      expect(isChatSendSucceeded(await service.sendMessage('continue, Riven'))).toBe(true);

      service.setActive('chat-2');
      expect(isChatSendSucceeded(await service.sendMessage('hi Maggie'))).toBe(true);
      expect(service.assistantJobPending()).toBe(true);
      streamingService.appendServerChunks.mockClear();

      // Thread A's slow turn starts streaming only after the user moved to thread B.
      jobA$.next(jobSnapshot('job-A', { draft_deltas: ['Riven reply'] }));

      expect(service.pendingAssistantDraftText()).toBe('');
      expect(streamingService.appendServerChunks).not.toHaveBeenCalled();

      jobB$.next(jobSnapshot('job-B', { draft_deltas: ['Maggie reply'] }));
      expect(service.pendingAssistantDraftText()).toBe('Maggie reply');
      expect(streamingService.appendServerChunks).toHaveBeenCalledTimes(1);
      expect(streamingService.appendServerChunks).toHaveBeenCalledWith(CHAT_PENDING_ASSISTANT_MESSAGE_ID, ['Maggie reply']);
    });

    it("does not let the previous thread's job completion tear down the active thread's turn", async () => {
      service.setActive('chat-1');
      await service.sendMessage('continue, Riven');
      service.setActive('chat-2');
      await service.sendMessage('hi Maggie');
      jobB$.next(jobSnapshot('job-B', { draft_deltas: ['Maggie reply'] }));
      sendGate.refresh.mockClear();

      jobA$.next(jobSnapshot('job-A', { status: 'complete', result_id: 'assistant-A' }));
      jobA$.complete();

      expect(service.assistantJobPending()).toBe(true);
      expect(service.pendingAssistantDraftText()).toBe('Maggie reply');
      expect(service.streamingMessageId()).toBe(CHAT_PENDING_ASSISTANT_MESSAGE_ID);
      expect(service.error()).toBeNull();
    });

    it("stops polling the previous thread's job when the active thread changes", async () => {
      service.setActive('chat-1');
      await service.sendMessage('continue, Riven');
      expect(jobA$.observed).toBe(true);

      service.setActive('chat-2');

      expect(jobA$.observed).toBe(false);
      expect(service.assistantJobPending()).toBe(false);
      expect(service.isGenerating()).toBe(false);
    });

    it('ignores a send that resolves after the user switched threads', async () => {
      const post$ = new Subject<any>();
      messageService.sendMessage.mockReturnValue(post$ as any);
      service.setActive('chat-1');
      const pending = service.sendMessage('continue, Riven');

      service.setActive('chat-2');
      post$.next({ id: 'user-A', job_id: 'job-A', type: 'chat_message' });
      post$.complete();
      expect(isChatSendSucceeded(await pending)).toBe(true);

      expect(jobService.pollJob).not.toHaveBeenCalled();
      expect(service.assistantJobPending()).toBe(false);
      expectLateAssistantNotStreamed();
    });

    it("does not restore a failed send's text into the newly active thread's composer", async () => {
      const post$ = new Subject<any>();
      messageService.sendMessage.mockReturnValue(post$ as any);
      service.setActive('chat-1');
      const pending = service.sendMessage('continue, Riven');

      service.setActive('chat-2');
      post$.error(new Error('network down'));
      expect(isChatSendFailed(await pending)).toBe(true);

      expect(service.draft()).toBe('');
      expect(service.error()).toBeNull();
      // The unsent text is still preserved for the thread it was written in.
      expect(draftService.saveDraft).toHaveBeenCalledWith('chat-1', 'continue, Riven');
    });

    it('does not post to the previous thread while the new thread is still loading', async () => {
      const secondChat$ = new Subject<Chat>();
      chatService.getChat.mockImplementation(id => (id === 'chat-2' ? secondChat$ : of(chat)));
      service.setActive('chat-1');
      service.setActive('chat-2');
      // Sidebar/URL already show chat-2, but its metadata has not arrived yet.
      expect(service.thread()?.id).toBe('chat-1');
      service.draft.set('hi Maggie');

      const result = await service.sendMessage('hi Maggie');

      expect(result.status).toBe('skipped');
      expect(messageService.sendMessage).not.toHaveBeenCalled();
      expect(service.draft()).toBe('hi Maggie');

      secondChat$.next(secondChat);
      expect(isChatSendSucceeded(await service.sendMessage('hi Maggie'))).toBe(true);
      expect(messageService.sendMessage).toHaveBeenCalledWith('chat-2', expect.objectContaining({ message: 'hi Maggie' }));
    });

    it('ignores thread patches that resolve after the user switched threads', async () => {
      const patch$ = new Subject<Chat>();
      chatService.patchChat.mockReturnValue(patch$);
      service.setActive('chat-1');
      service.setPersonality('personality-riven');

      service.setActive('chat-2');
      patch$.next({ ...chat, personality_id: 'personality-riven' });

      expect(service.thread()).toEqual(secondChat);
      expect(isChatSendSucceeded(await service.sendMessage('hi Maggie'))).toBe(true);
      expect(messageService.sendMessage).toHaveBeenCalledWith('chat-2', expect.anything());
      expect(messageService.sendMessage).not.toHaveBeenCalledWith('chat-1', expect.anything());
    });

    it("resumes the previous thread's job polling when navigating back to it", async () => {
      service.setActive('chat-1');
      await service.sendMessage('continue, Riven');
      service.setActive('chat-2');
      expect(jobA$.observed).toBe(false);

      messageService.listMessages.mockImplementation(() => {
        messages$.next([message('user-A', 'User')]);
        return of({ results: [message('user-A', 'User')], page: 1, total_count: 1 });
      });
      jobService.getActiveChatJob.mockReturnValue(of({ job_id: 'job-A', status: 'processing', message_id: 'user-A' } as any));
      jobService.pollJob.mockClear();

      service.setActive('chat-1');

      expect(jobService.pollJob).toHaveBeenCalledWith('job-A', 'chat-1', CHAT_JOB_POLL_INTERVAL_MS);
      expect(service.assistantJobPending()).toBe(true);
      jobA$.next(jobSnapshot('job-A', { draft_deltas: ['Riven reply'] }));
      expect(service.pendingAssistantDraftText()).toBe('Riven reply');
    });
  });
});

function message(id: string, origin: ChatMessage['origin'], overrides: Partial<ChatMessage> = {}): ChatMessage {
  return {
    id,
    chat_id: 'chat-1',
    message: `Message ${id}`,
    origin,
    sent_at: '2024-01-01T00:00:00Z',
    ...overrides,
  };
}
