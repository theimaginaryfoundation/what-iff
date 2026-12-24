import { ChangeDetectionStrategy, Component, computed, effect, inject, input, untracked } from '@angular/core';

import { ContextPanelService } from '../../../services/context-panel.service';
import { ScratchpadService, ScratchpadTarget } from '../../../services/scratchpad.service';
import { ButtonComponent } from '../../../../../shared/ui/button/button.component';
import { HelpHintComponent } from '../../../../../shared/ui/help-hint/help-hint.component';

@Component({
  selector: 'app-context-scratchpad-tab',
  standalone: true,
  imports: [ButtonComponent, HelpHintComponent],
  template: `
    <section class="tab-body" aria-label="Thread scratchpad">
      @if (!chatId()) {
        <p class="state">Open a thread to view context.</p>
      } @else if (scratchpad.loading()) {
        <p class="state">Loading scratchpad…</p>
      } @else {
        <div class="label-row">
          <label for="scratchpad-input" class="label">{{ scratchpadHeading() }}</label>
          <ui-help-hint label="What is the scratchpad?" heading="Scratchpad" guide="continuity" align="end">
            Working notes this personality keeps about you: goals, projects and what matters to you. It updates them at checkpoints as you
            chat, you can edit them here, and they carry into every thread with this personality. A sandboxed thread keeps its own notes
            instead, which stay in that thread.
          </ui-help-hint>
        </div>
        @if (sandboxed()) {
          <p class="hint" data-testid="scratchpad-sandboxed">
            This thread is sandboxed, so it keeps its own scratchpad. The personality's scratchpad from its other threads is not shown or
            changed here.
          </p>
        }
        <!-- Scratchpads are per-personality, shared by all of its chats: saving here goes through
             PATCH /chat/{id}/context -> UpdatePersonalityScratchpad(chat.personality_id)
             (internal/handlers/chat/chat.go). A sandboxed thread's save goes to its own
             scratchpad for that personality instead (UpdateSandboxScratchpad). -->
        <textarea
          id="scratchpad-input"
          [value]="scratchpad.value()"
          [disabled]="!canSave() || !scratchpad.loaded()"
          (input)="scratchpad.updateDraft($any($event.target).value)"
          aria-describedby="scratchpad-help"
          [placeholder]="
            sandboxed() ? 'Notes this personality keeps in this thread only' : 'Notes this personality keeps across all of its threads'
          "
        ></textarea>
        <p id="scratchpad-help" class="hint">
          @if (canSave() && sandboxed()) {
            Autosaves. Kept for this thread only.
          } @else if (canSave()) {
            Autosaves. Shared by every thread with this personality.
          } @else {
            Attach a personality to enable scratchpad saving.
          }
        </p>
        <div class="actions">
          <ui-button size="sm" variant="secondary" (activate)="copyToComposer()">Copy to composer</ui-button>
          @if (!scratchpad.loaded()) {
            <ui-button size="sm" variant="primary" (activate)="scratchpad.reload()">Try again</ui-button>
          } @else if (canSave()) {
            <ui-button size="sm" variant="primary" [loading]="scratchpad.status() === 'saving'" (activate)="saveNow()">
              Save now
            </ui-button>
          }
        </div>
        @if (scratchpad.error(); as error) {
          <p class="error" role="alert">{{ error }}</p>
        } @else if (scratchpad.status() === 'saved') {
          <p class="saved">Saved</p>
        }
        <details>
          <summary>Summary</summary>
          <p class="summary">{{ scratchpad.summary() || 'No summary available yet.' }}</p>
        </details>
      }
    </section>
  `,
  styles: [
    `
      .tab-body {
        display: grid;
        gap: 0.6rem;
      }

      .label-row {
        align-items: center;
        display: flex;
        justify-content: space-between;
        gap: 0.5rem;
      }

      .label {
        color: var(--color-text-muted);
        font-size: 0.75rem;
        font-weight: 700;
        text-transform: uppercase;
      }

      textarea {
        background: var(--color-surface-base);
        border: 1px solid var(--color-border-base);
        border-radius: 0.75rem;
        color: var(--color-text-primary);
        min-height: 12rem;
        padding: 0.75rem;
        resize: vertical;
        width: 100%;
      }

      .actions {
        display: flex;
        gap: 0.5rem;
      }

      .hint,
      .saved,
      .state,
      .summary {
        color: var(--color-text-muted);
        font-size: 0.8rem;
        margin: 0;
      }

      .error {
        color: var(--color-danger);
        margin: 0;
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ContextScratchpadTabComponent {
  readonly chatId = input<string | null>(null);
  /** A sandboxed thread shows and saves its own scratchpad, never the personality's (the API decides which). */
  readonly sandboxed = input(false);
  readonly canSave = input(false);
  /** Whose scratchpad the thread shows: a change means another scratchpad, so it is loaded again. */
  readonly personalityId = input<string | null>(null);
  readonly personalityName = input<string | null>(null);

  readonly scratchpad = inject(ScratchpadService);
  private readonly contextPanel = inject(ContextPanelService);
  private readonly target = computed<ScratchpadTarget | null>(() => {
    const chatId = this.chatId();
    return chatId ? { chatId, personalityId: this.personalityId(), sandboxed: this.sandboxed() } : null;
  });

  constructor() {
    effect(() => {
      const target = this.target();
      const canSave = this.canSave();
      // GET /chat/{id}/context answers with the thread's own scratchpad when it is sandboxed.
      untracked(() => void this.scratchpad.load(target, canSave));
    });
  }

  async saveNow(): Promise<void> {
    await this.scratchpad.saveNow();
  }

  copyToComposer(): void {
    this.contextPanel.requestComposerInsert(this.scratchpad.value());
  }

  scratchpadHeading(): string {
    const trimmedName = this.personalityName()?.trim();
    if (!trimmedName) return 'Scratchpad';
    const suffix = trimmedName.endsWith('s') ? "'" : "'s";
    return `${trimmedName}${suffix} Scratchpad`;
  }
}
