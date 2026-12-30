import type { MockedObject } from 'vitest';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection, signal } from '@angular/core';
import { HttpErrorResponse, provideHttpClient, withXhr } from '@angular/common/http';
import { HttpTestingController, TestRequest, provideHttpClientTesting } from '@angular/common/http/testing';
import { By } from '@angular/platform-browser';
import { ActivatedRoute, convertToParamMap, Router } from '@angular/router';
import { BehaviorSubject, EMPTY, Subject, of, throwError } from 'rxjs';
import { provideMarkdown } from 'ngx-markdown';

import { AuthService } from '../../core/services/auth.service';
import { ChatPageComponent } from './chat-page.component';
import { ChatComposerComponent } from './components/chat-composer/chat-composer.component';
import { MessageListComponent } from './components/message-list/message-list.component';
import { ChatService } from '../../core/services/chat.service';
import { FileAttachmentService } from '../../core/services/file-attachment.service';
import { ChatStreamingService } from '../../core/services/chat-streaming.service';
import { DraftMessageService } from '../../core/services/draft-message.service';
import { JobService } from '../../core/services/job.service';
import { MessageService } from '../../core/services/message.service';
import { ModelService } from '../../core/services/model.service';
import { PersonalityChange, PersonalityService } from '../../core/services/personality.service';
import { ConfirmationService } from '../../core/services/confirmation.service';
import { makeTestPersonality } from '../../core/models/personality.test-fixtures';
import { Chat } from '../../core/models/chat.model';
import { Ritual } from '../../core/models/ritual.model';
import { FileAttachment } from '../../core/models/file-attachment.model';
import { PaginatedResponse } from '../../core/models/common.model';
import { ChatMessage, ChatMessageResponse, MessageBookmark } from '../../core/models/message.model';
import { RightPanelService } from '../../core/services/right-panel.service';
import { FileWorkspaceService } from '../file-workspace/file-workspace.service';
import { ImageGalleryService } from '../../core/services/image-gallery.service';
import { ContextPanelService, DESKTOP_OPEN_STORAGE_KEY } from './services/context-panel.service';
import { ChatGroupService } from '../../core/services/chat-group.service';
import { ScratchpadService } from './services/scratchpad.service';
import { ThreadSandboxService } from './services/thread-sandbox.service';
import { ChatSendGate, NoopChatSendGate } from './services/chat-send-gate';
import { IntroChatService } from './intro/intro-chat.service';
import { INTRO_STARTERS, StarterPrompt } from './intro/intro-starters';
import { UserPreferencesService } from '../../core/services/user-preferences.service';
import { UserPreferences } from '../../core/models/user.model';
import { replaceForTest } from '../../core/utils/replace-property.test-fixtures';

describe('ChatPageComponent', () => {
  let fixture: ComponentFixture<ChatPageComponent>;
  let params$: BehaviorSubject<ReturnType<typeof convertToParamMap>>;
  let queryParams$: BehaviorSubject<ReturnType<typeof convertToParamMap>>;
  type ChatServiceMock = Pick<
    MockedObject<ChatService>,
    | 'createChat'
    | 'createWelcomeMessage'
    | 'getChat'
    | 'getChatContext'
    | 'getLastChatId'
    | 'patchChat'
    | 'setLastChatId'
    | 'clearLastChatId'
    | 'exportChat'
    | 'markChatRead'
    | 'listAllChats'
  >;
  type ImageGalleryServiceMock = Pick<MockedObject<ImageGalleryService>, 'referenceImage' | 'getImageUrl' | 'getFileInfo'>;
  type FileAttachmentServiceMock = Pick<MockedObject<FileAttachmentService>, 'uploadChatFileAttachment'>;
  type MessageServiceMock = Pick<
    MockedObject<MessageService>,
    'clearMessages' | 'listMessages' | 'listBookmarks' | 'sendMessage' | 'setCurrentChatId' | 'markAssistantMessagesRead' | 'messages$'
  >;
  type RouterMock = Pick<MockedObject<Router>, 'navigate' | 'events'>;

  let chatService: ChatServiceMock;
  let imageGallery: ImageGalleryServiceMock;
  let fileAttachmentService: FileAttachmentServiceMock;
  let messageService: MessageServiceMock;
  let messages$: BehaviorSubject<ChatMessage[]>;
  let router: RouterMock;
  let introChat: {
    openIntroChat: ReturnType<typeof vi.fn>;
    isIntroThread: IntroChatService['isIntroThread'];
    starters: IntroChatService['starters'];
    loadStarters: ReturnType<typeof vi.fn>;
  };
  let personalityService: {
    listAllPersonalities: ReturnType<typeof vi.fn>;
    invalidate: ReturnType<typeof vi.fn>;
    changes$: Subject<PersonalityChange>;
  };

  const chat: Chat = {
    id: 'chat-1',
    user_id: 'user-1',
    name: 'Test Chat',
    created_at: '',
    updated_at: '',
  };

  beforeEach(async () => {
    params$ = new BehaviorSubject(convertToParamMap({ id: 'chat-1' }));
    queryParams$ = new BehaviorSubject(convertToParamMap({}));
    chatService = {
      createChat: vi.fn().mockName('ChatService.createChat'),
      createWelcomeMessage: vi.fn().mockName('ChatService.createWelcomeMessage'),
      getChat: vi.fn().mockName('ChatService.getChat'),
      getChatContext: vi.fn().mockName('ChatService.getChatContext'),
      getLastChatId: vi.fn().mockName('ChatService.getLastChatId'),
      patchChat: vi.fn().mockName('ChatService.patchChat'),
      setLastChatId: vi.fn().mockName('ChatService.setLastChatId'),
      clearLastChatId: vi.fn().mockName('ChatService.clearLastChatId'),
      exportChat: vi.fn().mockName('ChatService.exportChat'),
      markChatRead: vi.fn().mockName('ChatService.markChatRead'),
      listAllChats: vi.fn().mockName('ChatService.listAllChats'),
    } as unknown as ChatServiceMock;
    messages$ = new BehaviorSubject<ChatMessage[]>([]);
    messageService = {
      reconcileLatestPage: vi.fn().mockName('MessageService.reconcileLatestPage').mockReturnValue(EMPTY),
      clearMessages: vi.fn().mockName('MessageService.clearMessages'),
      listMessages: vi.fn().mockName('MessageService.listMessages'),
      listBookmarks: vi.fn().mockName('MessageService.listBookmarks'),
      sendMessage: vi.fn().mockName('MessageService.sendMessage'),
      setCurrentChatId: vi.fn().mockName('MessageService.setCurrentChatId'),
      markAssistantMessagesRead: vi.fn().mockName('MessageService.markAssistantMessagesRead'),
      messages$: messages$.asObservable(),
    } as unknown as MessageServiceMock;
    const streamingService = {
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
    };
    const draftService = {
      clearDraft: vi.fn().mockName('DraftMessageService.clearDraft'),
      getDraft: vi.fn().mockName('DraftMessageService.getDraft'),
      saveDraft: vi.fn().mockName('DraftMessageService.saveDraft'),
    };
    const jobService = {
      pollJob: vi.fn().mockName('JobService.pollJob'),
      isJobBeingPolled: vi.fn().mockName('JobService.isJobBeingPolled'),
      getActiveChatJob: vi.fn().mockName('JobService.getActiveChatJob'),
    };
    const modelService = {
      getModels: vi.fn().mockName('ModelService.getModels'),
      models$: new BehaviorSubject([]).asObservable(),
    };
    personalityService = {
      listAllPersonalities: vi.fn().mockName('PersonalityService.listAllPersonalities'),
      invalidate: vi.fn().mockName('PersonalityService.invalidate'),
      changes$: new Subject<PersonalityChange>(),
    };
    personalityService.listAllPersonalities.mockReturnValue(of([]));
    fileAttachmentService = {
      uploadChatFileAttachment: vi.fn().mockName('FileAttachmentService.uploadChatFileAttachment'),
    } as unknown as FileAttachmentServiceMock;
    imageGallery = {
      referenceImage: vi.fn().mockName('ImageGalleryService.referenceImage'),
      getImageUrl: vi.fn().mockName('ImageGalleryService.getImageUrl'),
      getFileInfo: vi
        .fn()
        .mockName('ImageGalleryService.getFileInfo')
        .mockReturnValue(of({ id: 'f-1', user_id: 'u', name: 'a.txt', file_type: 'text/plain', created_at: '' })),
    } as unknown as ImageGalleryServiceMock;
    introChat = {
      openIntroChat: vi.fn().mockName('IntroChatService.openIntroChat').mockResolvedValue(null),
      isIntroThread: IntroChatService.prototype.isIntroThread,
      starters: signal<readonly StarterPrompt[]>(INTRO_STARTERS),
      loadStarters: vi.fn().mockName('IntroChatService.loadStarters'),
    };
    router = {
      navigate: vi.fn().mockName('Router.navigate'),
      events: EMPTY,
    } as unknown as RouterMock;

    chatService.getChat.mockReturnValue(of(chat));
    chatService.getChatContext.mockReturnValue(
      of({
        chat_id: 'chat-1',
        active_scratchpad: '',
        summary: "Heaven's Gate recruited through escalating commitment.",
      }),
    );
    chatService.createChat.mockReturnValue(of(chat));
    chatService.createWelcomeMessage.mockReturnValue(of({ id: 'msg-1', job_id: 'job-1', type: 'agent_job_run' }));
    chatService.patchChat.mockImplementation(
      (
        _id: string,
        patch: {
          name?: string;
        },
      ) =>
        of({
          ...chat,
          ...(patch.name ? { name: patch.name } : {}),
        }),
    );
    chatService.exportChat.mockReturnValue(of(void 0));
    chatService.markChatRead.mockReturnValue(of({ updated_count: 0 }));
    chatService.listAllChats.mockReturnValue(of({ chats: [], truncated: false }));
    messageService.markAssistantMessagesRead.mockImplementation(() => {});
    messageService.listMessages.mockReturnValue(of({ results: [], page: 1, total_count: 0 }));
    messageService.listBookmarks.mockReturnValue(of([]));
    messageService.sendMessage.mockReturnValue(of({ id: 'msg-1', job_id: '', type: 'message' }));
    draftService.getDraft.mockReturnValue(null);
    fileAttachmentService.uploadChatFileAttachment.mockReturnValue(of(fileAttachment()));
    imageGallery.referenceImage.mockReturnValue(of(fileAttachment({ id: 'gallery-ref-1', name: 'fox.png' })));
    jobService.pollJob.mockReturnValue(of(null as any));
    jobService.isJobBeingPolled.mockReturnValue(false);
    jobService.getActiveChatJob.mockReturnValue(of(null));
    modelService.getModels.mockReturnValue(of([]));
    streamingService.getDisplayMessage.mockImplementation(message => message.message);
    streamingService.getDisplayRevision.mockReturnValue(0);

    await TestBed.configureTestingModule({
      imports: [ChatPageComponent],
      providers: [
        provideZonelessChangeDetection(),
        { provide: AuthService, useValue: { currentUser: signal(null) } },
        provideHttpClient(withXhr()),
        provideHttpClientTesting(),
        provideMarkdown(),
        {
          provide: ActivatedRoute,
          useValue: {
            paramMap: params$.asObservable(),
            queryParamMap: queryParams$.asObservable(),
            snapshot: { paramMap: convertToParamMap({ id: 'chat-1' }) },
          },
        },
        { provide: ImageGalleryService, useValue: imageGallery },
        { provide: Router, useValue: router },
        { provide: ChatService, useValue: chatService },
        { provide: FileAttachmentService, useValue: fileAttachmentService },
        { provide: MessageService, useValue: messageService },
        { provide: ChatStreamingService, useValue: streamingService },
        { provide: DraftMessageService, useValue: draftService },
        { provide: JobService, useValue: jobService },
        { provide: ModelService, useValue: modelService },
        { provide: PersonalityService, useValue: personalityService },
        { provide: ChatSendGate, useClass: NoopChatSendGate },
        { provide: IntroChatService, useValue: introChat },
      ],
    }).compileComponents();

    localStorage.removeItem('contextPanel.tabsByChat.v1');
    localStorage.removeItem(DESKTOP_OPEN_STORAGE_KEY);
    TestBed.inject(ChatSendGate).clearCache();

    fixture = TestBed.createComponent(ChatPageComponent);

    // Root singletons are shared across the Karma run; other specs may leave the
    // panel open or persist tab choice for chat-1 in localStorage.
    TestBed.inject(RightPanelService).setVisible(false);
    TestBed.inject(ContextPanelService).closeMobile();
  });

  it('loads active chat from the route id', () => {
    fixture.detectChanges();

    expect(chatService.getChat).toHaveBeenCalledWith('chat-1');
    expect(fixture.nativeElement.textContent).toContain('Test Chat');
  });

  it('renders compact active chat shell and opens context rail tabs', async () => {
    const context = TestBed.inject(ContextPanelService);
    const rightPanel = TestBed.inject(RightPanelService);
    vi.spyOn(context, 'setActiveTab');

    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('.chat-page__title-bar')).not.toBeNull();
    expect(fixture.nativeElement.querySelector('.chat-page__conversation-column')).not.toBeNull();
    expect(fixture.nativeElement.querySelector('app-chat-composer')).not.toBeNull();
    // Chat page opens the context panel on init; start from scratchpad so the
    // memories click selects a new tab instead of toggling the panel closed.
    expect(context.activeTab()).toBe('scratchpad');
    expect(rightPanel.visible()).toBe(true);

    const memoriesButton = fixture.nativeElement.querySelector(
      '.chat-page__context-rail [aria-label="Open memories"]',
    ) as HTMLButtonElement;
    expect(memoriesButton, 'context rail memories button').toBeTruthy();

    memoriesButton.click();
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();

    expect(context.setActiveTab).toHaveBeenCalledWith('memories');
    expect(rightPanel.visible()).toBe(true);
    expect(memoriesButton.classList).toContain('chat-page__context-rail-button--active');
    expect(memoriesButton.getAttribute('aria-current')).toBe('true');
  });

  describe('remembering the context panel open or closed (#300)', () => {
    async function render(): Promise<void> {
      fixture.detectChanges();
      await fixture.whenStable();
      fixture.detectChanges();
    }

    it('reopens closed after the user closed it, and open after they reopened it', async () => {
      const rightPanel = TestBed.inject(RightPanelService);
      await render();
      expect(rightPanel.visible()).toBe(true);

      // Clicking the active tab's rail button closes the panel.
      (fixture.nativeElement.querySelector('.chat-page__context-rail [aria-label="Open scratchpad"]') as HTMLButtonElement).click();
      expect(rightPanel.visible()).toBe(false);

      // Leaving the page hides the panel without counting as the user closing it...
      fixture.destroy();
      expect(rightPanel.visible()).toBe(false);

      // ...and the next load ("refresh") restores the closed state.
      fixture = TestBed.createComponent(ChatPageComponent);
      await render();
      expect(rightPanel.visible()).toBe(false);

      fixture.componentInstance.openContextPanel('tools');
      fixture.destroy();
      fixture = TestBed.createComponent(ChatPageComponent);
      await render();
      expect(rightPanel.visible()).toBe(true);
    });
  });

  describe('sandboxed thread', () => {
    it('shows no indicator for a thread that is not sandboxed', async () => {
      fixture.detectChanges();
      await fixture.whenStable();
      fixture.detectChanges();

      expect(fixture.nativeElement.querySelector('app-thread-sandboxed-chip button')).toBeNull();
    });

    it('shows a shield-only button when the thread is sandboxed', async () => {
      chatService.getChat.mockReturnValue(of({ ...chat, context_scope: 'sandbox' }));
      fixture.detectChanges();
      await fixture.whenStable();
      fixture.detectChanges();

      const chip = fixture.nativeElement.querySelector('app-thread-sandboxed-chip button') as HTMLButtonElement;
      expect(chip?.getAttribute('aria-label')).toContain('Sandboxed thread');
    });

    it('names the shared sandbox the thread is in, made on another device since the folders were loaded', async () => {
      const folders = () => TestBed.inject(HttpTestingController).expectOne(request => request.url.endsWith('/chat-groups'));
      chatService.getChat.mockReturnValue(of({ ...chat, context_scope: 'sandbox', group_id: 'g1' }));
      const loading = TestBed.inject(ChatGroupService).load();
      folders().flush({ results: [] });
      await loading;
      fixture.detectChanges();
      await fixture.whenStable();
      folders().flush({ results: [{ id: 'g1', name: 'Garden', context_scope: 'sandbox' }] });
      await fixture.whenStable();
      fixture.detectChanges();

      expect(fixture.nativeElement.querySelector('app-thread-sandboxed-chip button')?.getAttribute('aria-label')).toContain('“Garden”');
    });

    it('leaves the folders to the load that is under way, and tries once more when it fails', async () => {
      vi.spyOn(console, 'error').mockReturnValue(undefined);
      const requests = () => TestBed.inject(HttpTestingController).match(request => request.url.endsWith('/chat-groups'));
      const fail = async (request: TestRequest) => {
        request.flush(null, { status: 502, statusText: 'Bad Gateway' });
        await fixture.whenStable();
      };
      chatService.getChat.mockReturnValue(of({ ...chat, group_id: 'g1' }));
      void TestBed.inject(ChatGroupService).load();
      fixture.detectChanges();
      await fixture.whenStable();
      const first = requests();
      expect(first.length).toBe(1);

      await fail(first[0]);
      const second = requests();
      expect(second.length).toBe(1);
      await fail(second[0]);
      expect(requests()).toEqual([]);
    });

    it('asks for confirmation to remove the thread from the sandbox when the chip is clicked', async () => {
      chatService.getChat.mockReturnValue(of({ ...chat, context_scope: 'sandbox' }));
      const leave = vi.spyOn(TestBed.inject(ThreadSandboxService), 'leave').mockResolvedValue({ status: 'cancelled' });
      fixture.detectChanges();
      await fixture.whenStable();
      fixture.detectChanges();

      (fixture.nativeElement.querySelector('app-thread-sandboxed-chip button') as HTMLButtonElement).click();

      expect(leave).toHaveBeenCalledTimes(1);
    });

    it('shows the error when removing the thread from the sandbox fails', async () => {
      chatService.getChat.mockReturnValue(of({ ...chat, context_scope: 'sandbox' }));
      vi.spyOn(TestBed.inject(ThreadSandboxService), 'leave').mockResolvedValue({ status: 'failed', message: 'Server said no' });
      const alert = vi.spyOn(TestBed.inject(ConfirmationService), 'alert').mockResolvedValue(undefined);
      fixture.detectChanges();
      await fixture.whenStable();

      await fixture.componentInstance.removeFromSandbox();

      expect(alert).toHaveBeenCalledWith(expect.objectContaining({ message: 'Server said no', type: 'danger' }));
    });

    it('closes the context panel when a file opens, and lets the rail bring it back over the file', async () => {
      const context = TestBed.inject(ContextPanelService);
      const workspace = TestBed.inject(FileWorkspaceService);
      fixture.detectChanges();
      await fixture.whenStable();
      context.setDesktopVisible(true);

      workspace.show('chat', 'f-1', { chatId: chat.id });
      fixture.detectChanges();
      await fixture.whenStable();
      expect(TestBed.inject(RightPanelService).visible()).toBe(false);

      context.setDesktopVisible(true);
      fixture.detectChanges();
      await fixture.whenStable();
      expect(TestBed.inject(RightPanelService).visible()).toBe(true);
      workspace.hide();
    });

    it('adopts a sandbox change saved from the context panel so the chip appears without a reload', async () => {
      const context = TestBed.inject(ContextPanelService);
      fixture.detectChanges();
      await fixture.whenStable();
      fixture.detectChanges();
      expect(fixture.nativeElement.querySelector('app-thread-sandboxed-chip button')).toBeNull();

      context.publishThreadUpdate({ ...chat, context_scope: 'sandbox' });
      fixture.detectChanges();
      await fixture.whenStable();
      fixture.detectChanges();

      expect(fixture.nativeElement.querySelector('app-thread-sandboxed-chip button')).not.toBeNull();
      expect(context.activeChat()?.context_scope).toBe('sandbox');
    });
  });

  it('exports the active thread from the compact title bar', () => {
    fixture.detectChanges();

    const exportButton = fixture.nativeElement.querySelector('.chat-page__export') as HTMLButtonElement;
    exportButton.click();

    expect(chatService.exportChat).toHaveBeenCalledWith('chat-1');
  });

  it('copies only the final answer of a reply with folded commentary, and all of any other', async () => {
    fixture.detectChanges();
    const writeText = vi.fn().mockResolvedValue(undefined);
    replaceForTest(navigator, 'clipboard', { value: { writeText, write: () => Promise.resolve() } });
    const narration = 'Let me look that up.\n\n';
    const reply = {
      id: 'm-1',
      chat_id: 'chat-1',
      origin: 'Assistant' as const,
      sent_at: '',
      message: `${narration}Your tomatoes go in next week.`,
      final_round_offset: new TextEncoder().encode(narration).length,
      preamble_commentary: true,
    };

    await fixture.componentInstance.copyMessage(reply);
    await fixture.componentInstance.copyMessage({ ...reply, final_round_offset: undefined });
    await fixture.componentInstance.copyMessage({ ...reply, preamble_commentary: undefined });

    expect(writeText.mock.calls).toEqual([['Your tomatoes go in next week.'], [reply.message], [reply.message]]);

    // The browser's own copy event, from copying selected text, is left alone.
    await fixture.componentInstance.copyMessage(new Event('copy'));
    expect(writeText).toHaveBeenCalledTimes(3);
  });

  it('renames the active thread when title edit blurs with a dirty non-empty value', async () => {
    fixture.detectChanges();

    const trigger = fixture.nativeElement.querySelector('.chat-page__thread-name-trigger') as HTMLButtonElement;
    trigger.click();
    fixture.detectChanges();

    const input = fixture.nativeElement.querySelector('.chat-page__thread-name-input') as HTMLInputElement;
    input.value = "Heaven's Gate Research";
    input.dispatchEvent(new Event('input'));
    input.dispatchEvent(new Event('blur'));
    fixture.detectChanges();
    await fixture.whenStable();

    expect(chatService.patchChat).toHaveBeenCalledWith('chat-1', { name: "Heaven's Gate Research" });
  });

  it('does not rename on the Enter that accepts an input-method candidate', () => {
    fixture.detectChanges();
    (fixture.nativeElement.querySelector('.chat-page__thread-name-trigger') as HTMLButtonElement).click();
    fixture.detectChanges();
    const input = fixture.nativeElement.querySelector('.chat-page__thread-name-input') as HTMLInputElement;
    input.value = 'New name';

    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', isComposing: true }));
    expect(chatService.patchChat).not.toHaveBeenCalled();
    expect(fixture.componentInstance.editingThreadName()).toBe(true);

    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
    expect(chatService.patchChat).toHaveBeenCalledWith('chat-1', { name: 'New name' });
  });

  it('does not rename when title edit blurs with empty value', () => {
    fixture.detectChanges();
    chatService.patchChat.mockClear();

    const trigger = fixture.nativeElement.querySelector('.chat-page__thread-name-trigger') as HTMLButtonElement;
    trigger.click();
    fixture.detectChanges();

    const input = fixture.nativeElement.querySelector('.chat-page__thread-name-input') as HTMLInputElement;
    input.value = '   ';
    input.dispatchEvent(new Event('input'));
    input.dispatchEvent(new Event('blur'));
    fixture.detectChanges();

    expect(chatService.patchChat).not.toHaveBeenCalled();
  });

  it('renders a summary banner and opens a summary modal on click', () => {
    fixture.detectChanges();

    const banner = fixture.nativeElement.querySelector('.chat-page__summary-bar') as HTMLButtonElement;
    expect(banner).not.toBeNull();
    expect(banner.textContent).toContain('Summary');

    banner.click();
    fixture.detectChanges();

    const modal = fixture.nativeElement.querySelector('.chat-page__summary-modal') as HTMLElement | null;
    expect(modal).not.toBeNull();
    expect(modal?.textContent).toContain("Heaven's Gate recruited through escalating commitment.");
  });

  it("links the summary to this thread's compaction log, from the banner and the modal", () => {
    fixture.detectChanges();
    router.navigate.mockClear();
    const chatId = fixture.componentInstance.session.thread()?.id;
    expect(chatId).toBeTruthy();

    const link = fixture.nativeElement.querySelector('[data-testid="summary-compaction-log"]') as HTMLButtonElement;
    link.click();
    expect(router.navigate).toHaveBeenCalledWith(['/memories'], { queryParams: { tab: 'compaction-log', chat: chatId } });

    router.navigate.mockClear();
    (fixture.nativeElement.querySelector('.chat-page__summary-bar') as HTMLButtonElement).click();
    fixture.detectChanges();
    (fixture.nativeElement.querySelector('.chat-page__summary-modal-log') as HTMLButtonElement).click();
    fixture.detectChanges();
    expect(router.navigate).toHaveBeenCalledWith(['/memories'], { queryParams: { tab: 'compaction-log', chat: chatId } });
    expect(fixture.nativeElement.querySelector('.chat-page__summary-modal')).toBeNull();
  });

  describe('personality picker (#318)', () => {
    it('reports a failed new-thread pick instead of silently doing nothing, and refreshes personalities', async () => {
      fixture.detectChanges();
      const alert = vi.spyOn(TestBed.inject(ConfirmationService), 'alert').mockResolvedValue(undefined);
      chatService.createChat.mockReturnValue(throwError(() => new Error('Personality not found')));
      router.navigate.mockClear();

      fixture.componentInstance.openPersonaPicker('new-thread');
      await fixture.componentInstance.onPersonaPicked(makeTestPersonality({ id: 'gone', name: 'Imported Card' }));

      expect(personalityService.invalidate).toHaveBeenCalled();
      expect(alert).toHaveBeenCalledWith(
        expect.objectContaining({
          type: 'danger',
          title: 'Could not start a chat with Imported Card',
          message: expect.stringContaining('Personality not found'),
        }),
      );
      expect(router.navigate).not.toHaveBeenCalled();
    });

    it('reloads its personality list when a personality changes elsewhere', () => {
      fixture.detectChanges();
      const before = personalityService.listAllPersonalities.mock.calls.length;

      personalityService.changes$.next({ kind: 'created', personality: makeTestPersonality({ id: 'new' }) });

      expect(personalityService.listAllPersonalities.mock.calls.length).toBe(before + 1);
    });
  });

  it('closes the active thread and returns to the thread manager', async () => {
    fixture.detectChanges();

    const closeButton = fixture.nativeElement.querySelector('.chat-page__close') as HTMLButtonElement;
    closeButton.click();
    await fixture.whenStable();

    expect(chatService.clearLastChatId).toHaveBeenCalled();
    expect(router.navigate).toHaveBeenCalledWith(['/chat']);
  });

  it('references a gallery image into pending attachments from galleryImageId query param', async () => {
    queryParams$.next(convertToParamMap({ galleryImageId: 'gallery-img-1' }));
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();

    expect(imageGallery.referenceImage).toHaveBeenCalledWith('gallery-img-1');
    expect(fixture.componentInstance.pendingAttachments()).toEqual([
      expect.objectContaining({
        attachment: expect.objectContaining({ id: 'gallery-ref-1' }),
        isUploading: false,
      }),
    ]);
    expect(router.navigate).toHaveBeenCalledWith(
      [],
      expect.objectContaining({
        queryParams: { galleryImageId: null, welcome: null },
        queryParamsHandling: 'merge',
        replaceUrl: true,
      }),
    );
  });

  it('triggers welcome job when welcome=true and chat has no messages', async () => {
    queryParams$.next(convertToParamMap({ welcome: 'true' }));
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();

    expect(chatService.createWelcomeMessage).toHaveBeenCalledWith('chat-1');
    expect(router.navigate).toHaveBeenCalledWith(
      [],
      expect.objectContaining({
        queryParams: { welcome: null },
        queryParamsHandling: 'merge',
        replaceUrl: true,
      }),
    );
  });

  it('skips polling when welcome endpoint returns no-op', async () => {
    chatService.createWelcomeMessage.mockReturnValue(of(null));
    queryParams$.next(convertToParamMap({ welcome: 'true' }));
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();

    expect(chatService.createWelcomeMessage).toHaveBeenCalledWith('chat-1');
    expect((TestBed.inject(JobService) as MockedObject<JobService>).pollJob).not.toHaveBeenCalled();
  });

  it('uploads selected composer files and sends them with the message', async () => {
    fixture.detectChanges();
    const file = new File(['hello'], 'notes.txt', { type: 'text/plain' });

    fixture.componentInstance.onFilesSelected([file]);
    await fixture.whenStable();
    fixture.detectChanges();

    expect(fileAttachmentService.uploadChatFileAttachment).toHaveBeenCalledWith('chat-1', file);
    expect(fixture.componentInstance.pendingAttachments()[0].attachment?.id).toBe('attachment-1');

    await fixture.componentInstance.send('Use this file');

    expect(messageService.sendMessage).toHaveBeenCalledWith(
      'chat-1',
      expect.objectContaining({
        message: 'Use this file',
        attachments: [expect.objectContaining({ id: 'attachment-1' })],
      }),
    );
    expect(fixture.componentInstance.pendingAttachments()).toEqual([]);
  });

  it('says an upload failed without naming the request URL', () => {
    fixture.detectChanges();
    const offline = new HttpErrorResponse({ status: 0, url: 'http://api.example/chat', error: new ProgressEvent('error') });
    fileAttachmentService.uploadChatFileAttachment.mockReturnValue(throwError(() => offline));

    fixture.componentInstance.onFilesSelected([new File(['a'], 'notes.txt', { type: 'text/plain' })]);

    expect(fixture.componentInstance.pendingAttachments()[0].uploadError).toBe('Upload failed');
  });

  it('keeps the text and the file when an upload failed, instead of sending without the file', async () => {
    fixture.detectChanges();
    fileAttachmentService.uploadChatFileAttachment.mockReturnValue(
      throwError(() => new HttpErrorResponse({ status: 502, url: 'https://api.example/files', error: '<html>' })),
    );
    fixture.componentInstance.onFilesSelected([new File(['hello'], 'notes.txt', { type: 'text/plain' })]);
    expect(fixture.componentInstance.pendingAttachments()[0].uploadError).toBe('Upload failed');

    await fixture.componentInstance.send('Use this file');

    expect(messageService.sendMessage).not.toHaveBeenCalled();
    expect(fixture.componentInstance.session.draft()).toBe('Use this file');
    expect(fixture.componentInstance.pendingAttachments().length).toBe(1);
  });

  it('keeps attached files and skills with the thread they were added in', async () => {
    chatService.getChat.mockImplementation((id: string) => of({ ...chat, id }));
    fixture.detectChanges();
    const page = fixture.componentInstance;
    const slow = new Subject<FileAttachment>();
    fileAttachmentService.uploadChatFileAttachment.mockReturnValueOnce(slow);
    page.onFilesSelected([new File(['a'], 'a.txt', { type: 'text/plain' })]);
    page.onPendingRitualsChange([{ id: 'skill-1', name: 'Recap' } as Ritual]);

    params$.next(convertToParamMap({ id: 'chat-2' }));
    fixture.detectChanges();
    expect(page.pendingAttachments()).toEqual([]);
    expect(page.pendingRituals()).toEqual([]);
    // Uploads for the first thread that finish while the second is open: from the composer and the Files tab.
    slow.next(fileAttachment({ id: 'from-composer' }));
    TestBed.inject(ContextPanelService).requestComposerAttachment(fileAttachment({ id: 'from-files-tab' }), 'chat-1');
    fixture.detectChanges();
    expect(page.pendingAttachments()).toEqual([]);

    params$.next(convertToParamMap({ id: 'chat-1' }));
    fixture.detectChanges();
    expect(page.pendingAttachments().map(item => item.attachment?.id)).toEqual(['from-composer', 'from-files-tab']);
    expect(page.pendingRituals().map(ritual => ritual.id)).toEqual(['skill-1']);
  });

  it('keeps files attached while a send was in flight for the next message', async () => {
    fixture.detectChanges();
    const first = new File(['a'], 'first.txt', { type: 'text/plain' });
    const second = new File(['b'], 'second.txt', { type: 'text/plain' });
    fileAttachmentService.uploadChatFileAttachment.mockImplementation((_chatId: string, file: File) =>
      of(fileAttachment({ id: `att-${file.name}`, name: file.name })),
    );
    fixture.componentInstance.onFilesSelected([first]);
    const post$ = new Subject<any>();
    messageService.sendMessage.mockReturnValue(post$ as any);

    const sending = fixture.componentInstance.send('Use this file');
    fixture.componentInstance.onFilesSelected([second]);
    post$.next({ id: 'msg-1', job_id: '', type: 'message' });
    post$.complete();
    await sending;

    expect(messageService.sendMessage).toHaveBeenCalledWith(
      'chat-1',
      expect.objectContaining({
        attachments: [expect.objectContaining({ id: 'att-first.txt' })],
      }),
    );
    expect(fixture.componentInstance.pendingAttachments().map(a => a.attachment?.id)).toEqual(['att-second.txt']);
  });

  describe('moving between threads', () => {
    const skill = { id: 'skill-1', name: 'Plan', hotkeys: '' } as Ritual;
    const attachedNames = () => fixture.componentInstance.pendingAttachments().map(item => item.file?.name ?? item.attachment?.name);
    const open = (id: string) => params$.next(convertToParamMap({ id }));

    beforeEach(() => {
      chatService.getChat.mockImplementation((id: string) => of({ ...chat, id }));
      fixture.detectChanges();
    });

    it('leaves files and skills with the thread they were added to, even one still uploading', async () => {
      const uploading = new Subject<FileAttachment>();
      fileAttachmentService.uploadChatFileAttachment.mockReturnValue(uploading);
      const page = fixture.componentInstance;
      page.onFilesSelected([new File(['a'], 'a.txt', { type: 'text/plain' })]);
      page.onPendingRitualsChange([skill]);

      open('chat-2');
      uploading.next(fileAttachment());
      await page.send('hello');

      const sent = messageService.sendMessage.mock.calls[0];
      expect(sent[0]).toBe('chat-2');
      expect(sent[1].attachments).toBeUndefined();
      expect(sent[1].rituals).toBeUndefined();

      open('chat-1');
      expect(attachedNames()).toEqual(['a.txt']);
      expect(page.pendingAttachments()[0].isUploading).toBe(false);
      expect(page.pendingRituals()).toEqual([skill]);
    });

    it("clears what a send took from its own thread, not what the next thread's message holds", async () => {
      const post$ = new Subject<ChatMessageResponse>();
      messageService.sendMessage.mockReturnValue(post$);
      const page = fixture.componentInstance;
      const contextPanel = TestBed.inject(ContextPanelService);
      page.onPendingRitualsChange([skill]);
      const sending = page.send('hello');

      open('chat-2');
      fixture.detectChanges();
      page.onPendingRitualsChange([skill]);
      contextPanel.toggleComposerThreadReference({ ...chat, id: 'chat-3' });
      post$.next({ id: 'msg-1', job_id: '', type: 'message' });
      post$.complete();
      await sending;

      expect(page.pendingRituals()).toEqual([skill]);
      expect(contextPanel.composerThreadReferences().map(thread => thread.id)).toEqual(['chat-3']);
      open('chat-1');
      expect(page.pendingRituals()).toEqual([]);
    });

    it('attaches a file picked while the next thread is still loading to that thread', async () => {
      chatService.getChat.mockReturnValue(new Subject<Chat>());
      open('chat-2');
      const file = new File(['a'], 'a.txt', { type: 'text/plain' });
      fixture.componentInstance.onFilesSelected([file]);

      expect(fileAttachmentService.uploadChatFileAttachment).toHaveBeenCalledWith('chat-2', file);
      expect(attachedNames()).toEqual(['a.txt']);
    });

    it('attaches a gallery file to the thread it was picked in, whichever is open when the server answers', () => {
      const composer: ChatComposerComponent = fixture.debugElement.query(By.directive(ChatComposerComponent)).componentInstance;
      const pick = (id: string) => {
        const answer = new Subject<FileAttachment>();
        imageGallery.referenceImage.mockReturnValueOnce(answer);
        composer.selectGalleryImage(fileAttachment({ id }));
        return () => {
          answer.next(fileAttachment({ id, name: id }));
          answer.complete();
        };
      };

      const answerFirst = pick('for-chat-1');
      open('chat-2');
      fixture.detectChanges();
      answerFirst();
      expect(attachedNames()).toEqual([]);

      // chat-3 is in the address but has not loaded yet: the file is for chat-3, not for chat-2.
      chatService.getChat.mockReturnValue(new Subject<Chat>());
      open('chat-3');
      fixture.detectChanges();
      pick('for-chat-3')();
      expect(attachedNames()).toEqual(['for-chat-3']);

      open('chat-2');
      expect(attachedNames()).toEqual([]);
      open('chat-1');
      expect(attachedNames()).toEqual(['for-chat-1']);
    });

    it('drops the export status, which is about the last thread', () => {
      fixture.componentInstance.exportActiveChat();
      expect(fixture.componentInstance.exportFeedback()).toBe('Export started.');
      open('chat-2');
      expect(fixture.componentInstance.exportFeedback()).toBeNull();
    });
  });

  it('clears the export status after a while', () => {
    vi.useFakeTimers();
    try {
      fixture.detectChanges();
      fixture.componentInstance.exportActiveChat();
      vi.advanceTimersByTime(6000);
      expect(fixture.componentInstance.exportFeedback()).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it('attaches a file that was handed over before the page opened', () => {
    TestBed.inject(ContextPanelService).requestComposerAttachment(fileAttachment({ id: 'handed-over' }), 'chat-1');
    fixture.detectChanges();
    expect(fixture.componentInstance.pendingAttachments().map(item => item.attachment?.id)).toEqual(['handed-over']);
  });

  it('adds the scratchpad copy after the text already typed', () => {
    fixture.detectChanges();
    fixture.componentInstance.session.draft.set('half a message');

    TestBed.inject(ContextPanelService).requestComposerInsert('scratchpad notes');
    fixture.detectChanges();
    expect(fixture.componentInstance.session.draft()).toBe('half a message\n\nscratchpad notes');
  });

  describe('a compaction log link to a checkpoint', () => {
    const loadOlderUntil = () => vi.spyOn(fixture.componentInstance.session, 'loadOlderMessagesUntil');

    afterEach(() => vi.restoreAllMocks());

    it('waits for the thread, then loads older messages until the checkpoint is there, once', async () => {
      const firstPage = new Subject<PaginatedResponse<ChatMessage>>();
      messageService.listMessages.mockReturnValue(firstPage);
      const scrollTo = vi.spyOn(MessageListComponent.prototype, 'scrollToMessage').mockResolvedValue(true);
      const load = loadOlderUntil().mockResolvedValue(true);
      queryParams$.next(convertToParamMap({ checkpoint: 'reply-7' }));
      fixture.detectChanges();
      await fixture.whenStable();
      expect(load).not.toHaveBeenCalled();

      firstPage.next({ results: [], page: 1, total_count: 0, next_cursor: 'older' });
      fixture.detectChanges();
      await fixture.whenStable();
      fixture.componentInstance.session.syncActiveThread(true);
      fixture.detectChanges();

      expect(load).toHaveBeenCalledExactlyOnceWith('reply-7');
      expect(scrollTo).toHaveBeenCalledExactlyOnceWith('reply-7');
      await vi.waitFor(() => expect(fixture.componentInstance.bookmarkJumpStatus()).toBeNull());
    });

    it('ends quietly when the user goes to another thread during the search', async () => {
      let finish: (found: boolean) => void = () => undefined;
      loadOlderUntil().mockReturnValue(new Promise(resolve => (finish = resolve)));
      queryParams$.next(convertToParamMap({ checkpoint: 'reply-7' }));
      fixture.detectChanges();
      await fixture.whenStable();
      expect(fixture.componentInstance.bookmarkJumpStatus()).toContain('Jumping');

      params$.next(convertToParamMap({ id: 'chat-2' }));
      finish(false);
      await vi.waitFor(() => expect(fixture.componentInstance.bookmarkJumpPending()).toBe(false));
      expect(fixture.componentInstance.bookmarkJumpStatus()).toBeNull();
    });

    it('leaves the next thread following its newest message, and a jump there undisturbed', async () => {
      const finish: ((found: boolean) => void)[] = [];
      loadOlderUntil().mockImplementation(() => new Promise(resolve => finish.push(resolve)));
      const endJump = vi.spyOn(MessageListComponent.prototype, 'endJump');
      const page = fixture.componentInstance;
      fixture.detectChanges();
      await fixture.whenStable();
      const first = page.jumpToBookmark({ id: 'old-1' } as MessageBookmark);

      params$.next(convertToParamMap({ id: 'chat-2' }));
      expect(endJump).toHaveBeenCalledTimes(1);
      expect(page.bookmarkJumpStatus()).toBeNull();

      const second = page.jumpToBookmark({ id: 'old-2' } as MessageBookmark);
      finish[0](true);
      await first;
      expect(endJump).toHaveBeenCalledTimes(1);
      expect(page.bookmarkJumpPending()).toBe(true);

      finish[1](false);
      await second;
      expect(endJump).toHaveBeenCalledTimes(2);
    });

    it('says so when the checkpoint is not in the thread', async () => {
      loadOlderUntil().mockResolvedValue(false);
      queryParams$.next(convertToParamMap({ checkpoint: 'gone' }));
      fixture.detectChanges();
      await fixture.whenStable();
      fixture.detectChanges();
      expect(fixture.nativeElement.querySelector('.chat-page__jump-toast')?.textContent).toContain('Could not find that message');
    });
  });

  it('syncs the thread once for the events that fire together on a return to the app', () => {
    vi.useFakeTimers();
    try {
      fixture.detectChanges();
      const sync = vi.spyOn(fixture.componentInstance.session, 'syncActiveThread');
      document.dispatchEvent(new Event('visibilitychange'));
      window.dispatchEvent(new Event('focus'));
      expect(sync).toHaveBeenCalledTimes(1);

      vi.advanceTimersByTime(1000);
      window.dispatchEvent(new Event('online'));
      expect(sync).toHaveBeenCalledTimes(2);
    } finally {
      vi.useRealTimers();
    }
  });

  it('does not reload the scratchpad after each of its own saves once a checkpoint has run', async () => {
    fixture.detectChanges();
    const scratchpad = TestBed.inject(ScratchpadService);
    await scratchpad.load({ chatId: 'chat-1', personalityId: null, sandboxed: false, groupId: null }, true);
    messages$.next([{ id: 'reply-1', origin: 'Assistant', message: 'hi', checkpoint_completed_at: '2026-01-01T00:00:00Z' } as ChatMessage]);
    fixture.detectChanges();
    await fixture.whenStable();
    chatService.getChatContext.mockClear();

    scratchpad.status.set('saving');
    fixture.detectChanges();
    scratchpad.status.set('saved');
    fixture.detectChanges();

    expect(chatService.getChatContext).not.toHaveBeenCalled();
  });

  describe('keeping the scratchpad on screen current', () => {
    let refresh: ReturnType<typeof vi.spyOn>;

    beforeEach(() => {
      Object.assign(personalityService, { listExpressions: () => of([]), getPersonality: () => of(makeTestPersonality({ id: 'riven' })) });
      refresh = vi.spyOn(TestBed.inject(ScratchpadService), 'refresh').mockResolvedValue();
    });

    async function open(partial: Partial<Chat>): Promise<void> {
      chatService.getChat.mockReturnValue(of({ ...chat, ...partial }));
      fixture.detectChanges();
      await fixture.whenStable();
    }
    const settleTurn = () => {
      fixture.componentInstance.session.settledTurns.update(n => n + 1);
      fixture.detectChanges();
    };

    it('reads it again after a turn and when the person returns to the app', async () => {
      await open({ personality_id: 'riven' });
      expect(refresh).not.toHaveBeenCalled();

      settleTurn();
      expect(refresh).toHaveBeenCalledTimes(1);
      window.dispatchEvent(new Event('focus'));
      expect(refresh).toHaveBeenCalledTimes(2);
    });

    it('does not while another tab is shown', async () => {
      await open({ personality_id: 'riven' });
      TestBed.inject(ContextPanelService).setActiveTab('tools');
      settleTurn();
      expect(refresh).not.toHaveBeenCalled();
    });

    it('does not for a thread without a personality', async () => {
      await open({});
      settleTurn();
      expect(refresh).not.toHaveBeenCalled();
    });
  });

  describe('what the page loads for a thread', () => {
    const skill = { id: 'skill-1', name: 'Plan', hotkeys: 'Ctrl+J' } as Ritual;
    const listExpressions = vi.fn();
    const skillRequests = () => TestBed.inject(HttpTestingController).match(request => request.params.get('has_hotkeys') === 'true');

    beforeEach(() => {
      listExpressions.mockReset().mockReturnValue(of([]));
      Object.assign(personalityService, { listExpressions, getPersonality: () => of(makeTestPersonality({ id: 'riven' })) });
      chatService.getChat.mockReturnValue(of({ ...chat, personality_id: 'riven' }));
      chatService.patchChat.mockImplementation((_id, patch) => of({ ...chat, personality_id: 'riven', ...patch } as Chat));
      fixture.detectChanges();
    });

    it('is not loaded again when only a setting changes', () => {
      expect(skillRequests().length).toBe(1);
      fixture.componentInstance.session.setReasoningEffort('high');
      fixture.detectChanges();

      expect(skillRequests()).toEqual([]);
      expect(listExpressions).toHaveBeenCalledTimes(1);
    });

    it('is refreshed after a turn, with the skill hotkeys working meanwhile', () => {
      skillRequests()[0].flush({ results: [skill], page: 1, total_count: 1 });
      fixture.componentInstance.session.settledTurns.set(1);
      fixture.detectChanges();
      expect(skillRequests().length).toBe(1);
      expect(listExpressions).toHaveBeenCalledTimes(2);

      document.dispatchEvent(new KeyboardEvent('keydown', { key: 'j', ctrlKey: true }));
      expect(fixture.componentInstance.pendingRituals()).toEqual([skill]);
    });
  });

  it('says why a thread could not be opened, above the thread list', () => {
    chatService.getChat.mockReturnValue(throwError(() => new Error('Chat not found')));
    fixture.detectChanges();

    const page: HTMLElement = fixture.nativeElement;
    expect(page.querySelector('app-thread-list-panel')).not.toBeNull();
    expect(page.querySelector('[role="alert"]')?.textContent).toContain('Chat not found');
  });

  it('leaves the composer textarea editable while a reply is in flight, with sending and other controls locked', async () => {
    (TestBed.inject(JobService) as MockedObject<JobService>).pollJob.mockReturnValue(new Subject<any>() as any);
    messageService.sendMessage.mockReturnValue(of({ id: 'msg-1', job_id: 'job-1', type: 'message' }));
    fixture.detectChanges();
    await fixture.whenStable();

    await fixture.componentInstance.send('first');
    fixture.detectChanges();

    const root: HTMLElement = fixture.nativeElement;
    expect(fixture.componentInstance.session.composerBusy()).toBe(true);
    expect((root.querySelector('#chat-composer-input') as HTMLTextAreaElement).disabled).toBe(false);
    expect((root.querySelector('button[aria-label="Open chat options"]') as HTMLButtonElement).disabled).toBe(true);
    expect(root.querySelector('button[aria-label="Send message"]')).toBeNull();
    expect(root.querySelector('button[aria-label="Stop response"]')).not.toBeNull();
  });

  describe('attached threads on send', () => {
    const refId = '11111111-1111-4111-8111-111111111111';
    const referenced = { id: refId, user_id: 'user-1', name: 'Old research', created_at: '', updated_at: '' };

    it('sends the reference block ahead of the text and clears the chips on success', async () => {
      fixture.detectChanges();
      await fixture.whenStable();
      const contextPanel = TestBed.inject(ContextPanelService);
      contextPanel.toggleComposerThreadReference(referenced);

      await fixture.componentInstance.send('Summarise it');

      expect(messageService.sendMessage).toHaveBeenCalledWith(
        'chat-1',
        expect.objectContaining({
          message: `[Referenced thread "Old research" — read it with find_context mode="conversation" target="${refId}"]\nSummarise it`,
        }),
      );
      expect(contextPanel.composerThreadReferences()).toEqual([]);
    });

    it('keeps the chips and a prefix-free draft when the send fails', async () => {
      fixture.detectChanges();
      await fixture.whenStable();
      const contextPanel = TestBed.inject(ContextPanelService);
      contextPanel.toggleComposerThreadReference(referenced);
      messageService.sendMessage.mockReturnValue(throwError(() => new Error('network down')));

      await fixture.componentInstance.send('Summarise it');

      expect(contextPanel.composerThreadReferences()).toEqual([referenced]);
      expect(TestBed.inject(DraftMessageService).saveDraft).toHaveBeenCalledWith('chat-1', 'Summarise it');
    });
  });

  it('redirects bare /chat to the last active chat', () => {
    chatService.getLastChatId.mockReturnValue('last-chat');
    params$.next(convertToParamMap({}));

    fixture.detectChanges();

    expect(router.navigate).toHaveBeenCalledWith(['/chat', 'last-chat'], { replaceUrl: true });
  });

  it('starts from the thread list when the last active chat is gone', async () => {
    chatService.getLastChatId.mockReturnValue('deleted');
    chatService.getChat.mockReturnValue(throwError(() => new Error('Not found', { cause: { status: 404 } })));
    // A page of its own: going from /chat to the thread makes a new one.
    params$.next(convertToParamMap({ id: 'deleted' }));
    fixture.detectChanges();
    await fixture.whenStable();

    expect(chatService.clearLastChatId).toHaveBeenCalled();
    expect(router.navigate).toHaveBeenCalledWith(['/chat'], { replaceUrl: true });
  });

  it('says so when a chat opened by its own link is gone', async () => {
    chatService.getChat.mockReturnValue(throwError(() => new Error('Chat not found', { cause: { status: 404 } })));
    fixture.detectChanges();
    await fixture.whenStable();

    expect(router.navigate).not.toHaveBeenCalledWith(['/chat'], expect.anything());
    expect(fixture.nativeElement.textContent).toContain('Chat not found');
  });

  describe('intro chat for a new account', () => {
    beforeEach(() => {
      const extra = personalityService as unknown as Record<'listExpressions' | 'getPersonality', ReturnType<typeof vi.fn>>;
      extra.listExpressions = vi.fn().mockReturnValue(of([]));
      extra.getPersonality = vi.fn().mockReturnValue(of(makeTestPersonality({ id: 'guide-1', name: 'Guide' })));
    });

    const setPreferences = (prefs: Partial<UserPreferences>) => {
      const service = TestBed.inject(UserPreferencesService) as unknown as {
        preferencesSubject: BehaviorSubject<UserPreferences | null>;
      };
      service.preferencesSubject.next({ user_id: 'user-1', default_model_id: 'model-1', ...prefs } as UserPreferences);
    };

    it('opens the intro chat on bare /chat when the account has nothing to return to', async () => {
      chatService.getLastChatId.mockReturnValue(null);
      introChat.openIntroChat.mockResolvedValue({ ...chat, id: 'intro-1' });
      params$.next(convertToParamMap({}));

      fixture.detectChanges();
      await fixture.whenStable();

      expect(introChat.openIntroChat).toHaveBeenCalled();
      expect(router.navigate).toHaveBeenCalledWith(['/chat', 'intro-1'], { replaceUrl: true });
    });

    it('does not look for an intro chat when returning to the last thread', () => {
      chatService.getLastChatId.mockReturnValue('last-chat');
      params$.next(convertToParamMap({}));

      fixture.detectChanges();

      expect(introChat.openIntroChat).not.toHaveBeenCalled();
    });

    it('shows the welcome line and starters in an empty thread with the starter, and sends the chosen one', async () => {
      chatService.getChat.mockReturnValue(of({ ...chat, personality_id: 'guide-1', personality_name: 'Guide' }));
      setPreferences({ starter_personality_id: 'guide-1' });
      fixture.detectChanges();
      await fixture.whenStable();
      fixture.detectChanges();

      const intro = fixture.nativeElement.querySelector('app-intro-starters') as HTMLElement;
      expect(intro).not.toBeNull();
      expect(intro.textContent).toContain('Guide is here to help you find your feet');
      const chip = Array.from(intro.querySelectorAll('button')).find(b => b.textContent?.includes('Show me around')) as HTMLButtonElement;
      chip.click();
      await fixture.whenStable();

      expect(messageService.sendMessage).toHaveBeenCalledWith(
        'chat-1',
        expect.objectContaining({
          message: expect.stringContaining('Show me around'),
        }),
      );
    });

    it("shows the chosen starter's own chips when the catalogue gave some", async () => {
      introChat.starters = signal<readonly StarterPrompt[]>([{ label: "What's for dinner?", prompt: 'Dinner ideas please' }]);
      chatService.getChat.mockReturnValue(of({ ...chat, personality_id: 'guide-1', personality_name: 'Saffron' }));
      setPreferences({ starter_personality_id: 'guide-1' });
      fixture = TestBed.createComponent(ChatPageComponent);
      fixture.detectChanges();
      await fixture.whenStable();
      fixture.detectChanges();

      const intro = fixture.nativeElement.querySelector('app-intro-starters') as HTMLElement;
      expect(intro.textContent).toContain("What's for dinner?");
      expect(intro.textContent).not.toContain('Show me around');
      expect(introChat.loadStarters).toHaveBeenCalled();
    });

    it('shows no starters in a thread with another personality', async () => {
      chatService.getChat.mockReturnValue(of({ ...chat, personality_id: 'someone-else' }));
      setPreferences({ starter_personality_id: 'guide-1' });
      fixture.detectChanges();
      await fixture.whenStable();
      fixture.detectChanges();

      expect(fixture.nativeElement.querySelector('app-intro-starters')).toBeNull();
    });

    it('puts the starter in the composer instead of sending while setup is unfinished', async () => {
      chatService.getChat.mockReturnValue(of({ ...chat, personality_id: 'guide-1' }));
      setPreferences({ starter_personality_id: 'guide-1', default_model_id: '00000000-0000-0000-0000-000000000000' });
      fixture.detectChanges();
      await fixture.whenStable();
      const component = fixture.componentInstance;
      vi.spyOn(component, 'introSetupPending').mockReturnValue(true);

      await component.onIntroStarter({ label: 'Surprise me', prompt: 'Surprise me!' });

      expect(messageService.sendMessage).not.toHaveBeenCalled();
      expect(component.session.draft()).toBe('Surprise me!');
    });
  });

  it('renders thread manager in main content when no active thread', async () => {
    chatService.getLastChatId.mockReturnValue(null);
    params$.next(convertToParamMap({}));

    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();

    expect(fixture.nativeElement.textContent).toContain('Thread Manager');
    expect(fixture.nativeElement.textContent).toContain('No threads found');
  });
});

function fileAttachment(overrides: Partial<FileAttachment> = {}): FileAttachment {
  return {
    id: 'attachment-1',
    user_id: 'user-1',
    name: 'notes.txt',
    file_type: 'text/plain',
    created_at: '',
    ...overrides,
  };
}
