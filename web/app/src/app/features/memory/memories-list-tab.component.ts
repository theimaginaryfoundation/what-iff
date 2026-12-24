import { DOCUMENT } from '@angular/common';
import { ChangeDetectionStrategy, Component, computed, DestroyRef, inject, OnInit, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router } from '@angular/router';
import { Observable, Subscription, fromEvent } from 'rxjs';

import { MemoryService } from '../../core/services/memory.service';
import { MemoryViewService } from '../../core/services/memory-view.service';
import { PersonalityService } from '../../core/services/personality.service';
import { Memory, MemoryMergeEvent, MemoryScopeMoveInput, MemorySort } from '../../core/models/memory.model';
import { apiErrorMessage } from '../../core/utils/api-error.helpers';
import { loadAllPages } from '../../core/utils/load-all-pages';
import { GLOBAL_SCOPE_LABEL, toMemoryCardVm } from './helpers/memory-vm.helpers';
import {
  filteredPersonalityIds,
  parseQueryParams,
  serializeFilters,
  normalizeDateRange,
  GLOBAL_PERSONALITY_FILTER,
  MemoryViewFilters,
  MemoryProvenanceFilter,
  MemoryStatusFilter,
} from './helpers/memory-filter.helpers';
import { MemoryPersonalityOption } from './components/memory-form.component';
import { MemoryCardGridComponent } from './components/memory-card-grid.component';
import { MemoryFocusPanelComponent } from './components/memory-focus-panel.component';
import { MemoryScopeDialogComponent } from './components/memory-scope-dialog.component';
import { DeleteMemoryModalComponent } from './components/delete-memory-modal.component';
import { MemoryCreateDialogComponent, MemoryCreateLevel } from './components/memory-create-dialog.component';
import { MemoryBulkImportDialogComponent } from './components/memory-bulk-import-dialog.component';
import { ButtonComponent } from '../../shared/ui/button/button.component';
import { EntityListComponent } from './components/entity-list.component';
import { ModalComponent } from '../../shared/ui/modal/modal.component';
import { TooltipDirective } from '../../shared/ui/tooltip/tooltip.directive';
import { CalendarIconComponent, ChevDownIconComponent, SearchIconComponent } from '../../shared/ui/icons/icons';
import { CheckboxComponent } from '../../shared/ui/checkbox/checkbox.component';

/** Matches memories-list-tab SCSS: rail beside list at >960px, modal below. */
const DESKTOP_FOCUS_QUERY = '(min-width: 961px)';

@Component({
  selector: 'app-memories-list-tab',
  standalone: true,
  imports: [
    ButtonComponent,
    CheckboxComponent,
    FormsModule,
    MemoryCardGridComponent,
    MemoryFocusPanelComponent,
    MemoryScopeDialogComponent,
    DeleteMemoryModalComponent,
    MemoryCreateDialogComponent,
    MemoryBulkImportDialogComponent,
    EntityListComponent,
    ModalComponent,
    CalendarIconComponent,
    ChevDownIconComponent,
    SearchIconComponent,
    TooltipDirective,
  ],
  templateUrl: './memories-list-tab.component.html',
  styleUrl: './memories-list-tab.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class MemoriesListTabComponent implements OnInit {
  private readonly view = inject(MemoryViewService);
  private readonly memoryService = inject(MemoryService);
  private readonly personalityService = inject(PersonalityService);
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  private readonly document = inject(DOCUMENT);
  private readonly destroyRef = inject(DestroyRef);

  readonly personalities = signal<MemoryPersonalityOption[]>([]);
  readonly deleteModalOpen = signal(false);
  readonly deleteTargetIds = signal<string[]>([]);
  readonly moveMenuOpen = signal(false);
  readonly moveTargetIds = signal<string[]>([]);
  /** Reasons the server gave for moves it refused; the other memories moved. */
  readonly moveErrors = signal<string[]>([]);
  /** The memories being moved into a thread (MemoryScopeDialogComponent). */
  readonly threadDialogMemories = signal<Memory[] | null>(null);
  readonly searchDraft = signal('');
  readonly pinUpdatingId = signal<string | null>(null);
  /** The memory whose inline edit is being saved; its card stays open until the save succeeds. */
  readonly savingId = signal<string | null>(null);
  /** Why the last edit, pin, star, archive or delete was refused; cleared when the next one starts. */
  readonly actionError = signal<string | null>(null);
  readonly focusedId = signal<string | null>(null);
  readonly mergeEvents = signal<MemoryMergeEvent[]>([]);
  readonly mergeEventsLoading = signal(false);
  readonly dateRangeError = signal<string | null>(null);
  readonly isDesktopFocusLayout = signal(this.readDesktopFocusLayout());
  readonly createOpen = signal(false);
  readonly bulkImportOpen = signal(false);
  readonly mergeEventsError = signal(false);
  private mergeEventsLoad: Subscription | null = null;

  readonly filters = this.view.filters;
  readonly loading = this.view.loading;
  readonly error = this.view.error;
  readonly totalPages = this.view.totalPages;
  readonly currentPage = this.view.currentPage;
  readonly totalCount = this.view.totalCount;
  readonly selectedIds = this.view.selectedIds;
  readonly selectedCount = this.view.selectedCount;
  readonly allSelected = this.view.allSelected;
  readonly globalPersonalityFilter = GLOBAL_PERSONALITY_FILTER;
  readonly globalScopeLabel = GLOBAL_SCOPE_LABEL;
  readonly provenanceFilterHint = computed(() =>
    this.filters().provenance === 'external'
      ? 'Memories learned from other people in Discord, Buzz or Slack threads (unverified)'
      : 'Filter by where memories came from: yours, or learned from other people in Discord, Buzz or Slack threads',
  );
  readonly deleting = this.view.deleting;
  readonly mutating = this.view.mutating;

  readonly personalityNames = computed<Record<string, string>>(() =>
    this.personalities().reduce<Record<string, string>>((acc, personality) => {
      acc[personality.id] = personality.label;
      return acc;
    }, {}),
  );
  readonly memories = computed(() => this.view.memories().map(memory => toMemoryCardVm(memory, 220, this.personalityNames())));
  readonly focusedMemory = computed(() => {
    const id = this.focusedId();
    if (!id) return null;
    return this.memories().find(memory => memory.id === id) ?? null;
  });
  readonly statusFilter = computed(() => this.filters().status);
  readonly isArchivedView = computed(() => this.statusFilter() === 'inactive');
  readonly isSummariesView = computed(() => this.statusFilter() === 'summaries');
  readonly isEntitiesView = computed(() => this.statusFilter() === 'entities');
  /** The entity a followed [[Name]] link asks for (?status=entities&entity=Name), searched for in Entities. */
  readonly entityLinkQuery = signal('');
  readonly isThreadView = computed(() => this.filters().scope === 'chat');
  readonly countLabel = computed(() => {
    const n = this.totalCount();
    if (this.isSummariesView()) {
      return `${n} summar${n === 1 ? 'y' : 'ies'}`;
    }
    return `${n} memor${n === 1 ? 'y' : 'ies'}`;
  });
  /** The personalities the list is filtered to; the sidebar can pick more than one. */
  readonly filteredPersonalityIds = computed(() => filteredPersonalityIds(this.filters()));
  /** The create dialog starts where the list is looking: a filtered personality, or the Thread tab. */
  readonly createInitialLevel = computed<MemoryCreateLevel>(() => {
    if (this.isThreadView()) return 'thread';
    return this.createInitialPersonalityId() ? 'personality' : 'global';
  });
  readonly createInitialPersonalityId = computed(() => {
    const ids = this.filteredPersonalityIds();
    return ids.length === 1 ? ids[0] : null;
  });
  readonly showDesktopFocusRail = computed(() => !!this.focusedMemory() && this.isDesktopFocusLayout());
  readonly showMobileFocusModal = computed(() => !!this.focusedMemory() && !this.isDesktopFocusLayout());

  ngOnInit(): void {
    this.bindDesktopFocusLayout();

    loadAllPages((page, limit) => this.personalityService.listPersonalities(page, limit)).subscribe({
      next: list => {
        this.personalities.set(
          list.map(item => ({
            id: item.id,
            label: item.name,
            accent_color: item.accent_color ?? null,
            cover_image_url: item.cover_image_url ?? null,
            thumbnail_circle: item.thumbnail_circle ?? null,
          })),
        );
      },
      error: () => {
        this.personalities.set([]);
      },
    });

    // The page shell keeps this route alive while its tabs come and go.
    this.route.queryParams.pipe(takeUntilDestroyed(this.destroyRef)).subscribe(params => {
      const parsed = parseQueryParams(params);
      const page = parsePage(params['page']);
      this.searchDraft.set(parsed.query);
      this.entityLinkQuery.set(String(params['entity'] ?? '').trim());
      this.dateRangeError.set(null);
      this.view.applyFilters(parsed, page);
      // The sidebar's "Add memory" links here with ?create=1 (merged into whatever was showing, so
      // possibly another Memory Manager tab, which the shell overrides while the flag is set). Open the
      // form once, then drop the flag and the tab in one navigation so this tab stays in view.
      if (String(params['create'] ?? '') === '1') {
        this.openCreate();
        void this.router.navigate([], { queryParams: { create: null, tab: null }, queryParamsHandling: 'merge', replaceUrl: true });
      }
    });
  }

  openCreate(): void {
    this.bulkImportOpen.set(false);
    this.createOpen.set(true);
  }

  closeCreate(): void {
    this.createOpen.set(false);
  }

  onMemoryCreated(): void {
    this.createOpen.set(false);
    this.view.load(this.currentPage());
  }

  openBulkImport(): void {
    this.createOpen.set(false);
    this.bulkImportOpen.set(true);
  }

  closeBulkImport(): void {
    this.bulkImportOpen.set(false);
  }

  /** Reloads behind the dialog as soon as the import finishes, so the list is current when it closes. */
  onBulkImported(createdCount: number): void {
    if (createdCount > 0) this.view.load(this.currentPage());
  }

  private bindDesktopFocusLayout(): void {
    const view = this.document.defaultView;
    if (!view?.matchMedia) {
      return;
    }
    const media = view.matchMedia(DESKTOP_FOCUS_QUERY);
    fromEvent(media, 'change')
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe(() => this.isDesktopFocusLayout.set(media.matches));
  }

  private readDesktopFocusLayout(): boolean {
    const view = this.document.defaultView;
    if (!view?.matchMedia) {
      return true;
    }
    return view.matchMedia(DESKTOP_FOCUS_QUERY).matches;
  }

  onFilterChanged(partial: Partial<MemoryViewFilters>): void {
    const next = { ...this.filters(), ...partial };
    this.view.setFilters(partial);
    this.writeFiltersToUrl(next);
  }

  private writeFiltersToUrl(filters: MemoryViewFilters): void {
    void this.router.navigate([], {
      queryParams: {
        ...serializeFilters(filters),
        tab: this.route.snapshot.queryParamMap.get('tab'),
      },
      replaceUrl: true,
    });
  }

  setStatusFilter(status: MemoryStatusFilter): void {
    if (status === 'entities') {
      this.clearSelection();
      this.clearFocus();
      this.onFilterChanged({ status, scope: 'all', level: 'all' });
      return;
    }
    if (status === 'summaries') {
      this.clearSelection();
      this.clearFocus();
      this.view.setFilters({ status, scope: 'all', level: 'all' });
      this.view.selectAllAssociations();
      this.writeFiltersToUrl(this.filters());
      return;
    }
    this.onFilterChanged({ status, scope: 'all', level: 'all' });
  }

  setScopeFilter(scope: 'user' | 'chat'): void {
    this.clearSelection();
    this.clearFocus();
    this.onFilterChanged({ status: 'active', scope, level: 'all' });
  }

  setSort(sort: MemorySort): void {
    this.onFilterChanged({ sort });
  }

  setProvenanceFilter(provenance: MemoryProvenanceFilter): void {
    this.clearSelection();
    this.onFilterChanged({ provenance });
  }

  onSearchSubmit(): void {
    this.onFilterChanged({ query: this.searchDraft().trim() });
  }

  onPersonalityFilterChange(personalityId: string): void {
    this.onFilterChanged({ personalityId });
    if (personalityId === GLOBAL_PERSONALITY_FILTER) {
      this.view.selectGlobalAssociations();
    } else if (personalityId) {
      this.view.setSelectedPersonalityIds([personalityId]);
    } else {
      this.view.selectAllAssociations();
    }
  }

  onMinDateChange(value: string): void {
    this.applyDateRange(value, this.filters().maxDate);
  }

  onMaxDateChange(value: string): void {
    this.applyDateRange(this.filters().minDate, value);
  }

  openDatePicker(input: HTMLInputElement): void {
    input.focus();
    const picker = (input as HTMLInputElement & { showPicker?: () => void }).showPicker;
    if (typeof picker === 'function') {
      try {
        picker.call(input);
        return;
      } catch {
        // Fall through to focus — some browsers only allow showPicker from direct user gestures.
      }
    }
  }

  private applyDateRange(minDate: string, maxDate: string): void {
    const normalized = normalizeDateRange(minDate, maxDate);
    this.dateRangeError.set(normalized.error);
    this.onFilterChanged({ minDate: normalized.minDate, maxDate: normalized.maxDate });
  }

  onClearFilters(): void {
    this.searchDraft.set('');
    this.dateRangeError.set(null);
    this.view.clearFilters();
    void this.router.navigate([], {
      queryParams: {
        tab: this.route.snapshot.queryParamMap.get('tab'),
      },
      replaceUrl: true,
    });
  }

  refresh(): void {
    this.view.load(this.currentPage());
  }

  focusMemory(id: string): void {
    this.focusedId.set(id);
    this.loadMergeEvents(id);
  }

  clearFocus(): void {
    this.focusedId.set(null);
  }

  /** Loads one memory's merge events. Focusing another memory drops the answer for the last one. */
  loadMergeEvents(memoryId: string): void {
    this.mergeEventsLoad?.unsubscribe();
    this.mergeEvents.set([]);
    this.mergeEventsError.set(false);
    this.mergeEventsLoading.set(true);
    this.mergeEventsLoad = this.memoryService
      .listMergeEvents(1, 100, memoryId)
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe({
        next: response => {
          this.mergeEvents.set(response.results ?? []);
          this.mergeEventsLoading.set(false);
        },
        error: () => {
          this.mergeEventsError.set(true);
          this.mergeEventsLoading.set(false);
        },
      });
  }

  toggleSelection(id: string): void {
    this.view.toggleSelection(id);
  }

  setAllSelected(selected: boolean): void {
    this.view.setAllSelected(selected);
  }

  clearSelection(): void {
    this.view.clearSelection();
  }

  onDeleteSingle(memoryId: string): void {
    this.deleteTargetIds.set([memoryId]);
    this.deleteModalOpen.set(true);
  }

  onDeleteSelected(): void {
    const ids = this.selectedIds();
    if (ids.length === 0) return;
    this.deleteTargetIds.set([...ids]);
    this.deleteModalOpen.set(true);
  }

  confirmDelete(): void {
    const ids = this.deleteTargetIds();
    this.actionError.set(null);
    const request$ = ids.length === 1 ? this.view.deleteOne(ids[0]) : this.view.deleteSelected();
    request$.subscribe({
      next: () => {
        this.deleteModalOpen.set(false);
        this.deleteTargetIds.set([]);
        if (this.focusedId() && ids.includes(this.focusedId()!)) {
          this.clearFocus();
        }
        this.view.load(this.currentPage());
      },
      error: error => {
        this.deleteModalOpen.set(false);
        this.reportFailure(error, ids.length === 1 ? 'Could not delete the memory.' : 'Could not delete the memories.');
      },
    });
  }

  closeDeleteModal(): void {
    this.deleteModalOpen.set(false);
    this.deleteTargetIds.set([]);
  }

  goToPage(page: number): void {
    this.view.load(page);
    const filters = serializeFilters(this.filters());
    void this.router.navigate([], {
      queryParams: {
        ...filters,
        page: page === 1 ? null : page,
        tab: this.route.snapshot.queryParamMap.get('tab'),
      },
      replaceUrl: true,
    });
  }

  onInlineSaveMemory(event: { id: string; content: string }): void {
    this.actionError.set(null);
    this.savingId.set(event.id);
    this.memoryService.patchMemory(event.id, { content: event.content }).subscribe({
      next: () => {
        this.savingId.set(null);
        this.view.load(this.currentPage());
      },
      // No reload here: it would replace the card, and the text still in its editor.
      error: error => {
        this.savingId.set(null);
        this.reportFailure(error, 'Could not save the memory. Your text is still in the editor.');
      },
    });
  }

  onFocusEdit(memoryId: string): void {
    void this.router.navigate(['/memories', memoryId], { queryParamsHandling: 'preserve' });
  }

  onMemoryPinChange(event: { id: string; pinnedPersonalityId: string | null }): void {
    this.actionError.set(null);
    this.pinUpdatingId.set(event.id);
    this.memoryService.updateMemoryPin(event.id, event.pinnedPersonalityId).subscribe({
      next: () => {
        this.pinUpdatingId.set(null);
        this.view.load(this.currentPage());
      },
      error: error => {
        this.pinUpdatingId.set(null);
        this.reportFailure(error, 'Could not pin the memory.');
        this.view.load(this.currentPage());
      },
    });
  }

  onToggleStar(event: { id: string; starred: boolean }): void {
    this.patchAndReload(this.view.patchOne(event.id, { starred: event.starred }), 'Could not change the star.');
  }

  /** Runs a change and reloads the list whatever came of it, saying so when it was refused. */
  private patchAndReload(request$: Observable<void>, failure: string): void {
    this.actionError.set(null);
    request$.subscribe({
      next: () => this.view.load(this.currentPage()),
      error: error => {
        this.reportFailure(error, failure);
        this.view.load(this.currentPage());
      },
    });
  }

  private reportFailure(error: unknown, fallback: string): void {
    this.actionError.set(apiErrorMessage(error, fallback));
  }

  onArchiveOne(memoryId: string): void {
    const nextStatus = this.isArchivedView() ? 'active' : 'inactive';
    this.patchAndReload(this.view.patchOne(memoryId, { status: nextStatus }), 'Could not archive or unarchive the memory.');
  }

  onArchiveSelected(): void {
    const nextStatus = this.isArchivedView() ? 'active' : 'inactive';
    this.patchAndReload(this.view.patchSelected({ status: nextStatus }), 'Could not archive or unarchive the memories.');
  }

  /**
   * The one Move menu, for the bulk bar on every tab and for a single card or the focus panel:
   * global, any personality, or a thread. Every level can go anywhere (the server refuses only a
   * sandboxed thread the memory was not made in); summaries stay with their thread.
   */
  openMoveMenu(ids: string[]): void {
    const memoriesByID = new Map(this.view.memories().map(memory => [memory.id, memory]));
    const eligibleIDs = ids.filter(id => {
      const level = memoriesByID.get(id)?.level;
      return level !== undefined && level !== 'summary';
    });
    if (eligibleIDs.length !== ids.length) {
      this.view.setSelectedIds(eligibleIDs);
    }
    if (eligibleIDs.length === 0) return;
    this.moveErrors.set([]);
    this.moveTargetIds.set(eligibleIDs);
    this.moveMenuOpen.set(true);
  }

  closeMoveMenu(): void {
    this.moveMenuOpen.set(false);
    this.moveTargetIds.set([]);
    this.moveErrors.set([]);
  }

  /** Moves the menu's memories to global (null) or to a personality, through the scope endpoint. */
  moveToPersonality(personalityId: string | null): void {
    const ids = this.moveTargetIds();
    if (ids.length === 0) return;
    const move: MemoryScopeMoveInput =
      personalityId === null ? { level: 'global' } : { level: 'personality', personality_id: personalityId };
    this.moveErrors.set([]);
    this.view.moveScope(ids, move).subscribe({
      next: reasons => {
        this.view.load(this.currentPage());
        if (reasons.length === 0) {
          this.closeMoveMenu();
          return;
        }
        // The rest have moved; the menu stays open to say which could not.
        this.moveErrors.set(reasons);
      },
      // moveScope reports each refusal as a reason; this is only for a failure outside the requests.
      error: () => {
        this.view.load(this.currentPage());
        this.moveErrors.set(['Failed to move memories']);
      },
    });
  }

  /** From the Move menu: pick a thread for the menu's memories. */
  moveToThread(): void {
    const ids = new Set(this.moveTargetIds());
    const memories = this.view.memories().filter(memory => ids.has(memory.id));
    this.closeMoveMenu();
    if (memories.length > 0) this.threadDialogMemories.set(memories);
  }

  onMoveOne(memoryId: string): void {
    this.openMoveMenu([memoryId]);
  }

  closeThreadDialog(): void {
    this.threadDialogMemories.set(null);
  }

  onThreadMoved(): void {
    this.threadDialogMemories.set(null);
    this.view.load(this.currentPage());
  }

  onMoveSelected(): void {
    this.openMoveMenu([...this.selectedIds()]);
  }
}

function parsePage(value: unknown): number {
  const page = Number.parseInt(String(value ?? ''), 10);
  return Number.isSafeInteger(page) && page > 0 ? page : 1;
}
