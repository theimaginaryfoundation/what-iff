import { ChangeDetectionStrategy, Component, computed, effect, inject, model, output } from '@angular/core';

import { CHAT_GROUP_NAME_MAX, isSharedSandbox } from '../../../core/models/chat-group.model';
import { ChatGroupService } from '../../../core/services/chat-group.service';
import { ButtonComponent } from '../../../shared/ui/button/button.component';
import { NO_FOLDER, NewThreadFolder } from './new-thread-folder.helpers';

const NEW_FOLDER = 'new:account';
const NEW_SHARED_SANDBOX = 'new:sandbox';

/**
 * The Folder field of the new-thread dialog: a folder or shared sandbox to start the thread in, none,
 * or a new one, whose name is asked for under the select. It only holds the choice; the folder is made
 * together with the thread, so a cancelled dialog leaves nothing behind.
 *
 * Styled like the Thread Title field at the top of the same form.
 */
@Component({
  selector: 'app-new-thread-folder-field',
  standalone: true,
  imports: [ButtonComponent],
  template: `
    <div class="grid grid-cols-[minmax(0,1fr)] gap-3">
      <div>
        <label class="flex flex-col gap-1">
          <span class="text-xs font-medium text-(--color-text-secondary)">Folder</span>
          <select
            class="w-full min-w-0 truncate rounded-lg border border-(--color-border-base) bg-(--color-surface-input) py-2 pr-10 pl-3 text-sm text-(--color-text-primary) outline-none focus:border-(--color-accent) focus:ring-2 focus:ring-(--color-accent)"
            data-testid="new-thread-folder"
            (change)="pick($any($event.target).value)"
          >
            <option value="" [selected]="selected() === ''">No folder</option>
            @if (folders().length > 0) {
              <optgroup label="Folders">
                @for (folder of folders(); track folder.id) {
                  <option [value]="folder.id" [selected]="selected() === folder.id">{{ folder.name }}</option>
                }
              </optgroup>
            }
            @if (sharedSandboxes().length > 0) {
              <optgroup label="Shared sandboxes">
                @for (sandbox of sharedSandboxes(); track sandbox.id) {
                  <option [value]="sandbox.id" [selected]="selected() === sandbox.id">{{ sandbox.name }}</option>
                }
              </optgroup>
            }
            <option [value]="newFolder" [selected]="selected() === newFolder">New folder…</option>
            <option [value]="newSharedSandbox" [selected]="selected() === newSharedSandbox">New shared sandbox…</option>
          </select>
        </label>
        <!-- Always in the page, so what appears in it is read out. -->
        <div class="text-xs text-(--color-text-secondary)" role="status">
          @if (gone(); as group) {
            <p class="m-0 pt-1 wrap-anywhere" data-testid="new-thread-folder-gone">
              “{{ group.name }}” no longer exists, so no folder is chosen.
            </p>
          } @else if (loadFailed()) {
            <p class="m-0 pt-1">Your folders couldn't be loaded. You can still start a thread without one.</p>
          }
        </div>
        @if (loadFailed()) {
          <ui-button class="mt-1 inline-block" size="xs" variant="secondary" (activate)="groups.load()">Load folders again</ui-button>
        }
      </div>
      @if (named(); as folder) {
        <label class="flex flex-col gap-1">
          <span class="text-xs font-medium text-(--color-text-secondary)">{{
            folder.scope === 'sandbox' ? 'Shared sandbox name' : 'Folder name'
          }}</span>
          <input
            type="text"
            class="w-full rounded-lg border border-(--color-border-base) bg-(--color-surface-input) px-3 py-2 text-sm text-(--color-text-primary) outline-none focus:border-(--color-accent) focus:ring-2 focus:ring-(--color-accent)"
            data-testid="new-thread-folder-name"
            required
            autocomplete="off"
            [attr.maxlength]="nameMax"
            [value]="folder.name"
            (input)="choice.set({ kind: 'new', scope: folder.scope, name: $any($event.target).value })"
            (keydown.enter)="submitted.emit()"
          />
        </label>
      }
    </div>
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class NewThreadFolderFieldComponent {
  readonly choice = model<NewThreadFolder>(NO_FOLDER);
  /** Enter in the name of a new folder. */
  readonly submitted = output<void>();

  readonly groups = inject(ChatGroupService);

  readonly nameMax = CHAT_GROUP_NAME_MAX;
  readonly newFolder = NEW_FOLDER;
  readonly newSharedSandbox = NEW_SHARED_SANDBOX;

  /** The chosen one is offered even before the list has it: the select must never show another choice than the form holds. */
  private readonly offered = computed(() => {
    const choice = this.choice();
    const listed = this.groups.groups();
    if (choice.kind !== 'existing' || listed.some(group => group.id === choice.group.id)) return listed;
    return [...listed, choice.group];
  });
  readonly folders = computed(() => this.offered().filter(group => !isSharedSandbox(group)));
  readonly sharedSandboxes = computed(() => this.offered().filter(isSharedSandbox));

  /** The value of the option that stands for the choice. */
  readonly selected = computed(() => {
    const choice = this.choice();
    if (choice.kind === 'existing') return choice.group.id;
    if (choice.kind === 'new') return choice.scope === 'sandbox' ? NEW_SHARED_SANDBOX : NEW_FOLDER;
    return '';
  });
  /** The new folder whose name is asked for. */
  readonly named = computed(() => {
    const choice = this.choice();
    return choice.kind === 'new' ? choice : null;
  });
  readonly gone = computed(() => {
    const choice = this.choice();
    return choice.kind === 'none' ? (choice.gone ?? null) : null;
  });
  /** A list loaded earlier is still good to choose from, so only a first load that failed is worth saying. */
  readonly loadFailed = computed(() => !!this.groups.error() && !this.groups.loaded());

  constructor() {
    effect(() => {
      const choice = this.choice();
      if (choice.kind !== 'existing' || !this.groups.loaded() || this.groups.get(choice.group.id)) return;
      this.choice.set({ kind: 'none', gone: choice.group });
    });
  }

  pick(value: string): void {
    if (value === NEW_FOLDER || value === NEW_SHARED_SANDBOX) {
      // The name stays when only the kind changes.
      this.choice.set({ kind: 'new', scope: value === NEW_SHARED_SANDBOX ? 'sandbox' : 'account', name: this.named()?.name ?? '' });
      return;
    }
    const group = this.offered().find(item => item.id === value);
    this.choice.set(group ? { kind: 'existing', group } : NO_FOLDER);
  }
}
