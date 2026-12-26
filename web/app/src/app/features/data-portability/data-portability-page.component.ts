import { ChangeDetectionStrategy, Component, DestroyRef, ElementRef, ViewChild, computed, effect, inject, signal } from '@angular/core';
import { Router, RouterLink } from '@angular/router';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { firstValueFrom } from 'rxjs';

import {
  AccountActivityEntry,
  AccountExportService,
  AccountImportProgress,
  AccountImportResult,
  AccountImportSelection,
} from '../../core/services/account-export.service';
import { ConfirmationService } from '../../core/services/confirmation.service';
import { PersonalityService } from '../../core/services/personality.service';
import { apiErrorMessage } from '../../core/utils/api-error.helpers';
import { pollJobUntilTerminal } from '../../core/utils/poll-job';
import { ThreadListService } from '../../core/services/thread-list.service';
import { AccountArchiveService, ArchiveContents } from './account-archive.service';
import { ChatImportModalComponent } from '../chat/components/chat-import-modal/chat-import-modal.component';
import { XIconComponent } from '../../shared/ui/icons/icons';
import { ExportDeliveryService } from '../../extensions/export-delivery.service';
import { TooltipDirective } from '../../shared/ui/tooltip/tooltip.directive';
import { CheckboxComponent } from '../../shared/ui/checkbox/checkbox.component';
import { FilesExportCardComponent } from './files-export-card.component';
import { MemoryBulkImportDialogComponent } from '../memory/components/memory-bulk-import-dialog.component';
import { MemoryPersonalityOption } from '../memory/components/memory-form.component';

type ExportPhase = 'idle' | 'queued' | 'building' | 'uploading' | 'complete' | 'failed';
type ImportPhase = 'idle' | 'inspecting' | 'review' | 'queued' | 'uploading' | 'validating' | 'importing' | 'complete' | 'failed';

/**
 * The unified Import & Export ("your data") screen. Account export + restore-from-export, promoted
 * from /experimental, with durable structured result reporting and an itemized selection ledger for
 * restores (choose which personalities and threads to bring in; memories with entities, and skills with
 * modes and jobs, are one toggle each). An
 * active account-import job is restored from session storage when the page is recreated.
 */
@Component({
  selector: 'app-data-portability-page',
  standalone: true,
  imports: [
    CheckboxComponent,
    ChatImportModalComponent,
    FilesExportCardComponent,
    MemoryBulkImportDialogComponent,
    RouterLink,
    XIconComponent,
    TooltipDirective,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './data-portability-page.component.html',
})
export class DataPortabilityPageComponent {
  private readonly accountExportService = inject(AccountExportService);
  private readonly archiveService = inject(AccountArchiveService);
  private readonly confirmationService = inject(ConfirmationService);
  private readonly personalityService = inject(PersonalityService);
  /** Build swap-point: hosted overlays replace the public/local delivery copy. */
  readonly exportDelivery = inject(ExportDeliveryService);
  private readonly destroyRef = inject(DestroyRef);
  private readonly router = inject(Router);
  private readonly threadList = inject(ThreadListService);

  @ViewChild('accountImportInput') accountImportInput?: ElementRef<HTMLInputElement>;

  // --- Export ---
  readonly exportPhase = signal<ExportPhase>('idle');
  readonly exportMessage = signal<string | null>(null);
  readonly exporting = signal(false);

  // --- Import (restore from a WhatIff export) ---
  readonly importPhase = signal<ImportPhase>('idle');
  readonly importMessage = signal<string | null>(null);
  readonly importing = signal(false);
  readonly importResult = signal<AccountImportResult | null>(null);
  readonly importWarnings = signal<string[]>([]);
  readonly importError = signal<string | null>(null);

  // Selection ledger — populated after inspecting a chosen ZIP, before the restore runs.
  readonly archive = signal<ArchiveContents | null>(null);
  readonly selectedPersonalityIds = signal<Set<string>>(new Set());
  readonly selectedConversationIds = signal<Set<string>>(new Set());
  readonly includeMemories = signal(true);
  /** Skills, modes and jobs, brought in together. */
  readonly includeSetup = signal(true);
  private pendingFile: File | null = null;

  readonly nothingSelected = computed(
    () =>
      this.selectedPersonalityIds().size === 0 &&
      this.selectedConversationIds().size === 0 &&
      !this.includeMemories() &&
      !this.includeSetup(),
  );

  // --- Memories from a spreadsheet (the Memory Manager's CSV import) ---
  readonly memoryImportOpen = signal(false);
  /** The import's personality column is checked against these; loaded when the dialog opens. */
  readonly memoryPersonalities = signal<MemoryPersonalityOption[]>([]);

  // --- Activity log ---
  readonly activity = signal<AccountActivityEntry[]>([]);
  private polledImportJobID: string | null = null;

  constructor() {
    this.loadActivity();
    effect(() => {
      const jobID = this.accountExportService.activeImportJobId();
      if (!jobID || jobID === this.polledImportJobID) return;

      this.polledImportJobID = jobID;
      this.importing.set(true);
      this.importPhase.set('queued');
      this.importMessage.set('Checking your account import…');
      this.pollAccountImport(jobID);
    });
  }

  /** Opens the CSV memory import, with the personalities its rows may name. */
  openMemoryImport(): void {
    this.personalityService
      .listAllPersonalities()
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe({
        next: personalities => {
          this.memoryPersonalities.set(personalities.map(item => ({ id: item.id, label: item.name })));
          this.memoryImportOpen.set(true);
        },
        // Without the list, rows naming a personality are flagged in review; the rest still import.
        error: () => {
          this.memoryPersonalities.set([]);
          this.memoryImportOpen.set(true);
        },
      });
  }

  /** A chat import ran, or its threads were brought back: the log and the sidebar's threads are out of date. */
  onChatsImported(): void {
    this.loadActivity();
    void this.threadList.refresh();
  }

  /** (Re)loads the recent import/export activity log. Called on load and after each run completes. */
  loadActivity(): void {
    this.accountExportService
      .getActivity()
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe({
        next: entries => this.activity.set(entries),
        // A failed activity fetch is non-fatal — the log just stays as-is.
        error: () => undefined,
      });
  }

  // ================= Export =================

  async requestAccountExport(): Promise<void> {
    if (this.exporting()) return;
    const confirmed = await this.confirmationService.confirm({
      title: 'Export account data?',
      message: this.exportDelivery.copy.confirmation,
      confirmText: 'Confirm export',
      type: 'warning',
    });
    if (!confirmed) return;

    this.exporting.set(true);
    this.exportPhase.set('queued');
    this.exportMessage.set('Preparing your export request…');
    this.accountExportService
      .enqueue()
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe({
        next: job => this.pollAccountExport(job.id),
        error: error => {
          this.exporting.set(false);
          this.exportPhase.set('failed');
          this.exportMessage.set(apiErrorMessage(error, 'Unable to request an account export.'));
        },
      });
  }

  // ================= Import: choose + inspect =================

  openAccountImportPicker(): void {
    if (!this.importing() && this.importPhase() !== 'inspecting') {
      this.accountImportInput?.nativeElement.click();
    }
  }

  /** After a ZIP is chosen we read it locally to build the selection ledger, before any upload. */
  async onArchiveFileChosen(event: Event): Promise<void> {
    const input = event.target as HTMLInputElement;
    const file = input.files?.[0];
    input.value = '';
    if (!file || this.importing() || this.importPhase() === 'inspecting') return;

    this.resetImportState();
    this.importPhase.set('inspecting');
    this.importMessage.set('Reading export…');
    try {
      const contents = await this.archiveService.inspect(file);
      this.pendingFile = file;
      this.archive.set(contents);
      // Default to everything selected.
      this.selectedPersonalityIds.set(new Set(contents.personalities.map(p => p.id)));
      this.selectedConversationIds.set(new Set(contents.conversations.map(c => c.id)));
      this.includeMemories.set(contents.hasMemories);
      this.includeSetup.set(contents.hasSetup);
      this.importPhase.set('review');
      this.importMessage.set(null);
    } catch (error) {
      this.resetImportState();
      this.importPhase.set('failed');
      this.importError.set(apiErrorMessage(error, 'Could not read that export ZIP.'));
    }
  }

  togglePersonality(id: string, checked: boolean): void {
    this.selectedPersonalityIds.update(set => withToggled(set, id, checked));
  }

  toggleConversation(id: string, checked: boolean): void {
    this.selectedConversationIds.update(set => withToggled(set, id, checked));
  }

  setAllPersonalities(checked: boolean): void {
    const contents = this.archive();
    this.selectedPersonalityIds.set(checked && contents ? new Set(contents.personalities.map(p => p.id)) : new Set());
  }

  setAllConversations(checked: boolean): void {
    const contents = this.archive();
    this.selectedConversationIds.set(checked && contents ? new Set(contents.conversations.map(c => c.id)) : new Set());
  }

  cancelReview(): void {
    this.resetImportState();
    this.importPhase.set('idle');
  }

  // ================= Import: run the selected restore =================

  async startSelectedImport(): Promise<void> {
    const file = this.pendingFile;
    if (!file || this.importing() || this.nothingSelected()) return;

    const personalityIds = [...this.selectedPersonalityIds()];
    const conversationIds = [...this.selectedConversationIds()];
    const includeMemories = this.includeMemories();
    const includeSetup = this.includeSetup();

    const parts = [
      `${personalityIds.length} personalit${personalityIds.length === 1 ? 'y' : 'ies'}`,
      `${conversationIds.length} thread${conversationIds.length === 1 ? '' : 's'}`,
    ];
    if (includeMemories) parts.push('memories and entities');
    if (includeSetup) parts.push('skills, modes and jobs');
    const confirmed = await this.confirmationService.confirm({
      title: 'Import selected data?',
      message: `This adds ${formatList(parts)} to this account. Existing matching items are skipped; nothing here is deleted.`,
      confirmText: 'Import selected',
      type: 'warning',
    });
    if (!confirmed) return;

    const selection: AccountImportSelection = {
      personality_ids: personalityIds,
      conversation_ids: conversationIds,
      include_memories: includeMemories,
      include_setup: includeSetup,
    };

    this.importing.set(true);
    this.importPhase.set('uploading');
    this.importMessage.set('Uploading account data…');
    try {
      const job = await firstValueFrom(this.accountExportService.importAccount(file, selection));
      this.pendingFile = null;
      this.archive.set(null);
      this.accountExportService.trackActiveImport(job.id);
    } catch (error) {
      this.importing.set(false);
      this.importPhase.set('failed');
      this.importError.set(apiErrorMessage(error, 'Unable to import that account export ZIP.'));
    }
  }

  // ================= polling =================

  private pollAccountExport(jobID: string): void {
    pollJobUntilTerminal(
      () => this.accountExportService.getStatus(jobID),
      1500,
      () => this.exportMessage.set('Reconnecting…'),
    )
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe({
        next: job => {
          const progress = this.parseExportProgress(job.progress);
          if (job.status === 'complete') {
            this.exporting.set(false);
            this.exportPhase.set('complete');
            this.exportMessage.set(progress?.message || this.exportDelivery.copy.completed);
            this.loadActivity();
          } else if (job.status === 'failed' || job.status === 'cancelled') {
            this.exporting.set(false);
            this.exportPhase.set('failed');
            this.exportMessage.set(progress?.message || job.error || 'Your account export could not be completed.');
            this.loadActivity();
          } else {
            const phase = (progress?.phase as ExportPhase) ?? 'building';
            this.exportPhase.set(phase);
            this.exportMessage.set(progress?.message || this.exportPhaseLabel(phase));
          }
        },
        error: error => {
          this.exporting.set(false);
          this.exportPhase.set('failed');
          this.exportMessage.set(apiErrorMessage(error, 'Unable to check account export status.'));
        },
      });
  }

  private pollAccountImport(jobID: string): void {
    pollJobUntilTerminal(
      () => this.accountExportService.getImportStatus(jobID),
      1500,
      () => this.importMessage.set('Reconnecting…'),
    )
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe({
        next: job => {
          const progress = this.parseImportProgress(job.progress);
          if (job.status === 'complete') {
            this.accountExportService.clearActiveImport();
            // The restore may have added personalities: refresh the pickers and sidebar filter (#318).
            this.personalityService.invalidate();
            this.importing.set(false);
            this.importPhase.set('complete');
            this.importResult.set(progress?.result ?? progress ?? {});
            this.importWarnings.set(progress?.warnings ?? progress?.result?.warnings ?? []);
            this.importMessage.set(progress?.message || 'Import complete.');
            this.loadActivity();
          } else if (job.status === 'failed' || job.status === 'cancelled') {
            this.accountExportService.clearActiveImport();
            this.importing.set(false);
            this.importPhase.set('failed');
            this.importError.set(progress?.message || job.error || 'Your account import could not be completed.');
            this.loadActivity();
          } else {
            const phase = (progress?.phase as ImportPhase) ?? 'importing';
            this.importPhase.set(phase);
            this.importMessage.set(progress?.message || this.importPhaseLabel(phase));
          }
        },
        error: error => {
          this.importing.set(false);
          this.importPhase.set('failed');
          this.importError.set(apiErrorMessage(error, 'Unable to check account import status.'));
        },
      });
  }

  private resetImportState(): void {
    this.importResult.set(null);
    this.importWarnings.set([]);
    this.importError.set(null);
    this.importMessage.set(null);
    this.archive.set(null);
    this.selectedPersonalityIds.set(new Set());
    this.selectedConversationIds.set(new Set());
    this.includeMemories.set(true);
    this.includeSetup.set(true);
    this.pendingFile = null;
  }

  private parseExportProgress(raw?: string): { phase?: string; message?: string } | null {
    if (!raw) return null;
    try {
      const parsed = JSON.parse(raw) as Record<string, unknown>;
      return {
        phase: typeof parsed['phase'] === 'string' ? parsed['phase'] : undefined,
        message: typeof parsed['message'] === 'string' ? parsed['message'] : undefined,
      };
    } catch {
      return null;
    }
  }

  private parseImportProgress(raw?: string): AccountImportProgress | null {
    if (!raw) return null;
    try {
      return JSON.parse(raw) as AccountImportProgress;
    } catch {
      return null;
    }
  }

  private exportPhaseLabel(phase?: string): string {
    switch (phase) {
      case 'building':
        return 'Building your export…';
      case 'uploading':
        return 'Securing your export for delivery…';
      default:
        return 'Your export is queued…';
    }
  }

  private importPhaseLabel(phase?: string): string {
    switch (phase) {
      case 'validating':
        return 'Validating your account export…';
      case 'importing':
        return 'Importing account data…';
      default:
        return 'Your account import is queued…';
    }
  }

  /** Friendly label for an activity row. */
  activityLabel(entry: AccountActivityEntry): string {
    if (entry.category === 'chat_import') return 'ChatGPT / Claude import';
    switch (entry.action) {
      case 'exported':
        return 'Account export';
      case 'imported':
        return 'Account restore';
      case 'import_failed':
        return 'Account restore failed';
      case 'files_requested':
        return 'Files export requested';
      case 'files_completed':
        return 'Files export';
      case 'files_failed':
        return 'Files export failed';
      default:
        return entry.action;
    }
  }

  /** True when an activity row represents a failure (for styling). */
  activityFailed(entry: AccountActivityEntry): boolean {
    return entry.action.includes('failed') || entry.metadata?.['success'] === false;
  }

  /** The human message with structured activity metadata rendered as a compact "key: value" summary. */
  activityDetail(entry: AccountActivityEntry): string {
    const parts = Object.entries(entry.metadata ?? {})
      .filter(([, v]) => typeof v === 'number' || typeof v === 'boolean' || typeof v === 'string')
      .map(([k, v]) => `${k.replace(/_/g, ' ')}: ${v}`);
    return parts.length ? `${entry.message} — ${parts.join(', ')}` : entry.message;
  }

  formatWhen(iso: string): string {
    const d = new Date(iso);
    return isNaN(d.getTime()) ? iso : d.toLocaleString();
  }

  close(): void {
    void this.router.navigate(['/chat']);
  }
}

/** Returns a new Set with `id` added (checked) or removed (unchecked). */
function withToggled(set: Set<string>, id: string, checked: boolean): Set<string> {
  const next = new Set(set);
  if (checked) {
    next.add(id);
  } else {
    next.delete(id);
  }
  return next;
}

function formatList(items: string[]): string {
  if (items.length < 2) return items.join('');
  if (items.length === 2) return items.join(' and ');
  return `${items.slice(0, -1).join(', ')}, and ${items.at(-1)}`;
}
