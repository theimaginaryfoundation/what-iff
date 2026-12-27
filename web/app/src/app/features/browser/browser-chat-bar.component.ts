import { ChangeDetectionStrategy, Component, DestroyRef, effect, inject, input, untracked } from '@angular/core';

import { ChatTurnToolCall } from '../../core/models/job.model';
import { ButtonComponent } from '../../shared/ui/button/button.component';
import { GlobeIconComponent } from '../../shared/ui/icons/icons';
import { FileWorkspaceService } from '../file-workspace/file-workspace.service';
import { BrowserPaneService } from './browser-pane.service';

/**
 * Ties the thread on screen to its shared browser, from what the chat page already knows. Where
 * the browser would cover the thread it isn't opened unasked; a line above the composer offers it.
 */
@Component({
  selector: 'app-browser-chat-bar',
  standalone: true,
  imports: [ButtonComponent, GlobeIconComponent],
  template: `
    @if (pane.browser() && !pane.open() && workspace.band() !== 'large') {
      <div class="browser-chat-bar">
        <ui-globe-icon [size]="14" />
        <span role="status">A browser is open in this thread.</span>
        <ui-button size="xs" (activate)="pane.show()">Show browser</ui-button>
      </div>
    }
  `,
  styles: [
    `
      .browser-chat-bar {
        align-items: center;
        color: var(--text-secondary);
        display: flex;
        font-size: 0.75rem;
        gap: 0.5rem;
        margin: 0 auto;
        max-width: 48rem;
        padding: 0.25rem 1rem;
        width: 100%;
      }
      .browser-chat-bar span {
        flex: 1 1 auto;
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class BrowserChatBarComponent {
  readonly chatId = input<string | null>(null);
  readonly agentName = input<string | null | undefined>(null);
  /** The running turn's tool calls. */
  readonly calls = input<readonly ChatTurnToolCall[]>([]);
  /** Counts finished turns. */
  readonly settled = input(0);
  /** The thread is waiting for the person's answer. */
  readonly answerNeeded = input(false);

  readonly pane = inject(BrowserPaneService);
  readonly workspace = inject(FileWorkspaceService);

  constructor() {
    effect(() => {
      const chatId = this.chatId();
      untracked(() => this.pane.setChat(chatId));
    });
    effect(() => {
      const name = this.agentName()?.trim() || 'The agent';
      this.pane.agentName.set(name);
    });
    effect(() => {
      const needed = this.answerNeeded();
      this.chatId(); // Set again after a change of thread cleared it.
      untracked(() => this.pane.answerNeeded.set(needed));
    });
    effect(() => {
      const calls = this.calls();
      untracked(() => this.pane.followCalls(calls));
    });
    // A short browser call can start and finish between two polls, so look once more after a turn.
    let turns: number | null = null;
    effect(() => {
      const settled = this.settled();
      if (turns !== null && settled !== turns) untracked(() => this.pane.enabled() && void this.pane.refresh());
      turns = settled;
    });
    inject(DestroyRef).onDestroy(() => this.pane.setChat(null));
  }
}
