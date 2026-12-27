import { ChangeDetectionStrategy, Component, computed, inject } from '@angular/core';

import { isSandboxed } from '../../../../core/models/chat.model';
import { ChatGroupService } from '../../../../core/services/chat-group.service';
import { ContextPanelService } from '../../services/context-panel.service';
import { ContextBreakdownTabComponent } from './tabs/context-breakdown-tab.component';
import { ContextMemoriesTabComponent } from './tabs/context-memories-tab.component';
import { ContextScratchpadTabComponent } from './tabs/context-scratchpad-tab.component';
import { ContextToolsTabComponent } from './tabs/context-tools-tab.component';
import { ContextFilesTabComponent } from './tabs/context-files-tab.component';
import { ThreadSandboxComponent } from './thread-sandbox.component';
import {
  BrainIconComponent,
  LayersIconComponent,
  NoteIconComponent,
  ShieldIconComponent,
  WrenchIconComponent,
  XIconComponent,
  FileIconComponent,
} from '../../../../shared/ui/icons/icons';
import { TooltipDirective } from '../../../../shared/ui/tooltip/tooltip.directive';

@Component({
  selector: 'app-context-panel',
  standalone: true,
  imports: [
    ContextScratchpadTabComponent,
    ContextMemoriesTabComponent,
    ContextToolsTabComponent,
    ContextFilesTabComponent,
    ThreadSandboxComponent,
    ContextBreakdownTabComponent,
    XIconComponent,
    NoteIconComponent,
    BrainIconComponent,
    ShieldIconComponent,
    WrenchIconComponent,
    LayersIconComponent,
    FileIconComponent,
    TooltipDirective,
  ],
  template: `
    <section class="context-panel" aria-label="Conversation context">
      <header class="context-panel__header">
        <span id="conversation-context-panel-title" class="context-panel__header-title">{{ activeTabLabel() }}</span>
        <button
          type="button"
          class="context-panel__close"
          aria-label="Close context panel"
          uiTooltip="Close context panel"
          placement="left"
          (click)="closePanel()"
        >
          <ui-x-icon [size]="14" />
        </button>
      </header>

      <nav class="context-panel__primary-tabs" aria-label="Context sections">
        <button
          type="button"
          [class.context-panel__primary-tab--active]="context.activeTab() === 'scratchpad'"
          [attr.aria-current]="context.activeTab() === 'scratchpad' ? 'page' : null"
          uiTooltip="Scratchpad"
          (click)="context.setActiveTab('scratchpad')"
        >
          <ui-note-icon class="context-panel__primary-tab-icon" [size]="20" />
          <span class="context-panel__primary-tab-label">Scratchpad</span>
        </button>
        <button
          type="button"
          [class.context-panel__primary-tab--active]="context.activeTab() === 'memories'"
          [attr.aria-current]="context.activeTab() === 'memories' ? 'page' : null"
          uiTooltip="Memories"
          (click)="context.setActiveTab('memories')"
        >
          <span style="position: relative; display: inline-flex;">
            <ui-brain-icon class="context-panel__primary-tab-icon" [size]="20" />
            @if (sandboxed()) {
              <ui-shield-icon
                [size]="12"
                style="position: absolute; top: -4px; right: -8px; color: var(--color-warning);"
                aria-hidden="true"
              />
            }
          </span>
          <span class="context-panel__primary-tab-label">Memories</span>
        </button>
        <button
          type="button"
          [class.context-panel__primary-tab--active]="context.activeTab() === 'tools'"
          [attr.aria-current]="context.activeTab() === 'tools' ? 'page' : null"
          uiTooltip="Tools"
          (click)="context.setActiveTab('tools')"
        >
          <ui-wrench-icon class="context-panel__primary-tab-icon" [size]="20" />
          <span class="context-panel__primary-tab-label">Tools</span>
        </button>
        <button
          type="button"
          [class.context-panel__primary-tab--active]="context.activeTab() === 'files'"
          [attr.aria-current]="context.activeTab() === 'files' ? 'page' : null"
          uiTooltip="Files"
          (click)="context.setActiveTab('files')"
        >
          <ui-file-icon class="context-panel__primary-tab-icon" [size]="20" />
          <span class="context-panel__primary-tab-label">Files</span>
        </button>
        <button
          type="button"
          [class.context-panel__primary-tab--active]="context.activeTab() === 'context'"
          [attr.aria-current]="context.activeTab() === 'context' ? 'page' : null"
          uiTooltip="Context"
          (click)="context.setActiveTab('context')"
        >
          <ui-layers-icon class="context-panel__primary-tab-icon" [size]="20" />
          <span class="context-panel__primary-tab-label">Context</span>
        </button>
      </nav>

      <div class="context-panel__body">
        @switch (context.activeTab()) {
          @case ('scratchpad') {
            <app-context-scratchpad-tab
              [chatId]="context.activeChatId()"
              [sandboxed]="isSandboxed(context.activeChat())"
              [groupId]="context.activeChat()?.group_id ?? null"
              [sharedSandbox]="sharedSandbox()"
              [canSave]="!!context.activeChat()?.personality_id"
              [personalityId]="context.activeChat()?.personality_id ?? null"
              [personalityName]="context.activeChat()?.personality_name ?? null"
            />
          }
          @case ('memories') {
            <app-thread-sandbox />
            <app-context-memories-tab
              [chatId]="context.activeChatId()"
              [personalityId]="context.activeChat()?.personality_id ?? null"
              [sandboxed]="isSandboxed(context.activeChat())"
            />
          }
          @case ('tools') {
            <app-context-tools-tab [chat]="context.activeChat()" [toolCalls]="context.toolCalls()" />
          }
          @case ('files') {
            <app-context-files-tab [chatId]="context.activeChatId()" />
          }
          @case ('context') {
            <app-context-breakdown-tab
              [breakdown]="context.shownBreakdown()"
              [messageId]="context.shownBreakdownId()"
              [turns]="context.breakdownTurns()"
              (showTurn)="context.selectBreakdown($event.breakdown, $event.id)"
            />
          }
        }
      </div>
    </section>
  `,
  styles: [
    `
      .context-panel {
        display: grid;
        /* Never wider than the panel/sheet, whatever the text size. */
        grid-template-columns: minmax(0, 1fr);
        grid-template-rows: auto minmax(0, 1fr);
        height: 100%;
        min-height: 0;
      }

      .context-panel__header {
        align-items: center;
        border-bottom: 1px solid var(--color-border-base);
        /* Desktop: secondary (brighter than muted) so the shared tab title —
           Scratchpad, Memories, Tools, etc. — reads as a panel label without
           matching primary thread titles. Mobile keeps --color-text-primary. */
        color: var(--color-text-secondary);
        display: flex;
        flex-shrink: 0;
        font-size: 0.625rem;
        font-weight: 700;
        justify-content: space-between;
        letter-spacing: 0.06em;
        padding: 0.625rem 0.875rem 0.5rem;
        text-transform: uppercase;
      }

      .context-panel__close {
        align-items: center;
        background: transparent;
        border: 0;
        color: var(--color-text-muted);
        cursor: pointer;
        display: inline-flex;
        flex-shrink: 0;
        justify-content: center;
        padding: 0.25rem;
        transition: color 120ms ease;
      }

      .context-panel__close:hover,
      .context-panel__close:focus-visible {
        color: var(--color-accent);
      }

      .context-panel__body {
        display: flex;
        flex-direction: column;
        min-height: 0;
        overflow-y: auto;
        padding: 0.875rem;
      }

      .context-panel__primary-tabs {
        display: none;
      }

      @media (max-width: 1023px) {
        /* Title, tab strip, then a body that takes the remaining height. */
        .context-panel {
          grid-template-rows: auto auto minmax(0, 1fr);
        }

        .context-panel__header {
          color: var(--color-text-primary);
          font-size: 0.875rem;
          padding-block: 0.5rem;
          padding-inline: 0.75rem;
        }

        .context-panel__close {
          height: 2.75rem;
          width: 2.75rem;
        }

        .context-panel__primary-tabs {
          border-bottom: 1px solid var(--color-border-base);
          display: flex;
          gap: 0.5rem;
          justify-content: center;
          /* Last resort if the tabs still can't fit at their 44px minimum. */
          overflow-x: auto;
          padding: 0.625rem 0.75rem;
        }

        .context-panel__primary-tabs button {
          align-items: center;
          border: 1px solid var(--color-border-base);
          border-radius: 0.625rem;
          color: var(--color-text-secondary);
          display: inline-flex;
          /* Shrink toward the 44px touch target at larger text sizes instead of overflowing. */
          flex: 0 1 2.75rem;
          height: 2.75rem;
          justify-content: center;
          min-width: 44px;
          padding: 0;
        }

        .context-panel__primary-tab-label {
          border: 0;
          clip: rect(0 0 0 0);
          height: 1px;
          margin: -1px;
          overflow: hidden;
          position: absolute;
          white-space: nowrap;
          width: 1px;
        }

        .context-panel__primary-tabs .context-panel__primary-tab--active {
          background: color-mix(in srgb, var(--color-accent) 14%, transparent);
          border-color: color-mix(in srgb, var(--color-accent) 45%, var(--color-border-base));
          color: var(--color-accent);
        }

        .context-panel__body {
          padding: 0.75rem;
        }
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ContextPanelComponent {
  readonly context = inject(ContextPanelService);
  readonly isSandboxed = isSandboxed;
  private readonly groups = inject(ChatGroupService);
  /** Undefined while the group of a sandboxed thread is not known; a thread that is not sandboxed is never in one. */
  readonly sharedSandbox = computed(() => {
    const chat = this.context.activeChat();
    return isSandboxed(chat) ? this.groups.sharedSandboxOf(chat) : null;
  });

  /** True for a sandboxed thread: the Memories tab, where its sandbox is set, carries a shield. */
  sandboxed(): boolean {
    return isSandboxed(this.context.activeChat());
  }

  activeTabLabel(): string {
    const tab = this.context.activeTab();
    if (tab === 'scratchpad') return 'Scratchpad';
    if (tab === 'memories') return 'Memories';
    if (tab === 'files') return 'Files';
    if (tab === 'context') return 'Context';
    return 'Tools';
  }

  closePanel(): void {
    this.context.setDesktopVisible(false);
    this.context.closeMobile();
  }
}
