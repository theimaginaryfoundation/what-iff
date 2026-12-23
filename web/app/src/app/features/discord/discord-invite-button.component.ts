import { ChangeDetectionStrategy, Component, DOCUMENT, inject, input, signal } from '@angular/core';

import { writeTextToClipboard } from '../../core/utils/clipboard.helpers';
import { ButtonComponent } from '../../shared/ui/button/button.component';
import { ModalComponent } from '../../shared/ui/modal/modal.component';

/**
 * "Invite to a server" on a bot's card. Asks first whether to copy the invite link or open it: the
 * person who can add the bot is often someone else, and a link copied out of Discord after opening it
 * can lose the permissions the bot needs (#382).
 */
@Component({
  selector: 'app-discord-invite-button',
  standalone: true,
  imports: [ButtonComponent, ModalComponent],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <button
      type="button"
      class="rounded-lg bg-indigo-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-indigo-700"
      data-testid="discord-invite"
      (click)="show()"
    >
      Invite to a server
    </button>
    <ui-modal [open]="open()" [portal]="true" [labelledBy]="titleId()" size="sm" (dismiss)="open.set(false)">
      <h3 modal-header [id]="titleId()" class="text-base font-semibold">Invite {{ botName() }} to a server</h3>
      <div class="space-y-3 text-sm text-text-secondary" data-testid="discord-invite-dialog">
        <p>If you can manage the server, open the invite in Discord and pick it there.</p>
        <p>
          If someone else runs it, copy the link and send it to them. Send the whole link: it asks for the permissions the bot needs to read
          and answer.
        </p>
        <input
          class="w-full rounded-md border border-border-base bg-(--color-surface-base) px-2 py-1.5 text-xs text-text-primary"
          readonly
          aria-label="Invite link"
          [value]="inviteUrl()"
          (focus)="$any($event.target).select()"
        />
        <p class="min-h-4 text-xs" role="status">{{ copyNote() }}</p>
      </div>
      <div modal-footer class="flex flex-wrap justify-end gap-2">
        <ui-button variant="secondary" size="sm" data-testid="discord-invite-copy" (activate)="copy()">Copy link</ui-button>
        <a
          class="inline-flex items-center rounded-lg bg-indigo-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-indigo-700"
          data-testid="discord-invite-open"
          [href]="inviteUrl()"
          target="_blank"
          rel="noopener"
          (click)="open.set(false)"
          >Open in Discord</a
        >
      </div>
    </ui-modal>
  `,
})
export class DiscordInviteButtonComponent {
  private readonly document = inject(DOCUMENT);

  readonly botId = input.required<string>();
  readonly botName = input.required<string>();
  readonly inviteUrl = input.required<string>();

  readonly open = signal(false);
  readonly copyNote = signal('');

  titleId(): string {
    return `discord-invite-${this.botId()}`;
  }

  show(): void {
    this.copyNote.set('');
    this.open.set(true);
  }

  async copy(): Promise<void> {
    const copied = await writeTextToClipboard(this.document, this.inviteUrl());
    this.copyNote.set(copied ? 'Link copied.' : 'Could not copy. Select the link above and copy it yourself.');
  }
}
