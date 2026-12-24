import { DOCUMENT } from '@angular/common';
import { Injectable, OnDestroy, Signal, WritableSignal, computed, effect, inject, isDevMode, signal, untracked } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { firstValueFrom, Subscription, finalize } from 'rxjs';
import { take } from 'rxjs/operators';

import { ChatService } from '../../core/services/chat.service';
import { ThreadListService } from '../../core/services/thread-list.service';
import { ChatStreamingService } from '../../core/services/chat-streaming.service';
import { DraftMessageService } from '../../core/services/draft-message.service';
import { JobService } from '../../core/services/job.service';
import { MessageService } from '../../core/services/message.service';
import { Chat, DEFAULT_THREAD_NAME, PatchChatRequest } from '../../core/models/chat.model';
import { FileAttachment, PendingFileAttachment } from '../../core/models/file-attachment.model';
import { ChatMessage, CommentMessage, CommentRef } from '../../core/models/message.model';
import { Model } from '../../core/models/model.model';
import { Ritual } from '../../core/models/ritual.model';
import { AgentLoop, ReasoningEffort, TurnSettingValues, TurnSettingsPatch } from '../../core/models/turn-settings.model';
import { ContextDepth } from '../../core/models/context-depth.model';
import { apiErrorMessage } from '../../core/utils/api-error.helpers';
import { AgentPromptResponse } from '../../core/models/job.model';
import {
  AUTOSAVE_DEBOUNCE_MS,
  CHAT_ACTIVE_TURN_WATCH_INTERVAL_MS,
  CODE_BLOCK_CHUNK_SIZE,
  MESSAGE_JUMP_PAGE_SIZE,
  MESSAGE_LIST_PAGE_SIZE,
  STREAMING_INTERVAL_MS,
  STREAMING_SCROLL_CHECK_INTERVAL,
} from './chat.constants';
import { isHttpErrorResponse } from './helpers/chat-send.helpers';
import { ChatSendMessageOptions, ChatSendMessageResult } from './chat-send-result';
import { ChatSendGate } from './services/chat-send-gate';
import { SpeechAutoplayService } from '../../core/services/speech-autoplay.service';
import { AssistantTurn } from './assistant-turn';

const TURN_SETTING_KEYS = ['reasoning_effort', 'agent_loop'] as const satisfies readonly (keyof TurnSettingsPatch)[];

@Injectable()
export class ChatSessionService implements OnDestroy {
  private readonly chatService = inject(ChatService);
  private readonly threadList = inject(ThreadListService);
  private readonly messageService = inject(MessageService);
  private readonly streamingService = inject(ChatStreamingService);
  private readonly draftService = inject(DraftMessageService);
  private readonly jobService = inject(JobService);
  private readonly sendGate = inject(ChatSendGate);
  private readonly speechAutoplay = inject(SpeechAutoplayService);
  private readonly document = inject(DOCUMENT);

  private readonly _thread = signal<Chat | null>(null);
  private readonly _model = signal<Model | null>(null);
  private readonly _loading = signal(false);
  private readonly _error = signal<string | null>(null);

  private activeThreadId: string | null = null;
  /**
   * Keyset token for the batch of messages immediately older than the oldest loaded one. Set from
   * each response's `next_cursor`; null when the oldest message in the thread is loaded. Older
   * loads (scroll-back and jump-to-bookmark) walk this cursor instead of doing page-offset math,
   * so the batch size can vary freely without gaps.
   */
  private olderCursor: string | null = null;
  /** Baseline for detecting checkpoints that land *after* the initial thread load. */
  private lastCheckpointAt = '';
  private checkpointBaselineInitialized = false;
  private autosaveTimer: ReturnType<typeof setTimeout> | null = null;
  /** The active thread's draft as last loaded or stored, to tell whether typing is still unsaved. */
  private storedDraft = '';
  private readonly subscriptions = new Subscription();
  /**
   * Counts turns that fully ended on the active thread, post-processing included: a checkpoint
   * may have run, so what it found (background notices) is worth reading again.
   */
  readonly settledTurns = signal(0);
  /**
   * The active thread's in-flight reply: job polling, pending draft, streaming, cancel and
   * resume-on-entry. New behaviour in those areas belongs in AssistantTurn, not here; this
   * service only decides when a turn starts and resets it on thread switches.
   */
  private readonly turn = new AssistantTurn({
    jobService: this.jobService,
    messageService: this.messageService,
    streamingService: this.streamingService,
    sendGate: this.sendGate,
    activeThreadId: () => this.activeThreadId,
    reportError: message => this._error.set(message),
    onJobSettled: chatId => {
      this.settledTurns.update(n => n + 1);
      this.refreshThread(chatId);
    },
    watchIntervalMs: CHAT_ACTIVE_TURN_WATCH_INTERVAL_MS,
    onSpeechTrack: (chatId, trackId, messageId) => this.speechAutoplay.onTurnTrack(chatId, trackId, messageId),
    canWatch: () => this.document.visibilityState !== 'hidden' && !this._loading(),
  });
  /**
   * A tab-return sync that arrived while this tab's reply was still landing. Replayed once that
   * settles; otherwise a turn sent from another tab in the meantime would stay invisible until
   * the next focus event. Cleared on every thread switch.
   */
  private deferredSync: { threadId: string; nearBottom: boolean } | null = null;

  readonly thread: Signal<Chat | null> = this._thread.asReadonly();
  readonly messages: Signal<ChatMessage[]> = toSignal(this.messageService.messages$, { initialValue: [] });
  readonly streamingMessageId: Signal<string | null> = this.turn.streamingMessageId;
  readonly isStreaming = this.turn.isStreaming;
  readonly loading = this._loading.asReadonly();
  readonly error = this._error.asReadonly();
  readonly pendingAssistantDraftText = this.turn.pendingAssistantDraftText;
  /** Tool calls the in-flight turn has made so far, for the live timeline above the pending reply. */
  readonly liveToolCalls = this.turn.liveToolCalls;
  /** Why the in-flight turn has not started yet (queued behind an earlier turn), or null. */
  readonly waitingOn = this.turn.waitingOn;
  /** The in-flight Advanced turn's step and plan, or null. */
  readonly advancedProgress = this.turn.advancedProgress;
  /** The question the in-flight turn is waiting on the person to answer (ADR 0x042), or null. */
  readonly pendingPrompt = this.turn.pendingPrompt;
  readonly pendingAssistantDraftReasoning = this.turn.pendingAssistantDraftReasoning;
  readonly draft: WritableSignal<string> = signal('');
  readonly model: Signal<Model | null> = this._model.asReadonly();
  readonly personalityId = computed(() => this._thread()?.personality_id ?? null);
  /** True while the assistant is generating (core inference pending and/or UI streaming). */
  readonly isGenerating = this.turn.isGenerating;
  /** A reply is in flight: the composer accepts typing but holds sends until it clears. */
  readonly composerBusy = computed(() => this.isGenerating());
  /** True while a chat_message job is in flight (after send) but not yet finished. */
  readonly assistantJobPending = this.turn.jobPending;
  /** The scheduled job's (or webhook's) run being followed in this thread, or null (ADR 0x039). */
  readonly jobRun = this.turn.jobRun;
  /** True while that run is generating: the composer says so instead of just holding the send. */
  readonly jobRunActive = this.turn.jobRunActive;
  /** True while a send would reach the user's running turn as a follow-up (ADR 0x042). */
  readonly canSteer = this.turn.canSteer;
  readonly hasMoreOlderMessages = signal(false);
  readonly loadingOlderMessages = signal(false);
  private readonly _contextCheckpointToken = signal(0);
  /**
   * Increments each time a post-turn checkpoint (scratchpad + summary) completes
   * for the active thread *after* its initial load. Views that cache thread context
   * (header summary, sidebar scratchpad) watch this to refresh in place.
   */
  readonly contextCheckpointToken = this._contextCheckpointToken.asReadonly();
  /**
   * Newest post-turn checkpoint timestamp across loaded messages. Bumps when a
   * background checkpoint (scratchpad + summary) completes, so views that cache
   * that context can refresh without a full reload. Empty when none present.
   */
  readonly latestCheckpointCompletedAt = computed(() => {
    let latest = '';
    for (const message of this.messages()) {
      const checkpointAt = message.checkpoint_completed_at?.trim();
      if (checkpointAt && checkpointAt > latest) {
        latest = checkpointAt;
      }
    }
    return latest;
  });

  constructor() {
    this.streamingService.configure({
      intervalMs: STREAMING_INTERVAL_MS,
      scrollCheckInterval: STREAMING_SCROLL_CHECK_INTERVAL,
      codeBlockChunkSize: CODE_BLOCK_CHUNK_SIZE,
    });

    this.subscriptions.add(this.messageService.messages$.subscribe(() => this.maybeBumpCheckpointToken()));

    effect(() => {
      const chatId = this.activeThreadId;
      const draft = this.draft();
      if (!chatId) return;

      if (this.autosaveTimer) {
        clearTimeout(this.autosaveTimer);
      }
      this.autosaveTimer = setTimeout(() => this.storeDraft(chatId, draft), AUTOSAVE_DEBOUNCE_MS);
    });

    effect(() => {
      if (this.turn.replyLanding()) return;
      untracked(() => this.flushDeferredSync());
    });
  }

  setActive(threadId: string): void {
    if (threadId === this.activeThreadId) return;
    this.flushDraft();

    const requestedThreadId = threadId;
    this.turn.reset();
    this.deferredSync = null;
    this.activeThreadId = threadId;
    this.olderCursor = null;
    this.lastCheckpointAt = '';
    this.checkpointBaselineInitialized = false;
    this.hasMoreOlderMessages.set(false);
    this.loadingOlderMessages.set(false);
    this._loading.set(true);
    this._error.set(null);
    // Clear the optimistic per-thread model selection so the picker reflects the
    // newly-loaded thread's own model_id instead of carrying the previous thread's pick.
    this._model.set(null);
    this.messageService.setCurrentChatId(threadId);
    this.messageService.clearMessages();

    this.storedDraft = this.draftService.getDraft(threadId)?.message ?? '';
    this.draft.set(this.storedDraft);

    this.subscriptions.add(
      this.chatService.getChat(threadId).subscribe({
        next: chat => {
          if (!this.isActiveThread(requestedThreadId)) return;
          this._thread.set(chat);
          this.threadList.rememberOpenedThread(chat);
          this.chatService.setLastChatId(chat.id);
        },
        error: error => {
          if (!this.isActiveThread(requestedThreadId)) return;
          this._error.set(error?.message ?? 'Failed to load chat');
          this._thread.set(null);
        },
      }),
    );

    this.subscriptions.add(
      this.messageService.listMessages(threadId, 1, MESSAGE_LIST_PAGE_SIZE).subscribe({
        next: response => {
          if (!this.isActiveThread(requestedThreadId)) return;
          this.olderCursor = response.next_cursor || null;
          this.hasMoreOlderMessages.set(!!this.olderCursor);
          this._loading.set(false);
          // Adopt the loaded thread's newest checkpoint as the baseline so only
          // checkpoints that complete afterward trigger an in-place context refresh.
          this.lastCheckpointAt = this.latestCheckpointCompletedAt();
          this.checkpointBaselineInitialized = true;
          this.turn.resumeIfRunning(threadId);
          this.subscriptions.add(
            this.chatService.markChatRead(threadId).subscribe({
              next: () => {
                if (!this.isActiveThread(requestedThreadId)) return;
                this.messageService.markAssistantMessagesRead(threadId);
                this.threadList.clearUnreadForThread(threadId);
              },
              error: () => {
                // Best-effort: thread still works if mark-read fails.
              },
            }),
          );
        },
        error: error => {
          if (!this.isActiveThread(requestedThreadId)) return;
          this._loading.set(false);
          this._error.set(error?.message ?? 'Failed to load messages');
        },
      }),
    );
  }

  /**
   * Refresh the active thread after a tab-return/focus without destroying the user's scrollback.
   * Thread metadata (name/summary) always refreshes. Messages are reconciled non-destructively:
   * messages already loaded are updated in place and anything new is appended — older loaded
   * pages and the scroll position are preserved. A full reload only happens when more than a
   * page arrived while away (a gap) AND the user is following at the bottom; a user reading
   * history is never yanked back to the present.
   *
   * While this tab is generating, the sync is deferred rather than dropped: the job poller owns
   * the list until the reply lands, and the sync runs once it settles. Post-inference phases
   * (expression, summarization) do not defer it — they can run for minutes, and the composer is
   * already unlocked for them.
   */
  syncActiveThread(nearBottom: boolean): void {
    const threadId = this.activeThreadId;
    if (!threadId) return;
    if (this.turn.replyLanding()) {
      this.deferredSync = { threadId, nearBottom };
      return;
    }
    this.deferredSync = null;

    this.subscriptions.add(
      this.chatService.getChat(threadId).subscribe({
        next: chat => {
          if (!this.isActiveThread(threadId)) return;
          this._thread.set(chat);
          this.threadList.rememberOpenedThread(chat);
        },
        error: () => {
          // Best-effort: keep showing current thread if the refetch fails.
        },
      }),
    );

    this.subscriptions.add(
      this.messageService.reconcileLatestPage(threadId, MESSAGE_LIST_PAGE_SIZE).subscribe({
        next: result => {
          if (!this.isActiveThread(threadId)) return;
          if (result.gap) {
            // More than a page arrived while away. Rebuild only if the user is following the
            // conversation; if they're reading history, leave their view exactly as it is.
            if (nearBottom) this.reloadFromLatest(threadId);
            return;
          }
          // Only newer messages were merged in, so whether older ones remain is unchanged.
          this.turn.resumeIfRunning(threadId);
          this.markActiveThreadRead(threadId);
        },
        error: () => {
          // Best-effort refresh: leave the current list intact on failure.
        },
      }),
    );
  }

  private flushDeferredSync(): void {
    const pending = this.deferredSync;
    if (!pending) return;
    this.deferredSync = null;
    if (this.isActiveThread(pending.threadId)) this.syncActiveThread(pending.nearBottom);
  }

  /** Destructive reload to the newest page (used only when a gap makes a merge unsafe). */
  private reloadFromLatest(threadId: string): void {
    this.subscriptions.add(
      this.messageService.listMessages(threadId, 1, MESSAGE_LIST_PAGE_SIZE).subscribe({
        next: response => {
          if (!this.isActiveThread(threadId)) return;
          this.olderCursor = response.next_cursor || null;
          this.hasMoreOlderMessages.set(!!this.olderCursor);
          this.turn.resumeIfRunning(threadId);
          this.markActiveThreadRead(threadId);
        },
        error: () => {
          // Best-effort: leave the current list intact on failure.
        },
      }),
    );
  }

  private markActiveThreadRead(threadId: string): void {
    this.subscriptions.add(
      this.chatService.markChatRead(threadId).subscribe({
        next: () => {
          if (!this.isActiveThread(threadId)) return;
          this.messageService.markAssistantMessagesRead(threadId);
          this.threadList.clearUnreadForThread(threadId);
        },
        error: () => {
          // Best-effort: thread still works if mark-read fails.
        },
      }),
    );
  }

  loadOlderMessages(): void {
    const threadId = this.activeThreadId;
    if (!threadId || this.loadingOlderMessages() || !this.hasMoreOlderMessages() || !this.olderCursor) {
      return;
    }
    this.loadingOlderMessages.set(true);
    this.messageService
      .listMessages(threadId, 1, MESSAGE_LIST_PAGE_SIZE, undefined, this.olderCursor)
      .pipe(finalize(() => this.loadingOlderMessages.set(false)))
      .subscribe({
        next: response => {
          if (!this.isActiveThread(threadId)) {
            return;
          }
          this.olderCursor = response.next_cursor || null;
          this.hasMoreOlderMessages.set(!!this.olderCursor);
        },
        error: () => {
          if (!this.isActiveThread(threadId)) {
            return;
          }
        },
      });
  }

  /**
   * Load successive older batches until `messageId` is present in the list, or there is nothing
   * older left / a batch cap is hit. Resolves to whether the message is now loaded. Powers jumping
   * to a bookmark that lives on an older, not-yet-loaded batch.
   *
   * Uses the larger jump batch and keyset cursor so a far-back target resolves in a handful of
   * roundtrips instead of dozens of small pages. The cap is on *batches*, not messages, so with a
   * 200-message batch it still reaches thousands of messages back.
   */
  loadOlderMessagesUntil(messageId: string, maxBatches = 40): Promise<boolean> {
    const threadId = this.activeThreadId;
    const isLoaded = () => this.messages().some(m => m.id === messageId);
    if (!threadId || isLoaded()) {
      return Promise.resolve(isLoaded());
    }
    return new Promise<boolean>(resolve => {
      let remaining = maxBatches;
      const step = (): void => {
        if (isLoaded()) {
          resolve(true);
          return;
        }
        if (!this.hasMoreOlderMessages() || !this.olderCursor || remaining-- <= 0) {
          resolve(isLoaded());
          return;
        }
        this.loadingOlderMessages.set(true);
        this.messageService
          .listMessages(threadId, 1, MESSAGE_JUMP_PAGE_SIZE, undefined, this.olderCursor)
          .pipe(finalize(() => this.loadingOlderMessages.set(false)))
          .subscribe({
            next: response => {
              if (!this.isActiveThread(threadId)) {
                resolve(false);
                return;
              }
              this.olderCursor = response.next_cursor || null;
              this.hasMoreOlderMessages.set(!!this.olderCursor);
              step();
            },
            error: () => resolve(isLoaded()),
          });
      };
      step();
    });
  }

  /** Stores the active thread's draft: what comes back when the thread is reopened. */
  private storeDraft(threadId: string, draft: string): void {
    this.storedDraft = draft;
    if (draft.trim()) {
      this.draftService.saveDraft(threadId, draft);
    } else {
      this.draftService.clearDraft(threadId);
    }
  }

  /**
   * Stores typing the autosave has not reached yet; call before leaving a thread. An unchanged
   * draft is left alone, since another tab may have stored a newer one.
   */
  private flushDraft(): void {
    if (this.autosaveTimer) {
      clearTimeout(this.autosaveTimer);
      this.autosaveTimer = null;
    }
    const draft = untracked(this.draft);
    if (this.activeThreadId && draft !== this.storedDraft) this.storeDraft(this.activeThreadId, draft);
  }

  clearActive(): void {
    this.flushDraft();
    this.turn.reset();
    this.deferredSync = null;
    this.activeThreadId = null;
    this.olderCursor = null;
    this.hasMoreOlderMessages.set(false);
    this.loadingOlderMessages.set(false);
    this._thread.set(null);
    this._model.set(null);
    this.messageService.setCurrentChatId(null);
    this.messageService.clearMessages();
    this.draft.set('');
  }

  async createThread(opts: { personalityId?: string; modelId?: string } = {}): Promise<Chat> {
    const chat = await firstValueFrom(
      this.chatService.createChat({
        name: DEFAULT_THREAD_NAME,
        personality_id: opts.personalityId,
        model_id: opts.modelId,
      }),
    );
    this.chatService.setLastChatId(chat.id);
    return chat;
  }

  /**
   * Posts the user's message. `options.contextPrefix` (e.g. the attached-thread reference
   * block) is prepended to the payload only: drafts are saved/restored from the user's own
   * text, so a failed send never writes the prefix into the composer or localStorage.
   */
  async sendMessage(
    text: string,
    attachments: readonly PendingFileAttachment[] = [],
    rituals: readonly Ritual[] = [],
    options: ChatSendMessageOptions = {},
  ): Promise<ChatSendMessageResult> {
    const chat = this._thread();
    const message = text.trim();
    // `_thread` still holds the previous thread until the new one's getChat resolves; never
    // let a send in that window post to the thread the user just navigated away from.
    if (!chat || !this.isActiveThread(chat.id) || !message) {
      return { status: 'skipped' };
    }
    if (this.isGenerating()) {
      // Mid-turn, a text message goes to the running turn as a follow-up (ADR 0x042); files wait.
      if (!this.canSteer() || attachments.length > 0) return { status: 'skipped' };
      return this.sendFollowUp(chat.id, message, options);
    }

    this.turn.beginSend();
    this.draft.set('');
    this.storeDraft(chat.id, '');

    const ritualPayload = rituals.length ? [...rituals] : undefined;

    let response;
    try {
      response = await firstValueFrom(
        this.messageService.sendMessage(chat.id, {
          message: `${options.contextPrefix ?? ''}${message}`,
          origin: 'User',
          attachments: toUploadedAttachments(attachments),
          rituals: ritualPayload,
        }),
      );
    } catch (error) {
      // The composer stays editable while the POST is in flight, so the user may have started
      // the next message already; put the failed text back in front of it rather than over it.
      const typedAhead = this.isActiveThread(chat.id) ? this.draft() : (this.draftService.getDraft(chat.id)?.message ?? '');
      const restored = restoreFailedSend(message, typedAhead);
      this.draftService.saveDraft(chat.id, restored);
      if (!isHttpErrorResponse(error)) {
        console.warn('[chat.sendMessage] send failed with non-HTTP error', error);
      }
      if (!this.isActiveThread(chat.id)) {
        // The user switched threads while the POST was in flight; the unsent text is kept as
        // that thread's saved draft and must not surface in the now-active thread's composer.
        return { status: 'failed', error };
      }
      this.turn.sendFailed();
      this.draft.set(restored);
      this._error.set(apiErrorMessage(error, 'Failed to send message'));
      return { status: 'failed', error };
    }

    if (!this.isActiveThread(chat.id)) {
      // Switched threads mid-POST: the turn belongs to the previous thread, whose job is picked
      // up by the turn's resume-on-entry when the user returns. Leave the active thread alone.
      return { status: 'sent' };
    }
    this._error.set(null);
    this.turn.sendAccepted(chat.id, response.id, response.job_id);
    return { status: 'sent' };
  }

  /** Shows an error about the chat that did not come from a request this service made. */
  reportError(message: string): void {
    this._error.set(message);
  }

  /**
   * Sends a document comment that mentioned the agent as a message (ADR 0x046): its text is the
   * comment's, and the composer's draft is left as it is. While a turn runs it is a follow-up to it.
   */
  async sendComment(chatId: string, text: string, comment: CommentMessage, ref: CommentRef): Promise<ChatSendMessageResult> {
    const chat = this._thread();
    const message = text.trim();
    if (!message) return { status: 'skipped' };
    // Posted in a chat that is no longer the one shown: sent there, without this chat's turn state.
    if (!chat || chat.id !== chatId || !this.isActiveThread(chatId)) {
      try {
        await firstValueFrom(this.messageService.sendMessage(chatId, { message, origin: 'User', comment }, ref));
        return { status: 'sent' };
      } catch (error) {
        return { status: 'failed', error };
      }
    }
    const steer = this.isGenerating();
    if (!steer) this.turn.beginSend();
    let response;
    try {
      response = await firstValueFrom(
        this.messageService.sendMessage(chat.id, { message, origin: 'User', comment, ...(steer ? { steer: true } : {}) }, ref),
      );
    } catch (error) {
      if (!this.isActiveThread(chat.id)) return { status: 'failed', error };
      if (!steer) this.turn.sendFailed();
      this._error.set(apiErrorMessage(error, 'Could not send the comment to the agent'));
      return { status: 'failed', error };
    }
    if (!this.isActiveThread(chat.id)) return { status: 'sent' };
    this._error.set(null);
    if (!steer) this.turn.sendAccepted(chat.id, response.id, response.job_id);
    return { status: 'sent' };
  }

  /**
   * Sends a follow-up while the user's turn runs (ADR 0x042). It is saved and shown like any
   * message; the running turn reads it at its next step, or, if that turn finishes first, it runs
   * as the next turn (picked up by the active-turn watch). The running turn stays the one followed.
   */
  private async sendFollowUp(chatId: string, message: string, options: ChatSendMessageOptions): Promise<ChatSendMessageResult> {
    this.draft.set('');
    this.storeDraft(chatId, '');
    try {
      await firstValueFrom(
        this.messageService.sendMessage(chatId, {
          message: `${options.contextPrefix ?? ''}${message}`,
          origin: 'User',
          steer: true,
        }),
      );
    } catch (error) {
      const typedAhead = this.isActiveThread(chatId) ? this.draft() : (this.draftService.getDraft(chatId)?.message ?? '');
      const restored = restoreFailedSend(message, typedAhead);
      this.draftService.saveDraft(chatId, restored);
      if (!this.isActiveThread(chatId)) return { status: 'failed', error };
      this.draft.set(restored);
      this._error.set(apiErrorMessage(error, 'Failed to send message'));
      return { status: 'failed', error };
    }
    if (this.isActiveThread(chatId)) this._error.set(null);
    return { status: 'sent' };
  }

  async retryUserMessage(message: ChatMessage): Promise<void> {
    const chat = this._thread();
    if (!chat || !this.isActiveThread(chat.id) || message.origin !== 'User' || this.isGenerating()) return;

    this.turn.beginRetry(message.id);
    this._error.set(null);
    try {
      const response = await firstValueFrom(this.messageService.retryUserMessage(chat.id, message.id));
      if (this.isActiveThread(chat.id)) this.turn.sendAccepted(chat.id, message.id, response.job_id);
    } catch (error) {
      if (!this.isActiveThread(chat.id)) return;
      this.turn.sendFailed();
      this._error.set(apiErrorMessage(error, 'Retry failed'));
    }
  }

  startAssistantJobPolling(jobId: string, chatId: string): void {
    this.turn.startPolling(jobId, chatId);
  }

  cancelStreaming(): void {
    this.turn.cancelStreaming();
  }

  cancelGeneration(): void {
    this.turn.cancelGeneration();
  }

  /**
   * Sends the answer to the question the in-flight turn is waiting on (ADR 0x042). The card hides
   * at once; on failure it comes back and the error is shown (a 409 means the turn stopped
   * waiting: it expired, was answered in another tab, or the turn ended).
   */
  answerPrompt(promptId: string, response: AgentPromptResponse): void {
    const threadId = this.activeThreadId;
    if (!threadId) return;
    this.turn.markPromptAnswered(promptId, true);
    this.subscriptions.add(
      this.messageService
        .answerPrompt(threadId, promptId, response)
        .pipe(take(1))
        .subscribe({
          error: err => {
            if (!this.isActiveThread(threadId)) return;
            if (err?.status === 409) {
              this._error.set('That question is no longer waiting for an answer.');
              return;
            }
            this.turn.markPromptAnswered(promptId, false);
            this._error.set(apiErrorMessage(err, 'Failed to send your answer'));
          },
        }),
    );
  }

  /** Refetches the active thread's metadata (name, model, personality) without touching messages. */
  private refreshThread(threadId: string): void {
    this.subscriptions.add(
      this.chatService
        .getChat(threadId)
        .pipe(take(1))
        .subscribe({
          next: chat => {
            if (!this.isActiveThread(threadId)) return;
            this._thread.set(chat);
            this.threadList.rememberOpenedThread(chat);
          },
          error: () => {
            // Best-effort: the next focus sync catches up.
          },
        }),
    );
  }

  /**
   * Switches the active thread's model. `_model` is only an overlay for the duration of the PATCH,
   * so a thread refetch that lands mid-request cannot flicker the picker back; once the PATCH
   * settles the thread's own model_id is the truth again. Keeping the overlay afterwards (as this
   * used to) pinned the picker to the user's last pick, hiding later server-side changes such as
   * a mode switch that moves the thread to its recommended model.
   */
  setModel(model: Model): void {
    const chat = this._thread();
    if (!chat) {
      this._model.set(model);
      return;
    }
    // `_thread` still holds the previous thread until the next one's getChat resolves; a pick in
    // that window must not be written onto the thread the user just left.
    if (!this.isActiveThread(chat.id)) return;
    const previousModel = this._model();
    const previousThread = { ...chat };
    const requestChatId = chat.id;
    const requestModelId = model.id;
    this._model.set(model);
    this._thread.set({
      ...chat,
      model_id: model.id,
      model_name: model.name,
    });
    this.subscriptions.add(
      this.chatService
        .patchChat(chat.id, { model_id: model.id })
        .pipe(take(1))
        .subscribe({
          next: updated => {
            if (this._thread()?.id !== requestChatId || this._model()?.id !== requestModelId) {
              return;
            }
            this._thread.set({
              ...updated,
              model_id: updated.model_id ?? model.id,
              model_name: updated.model_name ?? model.name,
            });
            this._model.set(null);
          },
          error: (error: unknown) => {
            if (this._thread()?.id !== requestChatId || this._model()?.id !== requestModelId) {
              return;
            }
            this._thread.set(previousThread);
            this._model.set(previousModel);
            this._error.set('Failed to update model. Please try again.');
          },
        }),
    );
  }

  /** Changes the active thread's own reasoning effort; null clears it, so turns inherit it again. */
  setReasoningEffort(effort: ReasoningEffort | null): void {
    this.setTurnSettings({ reasoning_effort: effort });
  }

  /** Changes the active thread's own agent loop; null clears it, so turns inherit it again. */
  setAgentLoop(loop: AgentLoop | null): void {
    this.setTurnSettings({ agent_loop: loop });
  }

  /**
   * Changes the active thread's own context depth (ADR 0x056); null clears it, so turns inherit
   * the personality's again. Optimistic like setTurnSettings: a failure reverts only if nothing
   * changed the value since.
   */
  setContextDepth(depth: ContextDepth | null): void {
    const chat = this._thread();
    if (!chat || !this.isActiveThread(chat.id)) return;
    const previous = chat.context_depth ?? null;
    if (previous === depth) return;
    this._thread.set({ ...chat, context_depth: depth });
    this.subscriptions.add(
      this.chatService
        .patchChat(chat.id, { context_depth: depth ?? '' })
        .pipe(take(1))
        .subscribe({
          next: updated => {
            const current = this._thread();
            if (!current || current.id !== chat.id) return;
            this._thread.set({
              ...updated,
              reasoning_effort: current.reasoning_effort ?? null,
              agent_loop: current.agent_loop ?? null,
              context_depth: current.context_depth ?? null,
            });
          },
          error: (err: unknown) => {
            const current = this._thread();
            if (!current || current.id !== chat.id) return;
            if ((current.context_depth ?? null) === depth) this._thread.set({ ...current, context_depth: previous });
            this._error.set(apiErrorMessage(err, 'Failed to update thread settings. Please try again.'));
          },
        }),
    );
  }

  /**
   * Optimistically writes thread turn settings (ADR 0x026) and PATCHes them, like setModel.
   *
   * Pattern: (1) apply the values to the local thread straight away, (2) PATCH only the keys that
   * actually changed, (3) on success adopt the server's thread but keep the local turn-setting
   * values, which already hold this change and any sent after it, (4) on error revert only the
   * keys whose local value still matches what this call set, so a later change is never undone
   * by an earlier request failing.
   */
  private setTurnSettings(values: TurnSettingsPatch): void {
    const requested = TURN_SETTING_KEYS.filter(key => key in values);
    if (requested.length === 0) {
      if (isDevMode()) console.error('ChatSessionService.setTurnSettings called with no turn settings');
      return;
    }
    const chat = this._thread();
    if (!chat || !this.isActiveThread(chat.id)) return;
    const keys = requested.filter(key => (chat[key] ?? null) !== (values[key] ?? null));
    if (keys.length === 0) return;
    const patch: PatchChatRequest = {};
    const previous: TurnSettingValues = {};
    const optimistic: Chat = { ...chat };
    for (const key of keys) {
      if (key === 'reasoning_effort') {
        previous.reasoning_effort = chat.reasoning_effort ?? null;
        optimistic.reasoning_effort = values.reasoning_effort ?? null;
        patch.reasoning_effort = values.reasoning_effort ?? '';
      } else {
        previous.agent_loop = chat.agent_loop ?? null;
        optimistic.agent_loop = values.agent_loop ?? null;
        patch.agent_loop = values.agent_loop ?? '';
      }
    }
    this._thread.set(optimistic);
    this.subscriptions.add(
      this.chatService
        .patchChat(chat.id, patch)
        .pipe(take(1))
        .subscribe({
          next: updated => {
            const current = this._thread();
            if (!current || current.id !== chat.id) return;
            this._thread.set({
              ...updated,
              reasoning_effort: current.reasoning_effort ?? null,
              agent_loop: current.agent_loop ?? null,
              context_depth: current.context_depth ?? null,
            });
          },
          error: (err: unknown) => {
            const current = this._thread();
            if (!current || current.id !== chat.id) return;
            const reverted: Chat = { ...current };
            for (const key of keys) {
              if ((current[key] ?? null) !== (optimistic[key] ?? null)) continue;
              if (key === 'reasoning_effort') reverted.reasoning_effort = previous.reasoning_effort;
              else reverted.agent_loop = previous.agent_loop;
            }
            this._thread.set(reverted);
            this._error.set(apiErrorMessage(err, 'Failed to update thread settings. Please try again.'));
          },
        }),
    );
  }

  setPersonality(id: string | null): void {
    const chat = this._thread();
    if (!chat || !this.isActiveThread(chat.id)) return;
    this.subscriptions.add(
      this.chatService.patchChat(chat.id, { personality_id: id ?? undefined }).subscribe({
        next: updated => {
          if (!this.isActiveThread(chat.id)) return;
          this._thread.set(updated);
        },
        error: err => {
          if (!this.isActiveThread(chat.id)) return;
          this._error.set(apiErrorMessage(err, 'Failed to update personality'));
        },
      }),
    );
  }

  /**
   * Adopts a newer server copy of the active thread that was saved outside this service (the
   * context panel's sandbox setting), so later optimistic updates don't start from stale state.
   */
  adoptThreadUpdate(updated: Chat): void {
    if (!this.isActiveThread(updated.id)) return;
    this._thread.set(updated);
  }

  /** Pins a generation mode on the thread, or clears to Auto when moodId is null. */
  setActiveMood(moodId: string | null): void {
    const chat = this._thread();
    if (!chat || !this.isActiveThread(chat.id)) return;
    const patch = moodId === null ? { clear_active_mood: true } : { active_mood_id: moodId, is_auto_mood: false };
    this.subscriptions.add(
      this.chatService.patchChat(chat.id, patch).subscribe({
        next: updated => {
          if (!this.isActiveThread(chat.id)) return;
          this._error.set(null);
          this._thread.set(updated);
        },
        error: err => {
          if (!this.isActiveThread(chat.id)) return;
          this._error.set(apiErrorMessage(err, 'Failed to update mode'));
        },
      }),
    );
  }

  setThreadName(name: string): void {
    const chat = this._thread();
    const trimmedName = name.trim();
    if (!chat || !this.isActiveThread(chat.id) || !trimmedName || trimmedName === chat.name) return;
    this.subscriptions.add(
      this.chatService.patchChat(chat.id, { name: trimmedName }).subscribe({
        next: updated => {
          if (!this.isActiveThread(chat.id)) return;
          this._thread.set(updated);
        },
      }),
    );
  }

  getDisplayMessage(message: ChatMessage): string {
    return this.streamingService.getDisplayMessage(message);
  }

  getDisplayRevision(): number {
    return this.streamingService.getDisplayRevision();
  }

  ngOnDestroy(): void {
    this.flushDraft();
    this.turn.dispose();
    this.subscriptions.unsubscribe();
    this.streamingService.destroy();
  }

  /**
   * Bumps the checkpoint token when a newer post-turn checkpoint appears after the
   * thread's initial load — i.e. a background scratchpad/summary update just landed.
   */
  private maybeBumpCheckpointToken(): void {
    if (!this.checkpointBaselineInitialized) return;
    const latest = this.latestCheckpointCompletedAt();
    if (latest && latest > this.lastCheckpointAt) {
      this.lastCheckpointAt = latest;
      this._contextCheckpointToken.update(n => n + 1);
    }
  }

  private isActiveThread(threadId: string): boolean {
    return this.activeThreadId === threadId;
  }
}

function toUploadedAttachments(attachments: readonly PendingFileAttachment[]): FileAttachment[] | undefined {
  const uploaded = attachments.map(item => item.attachment).filter((attachment): attachment is FileAttachment => attachment !== undefined);
  return uploaded.length ? uploaded : undefined;
}

/** The failed message, followed by anything typed after it was sent. */
function restoreFailedSend(failed: string, typedAhead: string): string {
  return typedAhead.trim() ? `${failed}\n\n${typedAhead}` : failed;
}
