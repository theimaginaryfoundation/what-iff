import { ChangeDetectionStrategy, Component, computed, input, output, signal } from '@angular/core';

import { ToolCall, ToolCallStatus } from '../../../../core/models/toolcall.model';
import { toolCallDisplayName, toolCallFailed } from '../../helpers/tool-call-format.helpers';
import { summarizeToolCall } from '../../helpers/tool-summary.helpers';
import { ToolPayloadComponent } from '../tool-payload/tool-payload.component';

@Component({
  selector: 'app-tool-call',
  standalone: true,
  imports: [ToolPayloadComponent],
  template: `
    <article class="tool-call" [class.tool-call--grouped]="grouped()" [class.tool-call--running]="isRunning()">
      <button type="button" class="tool-call__toggle" [attr.aria-expanded]="expanded()" [attr.aria-controls]="panelId()" (click)="toggle()">
        <span class="tool-call__head">
          <span
            class="tool-call__status-dot"
            [class.tool-call__status-dot--error]="hasError() && !seeView()"
            [class.tool-call__status-dot--running]="isRunning()"
            aria-hidden="true"
          ></span>
          <span class="tool-call__name">{{ displayName() }}</span>
          <span class="tool-call__summary">{{ summary() }}</span>
        </span>
        <span class="tool-call__side">
          <span class="tool-call__status" [attr.aria-live]="isRunning() ? 'polite' : null">{{ statusLabel() }}</span>
          <time class="tool-call__stamp" [attr.datetime]="toolCall().created_at">{{ shortTime(toolCall().created_at) }}</time>
          <span class="tool-call__chevron" [class.tool-call__chevron--open]="expanded()" aria-hidden="true">›</span>
        </span>
      </button>
      @if (expanded()) {
        <div class="tool-call__panel" [id]="panelId()">
          <app-tool-payload [toolCall]="toolCall()" [status]="status()">
            @if (!isRunning()) {
              <button type="button" class="tool-call__details" (click)="openDetail.emit(toolCall())">View details</button>
            }
          </app-tool-payload>
        </div>
      }
    </article>
  `,
  styles: [
    `
      :host {
        display: block;
        width: 100%;
      }

      .tool-call {
        border: 1px solid var(--color-border-base);
        border-radius: 0.5rem;
        background: color-mix(in srgb, var(--color-surface-muted) 64%, var(--color-surface-base));
        overflow: hidden;
        margin-inline: auto;
        max-width: 35rem;
        width: 100%;
      }

      .tool-call--grouped {
        border: none;
        border-radius: 0;
        background: transparent;
        max-width: none;
      }

      .tool-call__toggle {
        align-items: flex-start;
        background: none;
        color: var(--color-text-primary);
        display: flex;
        justify-content: space-between;
        gap: 0.75rem;
        padding: 0.4375rem 0.75rem;
        text-align: left;
        width: 100%;
      }

      .tool-call__head,
      .tool-call__side {
        align-items: center;
        display: flex;
        min-width: 0;
      }

      .tool-call__head {
        flex: 1;
        gap: 0.5rem;
      }

      .tool-call__side {
        color: var(--color-text-muted);
        flex-shrink: 0;
        font-size: 0.625rem;
        gap: 0.5rem;
        font-family: 'Outfit', sans-serif;
      }

      .tool-call__status-dot {
        background: var(--color-success, #22c55e);
        border-radius: 999px;
        flex-shrink: 0;
        height: 0.375rem;
        width: 0.375rem;
      }

      .tool-call__status-dot--error {
        background: var(--color-danger, #ef4444);
      }

      .tool-call__status-dot--running {
        background: var(--color-accent);
        animation: tool-call-pulse 1.2s ease-in-out infinite;
      }

      @keyframes tool-call-pulse {
        0%,
        100% {
          opacity: 1;
          transform: scale(1);
        }
        50% {
          opacity: 0.35;
          transform: scale(0.75);
        }
      }

      @media (prefers-reduced-motion: reduce) {
        .tool-call__status-dot--running {
          animation: none;
        }
      }

      .tool-call__name {
        color: var(--color-text-primary);
        font-size: 0.6875rem;
        font-weight: 600;
        text-transform: lowercase;
        white-space: nowrap;
      }

      .tool-call__summary {
        color: var(--color-text-muted);
        font-size: 0.6875rem;
        min-width: 0;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }

      /* A phone's row is too narrow for one line to say much. */
      @media (max-width: 640px) {
        .tool-call__summary {
          -webkit-box-orient: vertical;
          -webkit-line-clamp: 2;
          display: -webkit-box;
          overflow-wrap: anywhere;
          white-space: normal;
        }
      }

      .tool-call__status {
        font-size: 0.625rem;
      }

      .tool-call__chevron {
        display: inline-block;
        font-size: 0.875rem;
        line-height: 1;
        transform: rotate(0deg);
        transition: transform 150ms ease;
      }

      .tool-call__chevron--open {
        transform: rotate(90deg);
      }

      .tool-call__panel {
        border-top: 1px solid var(--color-border-base);
        padding: 0.625rem 0.75rem 0.375rem;
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ToolCallComponent {
  readonly toolCall = input.required<ToolCall>();
  readonly grouped = input(false);
  /** Set for live (in-flight) calls; saved calls derive complete/error from tool_error. */
  readonly status = input<ToolCallStatus | null>(null);
  readonly openDetail = output<ToolCall>();
  readonly expanded = signal(false);
  readonly resolvedStatus = computed<ToolCallStatus>(() => this.status() ?? (toolCallFailed(this.toolCall()) ? 'error' : 'complete'));
  readonly isRunning = computed(() => this.resolvedStatus() === 'running');
  readonly hasError = computed(() => this.resolvedStatus() === 'error');
  /** An errored call with an app view: often a form waiting for the person, so "Failed" would mislead. */
  readonly seeView = computed(() => this.hasError() && !!this.toolCall().app?.resource_uri);
  readonly statusLabel = computed(() => (this.seeView() ? 'See below' : STATUS_LABELS[this.resolvedStatus()]));
  readonly panelId = computed(() => `tool-call-${this.toolCall().id}`);
  readonly displayName = computed(() => toolCallDisplayName(this.toolCall().tool_name));
  readonly summary = computed(() => summarizeToolCall(this.toolCall(), this.resolvedStatus()));

  toggle(): void {
    this.expanded.set(!this.expanded());
  }

  shortTime(value: string): string {
    return new Date(value).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
  }
}

const STATUS_LABELS: Record<ToolCallStatus, string> = {
  running: 'Running…',
  complete: 'Complete',
  error: 'Failed',
};
