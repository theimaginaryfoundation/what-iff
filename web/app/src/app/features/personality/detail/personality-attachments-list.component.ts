import { ChangeDetectionStrategy, Component, computed, inject, input, OnChanges, signal, SimpleChanges } from '@angular/core';

import { RouterLink } from '@angular/router';

import { ConfirmationService } from '../../../core/services/confirmation.service';
import {
  createPendingFileAttachment,
  FileAttachment,
  PendingFileAttachment,
  pendingAttachmentKey,
} from '../../../core/models/file-attachment.model';
import { FileAttachmentService } from '../../../core/services/file-attachment.service';
import { apiErrorMessage } from '../../../core/utils/api-error.helpers';
import { HelpHintComponent } from '../../../shared/ui/help-hint/help-hint.component';
import { TooltipDirective } from '../../../shared/ui/tooltip/tooltip.directive';
import { ALLOWED_UPLOAD_EXTENSIONS } from '../../chat/chat.constants';

/** Uploads the API takes that are not reference reading: pictures, archives and data that file search does not index. */
const NOT_REFERENCE_TYPES = new Set<string>(['.csv', '.gif', '.jpeg', '.jpg', '.png', '.tar', '.tgz', '.webp', '.xml', '.zip']);
const SUPPORTED_FILE_TYPES: readonly string[] = ALLOWED_UPLOAD_EXTENSIONS.filter(ext => !NOT_REFERENCE_TYPES.has(ext));
const MAX_FILES = 40;
const MAX_FILE_SIZE = 10 * 1024 * 1024; // 10MB

/**
 * Manages personality-scoped file attachments. The component owns its own
 * upload + delete logic but delegates network calls to `FileAttachmentService`.
 * The parent provides the personality ID and is otherwise hands-off.
 */
@Component({
  selector: 'app-personality-attachments-list',
  standalone: true,
  imports: [RouterLink, HelpHintComponent, TooltipDirective],
  template: `
    <section [class]="containerClass()" aria-label="Personality attachments">
      <header class="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h2 class="inline-flex items-center gap-1 text-base font-semibold text-(--color-text-primary)">
            Attachments
            <ui-help-hint label="What are attachments?" heading="Attachments">
              Reference files this personality can search and read with its file tools, in any of its threads.
            </ui-help-hint>
          </h2>
          <p class="text-xs text-(--color-text-secondary)">{{ remaining() }} of {{ maxFiles }} slots available · 10MB max per file</p>
        </div>
        <div class="flex items-center gap-2">
          <input
            #fileInput
            id="personality-attachments-file-input"
            type="file"
            multiple
            class="hidden"
            (change)="onFilesSelected($event)"
          />
          <button
            type="button"
            class="rounded-lg bg-(--color-accent) px-3 py-1.5 text-sm font-semibold text-white hover:brightness-95 disabled:cursor-not-allowed disabled:opacity-60"
            [disabled]="!canAddMoreFiles()"
            (click)="fileInput.click()"
          >
            Upload
          </button>
        </div>
      </header>

      @if (errorMessage()) {
        <p class="rounded-md border border-red-500 bg-red-500/10 px-3 py-2 text-sm text-red-700 dark:text-red-300" role="alert">
          {{ errorMessage() }}
        </p>
      }

      @if (isLoading()) {
        <p class="text-sm text-(--color-text-secondary)" role="status">Loading attachments…</p>
      } @else if (attachments().length === 0 && pending().length === 0) {
        <p
          class="rounded-lg border border-dashed border-border-base bg-(--color-surface-elevated) p-6 text-center text-sm text-(--color-text-secondary)"
        >
          No files attached yet. Upload reference docs to give this personality more context.
        </p>
      } @else {
        <ul class="flex flex-col divide-y divide-border-base">
          @for (attachment of attachments(); track attachment.id) {
            <li class="flex items-center justify-between gap-3 py-2">
              <div class="min-w-0">
                <p
                  #attachmentName
                  class="truncate text-sm font-medium text-(--color-text-primary)"
                  [uiTooltip]="attachment.name"
                  truncatedOnly
                  [truncationTarget]="attachmentName"
                >
                  {{ attachment.name }}
                </p>
                <p class="text-xs text-(--color-text-secondary)">{{ attachment.file_type || 'file' }}</p>
              </div>
              <div class="flex shrink-0 items-center gap-1">
                <a
                  class="rounded-lg border border-border-base px-2 py-1 text-xs text-(--color-text-primary) outline-none hover:bg-(--color-surface-elevated) focus-visible:ring-2 focus-visible:ring-(--color-accent)"
                  routerLink="/gallery"
                  [queryParams]="{ file: attachment.id }"
                  [attr.aria-label]="'View ' + attachment.name"
                  uiTooltip="Read this file in the gallery"
                  >View</a
                >
                <button
                  type="button"
                  class="rounded-lg p-1.5 text-(--color-text-secondary) outline-none hover:bg-red-500/10 hover:text-red-600 focus-visible:ring-2 focus-visible:ring-red-500"
                  [attr.aria-label]="'Delete ' + attachment.name"
                  uiTooltip="Delete this file"
                  (click)="onDelete(attachment)"
                >
                  ✕
                </button>
              </div>
            </li>
          }
          @for (item of pending(); track pendingKey(item)) {
            <li class="flex items-center justify-between gap-3 py-2">
              <div class="min-w-0">
                <p class="truncate text-sm text-(--color-text-primary)" [title]="$safeNavigationMigration(item.file?.name)">
                  {{ item.file?.name }}
                </p>
                <p class="text-xs text-(--color-text-secondary)">
                  @if (item.uploadError) {
                    <span class="text-red-500">{{ item.uploadError }}</span>
                  } @else {
                    Uploading…
                  }
                </p>
              </div>
              @if (item.uploadError) {
                <div class="flex items-center gap-1">
                  <button
                    type="button"
                    class="rounded-lg border border-border-base px-2 py-1 text-xs text-(--color-text-primary) hover:bg-(--color-surface-elevated)"
                    (click)="onRetry(item)"
                  >
                    Retry
                  </button>
                  <button
                    type="button"
                    class="rounded-lg p-1.5 text-(--color-text-secondary) hover:text-red-600"
                    [attr.aria-label]="'Discard ' + item.file?.name"
                    (click)="onRemovePending(item)"
                  >
                    ✕
                  </button>
                </div>
              }
            </li>
          }
        </ul>
      }
    </section>
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class PersonalityAttachmentsListComponent implements OnChanges {
  readonly personalityId = input<string | null>(null);
  readonly borderless = input(false);

  private readonly fileAttachmentService = inject(FileAttachmentService);
  private readonly confirmation = inject(ConfirmationService);

  readonly attachments = signal<FileAttachment[]>([]);
  readonly pending = signal<PendingFileAttachment[]>([]);
  readonly isLoading = signal(false);
  readonly errorMessage = signal<string | null>(null);

  protected readonly pendingKey = pendingAttachmentKey;
  readonly maxFiles = MAX_FILES;
  readonly remaining = computed(() => this.maxFiles - (this.attachments().length + this.pending().length));
  readonly canAddMoreFiles = computed(() => this.remaining() > 0);
  readonly containerClass = computed(() =>
    this.borderless()
      ? 'attachments-list flex flex-col gap-3 bg-transparent p-0'
      : 'attachments-list flex flex-col gap-3 rounded-2xl border border-border-base bg-(--color-surface-card) p-4',
  );

  ngOnChanges(changes: SimpleChanges): void {
    if (changes['personalityId']) {
      const id = this.personalityId();
      this.attachments.set([]);
      this.pending.set([]);
      this.errorMessage.set(null);
      if (id) this.loadAttachments(id);
    }
  }

  private loadAttachments(personalityId: string): void {
    this.isLoading.set(true);
    this.fileAttachmentService.listFileAttachments(1, this.maxFiles, { personality_id: personalityId, docs_only: true }).subscribe({
      next: response => {
        if (personalityId !== this.personalityId()) return;
        this.attachments.set(response.results);
        this.isLoading.set(false);
      },
      error: err => {
        console.error('Failed to load attachments', err);
        if (personalityId !== this.personalityId()) return;
        this.isLoading.set(false);
        this.flashError('Failed to load attachments. Please try again.');
      },
    });
  }

  onFilesSelected(event: Event): void {
    const input = event.target as HTMLInputElement;
    if (!input.files || input.files.length === 0) return;
    const files = Array.from(input.files);
    input.value = '';
    void this.handleFiles(files);
  }

  private async handleFiles(files: File[]): Promise<void> {
    const personalityId = this.personalityId();
    if (!personalityId) return;

    const valid: File[] = [];
    for (const file of files) {
      const error = this.validateFile(file);
      if (error) {
        this.flashError(error);
        continue;
      }
      valid.push(file);
    }
    if (valid.length === 0) return;
    if (valid.length > this.remaining()) {
      this.flashError(`Can only add ${this.remaining()} more file(s).`);
      return;
    }

    const newPending = valid.map(file => ({ file, item: createPendingFileAttachment({ file, isUploading: true }) }));
    this.pending.update(current => [...current, ...newPending.map(({ item }) => item)]);
    newPending.forEach(({ file, item }) => this.uploadFile(personalityId, file, pendingAttachmentKey(item)));
  }

  /**
   * Uploads run side by side and finish in any order, so a row is found by its key, never by its
   * position. An answer for a personality no longer shown leaves this list alone.
   */
  private uploadFile(personalityId: string, file: File, key: string): void {
    this.fileAttachmentService.uploadPersonalityFileAttachment(personalityId, file).subscribe({
      next: attachment => {
        if (personalityId !== this.personalityId()) return;
        this.pending.update(current => current.filter(p => pendingAttachmentKey(p) !== key));
        this.attachments.update(current => [...current.filter(a => a.id !== attachment.id), attachment]);
      },
      error: err => {
        console.error('Failed to upload', err);
        if (personalityId !== this.personalityId()) return;
        const message = apiErrorMessage(err, 'Upload failed');
        this.pending.update(current =>
          current.map(p => (pendingAttachmentKey(p) === key ? { ...p, isUploading: false, uploadError: message } : p)),
        );
        this.flashError(`Failed to upload "${file.name}": ${message}`);
      },
    });
  }

  onRetry(item: PendingFileAttachment): void {
    const personalityId = this.personalityId();
    if (!personalityId || !item.file || item.isUploading) return;
    const key = pendingAttachmentKey(item);
    this.pending.update(current =>
      current.map(p => (pendingAttachmentKey(p) === key ? { ...p, isUploading: true, uploadError: undefined } : p)),
    );
    this.uploadFile(personalityId, item.file, key);
  }

  onRemovePending(item: PendingFileAttachment): void {
    const key = pendingAttachmentKey(item);
    this.pending.update(current => current.filter(p => pendingAttachmentKey(p) !== key));
  }

  async onDelete(attachment: FileAttachment): Promise<void> {
    const confirmed = await this.confirmation.confirm({
      title: 'Delete attachment',
      message: `Delete "${attachment.name}"?`,
      type: 'danger',
      confirmText: 'Delete',
      cancelText: 'Cancel',
    });
    if (!confirmed) return;
    this.fileAttachmentService.deleteFileAttachment(attachment.id).subscribe({
      next: () => {
        this.attachments.update(current => current.filter(a => a.id !== attachment.id));
      },
      error: err => {
        console.error('Failed to delete attachment', err);
        this.flashError(`Failed to delete "${attachment.name}".`);
      },
    });
  }

  private validateFile(file: File): string | null {
    if (file.size > MAX_FILE_SIZE) {
      return `"${file.name}" is too large. Max 10MB.`;
    }
    const dot = file.name.lastIndexOf('.');
    const ext = dot >= 0 ? file.name.substring(dot).toLowerCase() : '';
    if (!SUPPORTED_FILE_TYPES.includes(ext)) {
      return `Type "${ext || 'unknown'}" is not supported.`;
    }
    return null;
  }

  private flashError(message: string): void {
    this.errorMessage.set(message);
    setTimeout(() => {
      if (this.errorMessage() === message) this.errorMessage.set(null);
    }, 4000);
  }
}
