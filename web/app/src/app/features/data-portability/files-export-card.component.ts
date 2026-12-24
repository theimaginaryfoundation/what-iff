import { ChangeDetectionStrategy, Component, DestroyRef, computed, inject, output, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';

import { AccountExportService, TERMINAL_JOB_STATES } from '../../core/services/account-export.service';
import { ConfirmationService } from '../../core/services/confirmation.service';
import { pollJob } from '../../core/utils/poll-job';
import { ExportDeliveryService } from '../../extensions/export-delivery.service';
import { readableSize } from '../chat/components/chat-import-modal/chat-import-modal.utils';

type FilesExportPhase = 'idle' | 'queued' | 'building' | 'uploading' | 'complete' | 'failed';

/** The files export's delivery copy (see ExportDeliveryCopy.files). */
export interface FilesExportCopy {
  description: string;
  confirmation: string;
  completed: string;
}

/** What the files export contains, said without promising a delivery channel. */
const FILES_EXPORT_CONTENTS =
  'Download the files stored in your account — uploaded and generated images, chat attachments, gallery files, and agent and skill files — as ZIP archives. Large collections are split into parts of up to 2 GB, each with a manifest.';

/** Progress the API reports on an account_files_export job. */
export interface FilesExportProgress {
  phase?: string;
  message?: string;
  counts?: { files?: number; missing?: number; parts?: number };
  parts?: number;
  bytes?: number;
}

/**
 * The files export on the Import & Export screen: the bytes of the user's files, exported apart
 * from the account export. It starts the job, polls it, and reports when it finishes so the page
 * can refresh its activity log. Delivery copy comes from the ExportDeliveryService swap-point; an
 * overlay copy written before the files export has no `files` entry, so this falls back to
 * delivery-neutral copy that reuses the overlay's own "completed" line.
 */
@Component({
  selector: 'app-files-export-card',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './files-export-card.component.html',
})
export class FilesExportCardComponent {
  private readonly accountExportService = inject(AccountExportService);
  private readonly confirmationService = inject(ConfirmationService);
  private readonly exportDelivery = inject(ExportDeliveryService);
  private readonly destroyRef = inject(DestroyRef);

  /** Emits when an export reaches a terminal state (the page reloads its activity log). */
  readonly finished = output<void>();

  readonly phase = signal<FilesExportPhase>('idle');
  readonly message = signal<string | null>(null);
  readonly running = signal(false);

  readonly copy = computed<FilesExportCopy>(() => filesExportCopy(this.exportDelivery.copy));

  async requestFilesExport(): Promise<void> {
    if (this.running()) return;
    const confirmed = await this.confirmationService.confirm({
      title: 'Export your files?',
      message: this.copy().confirmation,
      confirmText: 'Export files',
      type: 'warning',
    });
    if (!confirmed) return;

    this.running.set(true);
    this.phase.set('queued');
    this.message.set('Requesting your files export…');
    this.accountExportService
      .enqueueFilesExport()
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe({
        next: job => this.poll(job.id),
        error: error => {
          this.running.set(false);
          this.phase.set('failed');
          this.message.set(errorMessage(error, 'Unable to request a files export.'));
        },
      });
  }

  private poll(jobID: string): void {
    pollJob(
      () => this.accountExportService.getFilesExportStatus(jobID),
      2000,
      job => TERMINAL_JOB_STATES.includes(job.status),
      () => this.message.set('Reconnecting…'),
    )
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe({
        next: job => {
          const progress = parseFilesExportProgress(job.progress);
          if (job.status === 'complete') {
            this.running.set(false);
            this.phase.set('complete');
            this.message.set(completedMessage(progress, this.copy().completed));
            this.finished.emit();
          } else if (job.status === 'failed' || job.status === 'cancelled') {
            this.running.set(false);
            this.phase.set('failed');
            this.message.set(progress?.message || job.error || 'Your files export could not be completed.');
            this.finished.emit();
          } else {
            const phase = (progress?.phase as FilesExportPhase) ?? 'building';
            this.phase.set(phase);
            this.message.set(filesExportStatusLine(phase, progress));
          }
        },
        error: error => {
          this.running.set(false);
          this.phase.set('failed');
          this.message.set(errorMessage(error, 'Unable to check files export status.'));
        },
      });
  }
}

/**
 * The files copy from the delivery swap-point, or delivery-neutral copy when the overlay has none.
 * The parameter is typed structurally rather than as ExportDeliveryCopy on purpose: an overlay
 * replaces that file wholesale, and its interface may predate `files`. The completed line is
 * followed by a generated summary (counts, size, parts), so overlay copy should not repeat them.
 */
export function filesExportCopy(copy: { completed: string; files?: FilesExportCopy }): FilesExportCopy {
  if (copy.files) return copy.files;
  return {
    description: `${FILES_EXPORT_CONTENTS} Thumbnails and read-aloud audio are not included.`,
    confirmation: `${FILES_EXPORT_CONTENTS}\n\nThumbnails and read-aloud audio are not included. Preparing your files may take a while for a large account, and you can request one files export per hour.\n\nTo proceed, click “Export files” below.`,
    completed: copy.completed,
  };
}

/** A running export's status line, with how far it has got. */
export function filesExportStatusLine(phase: FilesExportPhase, progress: FilesExportProgress | null): string {
  if (phase === 'queued') return progress?.message || 'Your files export is queued…';
  const files = progress?.counts?.files ?? 0;
  if (phase === 'uploading') return 'Finishing your files export…';
  if (files === 0) return 'Gathering your files…';
  const size = progress?.bytes ? ` (${readableSize(progress.bytes)})` : '';
  return `Archiving your files… ${files} so far${size}.`;
}

/** What a finished export says: the delivery line and a summary, or that there was nothing to export. */
export function completedMessage(progress: FilesExportProgress | null, completed: string): string {
  const files = progress?.counts?.files;
  if (files === 0) return progress?.message || 'You have no stored files to export.';
  const parts = progress?.parts ?? progress?.counts?.parts ?? 1;
  if (files === undefined) return progress?.message || completed;
  const missing = progress?.counts?.missing ?? 0;
  const summary = `${files} file${files === 1 ? '' : 's'}${progress?.bytes ? `, ${readableSize(progress.bytes)}` : ''}${
    parts > 1 ? `, in ${parts} parts` : ''
  }${missing ? `; ${missing} could not be found in storage and are listed in the manifest` : ''}.`;
  return `${completed} ${summary}`;
}

export function parseFilesExportProgress(raw?: string): FilesExportProgress | null {
  if (!raw) return null;
  try {
    return JSON.parse(raw) as FilesExportProgress;
  } catch {
    return null;
  }
}

function errorMessage(error: unknown, fallback: string): string {
  const err = error as { error?: { error?: string; message?: string }; message?: string };
  return err?.error?.error || err?.error?.message || err?.message || fallback;
}
