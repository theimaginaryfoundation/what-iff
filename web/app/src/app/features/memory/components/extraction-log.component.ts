import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';

import { ExtractionLog, ExtractionLogEntry } from '../../../core/models/memory.model';
import { TooltipDirective } from '../../../shared/ui/tooltip/tooltip.directive';

const TOOL_LABELS: Record<string, string> = {
  find_context: 'Checked',
  create_memory: 'Saved',
  archive_memory: 'Archived',
  update_memory: 'Corrected',
};

const NOTE_LABELS: Record<ExtractionLogEntry['kind'], string> = {
  tool: 'Tool',
  intent: 'Plan',
  skip: 'Skipped',
  note: 'Note',
  page: 'Page',
};

const PAGE_LABELS: Record<NonNullable<ExtractionLogEntry['page_action']>, string> = {
  created: 'New page',
  appended: 'Added to',
  unchanged: 'No change',
  skipped: 'Page skipped',
};

const STATUS_LABELS: Record<ExtractionLog['status'], string> = {
  done: 'Finished',
  capped: 'Stopped at the round cap',
  failed: 'Failed part way',
  running: 'Did not finish',
};

/** Label for one log entry: what the tool did, what happened to a page, or the kind of note the model wrote. */
export function extractionEntryLabel(entry: ExtractionLogEntry): string {
  if (entry.kind === 'tool') {
    return TOOL_LABELS[entry.tool ?? ''] ?? entry.tool ?? 'Tool';
  }
  if (entry.kind === 'page' && entry.page_action) {
    return PAGE_LABELS[entry.page_action] ?? NOTE_LABELS.page;
  }
  return NOTE_LABELS[entry.kind] ?? 'Note';
}

/** One-line description of how the run went, e.g. "Finished in 2 of 10 rounds". */
export function extractionRunSummary(log: ExtractionLog): string {
  if (log.mode === 'single') {
    return 'One-shot extraction';
  }
  const rounds = log.max_rounds ? `${log.rounds} of ${log.max_rounds} rounds` : `${log.rounds} rounds`;
  const status = STATUS_LABELS[log.status] ?? log.status;
  return log.status === 'done' ? `${status} in ${rounds}` : `${status} (${rounds})`;
}

/**
 * The extraction step's self-notes log for one checkpoint (ADR 0x058): what it checked, saved,
 * corrected or archived, and what it skipped and why. Read-only; memory links go through
 * `openMemory`.
 */
@Component({
  selector: 'app-extraction-log',
  standalone: true,
  imports: [TooltipDirective],
  templateUrl: './extraction-log.component.html',
  styleUrl: './extraction-log.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ExtractionLogComponent {
  readonly log = input.required<ExtractionLog>();
  readonly titleHint = 'What memory extraction did at this checkpoint, in its own words. A record only: it is never used as a memory.';
  readonly openMemory = output<string>();

  readonly summary = computed(() => extractionRunSummary(this.log()));
  readonly entries = computed(() => this.log().entries ?? []);
  readonly unfinished = computed(() => this.log().status !== 'done');

  label(entry: ExtractionLogEntry): string {
    return extractionEntryLabel(entry);
  }
}
