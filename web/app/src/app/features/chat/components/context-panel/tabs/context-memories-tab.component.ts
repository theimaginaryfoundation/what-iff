import { CommonModule } from '@angular/common';
import { ChangeDetectionStrategy, Component, OnChanges, SimpleChanges, computed, inject, input, signal } from '@angular/core';
import { Router } from '@angular/router';
import { firstValueFrom } from 'rxjs';

import { Memory } from '../../../../../core/models/memory.model';
import { ConfirmationService } from '../../../../../core/services/confirmation.service';
import { MemoryService } from '../../../../../core/services/memory.service';
import { apiErrorMessage } from '../../../../../core/utils/api-error.helpers';
import { ButtonComponent } from '../../../../../shared/ui/button/button.component';
import { ModalComponent } from '../../../../../shared/ui/modal/modal.component';

import { HelpHintComponent } from '../../../../../shared/ui/help-hint/help-hint.component';
import { TooltipDirective } from '../../../../../shared/ui/tooltip/tooltip.directive';

type MemoryContextTab = 'thread' | 'global';

/** How many memories of each kind the tab lists; the Memory Manager has them all. */
const MEMORIES_SHOWN = 20;
const NO_MEMORIES: { results: Memory[]; total_count: number } = { results: [], total_count: 0 };

@Component({
  selector: 'app-context-memories-tab',
  standalone: true,
  imports: [CommonModule, ButtonComponent, ModalComponent, HelpHintComponent, TooltipDirective],
  template: `
    <section class="tab-body">
      <div class="memory-scope-row">
        @if (sandboxed()) {
          <p class="sandbox-note">Sandboxed: showing only memories created in this thread.</p>
        } @else {
          <div class="context-tabs" role="tablist" aria-label="Memory scope">
            <button
              type="button"
              role="tab"
              [attr.aria-selected]="activeMemoryTab() === 'thread'"
              [class.context-tabs__button--active]="activeMemoryTab() === 'thread'"
              (click)="activeMemoryTab.set('thread')"
            >
              This thread
            </button>
            <button
              type="button"
              role="tab"
              [attr.aria-selected]="activeMemoryTab() === 'global'"
              [class.context-tabs__button--active]="activeMemoryTab() === 'global'"
              (click)="activeMemoryTab.set('global')"
            >
              User
            </button>
          </div>
        }
        @if (sandboxed()) {
          <ui-help-hint label="What are memories?" heading="Memories" guide="continuity" align="end">
            This thread is sandboxed, so it only sees memories created inside it. Memories it saves are visible only here. You can edit or
            remove any of them.
          </ui-help-hint>
        } @else {
          <ui-help-hint label="What are memories?" heading="Memories" guide="continuity" align="end">
            Things the personality has saved to remember. <strong>This thread</strong> memories are used only in this thread.
            <strong>User</strong> lists memories used with every personality, plus ones pinned to this personality. You can edit or remove
            any of them.
          </ui-help-hint>
        }
      </div>

      <div class="memory-content">
        @if (loading()) {
          <p class="state">Loading memories…</p>
        } @else if (error(); as error) {
          <p class="error" role="alert">{{ error }}</p>
        } @else {
          <ng-container *ngTemplateOutlet="memoryList; context: { $implicit: visibleMemories() }" />
          @if (visibleTotal() > visibleMemories().length) {
            <p class="state">Showing {{ visibleMemories().length }} of {{ visibleTotal() }}. Use Manage all memories to see more.</p>
          }
        }
      </div>

      <div class="memory-actions">
        <button type="button" class="add-memory" uiTooltip="Adds a memory for this thread only" (click)="openCreateModal()">
          Add memory
        </button>
        <button type="button" (click)="goToMemoryList()">Manage all memories</button>
      </div>
    </section>

    <ng-template #memoryList let-items>
      @if (items.length === 0) {
        <p class="state">No memories yet.</p>
      } @else {
        <ul class="list">
          @for (memory of items; track memory.id) {
            <li class="memory-item">
              <p class="memory-item__content">{{ memory.content }}</p>
              <div class="memory-meta">
                <time [attr.datetime]="memory.updated_at">{{ memory.updated_at | date: 'MMM d h:mm a' }}</time>
                <span class="memory-meta__actions">
                  <button type="button" (click)="openEditModal(memory)">edit</button>
                  <button type="button" class="memory-meta__delete" (click)="deleteMemory(memory)">delete</button>
                </span>
              </div>
            </li>
          }
        </ul>
      }
    </ng-template>

    <ui-modal [open]="editorOpen()" [portal]="true" [labelledBy]="'memory-editor-title'" (dismiss)="closeEditor()">
      <h4 modal-header id="memory-editor-title">{{ editingId() ? 'Edit memory' : 'Create memory' }}</h4>
      <label class="label" for="memory-content">Memory content</label>
      <textarea id="memory-content" [value]="draft()" (input)="draft.set($any($event.target).value)"></textarea>
      @if (editorError(); as error) {
        <p class="error" role="alert">{{ error }}</p>
      }
      <div modal-footer>
        <ui-button size="sm" variant="secondary" (activate)="closeEditor()">Cancel</ui-button>
        <ui-button size="sm" variant="primary" [loading]="saving()" (activate)="saveEditor()">Save</ui-button>
      </div>
    </ui-modal>
  `,
  styles: [
    `
      .tab-body {
        display: flex;
        flex: 1;
        flex-direction: column;
        gap: 0.625rem;
        min-height: 0;
        /* Never wider than the panel. :host is a row flexbox, so without this the tab took the
         min-content width of its widest memory: one long URL widened it past the 320px side
         panel and clipped the tabs, cards and buttons. */
        min-width: 0;
      }

      :host {
        display: flex;
        flex: 1;
        min-height: 0;
      }

      .memory-scope-row {
        align-items: center;
        display: flex;
        gap: 0.25rem;
      }

      .memory-scope-row .context-tabs {
        flex: 1;
      }

      .sandbox-note {
        color: var(--color-text-secondary);
        flex: 1;
        font-size: 0.75rem;
        margin: 0;
      }

      .context-tabs {
        border-radius: 0.375rem;
        display: flex;
        overflow: hidden;
      }

      .context-tabs button {
        background: transparent;
        border: 0;
        color: var(--color-text-muted);
        cursor: pointer;
        flex: 1;
        font-size: 0.625rem;
        font-weight: 700;
        padding: 0.3125rem 0;
      }

      .context-tabs .context-tabs__button--active {
        background: color-mix(in srgb, var(--color-accent) 14%, transparent);
        color: var(--color-accent);
      }

      .memory-content {
        flex: 1;
        min-height: 0;
        overflow-y: auto;
      }

      .list {
        display: grid;
        gap: 0.375rem;
        list-style: none;
        margin: 0;
        padding: 0;
      }

      .memory-item {
        background: var(--bg-elevated, var(--color-surface-elevated));
        border: 1px solid var(--border, var(--color-border-base));
        border-radius: 0.375rem;
        color: var(--color-text-primary);
        display: grid;
        gap: 0.375rem;
        padding: 0.5rem 0.625rem;
      }

      .memory-item__content {
        font-size: 0.75rem;
        line-height: 1.35;
        margin: 0;
        overflow-wrap: anywhere;
      }

      .memory-meta {
        align-items: center;
        color: var(--text-muted, var(--color-text-muted));
        display: flex;
        flex-wrap: wrap;
        font-size: 0.625rem;
        gap: 0.4rem;
        justify-content: space-between;
        line-height: 1;
      }

      .memory-meta time {
        text-transform: uppercase;
      }

      .memory-meta__actions {
        display: inline-flex;
        gap: 0.4rem;
        margin-left: auto;
      }

      .memory-meta button {
        background: transparent;
        border: 0;
        color: inherit;
        cursor: pointer;
        font-size: inherit;
        padding: 0;
      }

      .memory-meta button:hover {
        color: var(--accent, var(--color-accent));
      }

      .memory-meta .memory-meta__delete {
        color: var(--danger, var(--color-danger));
      }

      .memory-actions {
        border-top: 1px solid var(--color-border-base);
        display: grid;
        flex-shrink: 0;
        gap: 0.5rem;
        margin-top: 0.375rem;
        padding-top: 0.625rem;
      }

      .memory-actions button {
        background: var(--color-surface-base);
        border: 1px solid var(--color-border-base);
        border-radius: 0.45rem;
        color: var(--color-text-primary);
        cursor: pointer;
        font-size: 0.72rem;
        font-weight: 600;
        line-height: 1;
        padding: 0.45rem 0.55rem;
        width: 100%;
        white-space: nowrap;
      }

      .memory-actions .add-memory {
        background: color-mix(in srgb, var(--color-accent) 14%, var(--color-surface-base));
        border-color: color-mix(in srgb, var(--color-accent) 36%, var(--color-border-base));
        color: var(--color-accent);
      }

      .state,
      .error {
        margin: 0;
        font-size: 0.85rem;
      }

      .error {
        color: var(--color-danger);
      }

      .label {
        display: block;
        font-size: 0.8rem;
        margin-bottom: 0.25rem;
      }

      textarea {
        width: 100%;
        min-height: 8rem;
        border: 1px solid var(--color-border-base);
        border-radius: 0.625rem;
        padding: 0.6rem;
        color: var(--color-text-primary);
        background: var(--color-surface-base);
      }

      /* Phone/tablet sheet. The sheet is a fixed 85dvh (shorter still on a zoomed tablet) and the
       Sandbox card, scope tabs and actions took all of it, leaving the scrolling list no height.
       Here the list takes its natural height and the whole panel body scrolls instead, with the
       actions pinned to the bottom so Add memory stays reachable. */
      @media (max-width: 1023px) {
        :host {
          flex: none;
        }

        .memory-content {
          flex: none;
          overflow: visible;
        }

        /* Scrolling a focused edit/delete into view ignores the sticky actions below, so keep a
         footer's height clear under each item or keyboard focus lands behind it (WCAG 2.4.11). */
        .memory-item {
          scroll-margin-bottom: 6rem;
        }

        .memory-actions {
          background: var(--bg-card, var(--color-surface-card));
          /* Sit on the sheet's bottom edge, over the panel body's 0.75rem bottom padding, so list
           text can't show through underneath. */
          bottom: -0.75rem;
          padding-bottom: 1.375rem;
          position: sticky;
        }
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ContextMemoriesTabComponent implements OnChanges {
  readonly chatId = input<string | null>(null);
  readonly personalityId = input<string | null>(null);
  /** Sandboxed threads only see memories created inside them, so the User scope is hidden. */
  readonly sandboxed = input(false);
  readonly memoryService = inject(MemoryService);
  private readonly router = inject(Router);
  private readonly confirmationService = inject(ConfirmationService);

  readonly loading = signal(false);
  readonly error = signal<string | null>(null);
  readonly activeMemoryTab = signal<MemoryContextTab>('thread');
  readonly threadMemories = signal<Memory[]>([]);
  readonly globalMemories = signal<Memory[]>([]);
  readonly personalityMemories = signal<Memory[]>([]);
  readonly visibleMemories = computed(() =>
    this.sandboxed() || this.activeMemoryTab() === 'thread'
      ? this.threadMemories()
      : [...this.globalMemories(), ...this.personalityMemories()],
  );

  private readonly threadTotal = signal(0);
  private readonly userTotal = signal(0);
  /** How many memories the shown list would hold in full. */
  readonly visibleTotal = computed(() => (this.sandboxed() || this.activeMemoryTab() === 'thread' ? this.threadTotal() : this.userTotal()));
  /** Bumped by each load, so an answer for a thread the person has left is dropped. */
  private loadToken = 0;

  readonly editorOpen = signal(false);
  readonly draft = signal('');
  readonly editingId = signal<string | null>(null);
  readonly saving = signal(false);
  readonly editorError = signal<string | null>(null);
  /** The thread the open editor writes a new memory to, which stays the same if the person switches threads. */
  private editorChatId: string | null = null;
  /** Bumped by each opened editor, so a save that finishes later leaves an editor opened since alone. */
  private editorToken = 0;

  ngOnChanges(changes: SimpleChanges): void {
    if (changes['chatId'] || changes['personalityId'] || changes['sandboxed']) {
      void this.refresh();
    }
  }

  async refresh(): Promise<void> {
    const chatId = this.chatId();
    const sandboxed = this.sandboxed();
    const personalityId = this.personalityId();
    const token = ++this.loadToken;
    this.error.set(null);
    this.loading.set(true);
    try {
      const [threadPage, globalPage, personalityPage] = await Promise.all([
        chatId
          ? firstValueFrom(this.memoryService.getMemories(1, MEMORIES_SHOWN, { chat_id: chatId, level: 'thread' }))
          : Promise.resolve(NO_MEMORIES),
        sandboxed ? Promise.resolve(NO_MEMORIES) : firstValueFrom(this.memoryService.getMemories(1, MEMORIES_SHOWN, { level: 'global' })),
        personalityId && !sandboxed
          ? firstValueFrom(this.memoryService.getMemories(1, MEMORIES_SHOWN, { pinned_personality_id: personalityId }))
          : Promise.resolve(NO_MEMORIES),
      ]);
      if (token !== this.loadToken) return;
      this.threadMemories.set(threadPage.results ?? []);
      this.globalMemories.set(globalPage.results ?? []);
      this.personalityMemories.set(personalityPage.results ?? []);
      this.threadTotal.set(threadPage.total_count ?? 0);
      this.userTotal.set((globalPage.total_count ?? 0) + (personalityPage.total_count ?? 0));
    } catch (error) {
      if (token === this.loadToken) this.error.set(apiErrorMessage(error, 'Failed to load memories'));
    } finally {
      if (token === this.loadToken) this.loading.set(false);
    }
  }

  openCreateModal(): void {
    this.openEditor(null, '');
  }

  openEditModal(memory: Memory): void {
    this.openEditor(memory.id, memory.content);
  }

  private openEditor(memoryId: string | null, content: string): void {
    this.editorToken++;
    this.editingId.set(memoryId);
    this.draft.set(content);
    this.editorChatId = this.chatId();
    this.editorError.set(null);
    this.editorOpen.set(true);
  }

  closeEditor(): void {
    this.editorOpen.set(false);
  }

  async saveEditor(): Promise<void> {
    const chatId = this.editorChatId;
    const content = this.draft().trim();
    if (!chatId || !content || this.saving()) return;

    const token = this.editorToken;
    this.saving.set(true);
    this.editorError.set(null);
    try {
      if (this.editingId()) {
        await firstValueFrom(this.memoryService.patchMemory(this.editingId()!, { content }));
      } else {
        await firstValueFrom(
          this.memoryService.createMemory({
            chat_id: chatId,
            content,
            level: 'thread',
            type: 'Context',
          }),
        );
      }
    } catch (error) {
      if (token === this.editorToken) this.editorError.set(apiErrorMessage(error, 'Failed to save memory'));
      return;
    } finally {
      this.saving.set(false);
    }
    if (token === this.editorToken) this.closeEditor();
    await this.refresh();
  }

  async deleteMemory(memory: Memory): Promise<void> {
    const confirmed = await this.confirmationService.confirm({
      title: 'Delete Memory',
      message: 'Delete this memory? This cannot be undone.',
      type: 'danger',
      confirmText: 'Delete',
      cancelText: 'Cancel',
    });
    if (!confirmed) return;
    try {
      await firstValueFrom(this.memoryService.deleteMemory(memory.id));
      await this.refresh();
    } catch (error) {
      this.error.set(apiErrorMessage(error, 'Failed to delete memory'));
    }
  }

  /**
   * Opens the Memory Manager on the list shown here. The scope is always given: without one it shows
   * User memories, which leaves a thread's own out.
   */
  goToMemoryList(): void {
    const chatId = this.chatId();
    const threadShown = this.sandboxed() || this.activeMemoryTab() === 'thread';
    const queryParams = chatId && threadShown ? { scope: 'chat', chat: chatId } : { scope: 'user' };
    void this.router.navigate(['/memories'], { queryParams });
  }
}
