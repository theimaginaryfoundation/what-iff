import { NgComponentOutlet } from '@angular/common';
import { ChangeDetectionStrategy, Component, DestroyRef, Injector, computed, effect, inject, input, untracked } from '@angular/core';

import { XIconComponent } from '../../../shared/ui/icons/icons';
import { CHAT_COMMAND_PANEL_CONTEXT, ChatCommandPanelContext, ChatCommandPanelService } from './chat-command-panel';

/**
 * Renders the open command panel (see {@link ChatCommandPanelService}) just above the composer: a
 * card with the command's name, a close button, and the panel component inside. The panel is
 * page-local and ephemeral; switching thread closes it.
 */
@Component({
  selector: 'app-chat-command-panel-host',
  standalone: true,
  imports: [NgComponentOutlet, XIconComponent],
  template: `
    @if (view(); as v) {
      <section class="command-panel" role="region" [attr.aria-label]="v.label" data-testid="chat-command-panel" (keydown.escape)="close()">
        <header class="command-panel__header">
          <span class="command-panel__title">/{{ v.id }}</span>
          <span class="command-panel__hint">Only you see this. It isn't sent to the chat.</span>
          <button type="button" class="command-panel__close" aria-label="Close" (click)="close()">
            <ui-x-icon [size]="14" aria-hidden="true" />
          </button>
        </header>
        <div class="command-panel__body">
          <ng-container *ngComponentOutlet="v.component; injector: v.injector" />
        </div>
      </section>
    }
  `,
  styles: [
    `
      :host {
        display: block;
      }
      .command-panel {
        margin: 0 0 0.5rem;
        border: 1px solid var(--border);
        border-radius: 0.75rem;
        background: var(--bg-card);
        box-shadow: 0 4px 16px rgb(0 0 0 / 0.06);
        max-height: min(60vh, 32rem);
        display: flex;
        flex-direction: column;
        overflow: hidden;
      }
      .command-panel__header {
        display: flex;
        align-items: center;
        gap: 0.5rem;
        padding: 0.5rem 0.75rem;
        border-bottom: 1px solid var(--border);
      }
      .command-panel__title {
        font-weight: 600;
        font-size: 0.85rem;
        color: var(--text-primary);
      }
      .command-panel__hint {
        font-size: 0.75rem;
        color: var(--text-muted);
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
      .command-panel__close {
        margin-left: auto;
        display: inline-flex;
        align-items: center;
        justify-content: center;
        width: 1.75rem;
        height: 1.75rem;
        border: 0;
        border-radius: 0.5rem;
        background: transparent;
        color: var(--text-secondary);
        cursor: pointer;
      }
      .command-panel__close:hover,
      .command-panel__close:focus-visible {
        background: var(--bg-surface);
        color: var(--text-primary);
      }
      .command-panel__body {
        overflow: auto;
        padding: 0.75rem;
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ChatCommandPanelHostComponent {
  private readonly panels = inject(ChatCommandPanelService);
  private readonly injector = inject(Injector);

  /** The open thread; changing it closes the panel. */
  readonly chatId = input<string | null>(null);
  readonly personalityId = input<string | null>(null);

  /** The open panel with its own injector (re-made on every open, so the panel starts fresh). */
  readonly view = computed(() => {
    const open = this.panels.active();
    if (!open) {
      return null;
    }
    const context: ChatCommandPanelContext = {
      chatId: this.chatId,
      personalityId: this.personalityId,
      args: open.args,
      close: () => this.close(),
    };
    return {
      id: open.command.id,
      label: open.command.label,
      component: open.command.panel,
      revision: open.revision,
      injector: Injector.create({
        providers: [{ provide: CHAT_COMMAND_PANEL_CONTEXT, useValue: context }],
        parent: this.injector,
      }),
    };
  });

  constructor() {
    // A panel belongs to the thread it was opened in.
    let previous: string | null | undefined;
    effect(() => {
      const id = this.chatId();
      if (previous !== undefined && id !== previous) {
        untracked(() => this.panels.close());
      }
      previous = id;
    });
    // The service outlives the page: leaving the chat closes the panel, so it doesn't reappear
    // over whichever thread is opened next.
    inject(DestroyRef).onDestroy(() => this.panels.close());
  }

  close(): void {
    this.panels.close();
  }
}
