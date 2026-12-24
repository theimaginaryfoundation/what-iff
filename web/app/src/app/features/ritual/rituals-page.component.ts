import { CommonModule } from '@angular/common';
import { ChangeDetectionStrategy, Component, computed, DestroyRef, HostListener, inject, OnInit, signal, viewChild } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router } from '@angular/router';
import { debounceTime, firstValueFrom, Subject } from 'rxjs';

import { DEFAULT_THREAD_NAME } from '../../core/models/chat.model';
import { Ritual, RitualSort } from '../../core/models/ritual.model';
import { Personality } from '../../core/models/personality.model';
import { PersonalityService } from '../../core/services/personality.service';
import { listAllPersonalities } from '../../core/utils/list-all-personalities';
import { MCPServerService } from '../../core/services/mcp-server.service';
import { RitualViewService } from '../../core/services/ritual-view.service';
import { RitualService } from '../../core/services/ritual.service';
import { ChatService } from '../../core/services/chat.service';
import { DraftMessageService } from '../../core/services/draft-message.service';
import { ConfirmationService } from '../../core/services/confirmation.service';
import { ToolService } from '../../core/services/tool.service';
import { apiErrorMessage } from '../../core/utils/api-error.helpers';
import { loadAllPages } from '../../core/utils/load-all-pages';
import { filenameFromContentDisposition, saveBlobAsFile } from '../../core/utils/download.helpers';
import { parseQueryParams, RitualViewFilters, serializeFilters } from './helpers/ritual-filter.helpers';
import { toRitualRowVm } from './helpers/ritual-vm.helpers';
import { RitualSelectOption } from './components/ritual-filter-bar.component';
import { RitualFormComponent, RitualFormSave } from './components/ritual-form.component';
import { PersonaPickerDialogComponent } from '../personality/picker/persona-picker-dialog.component';
import { PersonaCoverComponent } from '../personality/picker/persona-cover.component';
import {
  BoltIconComponent,
  ChevDownIconComponent,
  DownloadIconComponent,
  EditIconComponent,
  SearchIconComponent,
  TrashIconComponent,
  UploadIconComponent,
  XIconComponent,
} from '../../shared/ui/icons/icons';
import { personalityAccent, personalityAccentSurface } from '../personality/helpers/personality-vm.helpers';
import { HelpHintComponent } from '../../shared/ui/help-hint/help-hint.component';
import { TooltipDirective } from '../../shared/ui/tooltip/tooltip.directive';

const NIL_UUID = '00000000-0000-0000-0000-000000000000';
/** How long typing in the search box pauses before the list loads. */
const SEARCH_DEBOUNCE_MS = 250;

import { EntityMarketplaceOutletComponent } from '../../extensions/entity-marketplace-outlet.component';
import { MarketplaceBrowseLinkComponent } from '../../extensions/marketplace-browse-link.component';

@Component({
  selector: 'app-rituals-page',
  standalone: true,
  imports: [
    CommonModule,
    EntityMarketplaceOutletComponent,
    MarketplaceBrowseLinkComponent,
    RitualFormComponent,
    PersonaPickerDialogComponent,
    PersonaCoverComponent,
    BoltIconComponent,
    ChevDownIconComponent,
    DownloadIconComponent,
    SearchIconComponent,
    EditIconComponent,
    TrashIconComponent,
    UploadIconComponent,
    HelpHintComponent,
    TooltipDirective,
    XIconComponent,
  ],
  templateUrl: './rituals-page.component.html',
  styleUrl: './rituals-page.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class RitualsPageComponent implements OnInit {
  private readonly view = inject(RitualViewService);
  private readonly ritualService = inject(RitualService);
  private readonly personalityService = inject(PersonalityService);
  private readonly mcpServerService = inject(MCPServerService);
  private readonly chatService = inject(ChatService);
  private readonly draftMessageService = inject(DraftMessageService);
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  private readonly confirmation = inject(ConfirmationService);
  private readonly toolService = inject(ToolService);

  readonly personalities = signal<RitualSelectOption[]>([]);
  /** This deployment's tools, offered in the editor for `allowed_tools`. */
  readonly tools = signal<RitualSelectOption[]>([]);
  readonly importing = signal(false);
  /** What the last bundle import did, shown under the header until dismissed. */
  readonly importNotice = signal<{ title: string; lines: string[]; kind: 'info' | 'danger' } | null>(null);
  readonly personalityRecords = signal<Personality[]>([]);
  readonly mcpServers = signal<RitualSelectOption[]>([]);
  readonly filters = this.view.filters;
  readonly loading = this.view.loading;
  readonly error = this.view.error;
  readonly currentPage = this.view.currentPage;
  readonly totalPages = this.view.totalPages;
  readonly totalCount = this.view.totalCount;
  readonly editorOpen = signal(false);
  readonly editorSaving = signal(false);
  readonly editorError = signal<string | null>(null);
  readonly editingRitual = signal<Ritual | null>(null);
  readonly creating = signal(false);
  readonly personaPickerOpen = signal(false);
  readonly pendingCallRitual = signal<{ id: string; name: string } | null>(null);
  private readonly ritualForm = viewChild(RitualFormComponent);
  private readonly destroyRef = inject(DestroyRef);
  private readonly searchTyped = new Subject<string>();

  readonly personalityNameById = computed(() => new Map(this.personalities().map(personality => [personality.id, personality.label])));
  private readonly personalityById = computed(() => new Map(this.personalityRecords().map(personality => [personality.id, personality])));
  readonly visibleRows = computed(() => this.view.rituals().map(ritual => toRitualRowVm(ritual, this.personalityNameById())));

  ngOnInit(): void {
    listAllPersonalities(this.personalityService).subscribe({
      next: list => {
        this.personalityRecords.set(list);
        this.personalities.set(list.map(personality => ({ id: personality.id, label: personality.name })));
      },
      error: () => {
        this.personalityRecords.set([]);
        this.personalities.set([]);
      },
    });

    loadAllPages((page, limit) => this.mcpServerService.listMCPServers(page, limit)).subscribe({
      next: list => this.mcpServers.set(list.map(server => ({ id: server.id, label: server.name }))),
      error: () => this.mcpServers.set([]),
    });

    this.toolService.listTools().subscribe({
      next: list => this.tools.set((list ?? []).map(tool => ({ id: tool.name, label: tool.name }))),
      error: () => this.tools.set([]),
    });

    this.searchTyped
      .pipe(debounceTime(SEARCH_DEBOUNCE_MS), takeUntilDestroyed(this.destroyRef))
      .subscribe(query => this.onFilterChanged({ query }));

    let urlFilters: string | null = null;
    this.route.queryParams.subscribe(params => {
      const filters = parseQueryParams(params);
      const key = filterKey(filters);
      // A filter picked on the page has loaded already by the time it comes back through the URL,
      // and a change to another parameter is no reason to load again.
      const alreadyLoaded = urlFilters !== null && (key === urlFilters || key === filterKey(this.filters()));
      urlFilters = key;
      if (!alreadyLoaded) this.view.applyFilters(filters);
      if (String(params['create'] ?? '') === '1' && !this.editorOpen()) {
        this.onOpen('new');
        void this.router.navigate([], { queryParams: { create: null }, queryParamsHandling: 'merge', replaceUrl: true });
      }
    });
  }

  onFilterChanged(partial: Partial<RitualViewFilters>): void {
    const next = { ...this.filters(), ...partial };
    this.view.setFilters(partial);
    void this.router.navigate([], { queryParams: serializeFilters(next), replaceUrl: true });
  }

  onClearFilters(): void {
    this.view.clearFilters();
    void this.router.navigate([], { queryParams: {}, replaceUrl: true });
  }

  onOpen(ritualId: string): void {
    this.view.setSelectedRitualId(ritualId);
    if (ritualId === 'new') {
      this.creating.set(true);
      this.editingRitual.set(null);
      this.editorError.set(null);
      this.editorOpen.set(true);
      return;
    }

    const personal = this.view.rituals().find(ritual => ritual.id === ritualId);
    if (personal) {
      this.creating.set(false);
      this.editingRitual.set(personal);
      this.editorError.set(null);
      this.editorOpen.set(true);
      return;
    }

    this.ritualService.getRitual(ritualId).subscribe({
      next: ritual => {
        this.creating.set(false);
        this.editingRitual.set(ritual);
        this.editorError.set(null);
        this.editorOpen.set(true);
      },
      error: error => this.alertFailure('Could not open the skill', error),
    });
  }

  closeEditor(): void {
    this.editorOpen.set(false);
    this.editorSaving.set(false);
    this.editorError.set(null);
    this.editingRitual.set(null);
    this.creating.set(false);
  }

  /**
   * Backdrop/Escape dismissal: confirm before discarding unsaved edits.
   * The Cancel button calls {@link closeEditor} directly and closes immediately.
   */
  async requestCloseEditor(): Promise<void> {
    if (this.editorSaving()) return;
    if (this.ritualForm()?.hasUnsavedEdits() && !(await this.confirmation.confirmDiscardChanges())) {
      return;
    }
    this.closeEditor();
  }

  /** Escape closes the editor, unless a dialog opened above it already took that press. */
  @HostListener('document:keydown.escape', ['$event'])
  onEscape(event?: Event): void {
    if (event?.defaultPrevented) return;
    if (this.editorOpen()) {
      void this.requestCloseEditor();
    }
  }

  onSaveFromEditor(payload: RitualFormSave): void {
    this.editorSaving.set(true);
    this.editorError.set(null);

    if (this.creating()) {
      this.ritualService.createRitual(payload).subscribe({
        next: () => {
          this.editorSaving.set(false);
          this.closeEditor();
          this.view.refresh();
        },
        error: error => {
          this.editorSaving.set(false);
          this.editorError.set(apiErrorMessage(error, 'Failed to create skill'));
        },
      });
      return;
    }

    const ritual = this.editingRitual();
    if (!ritual) {
      this.editorSaving.set(false);
      return;
    }

    this.ritualService.updateRitual(ritual.id, payload).subscribe({
      next: updated => {
        this.editorSaving.set(false);
        this.editingRitual.set(updated);
        this.closeEditor();
        this.view.refresh();
      },
      error: error => {
        this.editorSaving.set(false);
        this.editorError.set(apiErrorMessage(error, 'Failed to save skill'));
      },
    });
  }

  /** Imports an Agent Skills bundle (a zip, or a lone SKILL.md) and opens the editor on the result. */
  onBundleFileChosen(event: Event): void {
    const input = event.target;
    if (!(input instanceof HTMLInputElement)) return;
    const file = input.files?.[0];
    input.value = ''; // let the same file be chosen again
    if (!file) return;

    this.importing.set(true);
    this.importNotice.set(null);
    this.ritualService.importBundle(file).subscribe({
      next: result => {
        this.importing.set(false);
        this.view.refresh();
        this.importNotice.set({
          title: `Imported ${result.ritual.name}`,
          lines: result.warnings,
          kind: 'info',
        });
        this.creating.set(false);
        this.editingRitual.set(result.ritual);
        this.editorError.set(null);
        this.editorOpen.set(true);
      },
      error: err => {
        this.importing.set(false);
        this.importNotice.set({
          title: 'Import failed',
          lines: [apiErrorMessage(err, 'Could not import that skill. It needs a SKILL.md with a description and instructions.')],
          kind: 'danger',
        });
      },
    });
  }

  /** A bundle was imported into the skill open in the editor: show the new text and refresh the list. */
  onImportedIntoEditor(ritual: Ritual): void {
    this.editingRitual.set(ritual);
    this.view.refresh();
  }

  dismissImportNotice(): void {
    this.importNotice.set(null);
  }

  /** Downloads the skill as an Agent Skills zip (`<slug>/SKILL.md`). */
  exportRitual(row: { id: string; name: string }): void {
    this.ritualService.exportRitual(row.id).subscribe({
      next: response => {
        if (!response.body) return;
        const fallback = `${
          row.name
            .toLowerCase()
            .replace(/[^a-z0-9]+/g, '-')
            .replace(/^-+|-+$/g, '') || 'skill'
        }.zip`;
        saveBlobAsFile(response.body, filenameFromContentDisposition(response.headers.get('Content-Disposition'), fallback));
      },
      error: err => {
        this.importNotice.set({ title: 'Export failed', lines: [apiErrorMessage(err, 'Could not export that skill.')], kind: 'danger' });
      },
    });
  }

  async onDelete(ritualId: string): Promise<void> {
    const confirmed = await this.confirmation.confirm({
      title: 'Delete skill',
      message: 'Are you sure you want to delete this skill?',
      type: 'danger',
      confirmText: 'Delete',
      cancelText: 'Cancel',
    });
    if (!confirmed) return;

    this.view.deleteOne(ritualId).subscribe({
      next: () => this.view.load(this.currentPage()),
      error: error => this.alertFailure('Could not delete the skill', error),
    });
  }

  onSearch(query: string): void {
    this.searchTyped.next(query);
  }

  onSortChanged(value: string): void {
    if (value === 'created_desc' || value === 'updated_desc' || value === 'name_asc') {
      this.onFilterChanged({ sort: value as RitualSort });
    }
  }

  changePage(page: number): void {
    if (page < 1 || page > this.totalPages()) return;
    this.view.load(page);
  }

  personalityFor(id: string | null): Personality | null {
    const normalized = this.normalizePersonalityId(id);
    if (!normalized) return null;
    return this.personalityById().get(normalized) ?? null;
  }

  rowAccent(row: { personalityId: string | null }): string {
    const personality = this.personalityFor(row.personalityId);
    if (personality) {
      return personalityAccent(personality);
    }
    return 'var(--color-accent)';
  }

  rowAccentSurface(row: { personalityId: string | null }): string {
    return personalityAccentSurface(this.rowAccent(row));
  }

  rowPersonaLabel(row: { personalityId: string | null; affinityLabel: string }): string {
    if (!this.normalizePersonalityId(row.personalityId)) return 'GLOBAL';
    return row.affinityLabel.trim().toUpperCase();
  }

  /** Tooltip for the scope avatar/label on a skill card. */
  rowScopeHint(row: { personalityId: string | null }): string {
    if (!this.normalizePersonalityId(row.personalityId)) return 'Global: works in threads with every personality';
    return "Works only in this personality's threads";
  }

  callHint(row: { personalityId: string | null }): string {
    return this.normalizePersonalityId(row.personalityId)
      ? 'Start a new thread with this skill ready to send'
      : 'Pick a personality, then start a new thread with this skill';
  }

  async callRitual(row: { id: string; name: string; personalityId: string | null }): Promise<void> {
    const personalityId = this.normalizePersonalityId(row.personalityId);
    if (!personalityId) {
      this.pendingCallRitual.set({ id: row.id, name: row.name });
      this.personaPickerOpen.set(true);
      return;
    }
    await this.createChatWithSkill(row.name, personalityId);
  }

  closePersonaPicker(): void {
    this.personaPickerOpen.set(false);
    this.pendingCallRitual.set(null);
  }

  async onPersonaPickedForCall(personality: Personality): Promise<void> {
    const pending = this.pendingCallRitual();
    this.personaPickerOpen.set(false);
    if (!pending) return;
    this.pendingCallRitual.set(null);
    await this.createChatWithSkill(pending.name, personality.id);
  }

  private async createChatWithSkill(skillName: string, personalityId: string): Promise<void> {
    const ritualInvocation = `/ritual ${skillName}`;
    try {
      const chat = await firstValueFrom(this.chatService.createChat({ name: DEFAULT_THREAD_NAME, personality_id: personalityId }));
      this.draftMessageService.saveDraft(chat.id, ritualInvocation);
      this.chatService.setLastChatId(chat.id);
      await this.router.navigate(['/chat', chat.id]);
    } catch (error) {
      this.alertFailure('Could not start a thread with this skill', error);
    }
  }

  private alertFailure(title: string, error: unknown): void {
    void this.confirmation.alert({ title, message: apiErrorMessage(error, 'Something went wrong. Please try again.'), type: 'danger' });
  }

  private normalizePersonalityId(id: string | null | undefined): string | null {
    const value = id?.trim();
    if (!value || value === NIL_UUID) return null;
    return value;
  }
}

/** Filters as the URL spells them, for comparing two sets. */
function filterKey(filters: RitualViewFilters): string {
  return JSON.stringify(serializeFilters(filters));
}
