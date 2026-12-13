import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';

import { AgentPromptChange } from '../../../../core/models/job.model';
import { DiffLine, lineDiff } from './prompt-diff';

interface ChangeView {
  change: AgentPromptChange;
  /** Long text being replaced: its line diff. */
  diff?: DiffLine[];
}

/**
 * The exact change an enforced approval will make (ADR 0x042), field by field: long text in full
 * (as a line diff of before and after when it replaces something), short values as before → after.
 * It shows what the server will save, not the agent's account of it.
 */
@Component({
  selector: 'app-agent-prompt-changes',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <dl class="changes" data-testid="agent-prompt-changes">
      @for (v of views(); track v.change.field) {
        <div class="change" [attr.data-field]="v.change.field">
          <dt class="change__label">{{ v.change.label }}</dt>
          <dd class="change__value">
            @if (v.diff) {
              <div class="change__text change__text--diff" role="group" [attr.aria-label]="v.change.label + ', before and after'">
                @for (line of v.diff; track $index) {
                  <div class="line" [class.line--added]="line.kind === 'added'" [class.line--removed]="line.kind === 'removed'"><span class="line__sign" aria-hidden="true">{{ sign(line) }}</span><span class="sr-only">{{ srPrefix(line) }}</span>{{ line.text || ' ' }}</div>
                }
              </div>
            } @else if (v.change.long) {
              <div class="change__text">{{ v.change.after }}</div>
            } @else if (v.change.before !== undefined) {
              <span class="change__before"><del>{{ v.change.before || '(none)' }}</del></span>
              <span class="change__arrow" aria-label="becomes">→</span>
              <span class="change__after"><ins>{{ v.change.after || '(none)' }}</ins></span>
            } @else {
              <span class="change__after">{{ v.change.after }}</span>
            }
          </dd>
        </div>
      }
    </dl>
  `,
  styles: [`
    .changes { display: grid; gap: 0.625rem; margin: 0; }
    .change { display: grid; gap: 0.25rem; min-width: 0; }
    .change__label { color: var(--text-secondary); font-size: 0.75rem; font-weight: 600; letter-spacing: 0.02em; text-transform: uppercase; }
    .change__value { align-items: baseline; display: flex; flex-wrap: wrap; font-size: 0.875rem; gap: 0.375rem; margin: 0; min-width: 0; overflow-wrap: anywhere; }
    .change__before del { color: var(--text-muted); }
    .change__after ins { text-decoration: none; font-weight: 500; }
    .change__arrow { color: var(--text-muted); }
    .change__text {
      background: var(--bg-input);
      border: 1px solid var(--border);
      border-radius: 0.5rem;
      font-family: var(--font-mono, ui-monospace, SFMono-Regular, Menlo, monospace);
      font-size: 0.75rem;
      line-height: 1.45;
      margin: 0;
      max-height: 16rem;
      overflow: auto;
      padding: 0.375rem 0;
      width: 100%;
    }
    .change__text:not(.change__text--diff) { padding-inline: 0.625rem; white-space: pre-wrap; }
    .line { padding: 0 0.625rem 0 1.25rem; text-indent: -1rem; white-space: pre-wrap; }
    .line__sign { color: var(--text-muted); display: inline-block; user-select: none; width: 1rem; }
    .line--added { background: color-mix(in srgb, var(--success) 14%, transparent); }
    .line--added .line__sign { color: var(--success); }
    .line--removed { background: color-mix(in srgb, var(--danger) 12%, transparent); color: var(--text-secondary); text-decoration: line-through; text-decoration-color: color-mix(in srgb, var(--danger) 45%, transparent); }
    .line--removed .line__sign { color: var(--danger); text-decoration: none; }
    .sr-only { clip: rect(0 0 0 0); height: 1px; overflow: hidden; position: absolute; white-space: nowrap; width: 1px; }
  `],
})
export class AgentPromptChangesComponent {
  readonly changes = input.required<AgentPromptChange[]>();

  readonly views = computed<ChangeView[]>(() =>
    this.changes().map(change => ({
      change,
      diff: change.long && change.before !== undefined ? lineDiff(change.before, change.after) : undefined,
    })),
  );

  sign(line: DiffLine): string {
    return line.kind === 'added' ? '+' : line.kind === 'removed' ? '−' : ' ';
  }

  srPrefix(line: DiffLine): string {
    return line.kind === 'added' ? 'Added: ' : line.kind === 'removed' ? 'Removed: ' : '';
  }
}
