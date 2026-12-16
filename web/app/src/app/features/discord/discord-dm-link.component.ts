import { DatePipe, DOCUMENT } from '@angular/common';
import { ChangeDetectionStrategy, Component, inject, input, output, signal } from '@angular/core';
import { RouterLink } from '@angular/router';
import { firstValueFrom } from 'rxjs';

import { ConfirmationService } from '../../core/services/confirmation.service';
import { apiErrorMessage } from '../../core/utils/api-error.helpers';
import { writeTextToClipboard } from '../../core/utils/clipboard.helpers';
import { ButtonComponent } from '../../shared/ui/button/button.component';
import { DiscordBinding, DiscordBot, DiscordDmLink, DiscordService } from './discord.service';

/**
 * The owner's DMs with a bot. The owner starts a link here and sends the one-time code to the
 * bot in a Discord DM; that proves the Discord account is theirs, and from then on every DM
 * they send the bot is answered in a sandboxed relay thread that only they can reach. A linked
 * DM is a binding of kind "dm": unlinking removes it, and its thread stays.
 */
@Component({
  selector: 'app-discord-dm-link',
  standalone: true,
  imports: [ButtonComponent, DatePipe, RouterLink],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <div class="p-4 text-sm" data-testid="discord-dm">
      <h4 class="font-medium text-gray-900 dark:text-white">Direct messages</h4>
      @if (binding(); as b) {
        <p class="mt-1 text-gray-600 dark:text-gray-400" data-testid="discord-dm-linked">
          Linked. Your DMs with {{ botName() }} are answered in their own sandboxed thread, and nobody else can reach it there.
        </p>
        <div class="mt-2 flex flex-wrap items-center gap-3 text-xs">
          <a class="text-indigo-600 underline dark:text-indigo-400" [routerLink]="['/chat', b.chat_id]">Open DM thread</a>
          <ui-button variant="danger" size="xs" [disabled]="busy()" (activate)="unlink(b)" data-testid="discord-dm-unlink">
            Unlink DMs
          </ui-button>
        </div>
      } @else if (link(); as started) {
        <p class="mt-1 text-gray-600 dark:text-gray-400">
          Send this code to {{ botName() }} in a Discord DM before {{ started.expires_at | date: 'shortTime' }}. It answers that it is
          linked.
        </p>
        <div class="mt-2 flex flex-wrap items-center gap-2">
          <code
            class="rounded bg-gray-100 px-2 py-1 font-mono text-base text-gray-900 select-all dark:bg-gray-900 dark:text-white"
            data-testid="discord-dm-code"
            >{{ started.code }}</code
          >
          <ui-button size="xs" ariaLabel="Copy the code" (activate)="copy(started.code)">{{ copied() ? 'Copied' : 'Copy' }}</ui-button>
        </div>
        <div class="mt-2 flex flex-wrap gap-2">
          <ui-button variant="primary" size="xs" (activate)="sent.emit()" data-testid="discord-dm-sent">I sent it</ui-button>
          <ui-button variant="ghost" size="xs" [loading]="busy()" (activate)="start()">New code</ui-button>
        </div>
      } @else {
        <p class="mt-1 text-gray-600 dark:text-gray-400">
          Talk to {{ botName() }} in Discord DMs. Only you can: you prove it is you by sending the bot a one-time code. You need to share a
          server with the bot to DM it.
        </p>
        <ui-button class="mt-2" variant="primary" size="xs" [loading]="busy()" (activate)="start()" data-testid="discord-dm-start">
          Link my DMs
        </ui-button>
      }
      @if (error(); as message) {
        <p class="mt-2 text-xs text-red-700 dark:text-red-300" role="alert">{{ message }}</p>
      }
    </div>
  `,
})
export class DiscordDmLinkComponent {
  private readonly discord = inject(DiscordService);
  private readonly confirm = inject(ConfirmationService);
  private readonly document = inject(DOCUMENT);

  readonly bot = input.required<DiscordBot>();
  /** The bot's dm binding, once the DMs are linked. */
  readonly binding = input<DiscordBinding | null>(null);
  /** The owner says the code was sent: the tab reloads its bindings to show the link. */
  readonly sent = output<void>();
  /** The dm binding was removed (its id). */
  readonly unlinked = output<string>();

  readonly link = signal<DiscordDmLink | null>(null);
  readonly busy = signal(false);
  readonly copied = signal(false);
  readonly error = signal<string | null>(null);

  botName(): string {
    return this.bot().bot_username || 'the bot';
  }

  async start(): Promise<void> {
    await this.run(async () => {
      this.link.set(await firstValueFrom(this.discord.startDmLink(this.bot().id)));
      this.copied.set(false);
    }, 'Could not start the DM link.');
  }

  async copy(code: string): Promise<void> {
    this.copied.set(await writeTextToClipboard(this.document, code));
  }

  async unlink(b: DiscordBinding): Promise<void> {
    const ok = await this.confirm.confirm({
      title: 'Unlink DMs',
      message: `Stop answering your DMs with ${this.botName()}? The DM thread stays in your thread list.`,
      confirmText: 'Unlink',
      type: 'danger',
    });
    if (!ok) return;
    await this.run(async () => {
      await firstValueFrom(this.discord.removeBinding(b.id));
      this.link.set(null);
      this.unlinked.emit(b.id);
    }, 'Could not unlink the DMs.');
  }

  private async run(fn: () => Promise<void>, fallback: string): Promise<void> {
    this.busy.set(true);
    this.error.set(null);
    try {
      await fn();
    } catch (e) {
      this.error.set(apiErrorMessage(e, fallback));
    } finally {
      this.busy.set(false);
    }
  }
}
