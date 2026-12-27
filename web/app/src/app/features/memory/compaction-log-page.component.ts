import { CommonModule, DatePipe, UpperCasePipe } from '@angular/common';
import {
  afterNextRender,
  ChangeDetectionStrategy,
  Component,
  computed,
  DestroyRef,
  ElementRef,
  inject,
  Injector,
  input,
  OnInit,
  signal,
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import { catchError, from, map, mergeMap, of, Subscription, toArray } from 'rxjs';

import { CheckpointSnapshot, CompactionContextType, CompactionEvent, CompactionLoadedContext } from '../../core/models/memory.model';
import { ChatGroup } from '../../core/models/chat-group.model';
import { Chat } from '../../core/models/chat.model';
import { Personality, PersonalityPromptChange } from '../../core/models/personality.model';
import { ChatService } from '../../core/services/chat.service';
import { ConfirmationService } from '../../core/services/confirmation.service';
import { MemoryService } from '../../core/services/memory.service';
import { PersonalityService } from '../../core/services/personality.service';
import { HelpHintComponent } from '../../shared/ui/help-hint/help-hint.component';
import { TooltipDirective } from '../../shared/ui/tooltip/tooltip.directive';
import { SharedSandboxLookupService } from '../../core/services/shared-sandbox-lookup.service';
import { CompactionMemoryListComponent } from './components/compaction-memory-list.component';
import { ExtractionLogComponent } from './components/extraction-log.component';
import {
  compactionMergeSummary,
  createdMemoryRows,
  scratchpadChanged,
  summaryChanged,
  updatedMemoryRows,
} from './helpers/compaction-event.helpers';
import { memoryScopeLabel } from './helpers/memory-vm.helpers';

type PromptAuditEntry = PersonalityPromptChange & { personality_name: string };

/** One kind of non-memory loaded context, with the items of that kind. */
export interface LoadedContextGroup {
  type: CompactionContextType;
  label: string;
  items: CompactionLoadedContext[];
}

/** Whose notes a checkpoint's scratchpad is, in the page's words: restoring one changes it for all of those threads. */
interface ScratchpadReach {
  /** Beside the "Scratchpad" heading, with `hint` as its tooltip. */
  label: string;
  hint: string;
  /** The restore button's tooltip. */
  restore: string;
  confirmTitle: string;
  confirmMessage: string;
  restored: string;
}

const PERSONALITY_SCRATCHPAD: ScratchpadReach = {
  label: 'personality-wide',
  hint: "Notes shared across all of this personality's threads",
  restore: "Restore this scratchpad for all of this personality's threads",
  confirmTitle: 'Restore personality scratchpad?',
  confirmMessage: 'This restores the scratchpad for every thread using this personality. Continue?',
  restored: 'Scratchpad restored for this personality (shared across its threads).',
};

const THREAD_SCRATCHPAD: ScratchpadReach = {
  label: 'this thread only',
  hint: 'Notes this personality keeps in this sandboxed thread only',
  restore: "Restore this sandboxed thread's own scratchpad",
  confirmTitle: 'Restore thread scratchpad?',
  confirmMessage: "This restores this sandboxed thread's own scratchpad. Continue?",
  restored: 'Scratchpad restored for this thread.',
};

/** While it is not known whether other threads share the sandbox: the person must not be told that none do. */
const SANDBOX_SCRATCHPAD: ScratchpadReach = {
  label: 'sandbox',
  hint: "Notes this personality keeps in this thread's sandbox",
  restore: "Restore the scratchpad of this thread's sandbox",
  confirmTitle: 'Restore sandbox scratchpad?',
  confirmMessage:
    "This restores the scratchpad of this thread's sandbox. If other threads share that sandbox, it changes for them too. Continue?",
  restored: "Scratchpad restored for this thread's sandbox.",
};

function sharedSandboxScratchpad({ name }: ChatGroup): ScratchpadReach {
  return {
    label: `shared sandbox “${name}”`,
    hint: `Notes this personality keeps for all of its threads in the shared sandbox “${name}”`,
    restore: `Restore this scratchpad for all of this personality's threads in the shared sandbox “${name}”`,
    confirmTitle: 'Restore shared scratchpad?',
    confirmMessage: `This restores the scratchpad for every thread with this personality in the shared sandbox “${name}”, not only this one. Continue?`,
    restored: `Scratchpad restored for this personality's threads in the shared sandbox “${name}”.`,
  };
}

const LOADED_CONTEXT_GROUPS: readonly { type: CompactionContextType; label: string }[] = [
  { type: 'entity', label: 'Entities' },
  { type: 'summary', label: 'Conversation summaries' },
  { type: 'file', label: 'Files' },
  { type: 'thread', label: 'Conversation excerpts' },
];

@Component({
  selector: 'app-compaction-log-page',
  standalone: true,
  imports: [
    CommonModule,
    DatePipe,
    RouterLink,
    UpperCasePipe,
    HelpHintComponent,
    TooltipDirective,
    CompactionMemoryListComponent,
    ExtractionLogComponent,
  ],
  templateUrl: './compaction-log-page.component.html',
  styleUrl: './compaction-log-page.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CompactionLogPageComponent implements OnInit {
  private readonly memoryService = inject(MemoryService);
  private readonly confirmation = inject(ConfirmationService);
  private readonly router = inject(Router);
  private readonly route = inject(ActivatedRoute);
  private readonly chatService = inject(ChatService);
  private readonly personalityService = inject(PersonalityService);
  private readonly sandboxLookup = inject(SharedSandboxLookupService);

  /** When true, hide the standalone page chrome (used as a Memories tab). */
  readonly embedded = input(false);

  readonly events = signal<CompactionEvent[]>([]);
  readonly promptChanges = signal<PromptAuditEntry[]>([]);
  readonly promptChangesLoading = signal(false);
  readonly promptChangesError = signal<string | null>(null);
  readonly promptChangesExpanded = signal(false);
  readonly chats = signal<readonly Chat[]>([]);
  readonly personalities = signal<readonly Personality[]>([]);
  readonly selectedChatID = signal('');
  readonly selectedPersonalityID = signal('');
  readonly loading = signal(true);
  readonly error = signal<string | null>(null);
  readonly expandedIds = signal<Set<string>>(new Set());
  readonly collapsedSummaryIds = signal<Set<string>>(new Set());
  readonly collapsedMemoryIds = signal<Set<string>>(new Set());
  readonly collapsedLoadedMemoryIds = signal<Set<string>>(new Set());
  readonly collapsedLoadedContextIds = signal<Set<string>>(new Set());
  readonly revertingId = signal<string | null>(null);
  readonly revertingPromptChangeId = signal<string | null>(null);
  readonly revertedIds = signal<Set<string>>(new Set());
  readonly notice = signal<string | null>(null);
  readonly page = signal(1);
  readonly totalCount = signal(0);
  readonly totalPages = signal(1);

  private static readonly PAGE_SIZE = 20;
  /** Prompt changes load one personality at a time from the API; asking for 100 at once makes some fail. */
  private static readonly PROMPT_CHANGE_CONCURRENCY = 6;
  private readonly destroyRef = inject(DestroyRef);
  private promptChangesLoad?: Subscription;
  /** Set when opened from a thread (`?chat=`): expand that thread's newest checkpoint once it loads. */
  private expandNewestOnLoad = false;
  /** Set when opened from one checkpoint (`&event=`): expand that one instead, looking through later pages for it. */
  private linkedEventID = '';
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef).nativeElement;
  private readonly injector = inject(Injector);

  constructor() {
    // The threads whose checkpoints kept a sandbox's scratchpad; the checkpoint doesn't say whose sandbox.
    this.sandboxLookup.follow(
      computed(() => this.events().flatMap(event => (event.old_scratchpad ?? event.new_scratchpad)?.chat_id ?? [])),
    );
  }

  ngOnInit(): void {
    const chatID = this.route.snapshot.queryParamMap.get('chat')?.trim();
    if (chatID) {
      this.selectedChatID.set(chatID);
      this.linkedEventID = this.route.snapshot.queryParamMap.get('event')?.trim() ?? '';
      this.expandNewestOnLoad = !this.linkedEventID;
    }
    this.chatService.listAllChats(200).subscribe({ next: ({ chats }) => this.chats.set(chats) });
    this.personalityService.listAllPersonalities().subscribe({
      next: personalities => {
        this.personalities.set(personalities);
        this.loadPromptChanges();
      },
    });
    this.load(1);
  }

  load(page: number): void {
    this.loading.set(true);
    this.error.set(null);
    this.memoryService
      .listCompactionEvents(page, CompactionLogPageComponent.PAGE_SIZE, {
        chat_id: this.selectedChatID() || undefined,
        personality_id: this.selectedPersonalityID() || undefined,
      })
      .subscribe({
        next: response => {
          this.events.set(response.results ?? []);
          const newest = response.results?.[0];
          if (this.expandNewestOnLoad && newest) {
            this.expandedIds.set(new Set([newest.id]));
          }
          this.expandNewestOnLoad = false;
          this.page.set(response.page ?? page);
          this.totalCount.set(response.total_count ?? 0);
          this.totalPages.set(Math.max(1, Math.ceil((response.total_count ?? 0) / CompactionLogPageComponent.PAGE_SIZE)));
          this.loading.set(false);
          this.openLinkedEvent();
        },
        error: err => {
          this.error.set(err instanceof Error ? err.message : 'Failed to load compaction log');
          this.loading.set(false);
        },
      });
  }

  /** Expands the linked checkpoint and brings it into view, or loads the next page to look for it. */
  private openLinkedEvent(): void {
    const id = this.linkedEventID;
    if (!id) return;
    if (this.events().some(event => event.id === id)) {
      this.linkedEventID = '';
      this.expandedIds.set(new Set([id]));
      afterNextRender(() => this.host.querySelector(`[data-event-id="${id}"]`)?.scrollIntoView({ block: 'start' }), {
        injector: this.injector,
      });
    } else if (this.page() < this.totalPages()) {
      this.load(this.page() + 1);
    } else {
      this.linkedEventID = '';
      if (this.page() > 1) this.load(1);
    }
  }

  private loadPromptChanges(): void {
    const personalities = this.personalities();
    const selected = this.selectedPersonalityID();
    const targets = selected ? personalities.filter(item => item.id === selected) : [...personalities];

    // A newer filter replaces a load still in progress.
    this.promptChangesLoad?.unsubscribe();
    this.promptChangesError.set(null);

    if (targets.length === 0) {
      this.promptChanges.set([]);
      this.promptChangesLoading.set(false);
      return;
    }

    this.promptChangesLoading.set(true);
    this.promptChangesLoad = from(targets)
      .pipe(
        mergeMap(
          personality =>
            this.personalityService.listPromptChanges(personality.id).pipe(
              map((changes): PromptAuditEntry[] | null => changes.map(change => ({ ...change, personality_name: personality.name }))),
              // One personality's failure must not hide everyone else's changes.
              catchError(() => of(null)),
            ),
          CompactionLogPageComponent.PROMPT_CHANGE_CONCURRENCY,
        ),
        toArray(),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe(groups => {
        const failed = groups.filter(group => group === null).length;
        const changes = groups.flatMap(group => group ?? []).sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at));
        this.promptChanges.set(changes);
        if (failed > 0) {
          this.promptChangesError.set(
            failed === targets.length
              ? 'Failed to load personality prompt changes'
              : `Couldn't load prompt changes for ${failed} of ${targets.length} personalities. Reload the page to try again.`,
          );
        }
        this.promptChangesLoading.set(false);
      });
  }

  togglePromptChanges(): void {
    this.promptChangesExpanded.update(expanded => !expanded);
  }

  updateFilters(chatID: string, personalityID: string): void {
    this.linkedEventID = '';
    this.selectedChatID.set(chatID);
    this.selectedPersonalityID.set(personalityID);
    this.load(1);
    this.loadPromptChanges();
  }

  async revertPromptChange(change: PromptAuditEntry): Promise<void> {
    if (this.revertingPromptChangeId()) return;
    const confirmed = await this.confirmation.confirm({
      title: 'Restore personality prompt?',
      message: `Restore ${change.personality_name} to the prompt from before this change? The restore will be recorded as a new audit entry.`,
      type: 'warning',
      confirmText: 'Restore',
      cancelText: 'Cancel',
    });
    if (!confirmed) return;

    this.revertingPromptChangeId.set(change.id);
    this.notice.set(null);
    this.personalityService.revertPromptChange(change.personality_id, change.id).subscribe({
      next: () => {
        this.revertingPromptChangeId.set(null);
        this.notice.set(`Prompt restored for ${change.personality_name}.`);
        this.loadPromptChanges();
      },
      error: err => {
        this.revertingPromptChangeId.set(null);
        this.promptChangesError.set(err instanceof Error ? err.message : 'Failed to restore personality prompt');
      },
    });
  }

  checkpointReasonLabel(reason: string | null | undefined): string {
    const raw = reason ?? '';
    if (raw.startsWith('assistant_messages_since_checkpoint')) return 'Turn limit reached';
    if (raw.startsWith('last_input_tokens')) return 'Input size limit reached';
    if (raw.startsWith('estimated_context_tokens')) return 'Conversation size limit reached';
    return raw || 'Checkpoint created';
  }

  isExpanded(event: CompactionEvent): boolean {
    return this.expandedIds().has(event.id);
  }

  toggleExpanded(event: CompactionEvent): void {
    const next = new Set(this.expandedIds());
    if (next.has(event.id)) next.delete(event.id);
    else next.add(event.id);
    this.expandedIds.set(next);
  }

  isSectionCollapsed(event: CompactionEvent, section: 'summary' | 'memory'): boolean {
    return (section === 'summary' ? this.collapsedSummaryIds() : this.collapsedMemoryIds()).has(event.id);
  }

  toggleSection(event: CompactionEvent, section: 'summary' | 'memory'): void {
    const source = section === 'summary' ? this.collapsedSummaryIds() : this.collapsedMemoryIds();
    const next = new Set(source);
    next.has(event.id) ? next.delete(event.id) : next.add(event.id);
    if (section === 'summary') this.collapsedSummaryIds.set(next);
    else this.collapsedMemoryIds.set(next);
  }

  isLoadedMemoriesCollapsed(event: CompactionEvent): boolean {
    return this.collapsedLoadedMemoryIds().has(event.id);
  }

  toggleLoadedMemories(event: CompactionEvent): void {
    const next = new Set(this.collapsedLoadedMemoryIds());
    next.has(event.id) ? next.delete(event.id) : next.add(event.id);
    this.collapsedLoadedMemoryIds.set(next);
  }

  isLoadedContextCollapsed(event: CompactionEvent): boolean {
    return this.collapsedLoadedContextIds().has(event.id);
  }

  toggleLoadedContext(event: CompactionEvent): void {
    const next = new Set(this.collapsedLoadedContextIds());
    next.has(event.id) ? next.delete(event.id) : next.add(event.id);
    this.collapsedLoadedContextIds.set(next);
  }

  /** The non-memory context the segment loaded, grouped by kind; empty for checkpoints from before it was recorded. */
  loadedContextGroups(event: CompactionEvent): LoadedContextGroup[] {
    const items = event.loaded_context ?? [];
    return LOADED_CONTEXT_GROUPS.map(g => ({ ...g, items: items.filter(it => it.type === g.type) })).filter(g => g.items.length > 0);
  }

  loadedContextCount(event: CompactionEvent): number {
    return event.loaded_context?.length ?? 0;
  }

  /** How an item reached the conversation, in words. */
  loadedContextVia(item: CompactionLoadedContext): string {
    if (!item.via) return '';
    return item.via === 'retrieved' ? 'Fetched before the turn' : `Read with ${item.via}`;
  }

  readonly summaryChanged = summaryChanged;
  readonly scratchpadChanged = scratchpadChanged;
  readonly mergeSummary = compactionMergeSummary;
  readonly createdMemoryRows = createdMemoryRows;
  readonly updatedMemoryRows = updatedMemoryRows;
  readonly scopeLabel = memoryScopeLabel;

  scratchpadReach(snapshot: CheckpointSnapshot | null | undefined): ScratchpadReach {
    if (!snapshot?.chat_id) return PERSONALITY_SCRATCHPAD;
    const sharedSandbox = this.sandboxLookup.of(snapshot.chat_id);
    if (sharedSandbox === undefined) return SANDBOX_SCRATCHPAD;
    return sharedSandbox ? sharedSandboxScratchpad(sharedSandbox) : THREAD_SCRATCHPAD;
  }

  isSnapshotReverted(snapshot: CheckpointSnapshot | null | undefined): boolean {
    return !!snapshot && this.revertedIds().has(snapshot.id);
  }

  async revert(snapshot: CheckpointSnapshot | null | undefined): Promise<void> {
    if (!snapshot || this.revertingId()) return;

    const scratchpad = snapshot.kind === 'scratchpad' ? this.scratchpadReach(snapshot) : null;
    const confirmed = await this.confirmation.confirm({
      title: scratchpad?.confirmTitle ?? 'Restore thread summary?',
      message: scratchpad?.confirmMessage ?? 'This restores this thread to the selected checkpoint summary. Continue?',
      type: 'warning',
      confirmText: 'Restore',
      cancelText: 'Cancel',
    });
    if (!confirmed) return;

    const label = scratchpad ? 'scratchpad' : 'summary';
    this.revertingId.set(snapshot.id);
    this.notice.set(null);
    this.memoryService.revertSnapshot(snapshot.id).subscribe({
      next: () => {
        this.revertingId.set(null);
        const next = new Set(this.revertedIds());
        next.add(snapshot.id);
        this.revertedIds.set(next);
        this.notice.set(scratchpad?.restored ?? 'Thread summary restored.');
      },
      error: err => {
        this.revertingId.set(null);
        this.error.set(err instanceof Error ? err.message : `Failed to revert ${label}`);
      },
    });
  }

  openMemory(memoryId: string | null | undefined): void {
    if (memoryId) void this.router.navigate(['/memories', memoryId], { queryParamsHandling: 'preserve' });
  }

  openThread(event: CompactionEvent): void {
    void this.router.navigate(['/chat', event.chat_id], {
      queryParams: event.assistant_message_id ? { checkpoint: event.assistant_message_id } : undefined,
    });
  }

  goToPage(page: number): void {
    if (page < 1 || page > this.totalPages()) return;
    this.load(page);
  }
}
