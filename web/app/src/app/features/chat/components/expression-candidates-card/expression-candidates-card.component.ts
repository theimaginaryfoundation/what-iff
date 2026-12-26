import { AsyncPipe } from '@angular/common';
import { ChangeDetectionStrategy, Component, computed, DestroyRef, effect, inject, input, signal, untracked } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { forkJoin, Observable, of } from 'rxjs';
import { catchError, finalize, map, switchMap } from 'rxjs/operators';

import { parseExpressionCandidatesProgress } from '../../../../core/models/personality-media-job.model';
import { PersonalityExpression } from '../../../../core/models/personality.model';
import { ToolCallView } from '../../../../core/models/toolcall.model';
import { AuthImagePipe } from '../../../../core/pipes/auth-image.pipe';
import { ImageGalleryService } from '../../../../core/services/image-gallery.service';
import { PersonalityMediaJobService } from '../../../../core/services/personality-media-job.service';
import { PersonalityService } from '../../../../core/services/personality.service';
import { ButtonComponent } from '../../../../shared/ui/button/button.component';
import { CheckIconComponent, XIconComponent } from '../../../../shared/ui/icons';
import { SpinnerComponent } from '../../../../shared/ui/spinner/spinner.component';
import { TooltipDirective } from '../../../../shared/ui/tooltip/tooltip.directive';
import { expressionNameFromKey } from '../../../personality/helpers/expressions.helpers';
import {
  applyExpressions,
  CardCandidate,
  candidatesFromOutput,
  candidatesFromProgress,
  cardSummary,
  GenerateExpressionsOutput,
  parseGenerateExpressionsOutput,
} from './expression-candidates-card.helpers';

/**
 * The chat card for a `generate_expressions` call: the portraits an agent generated for its
 * personality, each of which the person keeps (saved as that expression) or discards (deleted).
 * Saving uses the same calls as the Generate modal. The card reads the personality's expressions
 * on load, so it shows what was kept elsewhere (in the personality's expressions, say). When the
 * tool returned before the run finished (`pending`), the card polls the run.
 */
@Component({
  selector: 'app-expression-candidates-card',
  standalone: true,
  imports: [AsyncPipe, AuthImagePipe, ButtonComponent, CheckIconComponent, SpinnerComponent, TooltipDirective, XIconComponent],
  template: `
    @if (output(); as out) {
      <section class="card" role="region" [attr.aria-label]="heading()" data-testid="expression-candidates-card">
        <header class="card__head">
          <h2 class="card__title">{{ heading() }}</h2>
          <span class="card__status" aria-live="polite">{{ statusText() }}</span>
        </header>

        @if (error(); as message) {
          <p class="card__error" role="alert">{{ message }}</p>
        }

        @if (generating()) {
          <div class="card__waiting">
            <ui-spinner [size]="20" ariaLabel="Generating expressions" />
            <span>Generating — this takes about a minute.</span>
          </div>
        } @else if (candidates().length) {
          <ul class="card__grid" role="list" aria-label="Generated expressions">
            @for (c of candidates(); track c.imageId) {
              <li
                class="cell"
                [class.cell--keep]="c.state === 'keep' || c.state === 'kept'"
                [class.cell--discard]="c.state === 'discard'"
                [class.cell--gone]="c.state === 'gone'"
                data-testid="expression-candidate"
              >
                <div class="cell__frame">
                  @if (c.state !== 'gone') {
                    <img class="cell__img" [src]="(thumbUrl(c.imageId) | authImage | async) ?? ''" [alt]="label(c.key)" decoding="async" />
                  } @else {
                    <span class="cell__gone">Discarded</span>
                  }
                  @if (c.state === 'undecided' || c.state === 'keep' || c.state === 'discard') {
                    <div class="cell__actions">
                      <button
                        type="button"
                        class="cell__btn cell__btn--keep"
                        [class.cell__btn--on]="c.state === 'keep'"
                        [attr.aria-pressed]="c.state === 'keep'"
                        [attr.aria-label]="'Keep ' + label(c.key)"
                        [uiTooltip]="
                          c.replacesExisting ? 'Keep: replaces the current ' + label(c.key) + ' image' : 'Keep as ' + label(c.key)
                        "
                        [disabled]="saving()"
                        (click)="choose(c.imageId, 'keep')"
                      >
                        <ui-check-icon [size]="14" />
                      </button>
                      <button
                        type="button"
                        class="cell__btn cell__btn--discard"
                        [class.cell__btn--on]="c.state === 'discard'"
                        [attr.aria-pressed]="c.state === 'discard'"
                        [attr.aria-label]="'Discard ' + label(c.key)"
                        uiTooltip="Discard: deleted when you save"
                        [disabled]="saving()"
                        (click)="choose(c.imageId, 'discard')"
                      >
                        <ui-x-icon [size]="14" />
                      </button>
                    </div>
                  }
                </div>
                <p class="cell__label">
                  @if (c.state === 'kept') {
                    <span class="cell__kept">✓ {{ label(c.keptAs ?? c.key) }}</span>
                  } @else {
                    {{ label(c.key) }}
                  }
                </p>
              </li>
            }
          </ul>
        }

        <footer class="card__footer">
          <p class="card__note">Unkept portraits are deleted after a week.</p>
          @if (pendingCount() > 0) {
            <ui-button
              size="xs"
              variant="primary"
              [loading]="saving()"
              [disabled]="saving()"
              (click)="save()"
              data-testid="expression-candidates-save"
            >
              {{ saveLabel() }}
            </ui-button>
          }
        </footer>
      </section>
    }
  `,
  styles: [
    `
      :host {
        display: block;
        width: min(100%, 35rem);
        margin-inline: auto;
      }
      .card {
        background: var(--bg-card);
        border: 1px solid var(--border);
        border-radius: 0.75rem;
        overflow: hidden;
      }
      .card__head {
        align-items: baseline;
        border-bottom: 1px solid var(--border);
        display: flex;
        flex-wrap: wrap;
        gap: 0.5rem;
        justify-content: space-between;
        padding: 0.5rem 0.75rem;
      }
      .card__title {
        color: var(--text-primary);
        font-size: var(--text-sm);
        font-weight: 600;
        margin: 0;
        min-width: 0;
        overflow-wrap: anywhere;
      }
      .card__status {
        color: var(--text-muted);
        font-size: var(--text-xs);
      }
      .card__error {
        color: var(--color-danger, #ef4444);
        font-size: var(--text-xs);
        margin: 0;
        padding: 0.5rem 0.75rem 0;
      }
      .card__waiting {
        align-items: center;
        color: var(--text-secondary);
        display: flex;
        font-size: var(--text-xs);
        gap: 0.5rem;
        justify-content: center;
        padding: 1.5rem 0.75rem;
      }
      .card__grid {
        display: grid;
        gap: 0.5rem;
        grid-template-columns: repeat(3, minmax(0, 1fr));
        list-style: none;
        margin: 0;
        padding: 0.75rem;
      }
      .cell {
        border: 1px solid var(--border);
        border-radius: 0.5rem;
        display: flex;
        flex-direction: column;
        min-width: 0;
        overflow: hidden;
      }
      .cell--keep {
        border-color: var(--accent);
      }
      .cell--discard .cell__img {
        opacity: 0.3;
      }
      .cell__frame {
        aspect-ratio: 1 / 1;
        background: var(--bg-base);
        position: relative;
      }
      .cell__img {
        display: block;
        height: 100%;
        object-fit: cover;
        transition: opacity 150ms ease;
        width: 100%;
      }
      .cell__gone {
        align-items: center;
        color: var(--text-muted);
        display: flex;
        font-size: var(--text-xs);
        height: 100%;
        justify-content: center;
      }
      .cell__actions {
        bottom: 0;
        display: flex;
        gap: 0.375rem;
        inset-inline: 0;
        justify-content: center;
        padding: 0.375rem;
        position: absolute;
      }
      .cell__btn {
        align-items: center;
        background: rgb(0 0 0 / 0.45);
        border: 1px solid rgb(255 255 255 / 0.3);
        border-radius: 999px;
        color: rgb(255 255 255 / 0.85);
        display: inline-flex;
        height: 1.75rem;
        justify-content: center;
        width: 1.75rem;
      }
      .cell__btn--keep.cell__btn--on {
        background: #059669;
        border-color: #059669;
        color: #fff;
      }
      .cell__btn--discard.cell__btn--on {
        background: #dc2626;
        border-color: #dc2626;
        color: #fff;
      }
      .cell__btn:focus-visible {
        outline: 2px solid var(--focus-ring);
        outline-offset: 1px;
      }
      .cell__label {
        color: var(--text-secondary);
        font-size: var(--text-xs);
        margin: 0;
        overflow-wrap: anywhere;
        padding: 0.25rem 0.375rem;
        text-align: center;
      }
      .cell__kept {
        color: var(--text-primary);
        font-weight: 600;
      }
      .card__footer {
        align-items: center;
        border-top: 1px solid var(--border);
        display: flex;
        flex-wrap: wrap;
        gap: 0.5rem;
        justify-content: flex-end;
        padding: 0.5rem 0.75rem;
      }
      .card__note {
        color: var(--text-muted);
        flex: 1 1 10rem;
        font-size: var(--text-xs);
        margin: 0;
        min-width: 0;
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ExpressionCandidatesCardComponent {
  private readonly personalities = inject(PersonalityService);
  private readonly gallery = inject(ImageGalleryService);
  private readonly mediaJobs = inject(PersonalityMediaJobService);
  private readonly destroyRef = inject(DestroyRef);

  readonly toolCall = input.required<ToolCallView>();

  readonly output = computed<GenerateExpressionsOutput | null>(() => parseGenerateExpressionsOutput(this.toolCall().tool_output));
  readonly candidates = signal<CardCandidate[]>([]);
  readonly generating = signal(false);
  readonly saving = signal(false);
  readonly error = signal<string | null>(null);

  readonly heading = computed(() => {
    const name = this.output()?.personality_name?.trim();
    return name ? `Expressions for ${name}` : 'Generated expressions';
  });
  readonly pendingCount = computed(() => this.candidates().filter(c => c.state === 'keep' || c.state === 'discard').length);
  readonly saveLabel = computed(() => {
    const keep = this.candidates().filter(c => c.state === 'keep').length;
    const discard = this.candidates().filter(c => c.state === 'discard').length;
    const parts = [];
    if (keep) parts.push(`keep ${keep}`);
    if (discard) parts.push(`discard ${discard}`);
    const text = parts.join(', ');
    return text.charAt(0).toUpperCase() + text.slice(1);
  });
  readonly statusText = computed(() => {
    if (this.generating()) return 'Generating…';
    if (this.saving()) return 'Saving…';
    return this.candidates().length ? cardSummary(this.candidates()) : '';
  });

  /** The output this card was last set up for, so a re-render with the same call does nothing. */
  private loadedFor: string | null = null;

  constructor() {
    effect(() => {
      const out = this.output();
      if (!out) return;
      const marker = `${out.job_id}:${out.status}`;
      if (marker === this.loadedFor) return;
      this.loadedFor = marker;
      untracked(() => this.load(out));
    });
  }

  label(key: string): string {
    return expressionNameFromKey(key);
  }

  thumbUrl(imageId: string): string {
    return this.gallery.getImageUrl(imageId, 'thumbnail');
  }

  choose(imageId: string, choice: 'keep' | 'discard'): void {
    this.candidates.update(list => list.map(c => (c.imageId === imageId ? { ...c, state: c.state === choice ? 'undecided' : choice } : c)));
  }

  save(): void {
    const out = this.output();
    if (!out?.personality_id || this.saving()) return;
    const pid = out.personality_id;
    const list = this.candidates();
    const keepers = list.filter(c => c.state === 'keep');
    const discards = list.filter(c => c.state === 'discard');
    this.error.set(null);
    this.saving.set(true);

    // Each change succeeds or fails on its own, so one failure doesn't hide the others' success.
    const ok = (o: Observable<unknown>) =>
      o.pipe(
        map(() => true),
        catchError(() => of(false)),
      );
    const ops: Observable<SaveOutcome>[] = [
      ...keepers.map(c => ok(this.personalities.upsertExpression(pid, c.key, { image_id: c.imageId })).pipe(map(done => ({ c, done })))),
      ...discards.map(c => ok(this.gallery.deleteImage(c.imageId)).pipe(map(done => ({ c, done })))),
    ];
    forkJoin(ops)
      .pipe(
        switchMap(outcomes =>
          this.personalities.listExpressions(pid).pipe(
            map(rows => ({ outcomes, rows })),
            catchError(() => of({ outcomes, rows: null })),
          ),
        ),
        // However the save ends (even an unexpected error), the card is usable again.
        finalize(() => this.saving.set(false)),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe({
        next: ({ outcomes, rows }) => {
          this.candidates.update(cur => applySaveOutcomes(cur, outcomes, rows));
          const failed = outcomes.filter(o => !o.done).length;
          if (failed) {
            const saved = outcomes.length - failed;
            this.error.set(
              saved
                ? `${saved} saved, but ${failed} couldn't be. They're still marked; save again to retry.`
                : "Couldn't save your choices. They're still marked; save again to retry.",
            );
          }
        },
        error: () => this.error.set("Couldn't save your choices. They're still marked; save again to retry."),
      });
  }

  private load(out: GenerateExpressionsOutput): void {
    if (out.status === 'ready') {
      this.refresh(candidatesFromOutput(out));
      return;
    }
    // pending: the run was still going when the tool returned.
    this.generating.set(true);
    this.mediaJobs
      .pollUntilTerminal(out.job_id!)
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe({
        next: job => {
          if (job.status === 'complete') {
            this.generating.set(false);
            const progress = parseExpressionCandidatesProgress(job.progress);
            if (!progress?.candidates?.length) {
              this.error.set('Generation finished without results.');
              return;
            }
            this.personalities
              .listExpressions(out.personality_id!)
              .pipe(takeUntilDestroyed(this.destroyRef))
              .subscribe({
                next: rows => this.refresh(candidatesFromProgress(progress, rows)),
                error: () => this.refresh(candidatesFromProgress(progress, [])),
              });
          } else if (job.status === 'failed' || job.status === 'cancelled') {
            this.generating.set(false);
            this.error.set(job.error || 'Expression generation failed. No credits were charged.');
          }
        },
        error: err => {
          this.generating.set(false);
          this.error.set(err?.message ?? 'Could not check on the generation.');
        },
      });
  }

  /** Shows the candidates as they stand now: kept ones (anywhere) and deleted ones marked. */
  private refresh(fresh: CardCandidate[]): void {
    const pid = this.output()?.personality_id;
    this.candidates.set(fresh);
    if (!pid || !fresh.length) return;
    this.personalities
      .listExpressions(pid)
      .pipe(
        switchMap(rows => {
          const kept = applyExpressions(fresh, rows);
          const checks = kept.map(c =>
            c.state === 'kept'
              ? of(c)
              : this.gallery.getFileInfo(c.imageId).pipe(
                  map(() => c),
                  catchError(err => of(err?.status === 404 ? { ...c, state: 'gone' as const } : c)),
                ),
          );
          return forkJoin(checks);
        }),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe({
        next: checked => this.candidates.update(current => mergeChecked(current, fresh, checked)),
        error: () => undefined,
      });
  }
}

/**
 * Takes over what the server said about each candidate, except where the person made or saved a
 * choice while it was asked: that stands, unless the image turned out to be kept or deleted already.
 */
function mergeChecked(
  current: readonly CardCandidate[],
  asked: readonly CardCandidate[],
  checked: readonly CardCandidate[],
): CardCandidate[] {
  const untouched = new Set(asked);
  const byId = new Map(checked.map(c => [c.imageId, c]));
  return current.map(c => {
    const answer = byId.get(c.imageId);
    if (!answer) return c;
    return untouched.has(c) || answer.state === 'kept' || answer.state === 'gone' ? answer : c;
  });
}

/** One change a save made: keeping or discarding `c`, and whether it went through. */
interface SaveOutcome {
  c: CardCandidate;
  done: boolean;
}

/**
 * Where the candidates stand after a save: a discard that went through is gone, a keep that went
 * through is kept, and anything that failed keeps its pending choice for a retry. With the
 * personality's expressions (`rows`) the kept ones are read from them, so a keep made elsewhere in
 * the meantime shows too.
 */
export function applySaveOutcomes(
  candidates: readonly CardCandidate[],
  outcomes: readonly SaveOutcome[],
  rows: readonly PersonalityExpression[] | null,
): CardCandidate[] {
  const byId = new Map(outcomes.map(o => [o.c.imageId, o]));
  const next = candidates.map(c => {
    const o = byId.get(c.imageId);
    if (!o?.done) return c;
    if (c.state === 'discard') return { ...c, state: 'gone' as const };
    return rows ? c : { ...c, state: 'kept' as const, keptAs: c.key };
  });
  return rows ? applyExpressions(next, rows) : next;
}
