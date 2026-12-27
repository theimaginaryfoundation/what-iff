import { DOCUMENT, NgTemplateOutlet } from '@angular/common';
import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  TemplateRef,
  computed,
  effect,
  inject,
  input,
  output,
  signal,
  untracked,
  viewChild,
} from '@angular/core';

import { ChatGroup, isSharedSandbox } from '../../core/models/chat-group.model';
import { Chat } from '../../core/models/chat.model';
import { ChatGroupService } from '../../core/services/chat-group.service';
import { NewThreadDialogService } from '../../core/services/new-thread-dialog.service';
import { ThreadFoldersService } from '../../features/chat/services/thread-folders.service';
import { FolderIconComponent, PlusIconComponent } from '../../shared/ui/icons/icons';
import { TooltipDirective } from '../../shared/ui/tooltip/tooltip.directive';
import { RowMenuComponent, RowMenuItemComponent } from './row-menu.component';
import { loadOpenFolderIds, saveOpenFolderIds, sidebarFolders } from './sidebar-folders.helpers';

/**
 * The sidebar's "Folders" section: every folder and shared sandbox, each opening in place to its latest
 * threads. The sidebar passes the threads its other sections list, already filtered, and the row it
 * draws them with.
 */
@Component({
  selector: 'app-sidebar-folders',
  standalone: true,
  imports: [FolderIconComponent, NgTemplateOutlet, PlusIconComponent, RowMenuComponent, RowMenuItemComponent, TooltipDirective],
  templateUrl: './app-sidebar-folders.component.html',
  styleUrl: './app-sidebar-folders.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AppSidebarFoldersComponent {
  private readonly chatGroups = inject(ChatGroupService);
  private readonly newThreadDialog = inject(NewThreadDialogService);
  protected readonly actions = inject(ThreadFoldersService);
  private readonly document = inject(DOCUMENT);
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  private readonly newFolderButton = viewChild<ElementRef<HTMLElement>>('newFolder');

  readonly threads = input.required<readonly Chat[]>();
  /** Whether a filter leaves threads out of {@link threads}. */
  readonly filtered = input(false);
  /** Whether every thread that matches the filter is in {@link threads}. */
  readonly complete = input(true);
  readonly loading = input(false);
  /** Whether threads are being picked to attach (selection mode); folders then only open and close. */
  readonly selecting = input(false);
  readonly threadRow = input.required<TemplateRef<{ $implicit: Chat }>>();
  /** Show this folder's threads in the Thread Manager. */
  readonly showAll = output<ChatGroup>();

  protected readonly folders = computed(() => sidebarFolders(this.chatGroups.groups(), this.threads(), this.filtered(), this.complete()));
  protected readonly openIds = signal(loadOpenFolderIds());
  /** The folder whose "⋮" menu is open, so its row keeps the buttons visible. */
  protected readonly menuFolderId = signal<string | null>(null);
  protected readonly isSharedSandbox = isSharedSandbox;

  constructor() {
    // A folder deleted on another device leaves its id behind here.
    effect(() => {
      if (!this.chatGroups.loaded()) return;
      const known = new Set(this.chatGroups.groups().map(group => group.id));
      const open = untracked(this.openIds);
      if ([...open].some(id => !known.has(id))) this.setOpen([...open].filter(id => known.has(id)));
    });
  }

  protected toggle(group: ChatGroup): void {
    const open = this.openIds();
    this.setOpen(open.has(group.id) ? [...open].filter(id => id !== group.id) : [...open, group.id]);
  }

  protected startThread(group: ChatGroup): void {
    this.setOpen([...this.openIds(), group.id]);
    this.newThreadDialog.show(group);
  }

  protected async remove(group: ChatGroup): Promise<void> {
    await this.actions.remove(group);
    // The row the focus was on goes with the folder.
    const active = this.document.activeElement;
    const focusIsHere = active === this.document.body || this.host.nativeElement.contains(active);
    if (!this.chatGroups.get(group.id) && focusIsHere) this.newFolderButton()?.nativeElement.focus();
  }

  private setOpen(ids: readonly string[]): void {
    const open = new Set(ids);
    this.openIds.set(open);
    saveOpenFolderIds(open);
  }
}
