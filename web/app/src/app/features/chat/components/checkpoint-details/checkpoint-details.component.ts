import { ChangeDetectionStrategy, Component, computed, effect, inject, input, signal, untracked } from '@angular/core';
import { Router, RouterLink } from '@angular/router';
import { Subscription } from 'rxjs';

import { CompactionEvent } from '../../../../core/models/memory.model';
import { MemoryService } from '../../../../core/services/memory.service';
import { ButtonComponent } from '../../../../shared/ui';
import { CompactionMemoryListComponent } from '../../../memory/components/compaction-memory-list.component';
import { ExtractionLogComponent } from '../../../memory/components/extraction-log.component';
import { compactionMergeSummary, createdMemoryRows, updatedMemoryRows } from '../../../memory/helpers/compaction-event.helpers';
import { AgentPromptChangesComponent } from '../agent-prompt-card/agent-prompt-changes.component';
import { checkpointNotes, checkpointTextChanges, checkpointUnchanged } from './checkpoint-details.helpers';

type State = { kind: 'loading' } | { kind: 'error' } | { kind: 'missing' } | { kind: 'ready'; event: CompactionEvent };

/** Memories listed before "Show more": enough to see what a checkpoint kept without pushing the thread far down. */
const MEMORY_LIMIT = 5;

/**
 * What one checkpoint did, under its marker in the chat: the memories it saved and merged, what it
 * changed in the summary and scratchpad, and its extraction log. Loads its record when created, so
 * the chat creates it only once the marker is opened, and calls load() when it is opened again: a
 * change may have been undone since, in another tab for one. Read-only; restoring an earlier version is on
 * the compaction log page it links to.
 */
@Component({
  selector: 'app-checkpoint-details',
  standalone: true,
  imports: [AgentPromptChangesComponent, ButtonComponent, CompactionMemoryListComponent, ExtractionLogComponent, RouterLink],
  templateUrl: './checkpoint-details.component.html',
  styleUrl: './checkpoint-details.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
  // The thread is a live region; reading a whole checkpoint aloud on opening it would be far too much.
  host: { role: 'group', 'aria-label': 'What this checkpoint did', 'aria-live': 'off', '[attr.aria-busy]': 'refreshing() || null' },
})
export class CheckpointDetailsComponent {
  private readonly memories = inject(MemoryService);
  private readonly router = inject(Router);

  readonly chatId = input.required<string>();
  /** The assistant message the checkpoint ran after. */
  readonly messageId = input.required<string>();

  readonly state = signal<State>({ kind: 'loading' });
  /** Loading again with the last answer still on screen. */
  readonly refreshing = signal(false);
  /** The last answer is still on screen because loading it again failed. */
  readonly stale = signal(false);
  readonly event = computed(() => {
    const state = this.state();
    return state.kind === 'ready' ? state.event : null;
  });
  readonly memoryRows = computed(() => {
    const event = this.event();
    return event ? [...createdMemoryRows(event), ...updatedMemoryRows(event)] : [];
  });
  readonly memorySummary = computed(() => (this.event() ? compactionMergeSummary(this.event()!) : ''));
  readonly changes = computed(() => (this.event() ? checkpointTextChanges(this.event()!) : []));
  readonly unchanged = computed(() => (this.event() ? checkpointUnchanged(this.event()!) : []));
  readonly notes = computed(() => (this.event() ? checkpointNotes(this.event()!) : []));
  readonly logParams = computed(() => ({ tab: 'compaction-log', chat: this.chatId(), event: this.event()?.id }));
  readonly memoryLimit = MEMORY_LIMIT;

  private request?: Subscription;

  constructor() {
    effect(onCleanup => {
      this.chatId();
      this.messageId();
      untracked(() => {
        this.state.set({ kind: 'loading' }); // another message's record is no use while waiting
        this.load();
      });
      onCleanup(() => this.request?.unsubscribe());
    });
  }

  /** Loads the record. One already shown stays until the answer comes, so the thread does not jump. */
  load(): void {
    this.request?.unsubscribe();
    const shown = this.state().kind === 'ready' || this.state().kind === 'missing';
    if (!shown) this.state.set({ kind: 'loading' });
    this.refreshing.set(shown);
    this.stale.set(false);
    this.request = this.memories.listCompactionEvents(1, 1, { chat_id: this.chatId(), assistant_message_id: this.messageId() }).subscribe({
      next: page => {
        const event = page.results?.[0];
        this.refreshing.set(false);
        this.state.set(event ? { kind: 'ready', event } : { kind: 'missing' });
      },
      error: () => {
        this.refreshing.set(false);
        if (shown) this.stale.set(true);
        else this.state.set({ kind: 'error' });
      },
    });
  }

  openMemory(id: string): void {
    void this.router.navigate(['/memories', id]);
  }
}
