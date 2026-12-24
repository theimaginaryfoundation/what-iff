import { Signal, computed, signal } from '@angular/core';
import { Subscription, finalize, interval } from 'rxjs';
import { take } from 'rxjs/operators';

import { ChatStreamingService } from '../../core/services/chat-streaming.service';
import { JobService } from '../../core/services/job.service';
import { MessageService } from '../../core/services/message.service';
import { ChatMessage, JobRun } from '../../core/models/message.model';
import {
  AgentPrompt,
  CHAT_TURN_WAITING_STATES,
  ChatTurnAdvancedProgress,
  ChatTurnProgress,
  ChatTurnToolCall,
  ChatTurnWaiting,
  Job,
} from '../../core/models/job.model';
import { apiErrorMessage } from '../../core/utils/api-error.helpers';
import { CHAT_JOB_POLL_INTERVAL_MS, CHAT_PENDING_ASSISTANT_MESSAGE_ID } from './chat.constants';
import { normalizePlanItems } from './helpers/agent-run.helpers';
import { ChatSendGate } from './services/chat-send-gate';

export interface AssistantTurnDeps {
  jobService: JobService;
  messageService: MessageService;
  streamingService: ChatStreamingService;
  sendGate: ChatSendGate;
  /** The thread the session is showing; every write is scoped to the turn's own thread. */
  activeThreadId: () => string | null;
  reportError: (message: string) => void;
  /**
   * Called once a polled job ends (complete, failed or cancelled, post-inference phases included)
   * while its thread is still the active one. The turn may have changed the thread server-side
   * (generated title, a mode switch that moved it to the mode's recommended model), and nothing
   * else refetches it until the tab next regains focus.
   */
  onJobSettled?: (chatId: string) => void;
  /**
   * Watch the active thread for turns this tab did not start (a scheduled job's run, a webhook,
   * another tab) every this many ms; omitted, a running turn is only picked up on thread entry
   * and tab-return syncs (ADR 0x039). The watch lives as long as the turn: dispose() ends it.
   */
  watchIntervalMs?: number;
  /** Whether a watch tick may ask now: the tab is visible and the thread has loaded. */
  canWatch?: () => boolean;
  /**
   * Called when the active turn's job carries a speech track: the chat reads replies aloud as they
   * arrive, and the reply can be claimed and heard as it streams (ADR 0x052 §9).
   */
  onSpeechTrack?: (chatId: string, trackId: string, messageId: string | null) => void;
}

/**
 * A chat-keyed run being followed in the open thread (ADR 0x039): a scheduled job's run, a webhook
 * background run or the onboarding welcome. It answers no saved user message, so its reply is told
 * apart by position: the first assistant message after the message that was newest when the run
 * was picked up (null when the thread was empty).
 */
export interface FollowedJobRun {
  afterMessageId: string | null;
  /**
   * The agent job the run is for (ADR 0x040), from the active-job lookup or its ticket. Only a
   * scheduled job's run has one, and only that one is shown as a job's: the others are followed
   * as a plain pending reply.
   */
  job: JobRun | null;
}

/**
 * The active thread's in-flight assistant turn: the chat job being polled, its phase and cancel
 * intent, the pending-assistant draft streamed from its deltas, and the local typing animation.
 *
 * Owned by ChatSessionService, which decides *when* a turn starts (send, retry, resume on thread
 * entry) and resets it on every thread switch. The pending-assistant slot, streaming id and
 * expectation flags here are shared across threads, so every async write is guarded by the
 * thread the job belongs to (#144).
 */
export class AssistantTurn {
  /** Stand-in job id between a send's POST and its job id coming back. */
  private static readonly PENDING_SEND_JOB_ID = 'pending-send';

  /** Set while an async chat job is being polled (typing placeholder; send is still allowed). */
  private readonly _activeChatJobId = signal<string | null>(null);
  /** Tracks explicit user-initiated cancel intent for an in-flight job id. */
  private readonly _cancelRequestedJobId = signal<string | null>(null);
  /** Latest observed status of the in-flight chat job (null until the first poll snapshot). */
  private readonly _activeJobPhase = signal<Job['status'] | null>(null);
  private readonly _streamingMessageId = signal<string | null>(null);
  private readonly _pendingAssistantDraftText = signal('');
  private readonly _liveToolCalls = signal<readonly ChatTurnToolCall[]>([]);
  private readonly _waitingOn = signal<ChatTurnWaiting | null>(null);
  private readonly _advancedProgress = signal<ChatTurnAdvancedProgress | null>(null);
  private readonly _pendingPrompt = signal<AgentPrompt | null>(null);
  /** Prompts answered from this tab, hidden until the job's progress stops showing them. */
  private readonly answeredPromptIds = new Set<string>();
  private readonly _jobRun = signal<FollowedJobRun | null>(null);
  /** Live model reasoning for the pending reply; replaced wholesale on each job snapshot. */
  private readonly _pendingAssistantDraftReasoning = signal('');

  private expectingAssistantResponse = false;
  private expectedAssistantAfterUserMessageId: string | null = null;
  private readonly jobRenderedDeltaIndex = new Map<string, number>();
  /**
   * Resume lookups, user-turn backfills and cancel requests; lives as long as the owning
   * session. These are one-shot HTTP calls: RxJS removes a child from this container when it
   * completes, so repeated resumes don't accumulate. Only requests still in flight are held.
   */
  private readonly subscriptions = new Subscription();
  /**
   * Job polls owned by the active thread. Torn down on every thread switch: a slow turn for
   * the previous thread (e.g. an imported thread stalled behind the rehydration gate) must not
   * keep writing its draft deltas / completion into the single pending-assistant slot, which
   * the newly active thread renders as its own reply (#144). Returning to the thread resumes
   * polling via resumeIfRunning.
   */
  private jobSubscriptions = new Subscription();

  readonly streamingMessageId: Signal<string | null> = this._streamingMessageId.asReadonly();
  readonly isStreaming = computed(() => this._streamingMessageId() !== null);
  readonly pendingAssistantDraftText = this._pendingAssistantDraftText.asReadonly();
  /** The active job's tool calls so far (live timeline from Job.progress); empty when idle. */
  readonly liveToolCalls = this._liveToolCalls.asReadonly();
  /** Why the active turn has not started: queued behind an earlier turn in the chat; null otherwise. */
  readonly waitingOn = this._waitingOn.asReadonly();
  /** An Advanced turn's current step and plan (ADR 0x026); null on Standard turns and when idle. */
  readonly advancedProgress = this._advancedProgress.asReadonly();
  /** The question the in-flight turn is waiting on the person to answer (ADR 0x042); null otherwise. */
  readonly pendingPrompt = this._pendingPrompt.asReadonly();
  readonly pendingAssistantDraftReasoning = this._pendingAssistantDraftReasoning.asReadonly();
  /** The chat-keyed run being followed, when the in-flight turn is one (not a reply to the user); null otherwise. */
  readonly jobRun = this._jobRun.asReadonly();
  /** True while the in-flight turn is a scheduled job's run, so the turn being generated is not the user's. */
  readonly jobRunActive = computed(() => !!this._jobRun()?.job && this.inferenceGenerating());
  /** True while a chat_message job is in flight (after send) but not yet finished. */
  readonly jobPending = computed(() => this._activeChatJobId() !== null);
  /**
   * True only while *core inference* is still running. Once the job reaches
   * inference_complete, the assistant reply is fully available and the post-inference
   * phases (expression pick, conversation summarization) continue in the background —
   * they must not keep the stop button up or the composer locked.
   */
  private readonly inferenceGenerating = computed(() => this.jobPending() && !isPostInferencePhase(this._activeJobPhase()));
  private readonly cancellationPending = computed(() => {
    const activeJobId = this._activeChatJobId();
    return !!activeJobId && activeJobId === this._cancelRequestedJobId();
  });
  /**
   * True while a send would reach the running turn as a follow-up (ADR 0x042): the user's own turn
   * is mid-inference with its job known (not a scheduled job's run, not a send still in flight,
   * not being stopped).
   */
  readonly canSteer = computed(() => {
    const jobId = this._activeChatJobId();
    return (
      this.inferenceGenerating() && !this.cancellationPending() && !this._jobRun() && !!jobId && jobId !== AssistantTurn.PENDING_SEND_JOB_ID
    );
  });
  /** True while the assistant is generating (core inference pending and/or UI streaming). */
  readonly isGenerating = computed(() => (this.inferenceGenerating() && !this.cancellationPending()) || this.isStreaming());
  /**
   * True while this turn's reply is still landing: core inference running (including while a
   * cancel winds down) or the reply animating in. Post-inference phases don't count. The session
   * holds tab-return syncs and resume lookups while this is true; it is not a generic busy flag.
   */
  readonly replyLanding = computed(() => this.inferenceGenerating() || this.isStreaming());

  constructor(private readonly deps: AssistantTurnDeps) {
    deps.streamingService.setCompletionCallback(messageId => {
      if (this._streamingMessageId() === messageId) {
        this._streamingMessageId.set(null);
      }
    });
    this.subscriptions.add(deps.messageService.messages$.subscribe(messages => this.maybeStreamLatestAssistant(messages)));
    if (deps.watchIntervalMs) {
      this.subscriptions.add(
        interval(deps.watchIntervalMs).subscribe(() => {
          const threadId = deps.activeThreadId();
          if (threadId && (deps.canWatch?.() ?? true)) this.resumeIfRunning(threadId);
        }),
      );
    }
  }

  /** Forget the turn on a thread switch. Its server-side job keeps running. */
  reset(): void {
    this.stopPolling();
    this._pendingAssistantDraftText.set('');
    this._pendingAssistantDraftReasoning.set('');
    this.deps.streamingService.clearMessageState(CHAT_PENDING_ASSISTANT_MESSAGE_ID);
    this.expectedAssistantAfterUserMessageId = null;
    this.expectingAssistantResponse = false;
    this.jobRenderedDeltaIndex.clear();
    this._activeChatJobId.set(null);
    this._activeJobPhase.set(null);
    this._cancelRequestedJobId.set(null);
    this._streamingMessageId.set(null);
    this._jobRun.set(null);
    this.clearLiveProgress();
  }

  dispose(): void {
    this.jobSubscriptions.unsubscribe();
    this.subscriptions.unsubscribe();
  }

  /** A send's POST is in flight: show the typing placeholder before the job id is known. */
  beginSend(): void {
    this.expectingAssistantResponse = true;
    this._cancelRequestedJobId.set(null);
    this._activeChatJobId.set(AssistantTurn.PENDING_SEND_JOB_ID);
    // The previous turn may still be in its post-reply phases; its phase says nothing about this one.
    this._activeJobPhase.set(null);
    this._jobRun.set(null);
    // The placeholder shows from here; it must not carry the previous turn's tool rows.
    this.clearLiveProgress();
  }

  sendFailed(): void {
    this.expectingAssistantResponse = false;
    this._activeChatJobId.set(null);
    this.expectedAssistantAfterUserMessageId = null;
  }

  /** The send's or retry's POST landed on the active thread: follow its job, honouring a stop pressed mid-POST. */
  sendAccepted(chatId: string, userMessageId: string, jobId: string | undefined): void {
    this.expectedAssistantAfterUserMessageId = userMessageId;
    if (jobId) {
      this.startPolling(jobId, chatId);
      if (this._cancelRequestedJobId() === AssistantTurn.PENDING_SEND_JOB_ID) {
        this._cancelRequestedJobId.set(jobId);
        this.requestCancelForJob(jobId);
      }
    } else {
      this._activeChatJobId.set(null);
      this._cancelRequestedJobId.set(null);
    }
  }

  /** A retry's POST is in flight. Settled by sendAccepted or sendFailed, like a send. */
  beginRetry(userMessageId: string): void {
    this.beginSend();
    this.expectedAssistantAfterUserMessageId = userMessageId;
  }

  cancelStreaming(): void {
    this.cancelStreamingWithOptions({ clearPendingDraft: true });
  }

  cancelGeneration(): void {
    const activeJobId = this._activeChatJobId();
    if (!activeJobId) {
      // Rare but possible during UI transitions: streaming may still be active
      // after job bookkeeping has already been cleared.
      this.cancelStreaming();
      return;
    }
    this._cancelRequestedJobId.set(activeJobId);
    if (activeJobId !== AssistantTurn.PENDING_SEND_JOB_ID) {
      this.requestCancelForJob(activeJobId);
    }
    // Stop local typing animation immediately, but preserve visible partial draft
    // until terminal cancel reconciliation arrives from polling.
    this.cancelStreamingWithOptions({ clearPendingDraft: false });
  }

  startPolling(jobId: string, chatId: string): void {
    const { jobService, streamingService, sendGate } = this.deps;
    if (!jobId || !this.isActiveThread(chatId)) return;
    if (jobService.isJobBeingPolled(jobId)) {
      // A retry can be answered with a job already followed here: its poll takes over from the POST.
      if (this._activeChatJobId() === AssistantTurn.PENDING_SEND_JOB_ID) this._activeChatJobId.set(jobId);
      return;
    }
    this.expectingAssistantResponse = true;
    this._activeChatJobId.set(jobId);
    this._activeJobPhase.set(null);
    this._jobRun.set(null);
    this.clearLiveProgress();
    if (this._cancelRequestedJobId() !== jobId) {
      this._pendingAssistantDraftText.set('');
      this._pendingAssistantDraftReasoning.set('');
      streamingService.clearMessageState(CHAT_PENDING_ASSISTANT_MESSAGE_ID);
    }
    this.jobRenderedDeltaIndex.set(jobId, 0);
    // Every write below is scoped to the thread this job belongs to: the pending-assistant
    // slot, streaming id and expectation flags are shared across threads.
    this.jobSubscriptions.add(
      jobService
        .pollJob(jobId, chatId, CHAT_JOB_POLL_INTERVAL_MS)
        .pipe(
          finalize(() => {
            this.jobRenderedDeltaIndex.delete(jobId);
            if (!this.isActiveThread(chatId)) return;
            // A job superseded while in its post-inference phases (a newer turn was sent or
            // resumed) no longer owns the pending-assistant slot; leave the newer draft alone.
            if (this._activeChatJobId() !== jobId) return;
            this.finishPendingDraftStream(this._cancelRequestedJobId() !== jobId);
          }),
          finalize(() => {
            sendGate.refresh();
            if (!this.isActiveThread(chatId)) return;
            this.deps.onJobSettled?.(chatId);
            if (this._activeChatJobId() === jobId) {
              this.clearLiveProgress();
              this._activeChatJobId.set(null);
              this._activeJobPhase.set(null);
              this._jobRun.set(null);
              // Left alone when a newer turn has taken over: it is still waiting for its reply.
              this.expectingAssistantResponse = false;
              this.expectedAssistantAfterUserMessageId = null;
            }
            if (this._cancelRequestedJobId() === jobId) {
              this._cancelRequestedJobId.set(null);
            }
          }),
        )
        .subscribe({
          next: job => {
            if (!this.isActiveThread(chatId)) return;
            this.handleJobProgressSnapshot(job);
          },
          error: err => {
            if (!this.isActiveThread(chatId)) return;
            this.deps.reportError(apiErrorMessage(err, 'Failed to process message'));
          },
        }),
    );
  }

  /**
   * Picks a running turn back up when the user (re)enters a thread: switching back from another
   * thread, a refresh, or a tab-focus sync, and on each watch tick. Job polls are scoped to the
   * active thread (#144), so this is the only way a turn that kept running while the user was
   * elsewhere, or that this tab did not start (a scheduled job's run), gets its typing placeholder
   * and streaming. The server is asked for the thread's active job directly rather than inferring
   * an "unanswered" user turn from the loaded page.
   */
  resumeIfRunning(threadId: string): void {
    // A job still in its post-inference phases doesn't block picking up a newer turn (e.g. one
    // sent from another tab); startPolling skips a job that is already being polled.
    if (!this.isActiveThread(threadId) || this.replyLanding()) return;
    this.subscriptions.add(
      this.deps.jobService.getActiveChatJob(threadId).subscribe({
        next: active => {
          if (!this.isActiveThread(threadId) || !active?.job_id) return;
          if (isTerminalJobStatus(active.status)) return;
          // The user sent something while the lookup was out: that turn is the one being followed.
          if (this.replyLanding()) return;
          // Already followed by this turn (polls are per tab and torn down on a thread switch, and
          // followJobRun marks a job's run in the same step that starts its poll): nothing to do.
          if (this.deps.jobService.isJobBeingPolled(active.job_id)) return;
          if (active.job_type === 'agent_job_run' && !active.message_id && !isPostInferencePhase(active.status)) {
            this.followJobRun(threadId, active.job_id, active.job_run ?? null);
            return;
          }
          if (active.message_id) this.ensureUserTurnLoaded(threadId, active.message_id);
          this.startPolling(active.job_id, threadId);
        },
        error: () => {
          // Best-effort: the thread still renders; a later sync can resume.
        },
      }),
    );
  }

  /**
   * Follows a chat-keyed run that is still generating (ADR 0x039): polled like a user's turn, its
   * reply placed after the newest message loaded now. One picked up only after it replied is polled
   * as a plain turn instead (resumeIfRunning), since its reply may already be loaded. job is the
   * agent job a scheduled run is for, null for any other run.
   */
  private followJobRun(threadId: string, jobId: string, job: JobRun | null): void {
    this.subscriptions.add(
      this.deps.messageService.messages$.pipe(take(1)).subscribe(messages => {
        if (!this.isActiveThread(threadId)) return;
        this.startPolling(jobId, threadId);
        if (this._activeChatJobId() !== jobId) return;
        // An empty thread has no anchor (null): then any assistant message is the run's reply.
        this._jobRun.set({ afterMessageId: messages[messages.length - 1]?.id ?? null, job });
      }),
    );
  }

  /**
   * The running turn's user message can be missing from the loaded page (e.g. it was sent from
   * another tab after this one loaded); fetch it so the typing placeholder has a turn to answer.
   */
  private ensureUserTurnLoaded(threadId: string, messageId: string): void {
    const { messageService } = this.deps;
    // Snapshot from the same stream the UI renders.
    this.subscriptions.add(
      messageService.messages$.pipe(take(1)).subscribe(messages => {
        if (messages.some(message => message.id === messageId)) return;
        this.subscriptions.add(
          messageService.getMessage(messageId).subscribe({
            next: message => {
              if (!this.isActiveThread(threadId)) return;
              messageService.addMessageToList(message);
            },
            error: () => {
              // Best-effort: polling still delivers the reply.
            },
          }),
        );
      }),
    );
  }

  private maybeStreamLatestAssistant(messages: readonly ChatMessage[]): void {
    const latest = messages[messages.length - 1];
    if (!latest || latest.origin !== 'Assistant' || !latest.message) return;
    // A job's run answers no user message: until its reply lands, the newest assistant message
    // is an earlier reply, which must neither end the run's draft nor animate again.
    const jobRun = this._jobRun();
    if (jobRun && !isAfterMessage(messages, jobRun.afterMessageId, latest.id)) return;
    if (this._pendingAssistantDraftText()) {
      this.finishPendingDraftStream();
      return;
    }
    if (!this.expectingAssistantResponse) return;
    if (!this.isAssistantForExpectedUserTurn(messages, latest.id)) return;
    this.expectingAssistantResponse = false;
    this.expectedAssistantAfterUserMessageId = null;
    this._streamingMessageId.set(latest.id);
    this.deps.streamingService.startStreaming(latest);
  }

  private isAssistantForExpectedUserTurn(messages: readonly ChatMessage[], assistantMessageId: string): boolean {
    const expectedUserId = this.expectedAssistantAfterUserMessageId;
    if (!expectedUserId) {
      return true;
    }
    if (!messages.some(message => message.id === expectedUserId)) {
      return false;
    }
    return isAfterMessage(messages, expectedUserId, assistantMessageId);
  }

  /** The job id and progress payload last applied to the live signals (null after a reset). */
  private appliedProgressKey: string | null = null;

  private handleJobProgressSnapshot(job: Job): void {
    if (!job) return;
    // Only the active job drives the generating/phase state. A prior job may still
    // be polling its post-inference phases (expression/summarization) after the
    // composer unlocked, and its late snapshots must not overwrite the new job's phase.
    if (this._activeChatJobId() === job.id) {
      this._activeJobPhase.set(job.status);
      const chatId = this.deps.activeThreadId();
      if (job.speech_track_id && chatId) this.deps.onSpeechTrack?.(chatId, job.speech_track_id, job.result_id ?? null);
      // The progress payload is rewritten only when the timeline changes, while polls come every
      // second; a long Advanced run's payload (up to 60 calls and a plan) is not re-parsed when it
      // is the same string as last time.
      const progressKey = `${job.id}\u0000${job.progress ?? ''}`;
      const run = this._jobRun();
      if (run && job.job_run && job.job_run.agent_job_id !== run.job?.agent_job_id) {
        this._jobRun.set({ ...run, job: job.job_run });
      }
      if (progressKey !== this.appliedProgressKey) {
        this.appliedProgressKey = progressKey;
        const toolCalls = parseChatTurnToolCalls(job.progress);
        if (toolCalls) this._liveToolCalls.set(toolCalls);
        this._waitingOn.set(parseChatTurnWaiting(job.progress));
        this._advancedProgress.set(parseChatTurnAdvancedProgress(job.progress));
        const prompt = inferenceRunningStatus(job.status) ? parseChatTurnPrompt(job.progress) : null;
        this._pendingPrompt.set(prompt && !this.answeredPromptIds.has(prompt.id) ? prompt : null);
      }
    }
    const cancelPendingForJob = this._cancelRequestedJobId() === job.id;
    if (cancelPendingForJob && job.status === 'cancelled') {
      this._cancelRequestedJobId.set(null);
    }
    // Reasoning is rendered from the whole array each snapshot (not a cursor like the
    // text below): the server resets it when a truncated call is retried. Only the
    // active job drives it, and a pending cancel freezes it like the text draft. Past
    // `processing` the server has already cleared the draft; keep showing the last
    // snapshot until the saved message (which carries model_reasoning) replaces it.
    const inferenceRunning = job.status === 'pending' || job.status === 'processing';
    if (this._activeChatJobId() === job.id && !cancelPendingForJob && inferenceRunning) {
      this._pendingAssistantDraftReasoning.set((job.draft_reasoning ?? []).join(''));
    }
    const draftDeltas = job.draft_deltas ?? [];
    if (draftDeltas.length === 0) return;
    const jobId = job.id;
    const renderedIdx = this.jobRenderedDeltaIndex.get(jobId) ?? 0;
    if (renderedIdx >= draftDeltas.length) return;
    // Only the active job writes the shared pending-assistant draft. A job stopped and then
    // superseded by a new send keeps polling until it reaches a terminal status, and the worker
    // may stream a little more before it honours the cancel: that text belongs to its own saved
    // (partial) message, not to the new turn's placeholder.
    if (cancelPendingForJob || this._activeChatJobId() !== jobId) {
      // Advance the cursor but do not animate more draft chunks.
      this.jobRenderedDeltaIndex.set(jobId, draftDeltas.length);
      return;
    }
    const newChunks = draftDeltas.slice(renderedIdx);
    this.jobRenderedDeltaIndex.set(jobId, draftDeltas.length);
    const nextDraftText = `${this._pendingAssistantDraftText()}${newChunks.join('')}`;
    this._pendingAssistantDraftText.set(nextDraftText);
    this.expectingAssistantResponse = false;
    this._streamingMessageId.set(CHAT_PENDING_ASSISTANT_MESSAGE_ID);
    this.deps.streamingService.appendServerChunks(CHAT_PENDING_ASSISTANT_MESSAGE_ID, newChunks);
  }

  private finishPendingDraftStream(clearPendingDraft: boolean = true): void {
    const { streamingService } = this.deps;
    const pendingText = this._pendingAssistantDraftText();
    if (pendingText) {
      streamingService.completeStreaming(CHAT_PENDING_ASSISTANT_MESSAGE_ID, pendingText, true);
    } else {
      streamingService.stopStreaming(CHAT_PENDING_ASSISTANT_MESSAGE_ID);
    }
    if (this._streamingMessageId() === CHAT_PENDING_ASSISTANT_MESSAGE_ID) {
      this._streamingMessageId.set(null);
    }
    if (clearPendingDraft) {
      this._pendingAssistantDraftText.set('');
      this._pendingAssistantDraftReasoning.set('');
      streamingService.clearMessageState(CHAT_PENDING_ASSISTANT_MESSAGE_ID);
    }
  }

  private cancelStreamingWithOptions(opts: { clearPendingDraft: boolean }): void {
    const messageId = this._streamingMessageId();
    if (messageId) {
      const fullText = messageId === CHAT_PENDING_ASSISTANT_MESSAGE_ID ? this._pendingAssistantDraftText() : undefined;
      this.deps.streamingService.stopStreaming(messageId, fullText, false);
      this._streamingMessageId.set(null);
    }
    if (opts.clearPendingDraft && messageId === CHAT_PENDING_ASSISTANT_MESSAGE_ID) {
      this._pendingAssistantDraftText.set('');
      this._pendingAssistantDraftReasoning.set('');
    }
    this.expectingAssistantResponse = false;
    this.expectedAssistantAfterUserMessageId = null;
  }

  private requestCancelForJob(jobId: string): void {
    const threadId = this.deps.activeThreadId();
    this.subscriptions.add(
      this.deps.jobService.cancelJob(jobId).subscribe({
        error: err => {
          if (threadId === null || !this.isActiveThread(threadId)) return;
          if (this._cancelRequestedJobId() === jobId) {
            this._cancelRequestedJobId.set(null);
          }
          this.deps.reportError(apiErrorMessage(err, 'Failed to stop response'));
        },
      }),
    );
  }

  /** Drops the live timeline (tool calls, queue state, Advanced step and plan). */
  private clearLiveProgress(): void {
    this.appliedProgressKey = null;
    this._liveToolCalls.set([]);
    this._waitingOn.set(null);
    this._advancedProgress.set(null);
    this._pendingPrompt.set(null);
  }

  /**
   * Hides a prompt this tab just answered at once, rather than until the worker picks the answer
   * up and rewrites the progress (up to a poll later). Undone when the answer fails to send.
   */
  markPromptAnswered(promptId: string, answered: boolean): void {
    if (answered) {
      this.answeredPromptIds.add(promptId);
      if (this._pendingPrompt()?.id === promptId) this._pendingPrompt.set(null);
      return;
    }
    this.answeredPromptIds.delete(promptId);
    // Re-apply the last snapshot on the next poll so the card comes back.
    this.appliedProgressKey = null;
  }

  /** Ends the current thread's job polls (the server-side jobs keep running). */
  private stopPolling(): void {
    this.jobSubscriptions.unsubscribe();
    this.jobSubscriptions = new Subscription();
  }

  private isActiveThread(threadId: string): boolean {
    return this.deps.activeThreadId() === threadId;
  }
}

/** The tool timeline from a chat_message job's progress payload; undefined when absent or unreadable. */
export function parseChatTurnToolCalls(progress: string | undefined): ChatTurnToolCall[] | undefined {
  if (!progress) return undefined;
  try {
    const parsed = JSON.parse(progress) as Partial<ChatTurnProgress>;
    return Array.isArray(parsed.tool_calls) ? parsed.tool_calls : undefined;
  } catch {
    return undefined;
  }
}

/**
 * The question a chat_message job's turn waits on (ADR 0x042), from its progress payload; null when
 * there is none or it is malformed.
 */
export function parseChatTurnPrompt(progress: string | undefined): AgentPrompt | null {
  if (!progress) return null;
  try {
    const prompt = (JSON.parse(progress) as Partial<ChatTurnProgress>).prompt;
    if (!prompt || typeof prompt.id !== 'string' || !prompt.payload || typeof prompt.payload.kind !== 'string') return null;
    return prompt;
  } catch {
    return null;
  }
}

function inferenceRunningStatus(status: Job['status']): boolean {
  return status === 'pending' || status === 'processing';
}

const CHAT_TURN_WAITING = new Set<string>(CHAT_TURN_WAITING_STATES);

/** What a queued turn is waiting on, from a chat_message job's progress payload; null when it is not queued. */
export function parseChatTurnWaiting(progress: string | undefined): ChatTurnWaiting | null {
  if (!progress) return null;
  try {
    const waiting = (JSON.parse(progress) as Partial<ChatTurnProgress>).waiting_on;
    return typeof waiting === 'string' && CHAT_TURN_WAITING.has(waiting) ? waiting : null;
  } catch {
    return null;
  }
}

/**
 * An Advanced turn's step and plan from a chat_message job's progress payload; null on a Standard
 * turn (no step) or when the payload is absent or unreadable. Malformed plan items are dropped.
 */
export function parseChatTurnAdvancedProgress(progress: string | undefined): ChatTurnAdvancedProgress | null {
  if (!progress) return null;
  try {
    const parsed = JSON.parse(progress) as Partial<ChatTurnProgress>;
    const step = parsed.step;
    if (typeof step !== 'number' || !Number.isFinite(step) || step < 1) return null;
    return { step: Math.floor(step), plan: normalizePlanItems(parsed.plan) };
  } catch {
    return null;
  }
}

/** Marks a followed job's run on its pending reply (ADR 0x039). */
export const JOB_RUN_PENDING_LABEL = 'Job running';

/** What the composer says while a job's run holds the thread (ADR 0x039). */
export const JOB_RUN_COMPOSER_NOTICE = 'A job is replying in this thread. You can send once it finishes, or stop it.';

/** The placeholder text for a turn queued behind an earlier one. */
export function chatTurnWaitingLabel(_waiting: ChatTurnWaiting): string {
  return 'Waiting for the previous reply…';
}

/**
 * Whether messageId comes after afterId in the list; with no afterId (or one no longer loaded),
 * whether it is in the list at all.
 */
export function isAfterMessage(messages: readonly ChatMessage[], afterId: string | null, messageId: string): boolean {
  const idx = messages.findIndex(message => message.id === messageId);
  if (idx < 0) return false;
  if (!afterId) return true;
  return idx > messages.findIndex(message => message.id === afterId);
}

function isTerminalJobStatus(status: Job['status']): boolean {
  return status === 'complete' || status === 'cancelled' || status === 'failed';
}

/**
 * Reports whether the job has progressed past core inference. At and beyond
 * inference_complete the assistant text is finalized; remaining phases (expression
 * classification, conversation summarization) are background post-processing.
 */
function isPostInferencePhase(status: Job['status'] | null): boolean {
  return (
    status === 'inference_complete' ||
    status === 'expression_complete' ||
    status === 'compaction_complete' ||
    status === 'complete' ||
    status === 'cancelled' ||
    status === 'failed'
  );
}
