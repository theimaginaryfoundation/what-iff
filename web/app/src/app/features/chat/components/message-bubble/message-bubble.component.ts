import { ListenButtonComponent } from '../listen-button/listen-button.component';
import { SpeechStatusComponent } from '../speech-status/speech-status.component';
import { McpAppFrameComponent } from '../mcp-app-frame/mcp-app-frame.component';
import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  afterRenderEffect,
  computed,
  effect,
  inject,
  input,
  output,
  viewChild,
} from '@angular/core';
import { Router } from '@angular/router';

import { ChatMessage, CommentRef, JobRun } from '../../../../core/models/message.model';
import { ChatBranchSummary } from '../../../../core/models/chat.model';
import { FileWorkspaceService } from '../../../file-workspace/file-workspace.service';
import { ToolCall } from '../../../../core/models/toolcall.model';
import { CHAT_PENDING_ASSISTANT_MESSAGE_ID } from '../../chat.constants';
import { parseThreadReferenceBlock } from '../../helpers/thread-reference.helpers';
import { foldedNarrationIndex, splitNarration } from '../../helpers/narration.helpers';
import { TooltipDirective } from '../../../../shared/ui/tooltip/tooltip.directive';
import {
  BrainIconComponent,
  BranchIconComponent,
  ChevRightIconComponent,
  ClockIconComponent,
  StarIconComponent,
  WrenchIconComponent,
} from '../../../../shared/ui/icons/icons';
import { MessageContentComponent } from '../message-content/message-content.component';
import { AgentRunNotesComponent } from '../agent-run-notes/agent-run-notes.component';
import { BubbleResizeDirective } from './bubble-resize.directive';
import { AgentRunView, agentRunView } from '../../helpers/agent-run.helpers';

/** How near the bottom (px) the live reasoning box counts as "at the bottom" (sub-pixel rounding). */
const REASONING_FOLLOW_EPSILON_PX = 8;

interface JobChip {
  /** The job's page. */
  href: string;
  /** "Job running · <title>" while the run is live, then the job's title. */
  label: string;
  live: boolean;
  /** The prompt the job ran, shown when the chip is opened. */
  prompt: string;
}

function jobChip(run: JobRun, liveLabel: string | null): JobChip {
  const title = run.title?.trim() ?? '';
  const label = liveLabel ? [liveLabel, title].filter(Boolean).join(' · ') : title || 'Scheduled job';
  return {
    href: `/agent-jobs/${encodeURIComponent(run.agent_job_id)}`,
    label,
    live: !!liveLabel,
    prompt: run.prompt?.trim() ?? '',
  };
}

@Component({
  selector: 'app-message-bubble',
  standalone: true,
  imports: [
    ListenButtonComponent,
    SpeechStatusComponent,
    BubbleResizeDirective,
    AgentRunNotesComponent,
    McpAppFrameComponent,
    MessageContentComponent,
    TooltipDirective,
    StarIconComponent,
    BrainIconComponent,
    BranchIconComponent,
    ChevRightIconComponent,
    ClockIconComponent,
    WrenchIconComponent,
  ],
  template: `
    <article
      class="bubble"
      [class.bubble--user]="message().origin === 'User'"
      [class.bubble--pending]="showPendingDots()"
      [class.bubble--bookmarked]="message().bookmarked && !isPendingPlaceholder()"
      [attr.aria-label]="ariaLabel()"
    >
      @if (jobChip(); as chip) {
        <!-- A job's turn (ADR 0x039, 0x040): a chip naming the job, like an attached thread's, that
             opens to the prompt the job ran (never saved as a message) and a link to the job. -->
        <details class="bubble__job" [class.bubble__job--live]="chip.live">
          <summary class="bubble__job-chip" uiTooltip="Show what the job asked">
            <ui-clock-icon [size]="12" />
            <span class="bubble__job-name">{{ chip.label }}</span>
            <ui-chev-right-icon class="bubble__job-chevron" [size]="10" />
          </summary>
          <div class="bubble__job-panel">
            @if (chip.prompt) {
              <div class="bubble__job-prompt">{{ chip.prompt }}</div>
            }
            <a class="bubble__job-open" [href]="chip.href" (click)="navigateInApp($event, chip.href)">Open job</a>
          </div>
        </details>
      }
      @if (agentRun(); as run) {
        <!-- A saved Advanced reply (ADR 0x026): its per-step working notes, plan and stop reason,
             collapsed like the reasoning below. It carries no model_reasoning. -->
        <details class="bubble__reasoning">
          <summary class="bubble__reasoning-summary" uiTooltip="Show or hide the model's working notes for this reply">
            <ui-chev-right-icon class="bubble__reasoning-chevron" [size]="12" />
            <ui-brain-icon [size]="12" />
            <span>Working notes</span>
          </summary>
          <app-agent-run-notes class="bubble__reasoning-text" [run]="run" (openToolCall)="openToolCall.emit($event)" />
        </details>
      } @else if (reasoning(); as reasoningText) {
        <!-- Live while the model is still thinking (open, auto-following); settles to a
             collapsed "Thought process" once reply text starts or the saved message lands.
             [open] only flips on that transition, so a manual toggle otherwise sticks. -->
        <details class="bubble__reasoning" [class.bubble__reasoning--live]="reasoningLive()" [open]="reasoningLive()">
          <summary class="bubble__reasoning-summary" uiTooltip="Show or hide the model's reasoning for this reply">
            <ui-chev-right-icon class="bubble__reasoning-chevron" [size]="12" />
            <ui-brain-icon [size]="12" />
            <span>{{ reasoningLive() ? 'Thinking…' : 'Thought process' }}</span>
          </summary>
          <div #reasoningBox class="bubble__reasoning-text" [attr.aria-live]="reasoningLive() ? 'polite' : null">{{ reasoningText }}</div>
        </details>
      }
      @if (userThreadBlock().references.length) {
        <div class="bubble__thread-refs" role="group" aria-label="Threads attached to this message">
          @for (ref of userThreadBlock().references; track ref.id) {
            <a
              class="bubble__thread-ref"
              [href]="'/chat/' + ref.id"
              [attr.aria-label]="'Open attached thread ' + ref.name"
              (click)="openReferencedThread($event, ref.id)"
            >
              <span aria-hidden="true">#</span>
              <span class="bubble__thread-ref-name">{{ ref.name }}</span>
            </a>
          }
        </div>
      }
      @if (narration(); as notes) {
        <!-- Text the model wrote before its last tool call ("let me check…"), kept in the saved
             reply but folded away: the final round below stands on its own. Open while it is
             still typing in, collapsed once the answer starts. -->
        <details class="bubble__reasoning bubble__narration" [open]="narrationLive()">
          <summary class="bubble__reasoning-summary" uiTooltip="Show or hide what the model said while it was using tools">
            <ui-chev-right-icon class="bubble__reasoning-chevron" [size]="12" />
            <ui-wrench-icon [size]="12" />
            <span>Progress notes</span>
          </summary>
          <app-message-content class="bubble__reasoning-text bubble__narration-text" [content]="notes" />
        </details>
      }
      <div class="bubble__body" [appBubbleResize]="message().id" [resizeEdge]="message().origin === 'User' ? 'left' : 'right'">
        @if (showPendingDots()) {
          @if (message().pending_status; as status) {
            <span class="bubble__pending-status" role="status" aria-live="polite">{{ status }}</span>
          } @else {
            <span class="bubble__pending-dots" aria-hidden="true"> <span></span><span></span><span></span> </span>
          }
        } @else {
          <app-message-content
            [content]="bodyContent()"
            [attachments]="message().attachments ?? []"
            [preserveLineBreaks]="message().origin === 'User'"
            imageSize="full"
          />
        }
      </div>
      <app-speech-status [message]="message()" />
      @for (call of appCalls(); track call.id) {
        <app-mcp-app-frame [chatId]="message().chat_id" [toolCall]="call" />
      }
      @if (message().comment_refs?.length) {
        <div class="bubble__comments" [class.bubble__comments--assistant]="message().origin === 'Assistant'">
          @for (ref of message().comment_refs!; track ref.file_id + ref.thread_id + (ref.comment_id ?? '')) {
            <button
              type="button"
              class="bubble__comment-ref"
              (click)="openComment(ref)"
              [attr.aria-label]="'Open the comment on ' + ref.file_name"
            >
              <span class="bubble__comment-file">{{ message().origin === 'Assistant' ? 'Comment on' : 'on' }} {{ ref.file_name }}</span>
              @if (ref.quote) {
                <span class="bubble__comment-quote">“{{ ref.quote }}”</span>
              }
            </button>
          }
        </div>
      }
      @if (userSkillNames().length) {
        <div class="bubble__skills" aria-label="Skills sent with this message">
          @for (name of userSkillNames(); track name) {
            <span class="bubble__skill-pill">{{ name }}</span>
          }
        </div>
      }
      @if (branches().length && !isPendingPlaceholder()) {
        <details class="bubble__branches">
          <summary class="bubble__branches-toggle" [attr.aria-label]="branchCountLabel() + ' from this message'">
            <ui-branch-icon [size]="11" />
            <span>{{ branchCountLabel() }}</span>
          </summary>
          <ul class="bubble__branches-list" role="list">
            @for (b of branches(); track b.id) {
              <li>
                <button type="button" class="bubble__branches-item" (click)="openBranch.emit(b)">
                  <span class="bubble__branches-name">{{ b.name }}</span>
                  <span class="bubble__branches-date">{{ shortDate(b.last_message_time || b.created_at) }}</span>
                </button>
              </li>
            }
          </ul>
        </details>
      }
      @if (!isPendingPlaceholder()) {
        <div class="bubble__meta" [class.bubble__meta--assistant]="message().origin === 'Assistant'">
          <div class="bubble__meta-start">
            <time class="bubble__timestamp" [attr.datetime]="message().sent_at" [uiTooltip]="formatTimestamp(message().sent_at)">
              <span>{{ shortDate(message().sent_at) }}</span>
              <span>{{ shortTime(message().sent_at) }}</span>
            </time>
            <button type="button" class="bubble__copy" (click)="copy.emit(message())">Copy</button>
            <app-listen-button [message]="message()" />
            <button
              type="button"
              class="bubble__bookmark"
              [class.bubble__bookmark--active]="message().bookmarked"
              [attr.aria-pressed]="!!message().bookmarked"
              [attr.aria-label]="message().bookmarked ? 'Remove bookmark' : 'Bookmark this message'"
              (click)="toggleBookmark.emit(message())"
              [uiTooltip]="message().bookmarked ? 'Remove bookmark' : 'Bookmark to jump back to this message later'"
            >
              <ui-star-icon [size]="12" [filled]="!!message().bookmarked" />
              <span>{{ message().bookmarked ? 'Bookmarked' : 'Bookmark' }}</span>
            </button>
            @if (canBranch()) {
              <button
                type="button"
                class="bubble__branch"
                [attr.aria-label]="branchActionTitle()"
                [uiTooltip]="branchActionTitle()"
                (click)="branch.emit(message())"
              >
                <ui-branch-icon [size]="12" />
                <span>{{ message().origin === 'User' ? 'What if…' : 'Branch' }}</span>
              </button>
            }
          </div>
          <div class="bubble__meta-end">
            @if (hasContextBreakdown()) {
              <button
                type="button"
                class="bubble__context"
                (click)="showContext.emit(message())"
                uiTooltip="See what was sent to the model for this reply"
              >
                Context
              </button>
            }
            @if (modelMoodHint(); as hint) {
              <span class="bubble__hint" uiTooltip="Model and mode used for this reply">{{ hint }}</span>
            }
          </div>
        </div>
      }
    </article>
  `,
  styles: [
    `
      :host {
        display: block;
        max-width: 100%;
        min-width: 0;
        /* Bookmark accent; a warm gold that reads on both light and dark surfaces. */
        --bookmark-gold: #e0a53a;
      }

      .bubble {
        max-width: 100%;
        min-width: 0;
        position: relative;
      }

      .bubble--user {
        margin-left: auto;
      }

      .bubble--pending {
        display: inline-block;
        width: fit-content;
        max-width: fit-content;
      }

      .bubble__body {
        background: var(--ai-bubble, var(--color-surface-muted));
        border-radius: 0.625rem 0.625rem 0.625rem 0.25rem;
        color: var(--ai-text, var(--color-text-primary));
        font-size: 0.8125rem;
        line-height: 1.6;
        max-width: 100%;
        min-width: 0;
        overflow: hidden;
        padding: 0.625rem 0.875rem;
        position: relative;
      }

      .bubble--pending .bubble__body {
        padding: 0.625rem 0.75rem;
      }

      .bubble--user .bubble__body {
        background: var(--user-bubble, color-mix(in srgb, var(--color-accent) 58%, var(--color-surface-base)));
        border-radius: 0.625rem 0.625rem 0.25rem;
        color: var(--user-text, var(--color-text-primary));
      }

      .bubble--user .bubble__body :where(p, li, blockquote, pre, code, strong, em, a, h1, h2, h3, h4, h5, h6, span) {
        color: inherit;
      }

      .bubble--user .bubble__body :where(a) {
        text-decoration-color: color-mix(in srgb, var(--user-text, #fff) 72%, transparent);
      }

      .bubble--user .bubble__body :where(code, pre) {
        background: color-mix(in srgb, currentColor 14%, transparent);
      }

      /* Collapsed-by-default model reasoning, sitting above the reply like a quiet aside. */
      .bubble__reasoning {
        margin-bottom: 0.25rem;
        max-width: 100%;
        min-width: 0;
      }

      .bubble__reasoning-summary {
        align-items: center;
        border-radius: 999px;
        color: var(--color-text-muted);
        cursor: pointer;
        display: inline-flex;
        font-family: 'Outfit', sans-serif;
        font-size: 0.6875rem;
        gap: 0.3rem;
        list-style: none;
        padding: 0.125rem 0.375rem 0.125rem 0.25rem;
        transition:
          background 150ms ease,
          color 150ms ease;
        user-select: none;
      }

      .bubble__reasoning-summary::-webkit-details-marker {
        display: none;
      }

      .bubble__reasoning-summary:hover,
      .bubble__reasoning-summary:focus-visible {
        background: color-mix(in srgb, var(--color-accent) 10%, transparent);
        color: var(--color-text-secondary);
      }

      .bubble__reasoning-chevron {
        display: inline-flex;
        transition: transform 150ms ease;
      }

      .bubble__reasoning[open] .bubble__reasoning-chevron {
        transform: rotate(90deg);
      }

      .bubble__reasoning-text {
        border-left: 2px solid color-mix(in srgb, var(--color-accent) 30%, var(--color-border-base));
        color: var(--color-text-secondary);
        font-size: 0.75rem;
        line-height: 1.55;
        margin: 0.25rem 0 0.375rem 0.5rem;
        max-height: 20rem;
        overflow-wrap: anywhere;
        overflow-y: auto;
        padding: 0.125rem 0 0.125rem 0.625rem;
        white-space: pre-wrap;
      }

      /* Progress notes render markdown, so the box keeps its own line breaks. */
      .bubble__narration-text {
        display: block;
        white-space: normal;
      }

      .bubble__reasoning--live .bubble__reasoning-summary span {
        animation: bubble-reasoning-pulse 1.6s ease-in-out infinite;
      }

      .bubble__reasoning--live .bubble__reasoning-text {
        max-height: 12rem;
      }

      @keyframes bubble-reasoning-pulse {
        0%,
        100% {
          opacity: 0.55;
        }
        50% {
          opacity: 1;
        }
      }

      @media (prefers-reduced-motion: reduce) {
        .bubble__reasoning-chevron {
          transition: none;
        }
        .bubble__reasoning--live .bubble__reasoning-summary span {
          animation: none;
        }
      }

      .bubble__thread-refs {
        display: flex;
        flex-wrap: wrap;
        gap: 0.25rem;
        justify-content: flex-end;
        margin-bottom: 0.25rem;
        max-width: 100%;
      }

      .bubble__thread-ref {
        align-items: center;
        background: color-mix(in srgb, var(--color-accent) 12%, transparent);
        border: 1px solid color-mix(in srgb, var(--color-accent) 35%, var(--color-border-base));
        border-radius: 999px;
        color: var(--color-text-secondary);
        display: inline-flex;
        font-size: 0.6875rem;
        font-weight: 600;
        gap: 0.25rem;
        max-width: 14rem;
        padding: 0.0625rem 0.5rem;
        text-decoration: none;
      }

      .bubble__thread-ref:hover,
      .bubble__thread-ref:focus-visible {
        border-color: var(--color-accent);
        color: var(--color-accent);
      }

      .bubble__thread-ref-name {
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }

      // Comments a message is about (ADR 0x046): a link that opens the file at the thread.
      .bubble__comments {
        display: flex;
        flex-direction: column;
        align-items: flex-end;
        gap: 0.125rem;
        margin-top: 0.25rem;
        max-width: 100%;
      }

      .bubble__comments--assistant {
        align-items: flex-start;
        flex-direction: row;
        flex-wrap: wrap;
        gap: 0.375rem;
        margin-top: 0.5rem;

        // The agent's comments, like the files it attaches: a pill each.
        .bubble__comment-ref {
          align-items: center;
          background: var(--color-surface-muted);
          border: 1px solid var(--color-border-base);
          border-radius: 9999px;
          max-width: 22rem;
          padding: 0.25rem 0.7rem;

          &:hover {
            border-color: var(--color-accent);
          }
        }
      }

      .bubble__comment-ref {
        background: none;
        border: 0;
        color: var(--color-text-secondary);
        cursor: pointer;
        display: inline-flex;
        font-size: 0.75rem;
        gap: 0.35rem;
        max-width: 100%;
        padding: 0;

        &:hover .bubble__comment-file {
          text-decoration: underline;
        }
      }

      .bubble__comment-file {
        color: var(--color-accent);
        flex: none;
      }

      .bubble__comment-quote {
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }

      .bubble__skills {
        display: flex;
        flex-wrap: wrap;
        gap: 0.25rem;
        justify-content: flex-end;
        margin-top: 0.25rem;
        max-width: 100%;
      }

      .bubble__skill-pill {
        background: color-mix(in srgb, var(--color-accent) 18%, transparent);
        border: 1px solid color-mix(in srgb, var(--color-accent) 40%, var(--color-border-base));
        border-radius: 999px;
        color: var(--color-text-secondary);
        font-size: 0.5625rem;
        font-weight: 700;
        letter-spacing: 0.03em;
        max-width: 12rem;
        overflow: hidden;
        padding: 0.0625rem 0.4rem;
        text-overflow: ellipsis;
        text-transform: uppercase;
        white-space: nowrap;
      }

      .bubble__meta {
        align-items: center;
        color: var(--color-text-muted);
        display: flex;
        font-family: 'Outfit', sans-serif;
        font-size: 0.5625rem;
        gap: 0.5rem;
        justify-content: flex-start;
        margin-top: 0.25rem;
        opacity: 0;
        transition: opacity 150ms ease;
        width: 100%;
      }

      .bubble__meta--assistant {
        justify-content: space-between;
        gap: 0.375rem;
      }

      .bubble__meta-start {
        align-items: center;
        display: inline-flex;
        flex-shrink: 0;
        gap: 0.5rem;
      }

      .bubble__meta-end {
        align-items: center;
        display: inline-flex;
        gap: 0.5rem;
        margin-left: auto;
        min-width: 0;
      }

      .bubble__hint {
        color: var(--color-text-muted);
        flex: 1 1 auto;
        font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, 'Liberation Mono', 'Courier New', monospace;
        font-size: 0.5rem;
        letter-spacing: 0.02em;
        line-height: 1.2;
        max-width: none;
        min-width: 0;
        opacity: 0.92;
        overflow-wrap: anywhere;
      }

      .bubble__timestamp {
        align-items: baseline;
        display: inline-flex;
        gap: 0.375rem;
      }

      .bubble__copy,
      .bubble__context {
        border: 1px solid color-mix(in srgb, var(--color-accent) 35%, var(--color-border-base));
        border-radius: 999px;
        color: var(--color-accent);
        flex-shrink: 0;
        opacity: 0.8;
        padding: 0.125rem 0.375rem;
        transition:
          background 150ms ease,
          opacity 150ms ease;
      }

      .bubble__copy:hover,
      .bubble__copy:focus-visible,
      .bubble__context:hover,
      .bubble__context:focus-visible {
        background: color-mix(in srgb, var(--color-accent) 14%, transparent);
        opacity: 1;
      }

      .bubble__bookmark {
        align-items: center;
        border: 1px solid var(--color-border-base);
        border-radius: 999px;
        color: var(--color-text-muted);
        display: inline-flex;
        flex-shrink: 0;
        gap: 0.2rem;
        opacity: 0.8;
        padding: 0.125rem 0.375rem;
        transition:
          background 150ms ease,
          color 150ms ease,
          opacity 150ms ease;
      }

      .bubble__bookmark:hover,
      .bubble__bookmark:focus-visible {
        opacity: 1;
      }

      .bubble__branch {
        align-items: center;
        border: 1px solid var(--color-border-base);
        border-radius: 999px;
        color: var(--color-text-muted);
        display: inline-flex;
        flex-shrink: 0;
        gap: 0.2rem;
        opacity: 0.8;
        padding: 0.125rem 0.375rem;
        transition:
          background 150ms ease,
          color 150ms ease,
          opacity 150ms ease;
      }

      .bubble__branch:hover,
      .bubble__branch:focus-visible {
        background: color-mix(in srgb, var(--color-accent) 12%, transparent);
        color: var(--color-accent);
        opacity: 1;
      }

      .bubble__branches {
        font-size: 0.6875rem;
        margin-top: 0.25rem;
        position: relative;
      }

      .bubble--user .bubble__branches {
        align-self: flex-end;
        text-align: right;
      }

      .bubble__branches-toggle {
        align-items: center;
        border: 1px dashed color-mix(in srgb, var(--color-accent) 45%, var(--color-border-base));
        border-radius: 999px;
        color: var(--color-accent);
        cursor: pointer;
        display: inline-flex;
        gap: 0.25rem;
        list-style: none;
        padding: 0.0625rem 0.4375rem;
        user-select: none;
      }

      .bubble__branches-toggle::-webkit-details-marker {
        display: none;
      }

      .bubble__branches[open] .bubble__branches-toggle {
        background: color-mix(in srgb, var(--color-accent) 12%, transparent);
        border-style: solid;
      }

      .bubble__branches-list {
        background: var(--color-surface-card, var(--color-surface-base));
        border: 1px solid var(--color-border-base);
        border-radius: 0.5rem;
        box-shadow: 0 6px 18px rgb(0 0 0 / 0.18);
        display: flex;
        flex-direction: column;
        margin-top: 0.25rem;
        max-width: min(20rem, 80vw);
        min-width: 12rem;
        padding: 0.25rem;
        position: absolute;
        z-index: 5;
      }

      .bubble--user .bubble__branches-list {
        right: 0;
      }

      .bubble__branches-item {
        align-items: baseline;
        border-radius: 0.375rem;
        color: var(--color-text-primary);
        display: flex;
        gap: 0.5rem;
        justify-content: space-between;
        padding: 0.375rem 0.5rem;
        text-align: left;
        width: 100%;
      }

      .bubble__branches-item:hover,
      .bubble__branches-item:focus-visible {
        background: color-mix(in srgb, var(--color-accent) 12%, transparent);
      }

      .bubble__branches-name {
        min-width: 0;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }

      .bubble__branches-date {
        color: var(--color-text-muted);
        flex-shrink: 0;
        font-size: 0.625rem;
      }

      .bubble__bookmark--active {
        border-color: color-mix(in srgb, var(--bookmark-gold) 50%, var(--color-border-base));
        color: var(--bookmark-gold);
        opacity: 1;
      }

      /* Always-visible gold bar so bookmarks are spottable while scrolling (layout-safe inset). */
      .bubble--bookmarked .bubble__body {
        box-shadow: inset 3px 0 0 0 var(--bookmark-gold);
      }
      .bubble--bookmarked.bubble--user .bubble__body {
        box-shadow: inset -3px 0 0 0 var(--bookmark-gold);
      }

      .bubble--user .bubble__meta {
        justify-content: flex-end;
      }

      .bubble:hover .bubble__meta,
      .bubble:focus-within .bubble__meta {
        opacity: 1;
      }

      .bubble__job {
        margin-bottom: 0.375rem;
        max-width: 100%;
        min-width: 0;
      }

      .bubble__job-chip {
        align-items: center;
        background: color-mix(in srgb, var(--color-accent) 12%, transparent);
        border: 1px solid color-mix(in srgb, var(--color-accent) 35%, var(--color-border-base));
        border-radius: 999px;
        color: var(--color-text-secondary);
        cursor: pointer;
        display: inline-flex;
        font-size: 0.6875rem;
        font-weight: 600;
        gap: 0.25rem;
        list-style: none;
        max-width: 100%;
        padding: 0.0625rem 0.5rem;
        transition:
          border-color 120ms ease,
          color 120ms ease;
        user-select: none;
      }

      .bubble__job-chip::-webkit-details-marker {
        display: none;
      }

      .bubble__job-chip:hover,
      .bubble__job-chip:focus-visible,
      .bubble__job--live .bubble__job-chip {
        border-color: var(--color-accent);
        color: var(--color-accent);
      }

      .bubble__job-name {
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }

      .bubble__job-chevron {
        display: inline-flex;
        flex-shrink: 0;
        transition: transform 150ms ease;
      }

      .bubble__job[open] .bubble__job-chevron {
        transform: rotate(90deg);
      }

      .bubble__job-panel {
        border-left: 2px solid color-mix(in srgb, var(--color-accent) 30%, var(--color-border-base));
        display: grid;
        gap: 0.375rem;
        margin: 0.375rem 0 0.25rem 0.5rem;
        padding: 0.125rem 0 0.125rem 0.625rem;
      }

      .bubble__job-prompt {
        color: var(--color-text-secondary);
        font-size: 0.75rem;
        line-height: 1.55;
        max-height: 16rem;
        overflow-wrap: anywhere;
        overflow-y: auto;
        white-space: pre-wrap;
      }

      .bubble__job-open {
        color: var(--color-accent);
        font-size: 0.6875rem;
        justify-self: start;
        text-decoration: underline;
        text-underline-offset: 2px;
      }

      @media (prefers-reduced-motion: reduce) {
        .bubble__job-chevron {
          transition: none;
        }
      }

      .bubble__pending-status {
        color: var(--color-text-muted);
        font-style: italic;
      }

      .bubble__pending-dots {
        display: inline-flex;
        gap: 0.25rem;
        min-height: 1em;
        align-items: center;
      }

      .bubble__pending-dots span {
        animation: bubble-pending-dot 1.2s ease-in-out infinite;
        background: var(--color-text-muted);
        border-radius: 999px;
        height: 0.375rem;
        width: 0.375rem;
      }

      .bubble__pending-dots span:nth-child(2) {
        animation-delay: 0.15s;
      }

      .bubble__pending-dots span:nth-child(3) {
        animation-delay: 0.3s;
      }

      @media (prefers-reduced-motion: reduce) {
        .bubble__pending-dots span {
          animation: none;
        }
      }

      @keyframes bubble-pending-dot {
        0%,
        60%,
        100% {
          opacity: 0.35;
          transform: translateY(0);
        }
        30% {
          opacity: 1;
          transform: translateY(-0.125rem);
        }
      }

      /* Applied by message-list.scrollToMessage when jumping to a message (e.g. a bookmark). */
      :host(.message-flash) .bubble__body {
        animation: bubble-flash 1.8s ease;
      }

      @keyframes bubble-flash {
        0%,
        100% {
          box-shadow: 0 0 0 0 transparent;
        }
        15% {
          box-shadow: 0 0 0 3px color-mix(in srgb, var(--bookmark-gold) 60%, transparent);
        }
      }

      @media (prefers-reduced-motion: reduce) {
        :host(.message-flash) .bubble__body {
          animation: none;
        }
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class MessageBubbleComponent {
  private readonly router = inject(Router);
  private readonly workspace = inject(FileWorkspaceService);

  /** Opens the file a comment is on, at its thread (ADR 0x046). */
  openComment(ref: CommentRef): void {
    this.workspace.requestOpen(ref.file_id, { comment: ref.thread_id });
  }
  readonly message = input.required<ChatMessage>();
  readonly displayContent = input('');

  /**
   * A user message's leading attached-thread lines (see thread-reference.helpers), split from
   * the text the user typed so the bubble shows chips instead of the raw block.
   */
  readonly userThreadBlock = computed(() =>
    this.message().origin === 'User' ? parseThreadReferenceBlock(this.displayContent()) : { references: [], body: this.displayContent() },
  );
  /**
   * Where a saved reply's final round starts (final_round_offset as a string index) when its
   * earlier text is vendor commentary to fold away; null when the reply shows whole: no tool
   * rounds, text between tool calls that isn't labelled commentary, an older message, or the
   * live placeholder.
   */
  private readonly finalRoundIndex = computed(() => {
    const m = this.message();
    if (m.id === CHAT_PENDING_ASSISTANT_MESSAGE_ID) return null;
    return foldedNarrationIndex(m);
  });
  private readonly narrationSplit = computed(() =>
    splitNarration(this.message().message ?? '', this.displayContent(), this.finalRoundIndex()),
  );
  /** Pre-tool narration shown as collapsed progress notes; '' hides them. */
  readonly narration = computed(() => this.narrationSplit().narration);
  /** True while a saved reply types in and has not reached its final round yet. */
  readonly narrationLive = computed(() => !!this.narrationSplit().narration && !this.narrationSplit().body);
  /** What the markdown renders: the message without its attached-thread block or folded narration. */
  readonly bodyContent = computed(() => (this.message().origin === 'User' ? this.userThreadBlock().body : this.narrationSplit().body));
  readonly copy = output<ChatMessage>();
  readonly toggleBookmark = output<ChatMessage>();
  readonly showContext = output<ChatMessage>();
  /** A tool call opened from the working notes. */
  readonly openToolCall = output<ToolCall>();
  /** Branches taken off this message (rendered as an always-visible marker). */
  readonly branches = input<readonly ChatBranchSummary[]>([]);
  /** False hides the branch action (e.g. while a reply is generating or on archived threads). */
  readonly branchingEnabled = input(true);
  /** "What if…" on a user message (re-ask differently) or "Branch" on a reply (continue from it). */
  readonly branch = output<ChatMessage>();
  readonly openBranch = output<ChatBranchSummary>();

  readonly canBranch = computed(() => {
    const m = this.message();
    // Optimistic ("temp-") and local error ("error-") rows have no server id to branch from.
    return this.branchingEnabled() && !this.isPendingPlaceholder() && !/^(temp|error)-/.test(m.id);
  });

  readonly branchActionTitle = computed(() =>
    this.message().origin === 'User'
      ? 'What if you had said something else? Start a branch here and rewrite this message'
      : 'Start a new branch that continues from this reply',
  );

  readonly branchCountLabel = computed(() => {
    const n = this.branches().length;
    return `${n} branch${n === 1 ? '' : 'es'}`;
  });

  /** The reply's tool calls whose MCP tool has an MCP App, rendered under it (ADR 0x042). */
  readonly appCalls = computed(() => {
    const m = this.message();
    if (m.origin !== 'Assistant') return [];
    return (m.tool_calls ?? []).filter(call => !!call.app?.resource_uri && !call.tool_error);
  });

  /** True for assistant replies that captured a Context X-ray snapshot. */
  readonly hasContextBreakdown = computed(() => {
    const m = this.message();
    return m.origin === 'Assistant' && (m.context_breakdown?.segments?.length ?? 0) > 0;
  });

  /** Model-reported reasoning for assistant replies; null hides the disclosure. */
  readonly reasoning = computed((): string | null => {
    const m = this.message();
    if (m.origin !== 'Assistant') {
      return null;
    }
    return m.model_reasoning?.trim() || null;
  });

  /** A saved Advanced reply's run (ADR 0x026), reduced to what is shown; null hides it. */
  readonly agentRun = computed((): AgentRunView | null => {
    const m = this.message();
    return m.origin === 'Assistant' ? agentRunView(m.agent_run, m.tool_calls) : null;
  });

  /** Reasoning is still streaming: pending placeholder with no reply text yet. */
  readonly reasoningLive = computed(() => this.isPendingPlaceholder() && !!this.reasoning() && !this.displayContent().trim());

  private readonly reasoningBox = viewChild<ElementRef<HTMLElement>>('reasoningBox');

  /**
   * Whether live reasoning follows its newest line. Scrolling the box away from the bottom
   * (wheel, drag, touch, keys) stops it, so a reader isn't yanked down mid-sentence;
   * scrolling back to the bottom picks it up again.
   */
  private reasoningFollowsTail = true;

  constructor() {
    // While live, keep the newest reasoning in view inside its scroll box, unless the reader
    // scrolled away. Runs after render so scrollHeight already includes the new chunk.
    afterRenderEffect(() => {
      this.reasoning();
      if (!this.reasoningLive()) {
        // The pending bubble is reused for the next turn: start that one following again.
        this.reasoningFollowsTail = true;
        return;
      }
      const box = this.reasoningBox()?.nativeElement;
      if (box && this.reasoningFollowsTail) {
        box.scrollTop = box.scrollHeight;
      }
    });
    effect(onCleanup => {
      const box = this.reasoningBox()?.nativeElement;
      if (!box) return;
      const onScroll = () => this.onReasoningScroll();
      box.addEventListener('scroll', onScroll, { passive: true });
      onCleanup(() => box.removeEventListener('scroll', onScroll));
    });
  }

  /** Tracks whether the reader left the bottom of the live reasoning box (see reasoningFollowsTail). */
  onReasoningScroll(): void {
    const box = this.reasoningBox()?.nativeElement;
    if (!box) return;
    this.reasoningFollowsTail = box.scrollHeight - box.scrollTop - box.clientHeight <= REASONING_FOLLOW_EPSILON_PX;
  }

  readonly isPendingPlaceholder = computed(() => this.message().id === CHAT_PENDING_ASSISTANT_MESSAGE_ID);
  /**
   * The job chip on a scheduled job's turn (ADR 0x040): "Job running" and the job while it runs,
   * then the job. A turn that names no job (any other chat-keyed run, such as a webhook's or the
   * welcome) gets none.
   */
  readonly jobChip = computed<JobChip | null>(() => {
    const message = this.message();
    const run = message.job_run;
    if (message.origin !== 'Assistant' || !run?.agent_job_id) return null;
    return jobChip(run, this.isPendingPlaceholder() ? (message.pending_label ?? null) : null);
  });
  readonly showPendingDots = computed(() => this.isPendingPlaceholder() && !this.displayContent().trim());
  readonly modelMoodHint = computed((): string | null => {
    const m = this.message();
    if (m.origin !== 'Assistant') {
      return null;
    }
    const model = m.generation_model?.trim();
    const mood = m.generation_mood_name?.trim();
    if (!model && !mood) {
      return null;
    }
    return `[${model || '—'}:${mood || '—'}]`;
  });

  readonly userSkillNames = computed((): string[] => {
    if (this.message().origin !== 'User') {
      return [];
    }
    const names = (this.message().rituals ?? []).map(r => r.name?.trim()).filter((n): n is string => !!n);
    return [...new Set(names)];
  });

  readonly ariaLabel = computed(() => (this.showPendingDots() ? 'Assistant is composing a reply' : `${this.message().origin} message`));

  /** Plain click navigates in-app; modified clicks keep the browser's new-tab behaviour. */
  navigateInApp(event: MouseEvent, href: string): void {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) {
      return;
    }
    event.preventDefault();
    void this.router.navigateByUrl(href);
  }

  openReferencedThread(event: MouseEvent, threadId: string): void {
    this.navigateInApp(event, `/chat/${encodeURIComponent(threadId)}`);
  }

  shortTime(value: string): string {
    return new Date(value).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
  }

  shortDate(value: string): string {
    return new Date(value).toLocaleDateString([], { month: 'short', day: 'numeric' }).toUpperCase();
  }

  formatTimestamp(value: string): string {
    return new Date(value).toLocaleString();
  }
}
