import { ChangeDetectionStrategy, Component, computed, DestroyRef, inject, input, output, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { catchError, concatMap, from, map, of } from 'rxjs';

import { MemoryService } from '../../../core/services/memory.service';
import { saveBlobAsFile } from '../../../core/utils/download.helpers';
import { BadgeComponent, BadgeIntent } from '../../../shared/ui/badge/badge.component';
import { ButtonComponent } from '../../../shared/ui/button/button.component';
import { ModalComponent } from '../../../shared/ui/modal/modal.component';
import {
  buildMemoryImportTemplate,
  MEMORY_IMPORT_MAX_ROWS,
  MEMORY_IMPORT_TEMPLATE_FILENAME,
  MemoryImportRow,
  parseMemoryImportCsv,
} from '../helpers/memory-import.helpers';
import { excerpt } from '../helpers/memory-vm.helpers';
import { MemoryPersonalityOption } from './memory-form.component';

/**
 * Rows per POST /memory/batch request: the API's cap (models.MaxMemoryBatchIDs). Batches go one
 * after another, so the progress line still moves on a large file.
 */
export const IMPORT_BATCH_SIZE = 100;

/** Spreadsheets of a few hundred memories are far below this; anything bigger is the wrong file. */
const MAX_FILE_BYTES = 2 * 1024 * 1024;

type RowOutcome = { status: 'created' } | { status: 'failed'; message: string };

export interface MemoryImportRowView {
  rowNumber: number;
  excerpt: string;
  targetLabel: string;
  statusLabel: string;
  intent: BadgeIntent;
  /** The validation or server error for this row. */
  message: string | null;
}

/**
 * Bulk memory import from a CSV file (format: helpers/memory-import.helpers.ts). The file is
 * parsed and validated in the browser, the person reviews every row, then the valid rows are
 * created with POST /memory/batch, IMPORT_BATCH_SIZE at a time. The batch reports each row it
 * could not create by position, so the summary can say which rows failed and why. Rows with
 * problems are skipped, never half-imported.
 */
@Component({
  selector: 'app-memory-bulk-import-dialog',
  standalone: true,
  imports: [BadgeComponent, ButtonComponent, ModalComponent],
  templateUrl: './memory-bulk-import-dialog.component.html',
  styleUrl: './memory-bulk-import-dialog.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class MemoryBulkImportDialogComponent {
  private readonly memoryService = inject(MemoryService);
  private readonly destroyRef = inject(DestroyRef);

  readonly personalities = input<MemoryPersonalityOption[]>([]);

  /** Emitted when the import has finished, with how many memories were created (for a list reload). */
  readonly imported = output<number>();
  readonly close = output<void>();

  readonly maxRows = MEMORY_IMPORT_MAX_ROWS;
  readonly fileName = signal<string | null>(null);
  readonly fileError = signal<string | null>(null);
  readonly rows = signal<MemoryImportRow[]>([]);
  readonly outcomes = signal<ReadonlyMap<number, RowOutcome>>(new Map());
  readonly importing = signal(false);
  readonly finished = signal(false);

  readonly readyRows = computed(() => this.rows().filter(row => row.input !== null));
  readonly invalidCount = computed(() => this.rows().length - this.readyRows().length);
  readonly doneCount = computed(() => this.outcomes().size);
  readonly createdCount = computed(() => [...this.outcomes().values()].filter(outcome => outcome.status === 'created').length);
  readonly failedCount = computed(() => this.doneCount() - this.createdCount());
  readonly canImport = computed(() => !this.importing() && !this.finished() && this.readyRows().length > 0);

  readonly summary = computed(() => {
    if (this.finished()) {
      const parts = [`${this.createdCount()} created`];
      if (this.failedCount() > 0) parts.push(`${this.failedCount()} failed`);
      if (this.invalidCount() > 0) parts.push(`${this.invalidCount()} skipped`);
      return parts.join(' · ');
    }
    if (this.importing()) {
      return `Importing ${this.doneCount()} of ${this.readyRows().length}…`;
    }
    const ready = this.readyRows().length;
    const parts = [`${ready} ready to import`];
    if (this.invalidCount() > 0) parts.push(`${this.invalidCount()} with problems (skipped)`);
    return parts.join(' · ');
  });

  readonly rowViews = computed<MemoryImportRowView[]>(() => {
    const outcomes = this.outcomes();
    return this.rows().map(row => {
      const base = { rowNumber: row.rowNumber, excerpt: excerpt(row.content, 140) || '(empty)', targetLabel: row.targetLabel };
      if (row.error) return { ...base, statusLabel: 'Skipped', intent: 'warning', message: row.error };
      const outcome = outcomes.get(row.rowNumber);
      if (!outcome) return { ...base, statusLabel: this.importing() ? 'Waiting' : 'Ready', intent: 'neutral', message: null };
      if (outcome.status === 'created') return { ...base, statusLabel: 'Created', intent: 'success', message: null };
      return { ...base, statusLabel: 'Failed', intent: 'danger', message: outcome.message };
    });
  });

  downloadTemplate(): void {
    const csv = buildMemoryImportTemplate(this.personalities());
    saveBlobAsFile(new Blob([csv], { type: 'text/csv;charset=utf-8' }), MEMORY_IMPORT_TEMPLATE_FILENAME);
  }

  async onFileSelected(event: Event): Promise<void> {
    const inputEl = event.target as HTMLInputElement;
    const file = inputEl.files?.[0];
    inputEl.value = '';
    if (!file) return;
    if (file.size > MAX_FILE_BYTES) {
      this.reset(file.name);
      this.fileError.set('The file is too large for a memory import (2 MB at most).');
      return;
    }
    try {
      this.loadCsv(await file.text(), file.name);
    } catch {
      this.reset(file.name);
      this.fileError.set('The file could not be read.');
    }
  }

  /** Parses and validates a file's text; nothing is sent until `startImport`. */
  loadCsv(text: string, name: string): void {
    this.reset(name);
    const result = parseMemoryImportCsv(text, this.personalities());
    this.fileError.set(result.fileError);
    this.rows.set(result.rows);
  }

  startImport(): void {
    if (!this.canImport()) return;
    this.importing.set(true);
    from(chunk(this.readyRows(), IMPORT_BATCH_SIZE))
      .pipe(
        concatMap(batch =>
          this.memoryService.createMemoriesBatch({ items: batch.map(row => row.input!), all_or_none: false }).pipe(
            map(response => {
              // The batch lists the rows it skipped by position; every other row was created.
              const failed = new Map((response.failed ?? []).map(f => [f.index, f.message] as const));
              return batch.map((row, i): [number, RowOutcome] => {
                const message = failed.get(i);
                return [row.rowNumber, message === undefined ? { status: 'created' } : { status: 'failed', message }];
              });
            }),
            catchError((err: unknown) => {
              // The whole request failed (network, server): none of its rows were created.
              const message = err instanceof Error && err.message ? err.message : 'Failed to save memories';
              return of(batch.map((row): [number, RowOutcome] => [row.rowNumber, { status: 'failed', message }]));
            }),
          ),
        ),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe({
        next: results => {
          this.outcomes.update(current => {
            const next = new Map(current);
            for (const [rowNumber, outcome] of results) next.set(rowNumber, outcome);
            return next;
          });
        },
        complete: () => {
          this.importing.set(false);
          this.finished.set(true);
          this.imported.emit(this.createdCount());
        },
      });
  }

  /** Closing mid-import would leave a partial import with no summary, so it waits. */
  requestClose(): void {
    if (this.importing()) return;
    this.close.emit();
  }

  private reset(name: string): void {
    this.fileName.set(name);
    this.fileError.set(null);
    this.rows.set([]);
    this.outcomes.set(new Map());
    this.finished.set(false);
  }
}

/** Splits rows into consecutive groups of at most size. */
function chunk<T>(items: readonly T[], size: number): T[][] {
  const out: T[][] = [];
  for (let i = 0; i < items.length; i += size) out.push(items.slice(i, i + size));
  return out;
}
