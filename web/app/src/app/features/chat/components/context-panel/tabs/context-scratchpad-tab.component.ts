import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  computed,
  effect,
  inject,
  input,
  signal,
  untracked,
  viewChild,
} from '@angular/core';

import { ChatGroup } from '../../../../../core/models/chat-group.model';
import { ContextPanelService } from '../../../services/context-panel.service';
import { ScratchpadService, ScratchpadTarget } from '../../../services/scratchpad.service';
import { ButtonComponent } from '../../../../../shared/ui/button/button.component';
import { HelpHintComponent } from '../../../../../shared/ui/help-hint/help-hint.component';

@Component({
  selector: 'app-context-scratchpad-tab',
  standalone: true,
  imports: [ButtonComponent, HelpHintComponent],
  template: `
    <section #body class="tab-body" aria-label="Thread scratchpad" tabindex="-1">
      @if (!chatId()) {
        <p class="state">Open a thread to view context.</p>
      } @else if (scratchpad.loading()) {
        <p class="state">Loading scratchpad…</p>
      } @else {
        <div class="label-row">
          <label for="scratchpad-input" class="label">{{ scratchpadHeading() }}</label>
          <ui-help-hint label="What is the scratchpad?" heading="Scratchpad" guide="continuity" align="end">
            Working notes this personality keeps about you: goals, projects and what matters to you. It updates them at checkpoints as you
            chat, you can edit them here, and they carry into every thread with this personality. A sandboxed thread has separate notes
            instead: its own, or the ones it shares with the other threads of a shared sandbox.
          </ui-help-hint>
        </div>
        @if (sharedSandbox(); as shared) {
          <p class="hint" data-testid="scratchpad-shared-sandbox">
            The threads in “{{ shared.name }}” with this personality share these notes. They are not the personality's own scratchpad, which
            is not shown or changed here.
          </p>
        } @else if (alone()) {
          <p class="hint" data-testid="scratchpad-sandboxed">
            This thread is sandboxed, so it keeps its own scratchpad. The personality's scratchpad from its other threads is not shown or
            changed here.
          </p>
        }
        <!-- Scratchpads are per-personality, shared by all of its chats: saving here goes through
             PATCH /chat/{id}/context -> UpdatePersonalityScratchpad(chat.personality_id)
             (internal/handlers/chat/chat.go). A sandboxed thread's save goes to its own or its shared
             sandbox's scratchpad for that personality instead (EditSandboxScratchpad). -->
        <textarea
          #box
          id="scratchpad-input"
          [disabled]="!canSave() || !scratchpad.loaded()"
          (input)="scratchpad.updateDraft($any($event.target).value)"
          aria-describedby="scratchpad-help"
          [placeholder]="placeholder()"
        ></textarea>
        <p id="scratchpad-help" class="hint">
          @if (!canSave()) {
            Attach a personality to enable scratchpad saving.
          } @else if (sharedSandbox(); as shared) {
            Autosaves. Shared by the threads in “{{ shared.name }}” with this personality.
          } @else if (alone()) {
            Autosaves. Kept for this thread only.
          } @else if (!sandboxed()) {
            Autosaves. Shared by every thread with this personality.
          } @else {
            Autosaves.
          }
        </p>
        <div class="actions">
          <ui-button size="sm" variant="secondary" (activate)="copyToComposer()">Copy to composer</ui-button>
          @if (!scratchpad.loaded()) {
            <ui-button size="sm" variant="primary" (activate)="scratchpad.reload()">Try again</ui-button>
          } @else if (scratchpad.conflict()) {
            <ui-button size="sm" variant="primary" [loading]="replacing()" data-testid="scratchpad-show-current" (activate)="showCurrent()">
              Show current notes
            </ui-button>
          } @else if (canSave()) {
            <ui-button size="sm" variant="primary" [loading]="scratchpad.status() === 'saving'" (activate)="saveNow()">
              Save now
            </ui-button>
          }
        </div>
        @if (scratchpad.error(); as error) {
          <div class="error" role="alert">
            <p>{{ error }}</p>
            @if (scratchpad.conflict()) {
              <p class="hint" data-testid="scratchpad-conflict-hint">
                Your text here is not saved, and showing the current notes replaces it. To keep it, use “Copy to composer” first.
              </p>
            }
          </div>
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
        grid-template-columns: minmax(0, 1fr);
        /* Takes the focus of a button that goes away; it is not a control. */
        outline: none;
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
        flex-wrap: wrap;
        gap: 0.5rem;
      }

      .hint,
      .saved,
      .state,
      .summary {
        color: var(--color-text-muted);
        font-size: 0.8rem;
        margin: 0;
        overflow-wrap: anywhere;
      }

      .error {
        color: var(--color-danger);
        display: grid;
        gap: 0.25rem;
      }

      .error p {
        margin: 0;
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ContextScratchpadTabComponent {
  readonly chatId = input<string | null>(null);
  /**
   * A sandboxed thread shows and saves its own scratchpad or its shared sandbox's, never the
   * personality's (the API decides which).
   */
  readonly sandboxed = input(false);
  /** The folder or shared sandbox the thread is in. */
  readonly groupId = input<string | null>(null);
  /** The shared sandbox the thread is in, null for none, undefined while it is not known what `groupId` is. */
  readonly sharedSandbox = input<ChatGroup | null | undefined>(null);
  readonly canSave = input(false);
  /** Whose scratchpad the thread shows: a change means another scratchpad, so it is loaded again. */
  readonly personalityId = input<string | null>(null);
  readonly personalityName = input<string | null>(null);

  readonly scratchpad = inject(ScratchpadService);
  private readonly contextPanel = inject(ContextPanelService);
  private readonly body = viewChild.required<ElementRef<HTMLElement>>('body');
  private readonly box = viewChild<ElementRef<HTMLTextAreaElement>>('box');
  /** Sandboxed, and known to be in no shared sandbox. */
  readonly alone = computed(() => this.sandboxed() && this.sharedSandbox() === null);
  readonly placeholder = computed(() => {
    const shared = this.sharedSandbox();
    if (shared) return `Notes this personality keeps for the threads in “${shared.name}”`;
    if (this.alone()) return 'Notes this personality keeps in this thread only';
    return this.sandboxed() ? 'Notes this personality keeps' : 'Notes this personality keeps across all of its threads';
  });
  /** The current notes are on their way after a refused save. */
  readonly replacing = signal(false);

  /**
   * Its own signal, so that counting a sandbox's threads again or renaming it doesn't load the notes
   * again. Until the folders are loaded it is a sandboxed thread's `groupId`: right for a shared sandbox,
   * and one that turns out to be in a folder loads once more.
   */
  private readonly sharedId = computed(() => {
    const shared = this.sharedSandbox();
    return shared === undefined ? this.groupId() : (shared?.id ?? null);
  });
  private readonly target = computed<ScratchpadTarget | null>(() => {
    const chatId = this.chatId();
    if (!chatId) return null;
    return { chatId, personalityId: this.personalityId(), sandboxed: this.sandboxed(), groupId: this.sharedId() };
  });

  constructor() {
    // Not a [value] binding: that puts the caret at the end whenever the text comes from the server.
    effect(() => {
      const box = this.box()?.nativeElement;
      const text = this.scratchpad.value();
      if (box) replaceText(box, text);
    });
    effect(() => {
      const target = this.target();
      const canSave = this.canSave();
      // GET /chat/{id}/context answers with the thread's own or shared scratchpad when it is sandboxed.
      untracked(() => void this.scratchpad.load(target, canSave));
    });
  }

  async saveNow(): Promise<void> {
    await this.scratchpad.saveNow();
    if (this.scratchpad.conflict()) this.keepFocus();
  }

  /** After a refused save: the stored notes in place of what was typed. */
  async showCurrent(): Promise<void> {
    this.replacing.set(true);
    await this.scratchpad.showStored();
    this.replacing.set(false);
    if (!this.scratchpad.conflict()) this.keepFocus();
  }

  copyToComposer(): void {
    this.contextPanel.requestComposerInsert(this.scratchpad.value());
  }

  /** For when the button that was pressed makes way for another. Focusing the text would open a phone's keyboard. */
  private keepFocus(): void {
    this.body().nativeElement.focus({ preventScroll: true });
  }

  scratchpadHeading(): string {
    const trimmedName = this.personalityName()?.trim();
    if (!trimmedName) return 'Scratchpad';
    const suffix = trimmedName.endsWith('s') ? "'" : "'s";
    return `${trimmedName}${suffix} Scratchpad`;
  }
}

/** Shows `text` in the box, leaving the caret and the scroll position where they were. */
function replaceText(box: HTMLTextAreaElement, text: string): void {
  if (box.value === text) return;
  const { selectionStart, selectionEnd, scrollTop } = box;
  box.value = text;
  // Only in a focused box: elsewhere there is no caret to keep, and Safari would take the focus.
  if (box.ownerDocument.activeElement === box) box.setSelectionRange(selectionStart, selectionEnd);
  box.scrollTop = scrollTop;
}
