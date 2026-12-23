import { DatePipe, DecimalPipe } from '@angular/common';
import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';

import { ContextBreakdown, ContextSegmentStat } from '../../../../../core/models/message.model';
import { ContextCostOutletComponent } from '../../../../../extensions/context-cost-outlet.component';
import { estimateInputAPICost } from '../../../helpers/api-pricing.helpers';
import { ContextBudgetView, contextBudgetView } from '../../../helpers/context-budget.helpers';
import { ContextTurn } from '../../../helpers/context-history.helpers';
import { ContextHistoryComponent } from './context-history.component';
import { HelpHintComponent } from '../../../../../shared/ui/help-hint/help-hint.component';
import { TooltipDirective } from '../../../../../shared/ui/tooltip/tooltip.directive';

interface KindMeta {
  label: string;
  description: string;
  color: string;
}

const KIND_META: Record<string, KindMeta> = {
  system_prompt: { label: 'System prompt', description: 'Base instructions + personality', color: 'hsl(221 70% 58%)' },
  checkpoint_summary: { label: 'Checkpoint summary', description: 'Compressed recap of earlier turns', color: 'hsl(199 75% 50%)' },
  scratchpad: { label: 'Scratchpad', description: 'This personality’s working notes about you', color: 'hsl(48 85% 55%)' },
  memory_context: { label: 'Memories', description: 'Long-term memories retrieved for this turn', color: 'hsl(280 60% 62%)' },
  retrieved_context: {
    label: 'Retrieved context',
    description: 'Entities, earlier conversations and files fetched before this turn (context depth)',
    color: 'hsl(292 45% 70%)',
  },
  mood: { label: 'Mode', description: 'Instructions from the thread’s active mode', color: 'hsl(330 70% 62%)' },
  skills: {
    label: 'Skills',
    description: 'Instructions of the skills active this turn (loaded, mode or message)',
    color: 'hsl(160 55% 48%)',
  },
  skills_index: { label: 'Skills index', description: 'The list of skills the agent may load', color: 'hsl(160 35% 62%)' },
  pre_context: {
    label: 'Turn context (before history)',
    description: 'Extra context sent with this turn, placed before the history',
    color: 'hsl(240 45% 66%)',
  },
  history_turn: { label: 'History', description: 'Recent verbatim conversation turns', color: 'hsl(162 62% 45%)' },
  attachment_context: { label: 'Attachments', description: 'Labels + content from attached files', color: 'hsl(24 80% 56%)' },
  tool_result: { label: 'Tool results', description: 'Tool calls and outputs carried in context', color: 'hsl(14 72% 58%)' },
  developer_context: { label: 'Developer notes', description: 'Extra per-turn instructions', color: 'hsl(210 12% 55%)' },
  post_context: {
    label: 'Turn context (before message)',
    description: 'Extra context sent with this turn, placed just before the message',
    color: 'hsl(240 30% 74%)',
  },
  tool_definitions: { label: 'Tool definitions', description: 'Function schemas available for this turn', color: 'hsl(262 52% 60%)' },
  vendor_prompt_other: {
    label: 'Vendor prompt / other',
    description: 'Vendor prompt, image tokens, and anything else we cannot accurately attribute',
    color: 'hsl(210 12% 55%)',
  },
  user_message: { label: 'Your message', description: 'The current user turn', color: 'hsl(146 55% 50%)' },
};

const FALLBACK_META: KindMeta = { label: 'Other', description: 'Additional context', color: 'var(--color-accent)' };

interface BreakdownRow {
  kind: string;
  label: string;
  description: string;
  color: string;
  tokens: number;
  segments: number;
  cacheable: boolean;
  images: number;
  sharePct: number;
  budgetPct: number;
}

@Component({
  selector: 'app-context-breakdown-tab',
  standalone: true,
  imports: [ContextCostOutletComponent, ContextHistoryComponent, DatePipe, DecimalPipe, HelpHintComponent, TooltipDirective],
  template: `
    <section class="tab-body" aria-label="Context breakdown">
      @if (breakdown(); as b) {
        @if (rows().length === 0) {
          <p class="state">No context snapshot for this turn yet.</p>
        } @else {
          <header class="xray-head">
            <span class="xray-head__title">
              <span class="xray-head__label">Turn context</span>
              <ui-help-hint label="What is turn context?" heading="Turn context" guide="context">
                Everything sent to the model for this reply, split by source. When a turn passes the checkpoint budget, older turns are
                compressed into the thread summary at the next checkpoint. An Advanced run is read against its own limit instead: past it,
                the run compacts its earlier steps before the next one.
              </ui-help-hint>
            </span>
            @if (b.captured_at) {
              <time class="xray-head__time" [attr.datetime]="b.captured_at">{{ b.captured_at | date: 'MMM d, h:mm a' }}</time>
            }
          </header>
          <div class="gauge" [class.gauge--over]="overBudget()">
            <div class="gauge__top">
              <span class="gauge__total">{{ format(total()) }}</span>
              <span class="gauge__budget" [uiTooltip]="budgetTooltip()">{{
                hasCeiling() ? '/ ' + format(displayBudget()) + ' tokens' : 'tokens'
              }}</span>
              @if (inputCost() || messageId()) {
                <app-context-cost-outlet [cost]="inputCost()" [messageId]="messageId()" />
              }
            </div>
            <div class="gauge__track" role="img" [attr.aria-label]="ariaSummary()" [class.gauge__track--over]="overBudget()">
              @for (row of rows(); track row.kind) {
                <span
                  class="gauge__slice"
                  [style.width.%]="row.budgetPct"
                  [style.background]="row.color"
                  [uiTooltip]="row.label + ': ' + format(row.tokens) + ' tokens'"
                ></span>
              }
              @if (ceilingMarkPct(); as mark) {
                <span class="gauge__past" [style.left.%]="mark" aria-hidden="true"></span>
                <span class="gauge__ceiling" [style.left.%]="mark" aria-hidden="true"></span>
              }
            </div>
            <div class="gauge__scale">
              <span [class.gauge__warn]="overBudget()">{{ fillLabel() }}</span>
              @if (overBudget()) {
                <span class="gauge__warn">{{ format(view()?.main?.overBy ?? 0) }} over</span>
              } @else if (hasCeiling()) {
                <span>{{ format(remaining()) }} free</span>
              }
            </div>
            @if (overBudget()) {
              <p class="gauge__notice" role="note">
                @if (view()?.kind === 'run') {
                  The run’s last call went past its own limit. A step can overshoot it; between steps, a run past it compacts: its earlier
                  steps are replaced by a work log of its plan, notes and newest tool calls, and the oldest calls are dropped.
                } @else {
                  Heavy turns can exceed this budget until the next compaction. This is normal: the thread will be compacted soon.
                }
              </p>
            }
            @if (view()?.checkpoint; as cp) {
              <div class="gauge__checkpoint" [class.gauge__checkpoint--over]="cp.over">
                <span
                  class="gauge__checkpoint-label"
                  uiTooltip="Checkpointing measures the run’s first call, not the work the run adds: past this budget, older turns get summarized"
                  >Thread checkpoint</span
                >
                <span class="gauge__checkpoint-value">
                  {{ format(cp.used) }} / {{ format(cp.ceiling) }} at turn start{{
                    cp.over ? ' · older turns get summarized at the next checkpoint' : ''
                  }}
                </span>
              </div>
            }
            @if (compactions() > 0) {
              <p class="gauge__note">
                Compacted {{ compactions() === 1 ? 'once' : compactions() + ' times' }} during this run. Tool results above count every call
                the run made, including ones compacted away, so the rows can add up to more than the total.
              </p>
            }
          </div>

          <app-context-history [turns]="turns()" [selectedId]="messageId()" (choose)="showTurn.emit($event)" />

          <ul class="legend">
            @for (row of rows(); track row.kind) {
              <li class="legend__row">
                <span class="legend__swatch" [style.background]="row.color"></span>
                <div class="legend__main">
                  <div class="legend__head">
                    <span class="legend__label">{{ row.label }}</span>
                    <span class="legend__percent">{{ row.sharePct | number: '1.0-0' }}%</span>
                  </div>
                  <div class="legend__bar">
                    <span class="legend__bar-fill" [style.width.%]="row.sharePct" [style.background]="row.color"></span>
                  </div>
                  <div class="legend__meta">
                    <span uiTooltip="Separate pieces of this kind in the prompt"
                      >{{ row.segments }} {{ row.segments === 1 ? 'segment' : 'segments' }}</span
                    >
                    @if (row.images > 0) {
                      <span>·</span>
                      <span>{{ row.images }} img</span>
                    }
                    @if (row.cacheable) {
                      <span>·</span>
                      <span class="legend__cache" uiTooltip="In the stable prompt prefix the provider can cache; not a confirmed hit"
                        >cacheable</span
                      >
                    }
                  </div>
                  <p class="legend__desc">{{ row.description }}</p>
                </div>
              </li>
            }
          </ul>

          <footer class="foot">
            @if (b.model) {
              <span class="foot__model">{{ b.model }}</span>
            }
            <span class="foot__note">Total reflects vendor-reported input usage when available; named buckets are estimates.</span>
            @if (inputCost(); as cost) {
              <span class="foot__note"
                >Input price: &#36;{{ cost.inputUsdPerMillion | number: '1.0-4' }}/1M · reviewed {{ cost.pricingCheckedAt }}. Output and
                non-token fees are not included.</span
              >
            }
          </footer>
        }
      } @else {
        <p class="state">Send a message to see what fills the model’s working memory for a turn.</p>
      }
    </section>
  `,
  styles: [
    `
      .tab-body {
        display: grid;
        gap: 0.9rem;
      }

      .state {
        color: var(--color-text-muted);
        font-size: 0.8rem;
        margin: 0;
      }

      .xray-head {
        align-items: baseline;
        border-bottom: 1px solid var(--color-border-base);
        display: flex;
        gap: 0.5rem;
        justify-content: space-between;
        padding-bottom: 0.5rem;
      }
      .xray-head__title {
        align-items: center;
        display: inline-flex;
        gap: 0.25rem;
      }
      .xray-head__label {
        color: var(--color-text-muted);
        font-size: 0.625rem;
        font-weight: 700;
        letter-spacing: 0.06em;
        text-transform: uppercase;
      }
      .xray-head__time {
        color: var(--color-text-secondary);
        font-size: 0.72rem;
        font-variant-numeric: tabular-nums;
      }

      .gauge {
        display: grid;
        gap: 0.4rem;
      }

      .gauge__top {
        align-items: baseline;
        display: flex;
        gap: 0.35rem;
      }
      .gauge__total {
        color: var(--color-text-primary);
        font-size: 1.35rem;
        font-weight: 700;
      }
      .gauge__budget {
        color: var(--color-text-muted);
        font-size: 0.8rem;
      }
      /*
     * The cost trails the total/budget pair at the row's right edge. The rule
     * has to live here, on the flex *item*, rather than on the .gauge__cost
     * span inside the outlet: since the cost display was extracted into
     * app-context-cost-outlet, that element is the flex child and the span is
     * one level down, where margin-left: auto resolves against a non-flex
     * parent and does nothing. Keeping it on the host also means any outlet
     * implementation -- including the private build's credit-cost UI -- lands
     * in the same place without restating the rule.
     *
     * Paired with the right-edge assertion in
     * e2e/tests/visual/context-xray.visual.spec.ts — change this rule and that
     * spec fails, which is how the original regression was caught. Keep them
     * in sync.
     *
     * No backticks anywhere in this comment: the styles block is a template
     * literal, so one would terminate it and fail the build with a "styles
     * could not be determined statically" compiler error.
     */
      .gauge__top app-context-cost-outlet {
        margin-left: auto;
      }

      .gauge__track {
        background: var(--color-surface-base);
        border: 1px solid var(--color-border-base);
        border-radius: 0.5rem;
        display: flex;
        height: 0.85rem;
        overflow: hidden;
        position: relative;
        width: 100%;
      }
      .gauge__track--over {
        border-color: var(--color-warning, #d97706);
        box-shadow: 0 0 0 1px var(--color-warning, #d97706) inset;
      }
      /* Past the ceiling: hatched over the slices so the overflow reads at a glance, in either theme. */
      .gauge__past {
        background: repeating-linear-gradient(
          135deg,
          color-mix(in srgb, var(--color-warning, #d97706) 55%, transparent) 0 3px,
          transparent 3px 6px
        );
        bottom: 0;
        position: absolute;
        right: 0;
        top: 0;
      }
      .gauge__ceiling {
        background: var(--color-warning, #d97706);
        bottom: 0;
        position: absolute;
        top: 0;
        transform: translateX(-1px);
        width: 2px;
      }
      .gauge--over .gauge__total {
        color: var(--color-warning, #d97706);
      }
      .gauge__notice {
        background: color-mix(in srgb, var(--color-warning, #d97706) 12%, transparent);
        border-left: 3px solid var(--color-warning, #d97706);
        border-radius: 0.35rem;
        color: var(--color-text-secondary);
        font-size: 0.74rem;
        margin: 0;
        padding: 0.4rem 0.55rem;
      }
      .gauge__checkpoint {
        align-items: baseline;
        color: var(--color-text-muted);
        display: flex;
        flex-wrap: wrap;
        font-size: 0.72rem;
        gap: 0.25rem 0.5rem;
        justify-content: space-between;
      }
      .gauge__checkpoint-label {
        font-weight: 600;
      }
      .gauge__checkpoint-value {
        font-variant-numeric: tabular-nums;
      }
      .gauge__checkpoint--over .gauge__checkpoint-value {
        color: var(--color-warning, #d97706);
        font-weight: 600;
      }
      .gauge__note {
        color: var(--color-text-muted);
        font-size: 0.72rem;
        margin: 0;
      }
      .gauge__slice {
        display: block;
        height: 100%;
      }
      .gauge__slice:not(:last-child) {
        border-right: 1px solid color-mix(in srgb, var(--color-surface-base) 55%, transparent);
      }

      .gauge__scale {
        color: var(--color-text-muted);
        display: flex;
        font-size: 0.72rem;
        justify-content: space-between;
      }
      .gauge__warn {
        color: var(--color-warning, #d97706);
        font-weight: 600;
      }

      .legend {
        display: grid;
        gap: 0.7rem;
        list-style: none;
        margin: 0;
        padding: 0;
      }
      .legend__row {
        display: grid;
        gap: 0.35rem;
        grid-template-columns: 0.6rem 1fr;
      }
      .legend__swatch {
        border-radius: 0.2rem;
        height: 0.6rem;
        margin-top: 0.28rem;
        width: 0.6rem;
      }
      .legend__main {
        display: grid;
        gap: 0.25rem;
        min-width: 0;
      }

      .legend__head {
        align-items: baseline;
        display: flex;
        gap: 0.5rem;
        justify-content: space-between;
      }
      .legend__label {
        color: var(--color-text-primary);
        font-size: 0.83rem;
        font-weight: 600;
      }
      .legend__percent {
        color: var(--color-text-secondary);
        font-size: 0.8rem;
        font-variant-numeric: tabular-nums;
      }
      .legend__bar {
        background: var(--color-surface-base);
        border-radius: 999px;
        height: 0.3rem;
        overflow: hidden;
        width: 100%;
      }
      .legend__bar-fill {
        border-radius: 999px;
        display: block;
        height: 100%;
        min-width: 2px;
      }

      .legend__meta {
        align-items: center;
        color: var(--color-text-muted);
        display: flex;
        flex-wrap: wrap;
        font-size: 0.72rem;
        gap: 0.3rem;
      }
      .legend__cache {
        background: color-mix(in srgb, var(--color-accent) 16%, transparent);
        border-radius: 0.35rem;
        color: var(--color-accent);
        padding: 0 0.3rem;
      }
      .legend__desc {
        color: var(--color-text-muted);
        font-size: 0.74rem;
        margin: 0;
      }

      .foot {
        border-top: 1px solid var(--color-border-base);
        color: var(--color-text-muted);
        display: grid;
        font-size: 0.72rem;
        gap: 0.2rem;
        padding-top: 0.6rem;
      }
      .foot__model {
        color: var(--color-text-secondary);
        font-weight: 600;
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ContextBreakdownTabComponent {
  readonly breakdown = input<ContextBreakdown | null>(null);
  /** Owning message id of the shown breakdown; forwarded to the cost outlet (used by private builds). */
  readonly messageId = input<string | null>(null);
  /** The thread's loaded replies with a snapshot, for the history chart. */
  readonly turns = input<readonly ContextTurn[]>([]);
  /** A reply was chosen in the history chart. */
  readonly showTurn = output<ContextTurn>();
  readonly inputCost = computed(() => estimateInputAPICost(this.breakdown()));

  readonly total = computed(() => {
    const b = this.breakdown();
    if (!b) return 0;
    if (typeof b.total_tokens === 'number' && b.total_tokens > 0) return b.total_tokens;
    return this.sumSegments(b.segments);
  });

  /** The limits this snapshot is read against, as the server recorded them (#397). */
  readonly view = computed<ContextBudgetView | null>(() => {
    const b = this.breakdown();
    return b ? contextBudgetView(b, this.total()) : null;
  });

  /** The gauge's ceiling: the checkpoint budget, or an Advanced run's own limit (0 when none). */
  private readonly ceiling = computed(() => this.view()?.main.ceiling ?? 0);
  readonly hasCeiling = computed(() => this.ceiling() > 0);
  readonly compactions = computed(() => this.view()?.compactions ?? 0);

  /** The track's scale: the ceiling, or the total when it is past it. */
  readonly budget = computed(() => Math.max(this.ceiling(), this.total(), 1));

  readonly displayBudget = computed(() => (this.ceiling() > 0 ? this.ceiling() : this.budget()));

  readonly remaining = computed(() => Math.max(this.budget() - this.total(), 0));
  readonly overBudget = computed(() => this.view()?.main.over ?? false);
  readonly fillPct = computed(() => Math.round(Math.min(this.total() / this.budget(), 1) * 100));

  /** Where the ceiling falls on an over-budget track, as a percentage of its width; null within budget. */
  readonly ceilingMarkPct = computed(() => (this.overBudget() ? (this.ceiling() / this.total()) * 100 : null));

  readonly fillLabel = computed(() => {
    const view = this.view();
    if (!view || !this.hasCeiling()) return 'No limit recorded';
    const limit = view.kind === 'run' ? 'run limit' : 'checkpoint budget';
    return `${view.main.usedPct}% of ${limit}`;
  });

  readonly budgetTooltip = computed(() => {
    if (this.view()?.kind !== 'run') return 'Checkpoint budget: past this, older turns get summarized';
    return this.hasCeiling()
      ? 'Advanced run limit: past this, the run compacts its earlier steps into a work log before the next step'
      : 'This Advanced run recorded no limit of its own';
  });

  readonly rows = computed<BreakdownRow[]>(() => {
    const b = this.breakdown();
    if (!b || !Array.isArray(b.segments)) return [];
    const total = this.total() || 1;
    const budget = this.budget() || 1;
    const merged = new Map<string, ContextSegmentStat>();
    for (const segment of b.segments) {
      if (!segment || segment.tokens <= 0) continue;
      const kind = segment.kind === 'expression_portrait' ? 'developer_context' : segment.kind;
      const existing = merged.get(kind);
      if (existing) {
        existing.tokens += segment.tokens;
        existing.segments += segment.segments ?? 0;
        existing.cacheable ||= !!segment.cacheable;
        existing.images = (existing.images ?? 0) + (segment.images ?? 0);
      } else {
        merged.set(kind, { ...segment, kind });
      }
    }
    return [...merged.values()].map(seg => this.toRow(seg, total, budget)).sort((a, b2) => b2.tokens - a.tokens);
  });

  ariaSummary(): string {
    const parts = this.rows().map(r => `${r.label} ${r.sharePct.toFixed(0)}%`);
    const over = this.overBudget() ? `, ${this.format(this.view()?.main.overBy ?? 0)} tokens over` : '';
    return `Context is ${this.fillLabel()}${over}: ${parts.join(', ')}.`;
  }

  format(n: number): string {
    return Math.round(n).toLocaleString();
  }

  private toRow(seg: ContextSegmentStat, total: number, budget: number): BreakdownRow {
    const meta = KIND_META[seg.kind] ?? FALLBACK_META;
    return {
      kind: seg.kind,
      label: meta.label,
      description: meta.description,
      color: meta.color,
      tokens: seg.tokens,
      segments: seg.segments ?? 0,
      cacheable: !!seg.cacheable,
      images: seg.images ?? 0,
      sharePct: (seg.tokens / total) * 100,
      budgetPct: Math.min((seg.tokens / budget) * 100, 100),
    };
  }

  private sumSegments(segments: ContextSegmentStat[] | undefined): number {
    if (!Array.isArray(segments)) return 0;
    return segments.reduce((acc, s) => acc + (s?.tokens ?? 0), 0);
  }
}
