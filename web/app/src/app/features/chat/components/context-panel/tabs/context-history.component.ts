import { DatePipe } from '@angular/common';
import { ChangeDetectionStrategy, Component, ElementRef, computed, inject, input, output, signal } from '@angular/core';

import { TooltipDirective } from '../../../../../shared/ui/tooltip/tooltip.directive';
import { CONTEXT_GROUPS, ContextHistoryPoint, ContextTurn, contextHistory } from '../../../helpers/context-history.helpers';

/** Fewer replies than this say nothing the gauge above does not. */
const MIN_TURNS = 3;

/**
 * How the thread's context filled up, reply by reply: a column per loaded reply, stacked by source,
 * growing until a checkpoint folds the older turns away. Pointing at a column reads it out below the
 * chart; choosing one shows that reply in the X-ray. Arrow keys move between columns.
 */
@Component({
  selector: 'app-context-history',
  standalone: true,
  imports: [DatePipe, TooltipDirective],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    @if (points().length >= minTurns) {
      <section class="history" aria-labelledby="context-history-title" data-testid="context-history">
        <h3 class="history__title" id="context-history-title">Last {{ points().length }} replies</h3>
        <div class="plot" role="group" aria-label="Context used by each reply, oldest first" (keydown)="onKey($event)" (pointerleave)="hoveredId.set(null)">
          @if (sharedCeiling(); as ceiling) {
            <span class="ceiling" [style.bottom.%]="(ceiling / scale()) * 100" aria-hidden="true"><span class="ceiling__label">Limit {{ format(ceiling) }}</span></span>
          }
          @for (p of points(); track p.id) {
            <button
              type="button"
              class="column"
              [class.column--selected]="p.id === selected()?.id"
              [class.column--checkpoint]="p.afterCheckpoint"
              [attr.data-id]="p.id"
              [attr.aria-label]="describe(p)"
              [attr.aria-pressed]="p.id === selected()?.id"
              [attr.tabindex]="p.id === selected()?.id ? 0 : -1"
              (pointerenter)="hoveredId.set(p.id)"
              (focus)="hoveredId.set(p.id)"
              (blur)="hoveredId.set(null)"
              (click)="choose.emit(p)"
            >
              <span class="stack" [style.height.%]="(p.total / scale()) * 100">
                @for (tokens of p.groups; track $index) {
                  @if (tokens > 0) {
                    <span class="part" [attr.data-group]="groups[$index].key" [style.flex-grow]="tokens"></span>
                  }
                }
              </span>
            </button>
          }
        </div>
        @if (shown(); as p) {
          <div class="readout" data-testid="context-history-readout">
            <p class="readout__head">
              <strong>{{ format(p.total) }} tokens</strong>
              <span>{{ p.capturedAt | date: 'MMM d, h:mm a' }}</span>
            </p>
            <ul class="readout__groups">
              @for (group of groups; track group.key) {
                <li [class.readout__none]="p.groups[$index] <= 0">
                  <span class="key" [attr.data-group]="group.key"></span>
                  <span [uiTooltip]="group.hint">{{ group.label }}</span>
                  <span class="readout__value">{{ format(p.groups[$index]) }}</span>
                </li>
              }
            </ul>
            @if (p.afterCheckpoint) {
              <p class="readout__note">Older turns were summarized just before this reply.</p>
            }
          </div>
        }
      </section>
    }
  `,
  styles: [`
    /* Categorical slots checked for colour-blind separation in this stacking order, in each theme. */
    :host { --instructions: #257de0; --memory: #f47230; --conversation: #00b894; --files: #f2a600; --other: var(--color-text-muted); display: block; }
    :host-context([data-theme='dark']) { --instructions: #338ced; --memory: #e76624; --conversation: #00a888; --files: #d28e05; }
    [data-group='instructions'] { background: var(--instructions); }
    [data-group='memory'] { background: var(--memory); }
    [data-group='conversation'] { background: var(--conversation); }
    [data-group='files'] { background: var(--files); }
    [data-group='other'] { background: var(--other); }

    .history { display: grid; gap: 0.5rem; }
    .history__title { color: var(--color-text-secondary); font-size: 0.75rem; font-weight: 600; margin: 0; }

    .plot { border-bottom: 1px solid var(--color-border-base); display: flex; height: 6rem; margin-top: 0.5rem; position: relative; }
    .column { align-items: flex-end; background: none; border: 0; cursor: pointer; display: flex; flex: 1 1 0; height: 100%; justify-content: center; max-width: 1.625rem; min-width: 0; padding: 0 1px; position: relative; }
    .column:hover, .column:focus-visible { background: color-mix(in srgb, var(--color-text-primary) 8%, transparent); }
    .column:focus-visible { outline: 2px solid var(--color-accent); outline-offset: 1px; z-index: 1; }
    .stack { border-radius: 0.1875rem 0.1875rem 0 0; display: flex; flex-direction: column-reverse; gap: 1px; min-height: 2px; overflow: hidden; width: 100%; }
    .column--selected { background: color-mix(in srgb, var(--color-text-primary) 14%, transparent); box-shadow: 0 2px 0 var(--color-text-primary); }
    .part { display: block; flex-basis: 0; min-height: 0; }
    /* A checkpoint sits on the axis under the first reply after it; the readout says it in words. */
    .column--checkpoint::after { background: var(--color-text-secondary); border-radius: 999px; bottom: -0.5rem; content: ''; height: 0.25rem; left: 50%; position: absolute; transform: translateX(-50%); width: 0.25rem; }

    .ceiling { border-top: 1.5px dashed var(--color-text-secondary); left: 0; pointer-events: none; position: absolute; right: 0; z-index: 1; }
    .ceiling__label { background: var(--color-surface-elevated, var(--color-surface-base)); bottom: 0.125rem; color: var(--color-text-secondary); font-size: 0.6875rem; position: absolute; right: 0; }

    .readout { display: grid; font-size: 0.75rem; gap: 0.375rem; padding-top: 0.25rem; }
    .readout__head { color: var(--color-text-secondary); display: flex; justify-content: space-between; margin: 0; }
    .readout__head strong { color: var(--color-text-primary); }
    .readout__groups { display: grid; gap: 0.125rem 1rem; grid-template-columns: 1fr 1fr; list-style: none; margin: 0; padding: 0; }
    .readout__groups li { align-items: center; color: var(--color-text-secondary); display: flex; gap: 0.375rem; min-width: 0; }
    .readout__groups .readout__none { opacity: 0.6; }
    .readout__value { color: var(--color-text-primary); font-variant-numeric: tabular-nums; margin-left: auto; }
    .key { border-radius: 0.125rem; flex-shrink: 0; height: 0.5rem; width: 0.5rem; }
    .readout__note { color: var(--color-text-secondary); margin: 0; }
  `],
})
export class ContextHistoryComponent {
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);

  readonly turns = input.required<readonly ContextTurn[]>();
  /** The reply the X-ray shows. */
  readonly selectedId = input<string | null>(null);
  /** A column was chosen. */
  readonly choose = output<ContextHistoryPoint>();

  readonly minTurns = MIN_TURNS;
  readonly groups = CONTEXT_GROUPS;
  readonly points = computed(() => contextHistory(this.turns()));
  readonly hoveredId = signal<string | null>(null);
  /** The shown reply's column, or the newest when that reply is not in the chart, so Tab always lands on one. */
  readonly selected = computed(() => this.find(this.selectedId()) ?? this.points().at(-1) ?? null);
  readonly shown = computed(() => this.find(this.hoveredId()) ?? this.selected());

  private readonly highest = computed(() => Math.max(1, ...this.points().map(p => p.total)));
  /** One limit line, only while every reply had the same one and it would not squash the columns. */
  readonly sharedCeiling = computed(() => {
    const ceiling = this.points()[0]?.ceiling ?? 0;
    return this.points().every(p => p.ceiling === ceiling) && ceiling <= this.highest() * 1.6 ? ceiling : 0;
  });
  readonly scale = computed(() => Math.max(this.highest(), this.sharedCeiling()));

  describe(p: ContextHistoryPoint): string {
    const parts = this.groups.flatMap((group, i) => (p.groups[i] > 0 ? [`${group.label} ${this.format(p.groups[i])}`] : []));
    const note = p.afterCheckpoint ? '. Older turns were summarized just before this reply' : '';
    return `${this.format(p.total)} tokens: ${parts.join(', ')}${note}`;
  }

  format(n: number): string {
    return Math.round(n).toLocaleString();
  }

  onKey(event: KeyboardEvent): void {
    const points = this.points();
    const at = points.findIndex(p => p.id === (event.target as HTMLElement).dataset['id']);
    const to = { ArrowLeft: at - 1, ArrowRight: at + 1, Home: 0, End: points.length - 1 }[event.key];
    if (to === undefined) return;
    event.preventDefault();
    this.host.nativeElement.querySelectorAll<HTMLButtonElement>('.column')[Math.min(Math.max(to, 0), points.length - 1)]?.focus();
  }

  private find(id: string | null): ContextHistoryPoint | null {
    return (id && this.points().find(p => p.id === id)) || null;
  }
}
