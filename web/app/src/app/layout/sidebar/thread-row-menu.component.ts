import { ChangeDetectionStrategy, Component, inject, input, output, viewChild } from '@angular/core';

import { Chat, isSandboxed } from '../../core/models/chat.model';
import type { ContextPanelTab } from '../../features/chat/services/context-panel.service';
import { ThreadFoldersService } from '../../features/chat/services/thread-folders.service';
import { ShieldIconComponent, StarIconComponent } from '../../shared/ui/icons/icons';
import { RowMenuComponent, RowMenuItemComponent } from './row-menu.component';

/**
 * The menu on a sidebar thread row: star / unstar the thread, open its Scratchpad, Memories, Tools or
 * Files panel, move it to a folder, make a shared sandbox around it, and archive it.
 */
@Component({
  selector: 'app-thread-row-menu',
  standalone: true,
  imports: [RowMenuComponent, RowMenuItemComponent, ShieldIconComponent, StarIconComponent],
  template: `
    <app-row-menu [label]="'Actions for ' + thread().name" triggerTestId="thread-menu-trigger" (openChange)="openChange.emit($event)">
      <ng-template>
        <button appRowMenuItem data-testid="thread-menu-star" (click)="onStar()">
          <ui-star-icon [size]="14" [filled]="!!thread().is_favorite" />
          <span>{{ thread().is_favorite ? 'Unstar' : 'Star' }}</span>
        </button>
        @for (link of panelLinks; track link.tab) {
          <button
            appRowMenuItem
            [attr.data-testid]="'thread-menu-' + link.tab"
            (click)="openPanel.emit({ thread: thread(), tab: link.tab })"
          >
            <span>{{ link.label }}</span>
            @if (link.tab === 'memories' && sandboxed()) {
              <ui-shield-icon class="sandbox" [size]="12" aria-label="Sandboxed thread" role="img" />
            }
          </button>
        }
        <hr class="divider" />
        <button appRowMenuItem data-testid="thread-menu-move" (click)="onMove()">Move to folder…</button>
        @if (folders.canShareSandbox(thread())) {
          <button appRowMenuItem data-testid="thread-menu-share-sandbox" (click)="onShareSandbox()">Make a shared sandbox…</button>
        }
        <button appRowMenuItem data-testid="thread-menu-archive" (click)="archive.emit(thread())">Archive</button>
      </ng-template>
    </app-row-menu>
  `,
  styles: `
    :host {
      display: inline-flex;
    }
    .sandbox {
      color: var(--color-warning);
      margin-left: auto;
    }
    .divider {
      border: 0;
      border-top: 1px solid var(--border);
      margin: 4px 0;
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ThreadRowMenuComponent {
  protected readonly folders = inject(ThreadFoldersService);
  private readonly menu = viewChild.required(RowMenuComponent);

  readonly thread = input.required<Chat>();
  readonly toggleStar = output<Chat>();
  readonly archive = output<Chat>();
  /** Open the thread with this right-panel section showing. */
  readonly openPanel = output<{ thread: Chat; tab: ContextPanelTab }>();
  readonly panelLinks: readonly { tab: ContextPanelTab; label: string }[] = [
    { tab: 'scratchpad', label: 'Scratchpad' },
    { tab: 'memories', label: 'Memories' },
    { tab: 'tools', label: 'Tools' },
    { tab: 'files', label: 'Files' },
  ];
  /** Lets the row keep the button visible while the menu is open. */
  readonly openChange = output<boolean>();

  /** A sandboxed thread's Memories link carries a shield: that is where its sandbox is set. */
  sandboxed(): boolean {
    return isSandboxed(this.thread());
  }

  onStar(): void {
    this.toggleStar.emit(this.thread());
    // Star keeps the row (the panel links navigate, Archive removes it), so put focus back on the button.
    this.menu().closeAndRefocus();
  }

  onMove(): void {
    // Before the dialog opens: it gives focus back to what had it.
    this.menu().closeAndRefocus();
    this.folders.openMove([this.thread()]);
  }

  onShareSandbox(): void {
    this.menu().closeAndRefocus();
    this.folders.openShareSandbox(this.thread());
  }
}
