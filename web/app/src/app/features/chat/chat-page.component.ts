import { CommonModule, DOCUMENT } from '@angular/common';
import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  OnDestroy,
  OnInit,
  computed,
  effect,
  inject,
  signal,
  untracked,
  viewChild,
} from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRoute, NavigationEnd, Router } from '@angular/router';
import { filter } from 'rxjs/operators';
import { Subscription, firstValueFrom } from 'rxjs';
import { take } from 'rxjs/operators';

import { ChatService } from '../../core/services/chat.service';
import { FileAttachmentService } from '../../core/services/file-attachment.service';
import { ImageGalleryService } from '../../core/services/image-gallery.service';
import { ModelService } from '../../core/services/model.service';
import { PersonalityService } from '../../core/services/personality.service';
import { CommentAgentService, NewReplies, agentPersonId } from '../office/comments/comment-agent.service';
import { CommentPerson } from '../office/comments/comment-threads';
import { RitualService } from '../../core/services/ritual.service';
import { Chat, isSandboxed } from '../../core/models/chat.model';
import { ChatMessage, CommentMessage, CommentRef, MessageBookmark } from '../../core/models/message.model';
import {
  createPendingFileAttachment,
  FileAttachment,
  PendingFileAttachment,
  pendingAttachmentKey,
} from '../../core/models/file-attachment.model';
import { Personality, PersonalityExpression } from '../../core/models/personality.model';
import { UserPreferencesService } from '../../core/services/user-preferences.service';
import { ToolCall } from '../../core/models/toolcall.model';
import { ChatComposerComponent, GalleryPick } from './components/chat-composer/chat-composer.component';
import { MessageListComponent } from './components/message-list/message-list.component';
import { AgentPromptCardComponent } from './components/agent-prompt-card/agent-prompt-card.component';
import { ThreadLineageComponent } from './components/thread-lineage/thread-lineage.component';
import { ThreadBookmarksComponent } from './components/thread-bookmarks/thread-bookmarks.component';
import { MessageService } from '../../core/services/message.service';
import { McpAppService } from '../../core/services/mcp-app.service';
import { PersonaPickerDialogComponent } from '../personality/picker/persona-picker-dialog.component';
import { personalityCoverUrl } from '../personality/helpers/cover-image.helpers';
import { startChatFailureAlert } from '../personality/helpers/start-chat-failure.helpers';
import { ConfirmationService } from '../../core/services/confirmation.service';
import { AuthImagePipe } from '../../core/pipes/auth-image.pipe';
import { ToolCallDetailModalComponent } from './components/tool-call-detail-modal/tool-call-detail-modal.component';
import { SketchOverlayComponent } from '../file-workspace/markup/sketch-overlay.component';
import {
  appendLiveToolCallGroup,
  appendPendingAssistantGroup,
  groupMessages,
  lastUserTurnWithGenerationError,
  needsJobRunPlaceholder,
  needsPendingAssistantPlaceholder,
  pendingAssistantPlaceholderMessage,
  GroupedItem,
  withForkDividers,
  withForkLinks,
} from './helpers/message-grouping.helpers';
import { ChatSessionService } from './chat-session.service';
import { isChatSendFailed, isChatSendSucceeded } from './chat-send-result';
import { ChatSendGate } from './services/chat-send-gate';
import { SpeechPlayerService } from '../../core/services/speech-player.service';
import { SpeechAutoplayService } from '../../core/services/speech-autoplay.service';
import { Mood } from '../../core/models/mood.model';
import { InheritedTurnSettings, effectiveReasoningEffort, resolveEffectiveTurnSettings } from '../../core/models/turn-settings.model';
import { BackgroundNoticesComponent } from './components/background-notices/background-notices.component';
import { ExpressionRunsService } from '../../core/services/expression-runs.service';
import { ExpressionRunsTracker } from './expression-runs-tracker';
import { PerChatList } from './helpers/per-chat-list';
import { contextTurns } from './helpers/context-history.helpers';
import { expressionJobIdsShown, withExpressionRuns } from './helpers/expression-runs.helpers';
import { GENERATE_EXPRESSIONS_TOOL } from './components/expression-candidates-card/expression-candidates-card.helpers';
import { ChatSendOutletComponent } from '../../extensions/chat-send-outlet.component';
import { ChatCommandPanelHostComponent } from './command-panels/chat-command-panel-host.component';
import { DiscordComposerToggleComponent } from '../discord/discord-composer-toggle.component';
import { BuzzComposerToggleComponent } from '../buzz/buzz-composer-toggle.component';
import { SlackComposerToggleComponent } from '../slack/slack-composer-toggle.component';
import { ThreadListService } from '../../core/services/thread-list.service';
import { ThreadListPanelComponent } from './components/thread-list-panel/thread-list-panel.component';
import { ContextPanelService, ContextPanelTab } from './services/context-panel.service';
import { ThreadSandboxService } from './services/thread-sandbox.service';
import { FileWorkspaceService } from '../file-workspace/file-workspace.service';
import { ScratchpadService } from './services/scratchpad.service';
import { ContextPanelToggleComponent } from './components/context-panel/context-panel-toggle.component';
import { ThreadSandboxedChipComponent } from './components/thread-sandboxed-chip/thread-sandboxed-chip.component';
import { HelpHintComponent } from '../../shared/ui/help-hint/help-hint.component';
import { TooltipDirective } from '../../shared/ui/tooltip/tooltip.directive';
import {
  BrainIconComponent,
  ChevDownIconComponent,
  EditIconComponent,
  FileIconComponent,
  LayersIconComponent,
  NoteIconComponent,
  ShieldIconComponent,
  WrenchIconComponent,
  XIconComponent,
} from '../../shared/ui/icons/icons';
import { thumbnailCircleToCirclePreviewTransform } from '../../shared/ui/avatar/avatar-thumbnail.helpers';
import { personalityAccent, personalityAccentSurface } from '../personality/helpers/personality-vm.helpers';
import { JOB_RUN_COMPOSER_NOTICE, JOB_RUN_PENDING_LABEL, chatTurnWaitingLabel } from './assistant-turn';
import { CHAT_PENDING_ASSISTANT_MESSAGE_ID } from './chat.constants';
import { HOTKEY_RITUALS_LIMIT, HOTKEY_SEQUENCE_TIMEOUT } from '../../core/constants/app.constants';
import { parseHotkey, normalizeKey } from '../../core/utils/hotkey.utils';
import { apiErrorMessage } from '../../core/utils/api-error.helpers';
import { writeTextToClipboard } from '../../core/utils/clipboard.helpers';
import { isInputMethodKey } from './helpers/keyboard.helpers';
import { messageCopyText } from './helpers/narration.helpers';
import { Ritual } from '../../core/models/ritual.model';
import { ProviderKeysService } from '../../core/services/provider-keys.service';
import { hasDefaultModel } from '../../core/utils/default-model';
import { IntroChatService } from './intro/intro-chat.service';
import { IntroStartersComponent } from './intro/intro-starters.component';
import { TourInviteComponent } from '../learning/tour-invite.component';
import { StarterPrompt, introWelcomeLine } from './intro/intro-starters';

const PORTRAIT_SOURCE_WIDTH = 200;
const PORTRAIT_SOURCE_HEIGHT = 267;
const HEADER_AVATAR_SIZE = 44;
const DEFAULT_ASSISTANT_ACCENT = 'hsl(220 70% 50%)';
const EXPORT_FEEDBACK_MS = 6000;

@Component({
  selector: 'app-chat-page',
  standalone: true,
  imports: [
    AgentPromptCardComponent,
    CommonModule,
    BackgroundNoticesComponent,
    ChatSendOutletComponent,
    ChatCommandPanelHostComponent,
    DiscordComposerToggleComponent,
    BuzzComposerToggleComponent,
    SlackComposerToggleComponent,
    ChatComposerComponent,
    MessageListComponent,
    ThreadBookmarksComponent,
    ThreadLineageComponent,
    PersonaPickerDialogComponent,
    ToolCallDetailModalComponent,
    SketchOverlayComponent,
    AuthImagePipe,
    ThreadListPanelComponent,
    ContextPanelToggleComponent,
    ThreadSandboxedChipComponent,
    IntroStartersComponent,
    TourInviteComponent,
    HelpHintComponent,
    TooltipDirective,
    BrainIconComponent,
    ChevDownIconComponent,
    EditIconComponent,
    FileIconComponent,
    LayersIconComponent,
    FileIconComponent,
    NoteIconComponent,
    ShieldIconComponent,
    WrenchIconComponent,
    XIconComponent,
  ],
  providers: [ChatSessionService],
  templateUrl: './chat-page.component.html',
  styleUrl: './chat-page.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ChatPageComponent implements OnInit, OnDestroy {
  readonly session = inject(ChatSessionService);
  readonly isSandboxed = isSandboxed;
  readonly sendGate = inject(ChatSendGate);
  private readonly speechPlayer = inject(SpeechPlayerService);
  private readonly speechAutoplay = inject(SpeechAutoplayService);
  /** The chat on screen, for replies read aloud as they arrive (ADR 0x052 §9). */
  private readonly trackOpenChat = effect(() => this.speechAutoplay.setOpenChat(this.session.threadId()));
  private readonly chatService = inject(ChatService);
  private readonly fileAttachmentService = inject(FileAttachmentService);
  private readonly imageGallery = inject(ImageGalleryService);
  private readonly modelService = inject(ModelService);
  private readonly personalityService = inject(PersonalityService);
  private readonly confirmation = inject(ConfirmationService);
  private readonly ritualService = inject(RitualService);
  private readonly messageService = inject(MessageService);
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  private readonly document = inject(DOCUMENT);
  private readonly subscriptions = new Subscription();
  readonly threadList = inject(ThreadListService);
  readonly contextPanel = inject(ContextPanelService);
  private readonly threadSandbox = inject(ThreadSandboxService);
  private readonly scratchpad = inject(ScratchpadService);
  private readonly mcpApps = inject(McpAppService);

  readonly models = toSignal(this.modelService.models$, { initialValue: [] });
  /** What the composer says while a scheduled job's run holds the thread (ADR 0x039), else null. */
  readonly composerBusyNotice = computed(() => (this.session.jobRunActive() ? JOB_RUN_COMPOSER_NOTICE : null));
  /** The chat's agent expression runs, for cards whose tool call a stopped turn never saved. */
  private readonly expressionRuns = new ExpressionRunsTracker(inject(ExpressionRunsService));
  /** The live turn's generate_expressions calls and their status: a change reloads the runs. */
  private readonly liveExpressionCalls = computed(() =>
    this.session
      .liveToolCalls()
      .filter(call => call.name === GENERATE_EXPRESSIONS_TOOL)
      .map(call => `${call.id}:${call.status}`)
      .join(','),
  );
  private readonly loadExpressionRuns = effect(() => {
    const chatId = this.session.threadId();
    this.session.settledTurns();
    this.liveExpressionCalls();
    untracked(() => void this.expressionRuns.load(chatId));
  });

  readonly groups = computed(() => {
    const messages = this.session.messages();
    const thread = this.session.thread();
    const lineage = this.session.lineage();
    let marked: readonly GroupedItem[] = groupMessages(messages);
    if (thread && lineage?.parent) marked = withForkDividers(marked, messages, { chatId: thread.id, createdAt: thread.created_at });
    if (lineage?.branches?.length) marked = withForkLinks(marked, lineage.branches);
    let grouped = withExpressionRuns(
      marked,
      this.expressionRuns.runs(),
      expressionJobIdsShown(messages, this.session.liveToolCalls()),
      messages[0]?.sent_at ?? null,
      this.session.hasMoreOlderMessages(),
    );
    const threadId = this.session.thread()?.id;
    const jobRun = this.session.jobRun();
    const jobPending = this.session.assistantJobPending();
    if (
      threadId &&
      (jobRun
        ? needsJobRunPlaceholder(messages, jobPending, jobRun.afterMessageId)
        : needsPendingAssistantPlaceholder(messages, jobPending))
    ) {
      const name = this.selectedPersonalityName()?.trim() || this.session.thread()?.personality_name?.trim() || 'Assistant';
      const waiting = this.session.waitingOn();
      const pending = pendingAssistantPlaceholderMessage({
        chatId: threadId,
        draftText: this.session.pendingAssistantDraftText(),
        draftReasoning: this.session.pendingAssistantDraftReasoning(),
        pendingStatus: waiting ? chatTurnWaitingLabel(waiting) : undefined,
        pendingLabel: jobRun?.job ? JOB_RUN_PENDING_LABEL : undefined,
        jobRun: jobRun?.job ?? null,
        generationPersonality: name,
        thinkingImageUrl: this.selectedPersonality()?.expressions_enabled === false ? null : this.thinkingExpressionThumbUrl(),
      });
      grouped = appendLiveToolCallGroup(grouped, pending, this.session.liveToolCalls(), this.session.advancedProgress());
      grouped = appendPendingAssistantGroup(grouped, pending);
    }
    return grouped;
  });

  /** User turn with a generation error and no assistant reply yet (composer retry affordance). */
  readonly retryableUserTurn = computed(() => lastUserTurnWithGenerationError(this.session.messages()));
  readonly loadedToolCalls = computed(() => this.session.messages().flatMap(message => message.tool_calls ?? []));
  /** Complete bookmark list for the active thread (for the navigator), loaded from the API. */
  readonly bookmarks = signal<MessageBookmark[]>([]);
  /** A sandbox holds one thread, so a sandboxed thread cannot be forked (ADR 0x063). */
  readonly canFork = computed(() => !!this.session.thread() && !isSandboxed(this.session.thread()));
  /** Not offered while sending is blocked: the reply would go, and nothing could replace it. */
  readonly rerunMessageId = computed(() => (this.sendGate.blocked() ? null : (this.session.rerunnableReply()?.id ?? null)));
  private forking = false;
  private readonly messageList = viewChild(MessageListComponent);
  /** Most recent assistant message that captured a Context X-ray, or null. */
  readonly latestContextMessage = computed(() => {
    const messages = this.session.messages();
    for (let i = messages.length - 1; i >= 0; i--) {
      const message = messages[i];
      const segments = message?.context_breakdown?.segments;
      if (Array.isArray(segments) && segments.length > 0) {
        return message;
      }
    }
    return null;
  });
  readonly selectedToolCall = signal<ToolCall | null>(null);
  /** The message a link from the compaction log points at (`?checkpoint=`), wherever it is in the thread. */
  private readonly checkpointMessageId = signal<string | null>(null);
  private handledCheckpointId: string | null = null;
  private readonly jumpToLinkedCheckpoint = effect(() => {
    const messageId = this.checkpointMessageId();
    const threadId = this.session.threadId();
    // Older pages can only be walked once the first page is in, and this page may still show the last thread.
    const ready = !this.session.loading() && !!threadId && threadId === this.routeThreadId() && !!this.messageList();
    if (messageId && (!ready || messageId === this.handledCheckpointId)) return;
    this.handledCheckpointId = messageId;
    if (messageId) untracked(() => void this.jumpToMessage(messageId));
  });
  readonly personalityExpressions = signal<readonly PersonalityExpression[]>([]);
  readonly copyFeedback = signal<string | null>(null);
  readonly personaPickerOpen = signal(false);
  readonly personaPickerMode = signal<'attach' | 'new-thread'>('attach');
  readonly personalities = signal<readonly Personality[]>([]);
  readonly selectedPersonality = computed<Personality | null>(() => {
    const personalityId = this.session.thread()?.personality_id;
    if (!personalityId) return null;
    return this.personalities().find(p => p.id === personalityId) ?? null;
  });
  readonly selectedPersonalityName = computed<string | null>(() => {
    return this.selectedPersonality()?.name ?? this.session.thread()?.personality_name ?? null;
  });

  /** Comments on a file open in this chat can mention its agent, which sends them to it (ADR 0x046). */
  private readonly commentAgentRegistration = (() => {
    const unregister = inject(CommentAgentService).register({
      chatId: computed(() => this.session.thread()?.id ?? null),
      agent: computed<CommentPerson | null>(() => {
        const thread = this.session.thread();
        if (!thread) return null;
        return { id: agentPersonId(thread.personality_id ?? null), name: this.selectedPersonalityName()?.trim() || 'Assistant' };
      }),
      sendComment: (chatId, text, comment, ref) => this.sendComment(chatId, text, comment, ref),
    });
    inject(DestroyRef).onDestroy(unregister);
    return unregister;
  })();

  /** The chat's replies so far, so only a new one that commented on files refreshes their comments. */
  private readonly newReplies = new NewReplies();
  private readonly agentCommentsWatch = effect(() => {
    const messages = this.session.messages();
    // Switching threads loads another chat: its replies so far are the new baseline.
    if (this.session.loading()) {
      this.newReplies.reset();
      return;
    }
    untracked(() => this.commentAgent.agentCommented(this.newReplies.filesCommentedOn(messages)));
  });
  private readonly commentAgent = inject(CommentAgentService);
  readonly selectedPersonalityAccentColor = computed<string | null>(() => {
    const personality = this.selectedPersonality();
    if (personality) {
      return personalityAccent(personality);
    }
    const thread = this.session.thread();
    const fallbackName = thread?.personality_name?.trim();
    if (fallbackName) {
      return personalityAccent({ id: thread?.personality_id ?? '', name: fallbackName, accent_color: null });
    }
    return null;
  });
  readonly selectedPersonalityAccentSurface = computed<string>(() =>
    personalityAccentSurface(this.selectedPersonalityAccentColor() ?? DEFAULT_ASSISTANT_ACCENT),
  );
  readonly selectedPersonalityAvatarTransform = computed(() =>
    thumbnailCircleToCirclePreviewTransform(
      this.selectedPersonality()?.thumbnail_circle,
      PORTRAIT_SOURCE_WIDTH,
      PORTRAIT_SOURCE_HEIGHT,
      HEADER_AVATAR_SIZE,
    ),
  );
  readonly selectedPersonalityAvatarUrl = computed(() =>
    personalityCoverUrl(this.selectedPersonality(), [], this.imageGallery.getImageUrl.bind(this.imageGallery)),
  );
  readonly selectedPersonalityPortraitUrl = computed(() => {
    const personality = this.selectedPersonality();
    if (!personality) return this.selectedPersonalityAvatarUrl();
    if (personality.cover_image_id) {
      return this.imageGallery.getImageUrl(personality.cover_image_id, 'full');
    }
    return personality.cover_image_url ?? this.selectedPersonalityAvatarUrl();
  });
  readonly threadParticipantLabel = computed(
    () => this.selectedPersonalityName() ?? this.session.thread()?.personality_name ?? 'Pick personality',
  );
  readonly personalityTriggerAriaLabel = computed(() => {
    const personality = this.selectedPersonalityName() ?? this.session.thread()?.personality_name ?? null;
    return personality ? `Change personality (currently ${personality})` : 'Pick personality';
  });
  readonly personalityByNormalizedName = computed(() => {
    const map = new Map<string, Personality>();
    for (const personality of this.personalities()) {
      const key = personality.name.trim().toLowerCase();
      if (key && !map.has(key)) {
        map.set(key, personality);
      }
    }
    return map;
  });
  readonly exportFeedback = signal<string | null>(null);
  /** Transient status while locating/loading a jump's target message (shown as a floating toast). */
  readonly bookmarkJumpStatus = signal<string | null>(null);
  /** True while a jump is still loading/scrolling (drives the toast spinner). */
  readonly bookmarkJumpPending = signal(false);
  private clearBookmarkJumpStatusTimer: ReturnType<typeof setTimeout> | null = null;
  /** Number of the latest jump. An earlier one still loading must not end it or change its status. */
  private latestJump = 0;
  readonly editingThreadName = signal(false);
  readonly threadNameDraft = signal('');
  readonly threadSummary = signal('');
  readonly summaryModalOpen = signal(false);
  private readonly attachmentsByThread = new PerChatList<PendingFileAttachment>();
  private readonly ritualsByThread = new PerChatList<Ritual>();
  /** Files waiting to go out with the next message in the thread the composer shows. */
  readonly pendingAttachments = computed(() => this.attachmentsByThread.for(this.routeThreadId()));
  /** Rituals (skills) waiting for the same message. */
  readonly pendingRituals = computed(() => this.ritualsByThread.for(this.routeThreadId()));
  private readonly pendingGalleryImageId = signal<string | null>(null);
  private readonly pendingWelcomeChatId = signal<string | null>(null);
  private galleryAttachInFlight = false;
  private welcomeRequestInFlight = false;
  /** Prevents the gallery-attach effect from starting duplicate reference calls. */
  private galleryAttachScheduled = false;
  readonly hotkeyRituals = signal<Ritual[]>([]);
  private clearCopyFeedbackTimer: ReturnType<typeof setTimeout> | null = null;
  private clearExportFeedbackTimer: ReturnType<typeof setTimeout> | null = null;
  /** Coalesces the focus/visibility/online refresh triggers, which often fire together. */
  private lastThreadRefreshAt = 0;
  private static readonly THREAD_REFRESH_THROTTLE_MS = 1000;
  /**
   * Reload the active thread when the user returns to the app (tab visible, window
   * focused, or network back online), so messages produced in another tab or by a
   * background job appear without a manual refresh. Event-driven — no polling.
   */
  private readonly onReturnToApp = (): void => {
    if (this.document.visibilityState === 'hidden') return;
    const now = Date.now();
    if (now - this.lastThreadRefreshAt < ChatPageComponent.THREAD_REFRESH_THROTTLE_MS) return;
    this.lastThreadRefreshAt = now;
    // Only follow the conversation to the present when the user is already at the bottom; if
    // they've scrolled up to read history, the sync preserves their position and loaded pages.
    const nearBottom = this.messageList()?.isNearBottom() ?? true;
    this.session.syncActiveThread(nearBottom);
    this.contextPanel.refreshFiles();
  };
  private readonly activeHotkeyListeners = new Map<string, (event: KeyboardEvent) => void>();
  readonly workspace = inject(FileWorkspaceService);
  /** The composer's Sketch page is open (ADR 0x047 §7). */
  readonly sketchOpen = signal(false);
  private readonly composer = viewChild(ChatComposerComponent);
  // The Files tab adds files to the message being composed and asks for the gallery picker (ADR 0x043 §4).
  private readonly adoptContextPanelAttachment = effect(() => {
    if (this.contextPanel.composerAttachments().length === 0) return;
    untracked(() => {
      for (const { chatId, attachment } of this.contextPanel.consumeComposerAttachments()) this.attachToThread(chatId, attachment);
    });
  });
  private readonly publishPendingAttachments = effect(() => {
    const files = this.pendingAttachments().flatMap(item => (item.attachment ? [item.attachment] : []));
    untracked(() => this.contextPanel.setComposerPending(files));
  });
  // The count is the service's, which outlives this page: only a request made while it is shown opens
  // the canvas, not one from an earlier visit.
  private handledSketchRequests = this.contextPanel.sketchRequests();
  private readonly openSketchOnRequest = effect(() => {
    const requests = this.contextPanel.sketchRequests();
    if (requests === this.handledSketchRequests) return;
    this.handledSketchRequests = requests;
    untracked(() => this.sketchOpen.set(true));
  });
  private readonly openGalleryPickerOnRequest = effect(() => {
    if (this.contextPanel.galleryPickerRequests() > 0) untracked(() => this.composer()?.openGalleryPicker());
  });
  // However a file opens (an attachment pill, a link, the thread's remembered file), the context
  // panel makes way for it; the rail brings it back over the open file.
  private readonly closeContextPanelForOpenFile = effect(() => {
    if (this.workspace.fileId()) untracked(() => this.contextPanel.hideForOpenFile());
  });
  /** Threads whose remembered file was already restored this visit, so closing it is not undone. */
  private readonly restoredWorkspaceFor = new Set<string>();
  private readonly hotkeySequenceState = new Map<
    string,
    { keys: string[]; currentIndex: number; timeout?: ReturnType<typeof setTimeout> }
  >();

  private readonly syncContextPanelChat = effect(() => {
    this.contextPanel.setActiveChat(this.session.thread());
  });

  // A change saved from the context panel (sandbox) is the newest copy of the chat; fold it
  // into the session so the header and later optimistic updates don't use a stale copy.
  private readonly adoptContextPanelUpdate = effect(() => {
    const updated = this.contextPanel.threadUpdate();
    if (updated) untracked(() => this.session.adoptThreadUpdate(updated));
  });

  // When a background checkpoint (scratchpad + summary) completes for the active
  // thread, refresh the header summary and sidebar scratchpad in place so users
  // see the new context without a full page reload.
  private readonly refreshContextOnCheckpoint = effect(() => {
    const token = this.session.contextCheckpointToken();
    if (token === 0) return;
    const threadId = this.session.threadId();
    if (!threadId) return;
    // Untracked: the refresh reads the scratchpad's save status, and each save must not set off another.
    untracked(() => {
      this.loadThreadSummary(threadId, false);
      void this.scratchpad.refresh();
    });
  });
  private readonly syncContextPanelToolCalls = effect(() => {
    this.contextPanel.setToolCalls(this.loadedToolCalls());
  });
  private readonly syncContextPanelBreakdown = effect(() => {
    const message = this.latestContextMessage();
    this.contextPanel.setLatestBreakdown(message?.context_breakdown ?? null, message?.id ?? null);
    this.contextPanel.setBreakdownTurns(contextTurns(this.session.messages()));
  });
  // Load the complete bookmark list whenever the active thread changes.
  private lastBookmarksThreadId: string | null = null;
  private readonly loadBookmarksOnThread = effect(() => {
    const threadId = this.session.threadId();
    if (threadId === this.lastBookmarksThreadId) return;
    this.lastBookmarksThreadId = threadId;
    this.bookmarks.set([]);
    if (threadId) this.refreshBookmarks(threadId);
  });
  /** The thread's active mode as the composer loaded it; its turn settings override the thread's (not in a sandboxed thread). */
  readonly activeMode = signal<Mood | null>(null);
  private readonly activeModel = computed(() => {
    const modelId = this.session.model()?.id ?? this.session.thread()?.model_id ?? null;
    return (modelId ? this.models().find(item => item.id === modelId) : undefined) ?? null;
  });
  private readonly syncActiveModel = effect(() => {
    this.sendGate.setActiveModel(this.activeModel());
  });
  private readonly syncPendingMessage = effect(() => {
    this.sendGate.setPendingMessage({
      threadId: this.session.thread()?.id ?? null,
      contextTokens: this.latestContextMessage()?.context_breakdown?.total_tokens ?? null,
      draftLength: this.session.draft().length,
    });
  });
  private readonly accountPreferences = toSignal(inject(UserPreferencesService).preferences$, { initialValue: null });
  private readonly introChat = inject(IntroChatService);
  /** The thread id in the current route, or null on bare /chat. */
  readonly routeThreadId = signal<string | null>(null);
  /**
   * /chat goes back to the thread this browser had open last. When that was deleted since, on
   * another device, forget it and start from the thread list, not from an error on every visit.
   */
  private readonly leaveGoneThread = effect(() => {
    const gone = this.session.goneThreadId();
    if (!gone || gone !== this.routeThreadId() || gone !== this.chatService.getLastChatId()) return;
    this.chatService.clearLastChatId();
    void this.router.navigate(['/chat'], { replaceUrl: true });
  });
  /** Set on destroy, so an intro thread resolving after the person left does not pull them back. */
  private pageDestroyed = false;
  private readonly providerKeys = inject(ProviderKeysService);
  /** Starter prompts for a new account's first thread with its starter (see IntroChatService). */
  readonly introStarters = this.introChat.starters;
  /** An empty thread with the account's starter personality shows a welcome line and starters. */
  readonly showIntroStarters = computed(
    () =>
      !this.session.loading() &&
      this.groups().length === 0 &&
      this.introChat.isIntroThread(this.session.thread(), this.accountPreferences()?.starter_personality_id),
  );
  /** Until the person has said something here. A personality's own welcome message does not count. */
  readonly showTourInvite = computed(
    () => !!this.session.thread() && !this.session.loading() && !this.session.messages().some(message => message.origin === 'User'),
  );
  /** Fetches the chosen starter's chips the first time the intro starters show. */
  private readonly loadIntroStarters = effect(() => {
    if (this.showIntroStarters()) untracked(() => this.introChat.loadStarters());
  });
  readonly introWelcome = computed(() => introWelcomeLine(this.selectedPersonalityName()));
  /** The account still has to add a provider key or pick a model (the first-run prompt is open). */
  readonly introSetupPending = computed(
    () => this.providerKeys.needsFirstKey() || (this.providerKeys.accountsSupplyKeys() && !hasDefaultModel(this.accountPreferences())),
  );
  /** What a thread that sets no turn setting of its own inherits (ADR 0x026), for the composer's picker. */
  readonly inheritedTurnSettings = computed((): InheritedTurnSettings => ({
    personality: this.selectedPersonality(),
    account: this.accountPreferences(),
    sandboxed: isSandboxed(this.session.thread()),
  }));
  private readonly syncActiveTurnSettings = effect(() => {
    const resolved = resolveEffectiveTurnSettings({
      ...this.inheritedTurnSettings(),
      mode: this.activeMode(),
      thread: this.session.thread(),
    });
    this.sendGate.setActiveTurnSettings({
      reasoningEffort: effectiveReasoningEffort(this.activeModel()?.reasoning_support, resolved.reasoningEffort.value),
      agentLoop: resolved.agentLoop.value,
    });
  });

  private readonly syncComposerInsert = effect(() => {
    const pending = this.contextPanel.composerInsert();
    if (!pending) return;
    untracked(() => this.appendToDraft(pending));
    this.contextPanel.consumeComposerInsert();
  });

  private readonly loadPersonalityExpressions = effect(onCleanup => {
    const pid = this.session.personalityId();
    // The turn may have changed the personality's expressions.
    this.session.settledTurns();
    if (!pid) {
      this.personalityExpressions.set([]);
      return;
    }
    const sub = this.personalityService.listExpressions(pid).subscribe({
      next: rows => this.personalityExpressions.set(rows ?? []),
      error: () => this.personalityExpressions.set([]),
    });
    onCleanup(() => sub.unsubscribe());
  });
  // When thread + route are ready, reference the gallery image into composer attachments.
  // No onCleanup unsubscribe: clearing pendingGalleryImageId inside the effect re-ran cleanup
  // and cancelled referenceImage before it completed.
  private readonly attachPendingGalleryImage = effect(() => {
    const imageId = this.pendingGalleryImageId();
    const thread = this.session.thread();
    const routeThreadId = this.route.snapshot.paramMap.get('id');
    if (!imageId || !thread?.id || thread.id !== routeThreadId) {
      this.galleryAttachScheduled = false;
      return;
    }
    if (this.galleryAttachInFlight || this.galleryAttachScheduled) {
      return;
    }
    this.galleryAttachScheduled = true;
    this.galleryAttachInFlight = true;
    this.imageGallery
      .referenceImage(imageId)
      .pipe(take(1))
      .subscribe({
        next: attachment => {
          this.attachToThread(thread.id, attachment);
          this.pendingGalleryImageId.set(null);
          this.galleryAttachInFlight = false;
          this.galleryAttachScheduled = false;
        },
        error: () => {
          this.pendingGalleryImageId.set(null);
          this.galleryAttachInFlight = false;
          this.galleryAttachScheduled = false;
        },
      });
  });

  private readonly maybeTriggerWelcomeMessage = effect(() => {
    const pendingChatId = this.pendingWelcomeChatId();
    if (!pendingChatId || this.welcomeRequestInFlight || this.session.loading()) {
      return;
    }
    const activeThreadId = this.session.thread()?.id;
    if (!activeThreadId || activeThreadId !== pendingChatId) {
      return;
    }

    // If messages already exist, skip welcome trigger.
    if (this.session.messages().length > 0) {
      this.pendingWelcomeChatId.set(null);
      return;
    }

    this.welcomeRequestInFlight = true;
    this.chatService
      .createWelcomeMessage(pendingChatId)
      .pipe(take(1))
      .subscribe({
        next: response => {
          if (response?.job_id) {
            this.session.startAssistantJobPolling(response.job_id, pendingChatId);
          }
          this.pendingWelcomeChatId.set(null);
          this.welcomeRequestInFlight = false;
        },
        error: () => {
          this.pendingWelcomeChatId.set(null);
          this.welcomeRequestInFlight = false;
        },
      });
  });

  private hotkeysThreadId: string | null = null;
  private readonly loadHotkeyRituals = effect(onCleanup => {
    const threadId = this.session.threadId();
    // Which skills a thread offers depends on its personality, and the turn may have changed them.
    this.session.personalityId();
    this.session.settledTurns();
    // A reload for the same thread keeps its hotkeys working until the new list arrives.
    if (threadId !== this.hotkeysThreadId) {
      this.unregisterAllHotkeys();
      this.hotkeyRituals.set([]);
    }
    this.hotkeysThreadId = threadId;
    if (!threadId) return;
    const sub = this.ritualService.getAvailableRituals(threadId, 1, HOTKEY_RITUALS_LIMIT, { has_hotkeys: true }).subscribe({
      next: response => {
        this.hotkeyRituals.set(response.results ?? []);
        this.registerHotkeys();
      },
      error: () => {
        // Best-effort: the thread keeps the hotkeys it has, if any.
      },
    });
    onCleanup(() => sub.unsubscribe());
  });

  readonly thinkingExpressionThumbUrl = computed(() => {
    const row = this.personalityExpressions().find(e => e.expression_key === 'thinking');
    if (!row) return null;
    if (row.image_id) {
      return this.imageGallery.getImageUrl(row.image_id, 'thumbnail');
    }
    return row.image_url ?? null;
  });

  private readonly threadVoiceAutoplay = computed(() => this.session.thread()?.voice_autoplay ?? null);
  private readonly syncActiveThreadPersonality = effect(onCleanup => {
    const personalityId = this.session.personalityId();
    const threadId = this.session.threadId();
    // Voice tools change this on the server, so it can arrive with a refetched thread.
    this.threadVoiceAutoplay();
    this.session.settledTurns();
    if (!personalityId) return;
    const sub = this.personalityService.getPersonality(personalityId).subscribe({
      next: personality => {
        this.upsertPersonality(personality);
        // Replies get Listen when the personality has a voice (ADR 0x052).
        if (threadId) {
          this.speechPlayer.setChatVoice(threadId, !!personality.voice);
          this.speechAutoplay.setChatAutoplay(threadId, {
            personality: !!personality.voice?.autoplay,
            override: this.threadVoiceAutoplay(),
          });
        }
      },
    });
    onCleanup(() => sub.unsubscribe());
  });

  ngOnInit(): void {
    this.sendGate.enterChat();
    this.sendGate.refresh();
    // An MCP App asked to send a message (ui/message, ADR 0x042): it goes in the composer for the
    // person to read and send, never straight to the agent.
    this.subscriptions.add(this.mcpApps.composerText$.subscribe(text => this.appendToDraft(text)));
    this.subscriptions.add(
      this.router.events
        .pipe(
          filter((event): event is NavigationEnd => event instanceof NavigationEnd),
          filter(event => /^\/chat(\/|$)/.test(event.urlAfterRedirects.split('?')[0] ?? '')),
        )
        .subscribe(() => {
          this.sendGate.refresh();
          this.reloadPersonalities();
        }),
    );
    this.contextPanel.restoreDesktopVisible();
    this.document.addEventListener('visibilitychange', this.onReturnToApp);
    const view = this.document.defaultView;
    view?.addEventListener('focus', this.onReturnToApp);
    view?.addEventListener('online', this.onReturnToApp);
    void this.threadList.refresh();
    this.subscriptions.add(this.modelService.getModels().subscribe());
    this.reloadPersonalities();
    // Keep names, accents and avatars current when a personality is created, edited or removed
    // elsewhere while this page stays mounted (#318).
    this.subscriptions.add(this.personalityService.changes$.subscribe(() => this.reloadPersonalities()));
    this.subscriptions.add(
      this.route.paramMap.subscribe(params => {
        const id = params.get('id');
        this.routeThreadId.set(id);
        this.setExportFeedback(null);
        this.abandonJump();
        if (id) {
          this.threadList.setActiveThreadId(id);
          this.session.setActive(id);
          this.loadThreadSummary(id);
          return;
        }

        const lastChatId = this.chatService.getLastChatId();
        if (lastChatId) {
          void this.router.navigate(['/chat', lastChatId], { replaceUrl: true });
          return;
        }

        this.session.clearActive();
        this.threadList.setActiveThreadId(null);
        this.threadSummary.set('');
        this.summaryModalOpen.set(false);
        void this.openIntroChatIfNew();
      }),
    );
    this.subscriptions.add(
      this.route.queryParamMap.subscribe(params => {
        this.checkpointMessageId.set(params.get('checkpoint')?.trim() || null);
        this.syncWorkspaceWithRoute(params.get('file')?.trim() || null);
        this.workspace.followCommentLink(params.get('file')?.trim() || null, params.get('comment')?.trim() || null);
        const galleryImageId = params.get('galleryImageId')?.trim();
        const welcomeFlag = params.get('welcome')?.trim().toLowerCase() === 'true';
        const routeChatId = this.route.snapshot.paramMap.get('id')?.trim();
        if (!galleryImageId) {
          if (!welcomeFlag || !routeChatId) {
            return;
          }
          this.pendingWelcomeChatId.set(routeChatId);
          void this.router.navigate([], {
            relativeTo: this.route,
            queryParams: { welcome: null },
            queryParamsHandling: 'merge',
            replaceUrl: true,
          });
          return;
        }
        this.pendingGalleryImageId.set(galleryImageId);
        if (welcomeFlag && routeChatId) {
          this.pendingWelcomeChatId.set(routeChatId);
        }
        void this.router.navigate([], {
          relativeTo: this.route,
          queryParams: { galleryImageId: null, welcome: null },
          queryParamsHandling: 'merge',
          replaceUrl: true,
        });
      }),
    );
  }

  ngOnDestroy(): void {
    this.pageDestroyed = true;
    this.speechAutoplay.setOpenChat(null);
    if (this.workspace.host() === 'chat') this.workspace.hide();
    if (this.clearCopyFeedbackTimer) {
      clearTimeout(this.clearCopyFeedbackTimer);
      this.clearCopyFeedbackTimer = null;
    }
    if (this.clearExportFeedbackTimer) clearTimeout(this.clearExportFeedbackTimer);
    if (this.clearBookmarkJumpStatusTimer) {
      clearTimeout(this.clearBookmarkJumpStatusTimer);
      this.clearBookmarkJumpStatusTimer = null;
    }
    this.contextPanel.hideOnPageExit();
    this.document.removeEventListener('visibilitychange', this.onReturnToApp);
    const view = this.document.defaultView;
    view?.removeEventListener('focus', this.onReturnToApp);
    view?.removeEventListener('online', this.onReturnToApp);
    this.subscriptions.unsubscribe();
    this.unregisterAllHotkeys();
  }

  async startConversation(): Promise<void> {
    const chat = await this.session.createThread();
    this.threadList.setActiveThreadId(chat.id);
    await this.router.navigate(['/chat', chat.id]);
    void this.threadList.refresh();
  }

  /** Opens a new thread that carries on from a message. In a fork, the message may be the original's. */
  async forkFrom(message: ChatMessage): Promise<void> {
    if (this.forking) return;
    this.forking = true;
    try {
      const chat = await firstValueFrom(this.chatService.forkChat(message.chat_id, message.id));
      // The person may have left the chat page meanwhile; the fork is in their thread list.
      if (this.pageDestroyed) return;
      this.threadList.setActiveThreadId(chat.id);
      await this.router.navigate(['/chat', chat.id]);
      void this.threadList.refresh();
    } catch (error) {
      this.session.reportError(error instanceof Error ? error.message : 'Could not fork the thread');
    } finally {
      this.forking = false;
    }
  }

  /** A brand-new account with a starter guide lands in a thread with it instead of an empty page. */
  private async openIntroChatIfNew(): Promise<void> {
    const chat = await this.introChat.openIntroChat();
    // The person may have opened a thread, or left the chat page, meanwhile.
    if (!chat || this.routeThreadId() || this.pageDestroyed) return;
    this.threadList.setActiveThreadId(chat.id);
    await this.router.navigate(['/chat', chat.id], { replaceUrl: true });
    void this.threadList.refresh();
  }

  /** A starter chip: send it, or leave it in the composer when sending is held up. */
  async onIntroStarter(starter: StarterPrompt): Promise<void> {
    if (this.introSetupPending() || this.sendGate.blocked()) {
      this.session.draft.set(starter.prompt);
      return;
    }
    await this.send(starter.prompt);
  }

  openPersonaPicker(mode: 'attach' | 'new-thread' = 'attach'): void {
    this.personaPickerMode.set(mode);
    this.personaPickerOpen.set(true);
  }

  closePersonaPicker(): void {
    this.personaPickerOpen.set(false);
  }

  async onPersonaPicked(personality: Personality): Promise<void> {
    this.personaPickerOpen.set(false);
    if (this.personaPickerMode() === 'new-thread') {
      let chat: Chat;
      try {
        chat = await this.session.createThread({ personalityId: personality.id });
      } catch (error) {
        // Never fail silently (#318); see AppLayoutComponent.onPersonaPicked.
        console.error('Failed to start chat with personality', error);
        this.personalityService.invalidate();
        await this.confirmation.alert({
          ...startChatFailureAlert(personality.name, error),
          type: 'danger',
        });
        return;
      }
      this.threadList.setActiveThreadId(chat.id);
      await this.router.navigate(['/chat', chat.id]);
      void this.threadList.refresh();
      return;
    }
    this.session.setPersonality(personality.id);
  }

  async send(text: string): Promise<void> {
    if (this.sendGate.blocked()) {
      return;
    }
    const threadId = this.routeThreadId();
    const attachments = this.pendingAttachments();
    if (attachments.some(attachment => attachment.isUploading || attachment.uploadError)) {
      this.session.draft.set(text);
      return;
    }
    const rituals = this.pendingRituals();
    const sendResult = await this.session.sendMessage(text, attachments, rituals, {
      contextPrefix: this.contextPanel.composerThreadReferencesText(),
    });
    this.sendGate.refresh();
    if (isChatSendFailed(sendResult)) {
      this.sendGate.handleSendError(sendResult.error);
      return;
    }
    if (!isChatSendSucceeded(sendResult)) {
      return;
    }
    this.sendGate.sendSucceeded();
    this.contextPanel.refreshFiles();
    if (!threadId) return;
    // Only drop what went out: anything added while the POST was in flight belongs to the next message.
    this.attachmentsByThread.update(threadId, current => current.filter(attachment => !attachments.includes(attachment)));
    this.ritualsByThread.update(threadId, current => current.filter(ritual => !rituals.includes(ritual)));
    // Attached threads are dropped when their chat is left, so the ones here now are another chat's.
    if (this.routeThreadId() === threadId) this.contextPanel.clearComposerThreadReferences();
  }

  /** Adds text from elsewhere (the scratchpad, an MCP App) after whatever is already typed. */
  private appendToDraft(text: string): void {
    const current = this.session.draft().trim();
    this.session.draft.set(current ? `${current}\n\n${text}` : text);
  }

  /**
   * Sends a comment that mentions the agent (ADR 0x046) through the same gate as a message: a
   * blocked chat does not send it, and a refusal (out of credits, no provider) shows as it does
   * for a message.
   */
  private async sendComment(chatId: string, text: string, comment: CommentMessage, ref: CommentRef): Promise<boolean> {
    if (this.sendGate.blocked()) {
      // Said, not dropped silently: the comment is saved in the file, but the agent did not get it.
      this.session.reportError('Your comment was saved, but it could not be sent to the agent: sending is blocked right now.');
      return false;
    }
    const result = await this.session.sendComment(chatId, text, comment, ref);
    this.sendGate.refresh();
    if (isChatSendFailed(result)) {
      this.sendGate.handleSendError(result.error);
      return false;
    }
    if (!isChatSendSucceeded(result)) return false;
    this.sendGate.sendSucceeded();
    return true;
  }

  onPendingRitualsChange(next: readonly Ritual[]): void {
    const threadId = this.routeThreadId();
    if (threadId) this.ritualsByThread.update(threadId, () => next);
  }

  onRetryGeneration(): void {
    const target = this.retryableUserTurn();
    if (target) {
      void this.session.retryUserMessage(target);
    }
  }

  stopGeneration(): void {
    this.session.cancelGeneration();
  }

  retryUserMessageFromList(message: ChatMessage): void {
    void this.session.retryUserMessage(message);
  }

  onFilesSelected(files: File[]): void {
    // The thread the composer shows, which is known before the session has loaded it.
    const threadId = this.routeThreadId();
    if (!threadId || files.length === 0) return;

    const pending: PendingFileAttachment[] = files.map(file => createPendingFileAttachment({ file, isUploading: true }));
    this.attachmentsByThread.update(threadId, current => [...current, ...pending]);
    const finish = (item: PendingFileAttachment, result: Partial<PendingFileAttachment>) =>
      this.attachmentsByThread.update(threadId, current =>
        current.map(existing => (existing === item ? { ...existing, ...result, isUploading: false } : existing)),
      );

    for (const item of pending) {
      if (!item.file) continue;
      this.subscriptions.add(
        this.fileAttachmentService.uploadChatFileAttachment(threadId, item.file).subscribe({
          next: attachment => finish(item, { attachment }),
          error: error => finish(item, { uploadError: apiErrorMessage(error, 'Upload failed') }),
        }),
      );
    }
  }

  onGalleryAttachment({ chatId, attachment }: GalleryPick): void {
    if (chatId) this.attachToThread(chatId, attachment);
  }

  /** Puts a file on the next message of `threadId`, which may not be the thread on screen any more. */
  private attachToThread(threadId: string, attachment: FileAttachment): void {
    // Already on the message (the same file added twice from the Files tab or gallery).
    if (this.attachmentsByThread.for(threadId).some(item => item.attachment?.id === attachment.id)) return;
    const pending = createPendingFileAttachment({
      clientKey: `attachment:${attachment.id}`,
      attachment,
      isUploading: false,
    });
    this.attachmentsByThread.update(threadId, current => [...current, pending]);
  }

  onAttachmentRemoved(key: string): void {
    const threadId = this.routeThreadId();
    if (threadId) this.attachmentsByThread.update(threadId, current => current.filter(item => pendingAttachmentKey(item) !== key));
  }

  async copyMessage(message: ChatMessage | Event): Promise<void> {
    // Copying selected text fires the browser's own "copy" event, which reaches the same handler.
    if (message instanceof Event) return;
    if (message.id === CHAT_PENDING_ASSISTANT_MESSAGE_ID) return;
    const copied = await this.writeToClipboard(messageCopyText(message, this.session.getDisplayMessage(message)));
    this.setCopyFeedback(copied ? 'Message copied.' : 'Could not copy message.');
  }

  openToolCall(toolCall: ToolCall): void {
    this.selectedToolCall.set(toolCall);
  }

  closeToolCall(): void {
    this.selectedToolCall.set(null);
  }

  async openThread(threadId: string): Promise<void> {
    if (this.threadList.activeThreadId() === threadId) {
      this.threadList.setActiveThreadId(null);
      await this.router.navigate(['/chat']);
      return;
    }
    this.threadList.setActiveThreadId(threadId);
    await this.router.navigate(['/chat', threadId]);
  }

  /**
   * The file workspace follows `?file=` (ADR 0x043 §1): the URL is what is open, so a link opens it
   * and Back closes it. Without the parameter, the file last open in this thread is restored.
   */
  private syncWorkspaceWithRoute(fileId: string | null): void {
    const chatId = this.route.snapshot.paramMap.get('id')?.trim() || null;
    if (fileId) {
      this.workspace.show('chat', fileId, { chatId });
      return;
    }
    if (this.workspace.host() === 'chat') {
      // Closed in this thread: forget it. Moving to another thread keeps the old thread's memory.
      this.workspace.hide({ forget: this.workspace.chatId() === chatId });
    }
    const remembered = chatId ? this.workspace.rememberedFileFor(chatId) : null;
    if (remembered && !this.restoredWorkspaceFor.has(chatId!)) {
      this.restoredWorkspaceFor.add(chatId!);
      this.workspace.requestOpen(remembered, { replaceUrl: true });
    }
  }

  openContextPanelMobile(): void {
    this.contextPanel.setDesktopVisible(true);
    this.contextPanel.openMobile();
  }

  openContextPanel(tab: ContextPanelTab): void {
    const sameTab = this.contextPanel.activeTab() === tab;
    if (sameTab && this.contextPanel.visible()) {
      this.contextPanel.setDesktopVisible(false);
      this.contextPanel.closeMobile();
      return;
    }
    this.contextPanel.setActiveTab(tab);
    this.contextPanel.setDesktopVisible(true);
    if (this.contextPanel.isMobileViewport()) {
      this.contextPanel.openMobile();
    }
  }

  /** The header shield: asks to take this thread out of its sandbox (the same confirmation as the Memories panel). */
  async removeFromSandbox(): Promise<void> {
    const result = await this.threadSandbox.leave(this.session.thread());
    // The owner just confirmed an irreversible change: a failed save must not pass silently.
    if (result.status === 'failed') {
      await this.confirmation.alert({ title: "Couldn't remove from sandbox", message: result.message, type: 'danger' });
    }
  }

  // "Show context" on a past assistant message: pin that turn's breakdown and open the
  // Context tab. Unlike openContextPanel this never toggles closed — it always reveals.
  openContextForMessage(message: ChatMessage): void {
    const breakdown = message.context_breakdown;
    if (!breakdown) return;
    this.contextPanel.selectBreakdown(breakdown, message.id);
    this.contextPanel.setActiveTab('context');
    this.contextPanel.setDesktopVisible(true);
    if (this.contextPanel.isMobileViewport()) {
      this.contextPanel.openMobile();
    }
  }

  private refreshBookmarks(chatId: string): void {
    this.subscriptions.add(
      this.messageService.listBookmarks(chatId).subscribe({
        next: bookmarks => {
          if (this.session.thread()?.id === chatId) this.bookmarks.set(bookmarks);
        },
        error: () => {
          /* best-effort: navigator just stays empty */
        },
      }),
    );
  }

  // Toggle a message's bookmark (star button in its hover row). The message list updates
  // optimistically in MessageService; we refresh the navigator list on success.
  toggleBookmarkFromList(message: ChatMessage): void {
    const chatId = this.session.thread()?.id;
    if (!chatId) return;
    const next = !message.bookmarked;
    this.subscriptions.add(
      // Scrolled back past a fork's start, the message is the original thread's.
      this.messageService.setBookmark(message.chat_id, message.id, next).subscribe({
        next: () => this.refreshBookmarks(chatId),
        error: () => this.refreshBookmarks(chatId),
      }),
    );
  }

  jumpToBookmark(bookmark: MessageBookmark): Promise<void> {
    return this.jumpToMessage(bookmark.id);
  }

  // Jump to a message (a bookmark, a linked checkpoint): load older batches until it's present,
  // then scroll to it. The floating toast communicates progress and only clears once the target is actually
  // scrolled into view (not merely loaded) — a far-back jump prepends hundreds of bubbles, so the
  // scroll has to wait for them to render. Failures are reported so the click never looks dead.
  private async jumpToMessage(messageId: string): Promise<void> {
    if (this.clearBookmarkJumpStatusTimer) {
      clearTimeout(this.clearBookmarkJumpStatusTimer);
      this.clearBookmarkJumpStatusTimer = null;
    }
    this.bookmarkJumpPending.set(true);
    this.bookmarkJumpStatus.set('Jumping to the message…');
    // Stop following the tail for the whole jump (load + scroll), not just the scroll: the older
    // batches prepend while the reader sits at the bottom, and without this they'd snap the view
    // back down before we reach the target.
    const list = this.messageList();
    const jump = ++this.latestJump;
    list?.beginJump();
    try {
      const found = await this.session.loadOlderMessagesUntil(messageId);
      if (jump !== this.latestJump) return;
      if (!found) {
        this.failBookmarkJump();
        return;
      }
      const scrolled = (await list?.scrollToMessage(messageId)) ?? false;
      if (jump !== this.latestJump) return;
      if (!scrolled) {
        this.failBookmarkJump();
        return;
      }
      this.bookmarkJumpPending.set(false);
      this.bookmarkJumpStatus.set(null);
    } catch {
      if (jump === this.latestJump) this.failBookmarkJump();
    } finally {
      if (jump === this.latestJump) list?.endJump();
    }
  }

  /**
   * Drops the jump under way when its thread is left. The list stays for the next thread, which
   * must be free to scroll to its own newest message, and the status would read as being about it.
   */
  private abandonJump(): void {
    if (!this.bookmarkJumpPending()) return;
    this.latestJump++;
    this.bookmarkJumpPending.set(false);
    this.bookmarkJumpStatus.set(null);
    this.messageList()?.endJump();
  }

  private failBookmarkJump(): void {
    this.bookmarkJumpPending.set(false);
    this.bookmarkJumpStatus.set('Could not find that message in this thread.');
    if (this.clearBookmarkJumpStatusTimer) {
      clearTimeout(this.clearBookmarkJumpStatusTimer);
    }
    this.clearBookmarkJumpStatusTimer = setTimeout(() => {
      this.bookmarkJumpStatus.set(null);
      this.clearBookmarkJumpStatusTimer = null;
    }, 4000);
  }

  // Commit the bookmark removals the user queued in the navigator. The navigator defers the actual
  // unbookmark until its menu closes (star toggles unfilled but the row stays), so a mis-click is
  // freely undoable while the menu is open — only what's still un-starred on close is saved here.
  commitBookmarkRemovals(ids: string[]): void {
    const chatId = this.session.thread()?.id;
    if (!chatId || ids.length === 0) return;
    let remaining = ids.length;
    const done = () => {
      if (--remaining === 0) this.refreshBookmarks(chatId);
    };
    for (const id of ids) {
      this.subscriptions.add(this.messageService.setBookmark(chatId, id, false).subscribe({ next: done, error: done }));
    }
  }

  exportActiveChat(): void {
    const chat = this.session.thread();
    if (!chat) return;
    this.setExportFeedback('Preparing export...');
    this.subscriptions.add(
      this.chatService.exportChat(chat.id).subscribe({
        next: () => this.setExportFeedback('Export started.', EXPORT_FEEDBACK_MS),
        error: error => this.setExportFeedback(error?.message ?? 'Export failed.', EXPORT_FEEDBACK_MS),
      }),
    );
  }

  async closeActiveChat(): Promise<void> {
    this.chatService.clearLastChatId();
    this.session.clearActive();
    this.threadList.setActiveThreadId(null);
    this.threadSummary.set('');
    this.summaryModalOpen.set(false);
    await this.router.navigate(['/chat']);
  }

  openSummaryModal(): void {
    if (!this.threadSummary().trim()) return;
    this.summaryModalOpen.set(true);
  }

  closeSummaryModal(): void {
    this.summaryModalOpen.set(false);
  }

  /** Opens the compaction log filtered to this thread, its newest checkpoint expanded. */
  openCompactionLog(): void {
    const chatId = this.session.thread()?.id;
    if (!chatId) return;
    this.summaryModalOpen.set(false);
    void this.router.navigate(['/memories'], { queryParams: { tab: 'compaction-log', chat: chatId } });
  }

  startThreadRename(): void {
    const name = this.session.thread()?.name ?? '';
    this.threadNameDraft.set(name);
    this.editingThreadName.set(true);
  }

  commitThreadRenameOnEnter(event: KeyboardEvent): void {
    if (!isInputMethodKey(event)) this.commitThreadRename((event.target as HTMLInputElement).value);
  }

  commitThreadRename(nextValue: string): void {
    const thread = this.session.thread();
    this.editingThreadName.set(false);
    if (!thread) return;
    const trimmed = nextValue.trim();
    if (!trimmed || trimmed === thread.name) return;
    this.session.setThreadName(trimmed);
  }

  cancelThreadRename(): void {
    this.editingThreadName.set(false);
    this.threadNameDraft.set(this.session.thread()?.name ?? '');
  }

  selectedPersonalityInitials(): string {
    return (this.selectedPersonalityName() ?? 'Assistant')
      .split(/\s+/)
      .map(word => word.charAt(0))
      .join('')
      .toUpperCase()
      .slice(0, 2);
  }

  assistantVisualForMessage = (
    message: ChatMessage,
  ): { avatarUrl: string | null; accentColor: string | null; accentSurface: string | null; expressionsEnabled: boolean } => {
    const generationPersonality = message.generation_personality?.trim();
    const personalityFromMessage = generationPersonality
      ? (this.personalityByNormalizedName().get(generationPersonality.toLowerCase()) ?? null)
      : null;
    const personality = personalityFromMessage ?? (!generationPersonality ? this.selectedPersonality() : null);
    const avatarUrl = personalityCoverUrl(personality, [], this.imageGallery.getImageUrl.bind(this.imageGallery));
    const accentColor = personality
      ? personalityAccent(personality)
      : generationPersonality
        ? personalityAccent({ id: '', name: generationPersonality, accent_color: null })
        : this.selectedPersonalityAccentColor();
    return {
      avatarUrl,
      accentColor,
      accentSurface: personalityAccentSurface(accentColor ?? DEFAULT_ASSISTANT_ACCENT),
      // Thread personality is authoritative for the images-in-chat display setting.
      expressionsEnabled: this.selectedPersonality()?.expressions_enabled ?? true,
    };
  };

  private reloadPersonalities(): void {
    this.subscriptions.add(
      this.personalityService.listAllPersonalities().subscribe(personalities => {
        this.personalities.set(personalities);
      }),
    );
  }

  private upsertPersonality(personality: Personality): void {
    this.personalities.update(list => {
      const index = list.findIndex(row => row.id === personality.id);
      if (index < 0) return [...list, personality];
      const next = list.slice();
      next[index] = personality;
      return next;
    });
  }

  /** Shows how the export is going; cleared after clearAfterMs when given. */
  private setExportFeedback(message: string | null, clearAfterMs?: number): void {
    this.exportFeedback.set(message);
    if (this.clearExportFeedbackTimer) clearTimeout(this.clearExportFeedbackTimer);
    this.clearExportFeedbackTimer = clearAfterMs ? setTimeout(() => this.exportFeedback.set(null), clearAfterMs) : null;
  }

  private setCopyFeedback(message: string): void {
    this.copyFeedback.set(message);
    if (this.clearCopyFeedbackTimer) {
      clearTimeout(this.clearCopyFeedbackTimer);
    }
    this.clearCopyFeedbackTimer = setTimeout(() => {
      this.copyFeedback.set(null);
      this.clearCopyFeedbackTimer = null;
    }, 1800);
  }

  private writeToClipboard(text: string): Promise<boolean> {
    return writeTextToClipboard(this.document, text);
  }

  private loadThreadSummary(threadId: string, resetView: boolean = true): void {
    // On initial thread load we blank the summary and close any open modal; on an
    // in-place refresh (post-checkpoint) we keep the current view and just swap text.
    if (resetView) {
      this.threadSummary.set('');
      this.summaryModalOpen.set(false);
    }
    this.subscriptions.add(
      this.chatService.getChatContext(threadId).subscribe({
        next: context => {
          if (this.threadList.activeThreadId() !== threadId) return;
          this.threadSummary.set(context.summary?.trim() ?? '');
        },
        error: () => {
          if (this.threadList.activeThreadId() !== threadId || !resetView) return;
          this.threadSummary.set('');
        },
      }),
    );
  }

  private registerHotkeys(): void {
    this.unregisterAllHotkeys();
    this.hotkeyRituals().forEach(ritual => {
      if (!ritual.hotkeys?.trim()) return;
      const hotkeyListener = (event: KeyboardEvent) => {
        if (this.isHotkeyMatch(event, ritual.hotkeys, ritual.id)) {
          event.preventDefault();
          event.stopPropagation();
          this.addRitualViaHotkey(ritual);
        }
      };
      this.activeHotkeyListeners.set(ritual.id, hotkeyListener);
      this.document.addEventListener('keydown', hotkeyListener);
    });
  }

  private unregisterAllHotkeys(): void {
    this.activeHotkeyListeners.forEach(listener => {
      this.document.removeEventListener('keydown', listener);
    });
    this.activeHotkeyListeners.clear();
    this.hotkeySequenceState.forEach(state => {
      if (state.timeout) {
        clearTimeout(state.timeout);
      }
    });
    this.hotkeySequenceState.clear();
  }

  private isHotkeyMatch(event: KeyboardEvent, hotkeyString: string, ritualId: string): boolean {
    const parsedHotkey = parseHotkey(hotkeyString);
    if (
      event.ctrlKey !== parsedHotkey.modifiers.ctrl ||
      event.shiftKey !== parsedHotkey.modifiers.shift ||
      event.altKey !== parsedHotkey.modifiers.alt ||
      event.metaKey !== parsedHotkey.modifiers.meta
    ) {
      this.resetHotkeySequence(ritualId);
      return false;
    }

    let sequenceState = this.hotkeySequenceState.get(ritualId);
    if (!sequenceState) {
      sequenceState = { keys: parsedHotkey.keys, currentIndex: 0 };
      this.hotkeySequenceState.set(ritualId, sequenceState);
    }

    const actualKey = normalizeKey(event.key);
    const expectedKey = sequenceState.keys[sequenceState.currentIndex];
    if (actualKey === expectedKey) {
      sequenceState.currentIndex += 1;
      if (sequenceState.timeout) {
        clearTimeout(sequenceState.timeout);
      }
      if (sequenceState.currentIndex >= sequenceState.keys.length) {
        this.resetHotkeySequence(ritualId);
        return true;
      }
      sequenceState.timeout = setTimeout(() => {
        this.resetHotkeySequence(ritualId);
      }, HOTKEY_SEQUENCE_TIMEOUT);
      return false;
    }

    this.resetHotkeySequence(ritualId);
    return false;
  }

  private resetHotkeySequence(ritualId: string): void {
    const sequenceState = this.hotkeySequenceState.get(ritualId);
    if (!sequenceState) return;
    if (sequenceState.timeout) {
      clearTimeout(sequenceState.timeout);
    }
    sequenceState.currentIndex = 0;
    delete sequenceState.timeout;
  }

  private addRitualViaHotkey(ritual: Ritual): void {
    const current = this.pendingRituals();
    if (current.some(r => r.id === ritual.id)) return;
    this.onPendingRitualsChange([...current, ritual]);
  }
}
