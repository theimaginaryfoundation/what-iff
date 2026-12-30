import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  Injector,
  OnInit,
  afterNextRender,
  afterRenderEffect,
  computed,
  effect,
  inject,
  input,
  untracked,
  viewChild,
} from '@angular/core';

import { ChatGroup, isSharedSandbox } from '../../../../core/models/chat-group.model';
import { ChatGroupService } from '../../../../core/services/chat-group.service';
import { ThreadListScope, ThreadListService } from '../../../../core/services/thread-list.service';
import { ButtonComponent } from '../../../../shared/ui/button/button.component';
import { FolderIconComponent, PlusIconComponent } from '../../../../shared/ui/icons/icons';
import { TagComponent } from '../../../../shared/ui/tag/tag.component';
import { TooltipDirective } from '../../../../shared/ui/tooltip/tooltip.directive';
import { ThreadFoldersService } from '../../services/thread-folders.service';
import { folderChipLabel, folderThreadCount } from './thread-folder.helpers';

/**
 * The Thread Manager's row of folder chips: all threads, or those of one folder or shared sandbox. It
 * loads the folders and keeps the filter to one that exists; the panel narrows the table by it.
 */
@Component({
  selector: 'app-thread-folder-strip',
  standalone: true,
  imports: [ButtonComponent, FolderIconComponent, PlusIconComponent, TagComponent, TooltipDirective],
  template: `
    <div class="strip" role="group" aria-label="Folders">
      @if (groups.groups().length > 0) {
        <div #chips class="strip__chips">
          <ui-tag class="strip__chip" data-testid="thread-folder-chip" [selected]="chosenId() === null" (toggle)="choose(null)">
            All threads
          </ui-tag>
          @for (folder of groups.groups(); track folder.id) {
            <ui-tag class="strip__chip" data-testid="thread-folder-chip" [selected]="chosenId() === folder.id" (toggle)="choose(folder)">
              <span class="strip__face" aria-hidden="true">
                <ui-folder-icon
                  class="strip__icon"
                  [class.strip__icon--sandbox]="isSharedSandbox(folder)"
                  [size]="14"
                  [shielded]="isSharedSandbox(folder)"
                />
                <span class="strip__name" [uiTooltip]="folder.name" placement="bottom" truncatedOnly>{{ folder.name }}</span>
                @if (countOf(folder); as count) {
                  <span class="strip__count">{{ count }}</span>
                }
              </span>
              <span class="sr-only">{{ labelOf(folder) }}</span>
            </ui-tag>
          }
        </div>
      } @else if (groups.error()) {
        <p class="strip__error" role="alert">Your folders couldn't be loaded.</p>
        <ui-button class="strip__button" variant="ghost" size="sm" ariaLabel="Retry loading folders" (activate)="groups.load()">
          Retry
        </ui-button>
      }
      <ui-button class="strip__button" variant="ghost" size="sm" data-testid="thread-folders-new" (activate)="create()">
        <ui-plus-icon button-leading [size]="14" />
        New folder
      </ui-button>
    </div>
  `,
  styles: [
    `
      :host {
        display: block;
      }

      .strip {
        align-items: center;
        border-bottom: 1px solid var(--color-border-base);
        display: flex;
        gap: 0.5rem;
        padding: 0.375rem 1.25rem;
      }

      .strip__chips {
        display: flex;
        gap: 0.5rem;
        min-width: 0;
        overflow-x: auto;
        overscroll-behavior-x: contain;
        /* Room for the focus ring, which a scroller would cut off. */
        margin-inline: -0.1875rem;
        padding: 0.1875rem;
        scroll-padding-inline: 1.5rem;
        scrollbar-width: thin;
      }

      .strip__chip {
        flex: none;
        /* Holds the visually hidden label, which would otherwise widen the page. */
        position: relative;
      }

      .strip__face {
        align-items: center;
        display: inline-flex;
        gap: 0.375rem;
      }

      .strip__icon {
        flex: none;
        line-height: 0;
      }

      .strip__icon--sandbox {
        color: var(--color-warning);
      }

      .strip__name {
        max-width: 11rem;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }

      .strip__count {
        font-variant-numeric: tabular-nums;
        font-weight: 400;
      }

      .strip__button {
        flex: none;
      }

      .strip__error {
        color: var(--color-danger);
        font-size: var(--text-xs);
        margin: 0;
        min-width: 0;
      }

      @media (max-width: 767px) {
        .strip {
          padding-inline: 0.875rem;
        }
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ThreadFolderStripComponent implements OnInit {
  protected readonly groups = inject(ChatGroupService);
  private readonly threads = inject(ThreadListService);
  private readonly folders = inject(ThreadFoldersService);
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  private readonly injector = inject(Injector);
  private readonly destroyRef = inject(DestroyRef);

  /** The tab the table shows, which decides what the chips count. */
  readonly tab = input.required<ThreadListScope>();

  protected readonly isSharedSandbox = isSharedSandbox;
  /** Null for all threads, also while the chosen folder is one that is not (or no longer) there. */
  protected readonly chosenId = computed(() => this.groups.get(this.threads.selectedGroupId())?.id ?? null);
  private readonly chips = viewChild<ElementRef<HTMLElement>>('chips');

  constructor() {
    // Deleted on another device or in another tab: the filter would keep narrowing what the server sends.
    effect(() => {
      if (this.groups.loaded() && this.threads.selectedGroupId() && this.chosenId() === null) {
        untracked(() => this.threads.setGroupFilter(null));
      }
    });
    afterRenderEffect(() => {
      this.chosenId();
      this.chips()?.nativeElement.querySelector('[aria-pressed="true"]')?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' });
    });
  }

  ngOnInit(): void {
    void this.groups.load();
  }

  protected choose(folder: ChatGroup | null): void {
    this.threads.setGroupFilter(folder?.id ?? null);
  }

  protected create(): void {
    this.folders.openCreate('account', folder => this.choose(folder));
  }

  /** Deletes a folder. The bar that offers it goes with the folder, so focus moves here. */
  async remove(folder: ChatGroup): Promise<void> {
    await this.folders.remove(folder);
    if (this.groups.get(folder.id) || this.destroyRef.destroyed) return;
    afterNextRender(() => this.host.nativeElement.querySelector('button')?.focus(), { injector: this.injector });
  }

  /** As text, so that 0 is shown too. */
  protected countOf(folder: ChatGroup): string | null {
    return folderThreadCount(folder, this.tab())?.toString() ?? null;
  }

  protected labelOf(folder: ChatGroup): string {
    return folderChipLabel(folder, this.tab());
  }
}
