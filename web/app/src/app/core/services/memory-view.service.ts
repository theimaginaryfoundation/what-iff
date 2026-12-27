import { Injectable, computed, inject, signal } from '@angular/core';
import { catchError, finalize, from, map, mergeMap, Observable, of, toArray } from 'rxjs';

import { Memory, MemoryPatch, MemoryScopeMoveInput } from '../models/memory.model';
import { apiErrorMessage } from '../utils/api-error.helpers';
import { MemoryService } from './memory.service';
import {
  DEFAULT_MEMORY_VIEW_FILTERS,
  filteredPersonalityIds,
  GLOBAL_PERSONALITY_FILTER,
  MemoryViewFilters,
  toApiFilters,
} from '../../features/memory/helpers/memory-filter.helpers';

/** Scope moves in flight at once; the endpoint takes one memory per request. */
const SCOPE_MOVE_CONCURRENCY = 4;

@Injectable({ providedIn: 'root' })
export class MemoryViewService {
  private readonly memoryService = inject(MemoryService);
  private loadRequestID = 0;

  readonly pageSize = 100;
  readonly memories = signal<Memory[]>([]);
  readonly totalCount = signal(0);
  readonly currentPage = signal(1);
  readonly loading = signal(false);
  readonly deleting = signal(false);
  readonly mutating = signal(false);
  readonly error = signal<string | null>(null);
  readonly filters = signal<MemoryViewFilters>({ ...DEFAULT_MEMORY_VIEW_FILTERS });
  readonly selectedIds = signal<string[]>([]);
  /** The sidebar's view of the personality filter; `filters().personalityId` is the one place it is kept. */
  readonly selectedPersonalityIds = computed(() => filteredPersonalityIds(this.filters()));
  readonly associationFilterMode = computed<'all' | 'global' | 'personality'>(() => {
    if (this.filters().personalityId === GLOBAL_PERSONALITY_FILTER) return 'global';
    return this.selectedPersonalityIds().length > 0 ? 'personality' : 'all';
  });

  readonly hasMemories = computed(() => this.memories().length > 0);
  readonly totalPages = computed(() => Math.max(1, Math.ceil(this.totalCount() / this.pageSize)));
  readonly allSelected = computed(() => this.memories().length > 0 && this.selectedIds().length === this.memories().length);
  readonly selectedCount = computed(() => this.selectedIds().length);

  load(page: number = 1): void {
    const requestID = ++this.loadRequestID;
    if (this.filters().status === 'entities') {
      // The Entities tab lists entities itself (EntityListComponent); there are no memories to load.
      this.memories.set([]);
      this.totalCount.set(0);
      this.selectedIds.set([]);
      this.loading.set(false);
      this.error.set(null);
      return;
    }
    this.loading.set(true);
    this.error.set(null);
    this.currentPage.set(page);
    this.memoryService
      .getMemories(page, this.pageSize, toApiFilters(this.filters()))
      .pipe(
        finalize(() => {
          if (requestID === this.loadRequestID) {
            this.loading.set(false);
          }
        }),
      )
      .subscribe({
        next: response => {
          if (requestID !== this.loadRequestID) return;
          this.memories.set(response.results ?? []);
          this.totalCount.set(response.total_count ?? 0);
          this.selectedIds.set([]);
        },
        error: error => {
          if (requestID !== this.loadRequestID) return;
          this.memories.set([]);
          this.totalCount.set(0);
          this.error.set(error instanceof Error ? error.message : 'Failed to load memories');
        },
      });
  }

  setFilters(partial: Partial<MemoryViewFilters>): void {
    this.filters.update(current => ({ ...current, ...partial }));
    this.load(1);
  }

  applyFilters(filters: MemoryViewFilters, page = 1): void {
    this.filters.set({ ...filters });
    this.load(page);
  }

  clearFilters(): void {
    this.filters.set({ ...DEFAULT_MEMORY_VIEW_FILTERS });
    this.load(1);
  }

  toggleSelection(memoryId: string): void {
    this.selectedIds.update(current => (current.includes(memoryId) ? current.filter(id => id !== memoryId) : [...current, memoryId]));
  }

  setAllSelected(selected: boolean): void {
    this.selectedIds.set(selected ? this.memories().map(memory => memory.id) : []);
  }

  setSelectedIds(ids: readonly string[]): void {
    this.selectedIds.set([...ids]);
  }

  clearSelection(): void {
    this.selectedIds.set([]);
  }

  deleteSelected() {
    const ids = this.selectedIds();
    if (ids.length === 0) {
      return of(void 0);
    }
    this.deleting.set(true);
    return this.memoryService.deleteMemoriesBatch({ ids, all_or_none: true }).pipe(
      map(() => void 0),
      finalize(() => this.deleting.set(false)),
    );
  }

  deleteOne(memoryId: string) {
    this.deleting.set(true);
    return this.memoryService.deleteMemory(memoryId).pipe(finalize(() => this.deleting.set(false)));
  }

  patchSelected(patch: MemoryPatch) {
    const ids = this.selectedIds();
    if (ids.length === 0) {
      return of(void 0);
    }
    this.mutating.set(true);
    return this.memoryService.patchMemoriesBatch({ ids, patch, all_or_none: true }).pipe(
      map(() => void 0),
      finalize(() => this.mutating.set(false)),
    );
  }

  patchOne(memoryId: string, patch: MemoryPatch) {
    this.mutating.set(true);
    return this.memoryService.patchMemory(memoryId, patch).pipe(
      map(() => void 0),
      finalize(() => this.mutating.set(false)),
    );
  }

  /**
   * Moves each memory across the thread boundary (POST /memory/{id}/scope), which takes one memory
   * per request; a few run at a time. Emits the server's reasons for any it refused (the others
   * have moved), so an empty array means every memory moved.
   */
  moveScope(ids: readonly string[], move: MemoryScopeMoveInput): Observable<string[]> {
    if (ids.length === 0) return of([]);
    this.mutating.set(true);
    return from(ids).pipe(
      mergeMap(
        id =>
          this.memoryService.moveMemoryScope(id, move).pipe(
            map(() => null),
            catchError(error => of(apiErrorMessage(error, 'Failed to move memory'))),
          ),
        SCOPE_MOVE_CONCURRENCY,
      ),
      toArray(),
      map(results => results.filter((reason): reason is string => reason !== null)),
      finalize(() => this.mutating.set(false)),
    );
  }

  setSelectedPersonalityIds(ids: readonly string[]): void {
    this.setFilters({ personalityId: ids.join(',') });
  }

  selectAllAssociations(): void {
    this.setFilters({ personalityId: '' });
  }

  selectGlobalAssociations(): void {
    this.setFilters({ personalityId: GLOBAL_PERSONALITY_FILTER });
  }
}
