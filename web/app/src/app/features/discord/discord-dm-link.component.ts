import { DatePipe, DOCUMENT } from '@angular/common';
import { ChangeDetectionStrategy, Component, computed, inject, input, output, signal } from '@angular/core';
import { RouterLink } from '@angular/router';
import { firstValueFrom } from 'rxjs';

import { ConfirmationService } from '../../core/services/confirmation.service';
import { apiErrorMessage } from '../../core/utils/api-error.helpers';
import { saveCheckbox } from '../../core/utils/checkbox.helpers';
import { writeTextToClipboard } from '../../core/utils/clipboard.helpers';
import { ButtonComponent } from '../../shared/ui/button/button.component';
import { CheckboxComponent } from '../../shared/ui/checkbox/checkbox.component';
import { DiscordBinding, DiscordBot, DiscordDmLink, DiscordService, UNRESTRICTED_WARNING } from './discord.service';

/**
 * The owner's DMs with a bot. The owner starts a link here and sends the one-time code to the
 * bot in a Discord DM; that proves the Discord account is theirs, and from then on every DM
 * they send the bot is answered in a sandboxed relay thread that only they can reach. A linked
 * DM is a binding of kind "dm": it can break or pause like a channel's (its thread deleted or
 * taken out of the sandbox, the bot unable to post), and unlinking removes it while its thread
 * stays.
 */
@Component({
  selector: 'app-discord-dm-link',
  standalone: true,
  imports: [ButtonComponent, CheckboxComponent, DatePipe, RouterLink],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <div class="p-4 text-sm" data-testid="discord-dm">
      <h4 class="font-medium text-gray-900 dark:text-white">Direct messages</h4>
      @if (binding(); as b) {
        @if (b.status === 'broken') {
          <p class="mt-1 text-red-700 dark:text-red-300" data-testid="discord-dm-broken">
            Your DMs are linked, but not answered right now. {{ b.last_error }}
          </p>
        } @else if (b.chat_sandboxed === false && !b.allow_unrestricted) {
          <p class="mt-1 text-amber-800 dark:text-amber-300" data-testid="discord-dm-paused">
            Your DMs are linked, but paused: the DM thread is no longer sandboxed.
          </p>
        } @else {
          <p class="mt-1 text-gray-600 dark:text-gray-400" data-testid="discord-dm-linked">
            Linked. Your DMs with {{ botName() }} are answered in their own sandboxed thread, and nobody else can reach it there.
          </p>
        }
        @if (b.allow_user_ids.length) {
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400" data-testid="discord-dm-account">
            Linked to the Discord account with user ID {{ b.allow_user_ids[0] }}. If that isn't yours, unlink now.
          </p>
        }
        @if (b.chat_sandboxed === false) {
          <label class="mt-2 flex max-w-xl items-start gap-2 text-xs text-amber-900 dark:text-amber-200">
            <ui-checkbox
              class="mt-0.5"
              [checked]="b.allow_unrestricted"
              (change)="setAcknowledged(b, $any($event.target))"
              testId="discord-dm-ack"
            />
            <span>This thread is not sandboxed. {{ unrestrictedWarning }} Until this is ticked, your DMs are not answered.</span>
          </label>
        }
        <div class="mt-2 flex flex-wrap items-center gap-3 text-xs">
          <a class="text-indigo-600 underline dark:text-indigo-400" [routerLink]="['/chat', b.chat_id]">Open DM thread</a>
          @if (b.status === 'broken') {
            <ui-button size="xs" [disabled]="busy()" (activate)="tryAgain(b)" data-testid="discord-dm-try-again">Try again</ui-button>
          }
          <ui-button variant="danger" size="xs" [disabled]="busy()" (activate)="unlink(b)" data-testid="discord-dm-unlink">
            Unlink DMs
          </ui-button>
        </div>
      } @else if (link(); as started) {
        <p class="mt-1 text-gray-600 dark:text-gray-400">
          Send this code to {{ botName() }} in a Discord DM before {{ started.expires_at | date: 'shortTime' }}. Wait for it to answer that
          it is linked before you send anything else.
        </p>
        <div class="mt-2 flex flex-wrap items-center gap-2">
          <code
            class="rounded bg-gray-100 px-2 py-1 font-mono text-base text-gray-900 select-all dark:bg-gray-900 dark:text-white"
            data-testid="discord-dm-code"
            >{{ started.code }}</code
          >
          <ui-button size="xs" [ariaLabel]="copied() ? 'Code copied' : 'Copy the code'" (activate)="copy(started.code)">
            {{ copied() ? 'Copied' : 'Copy' }}
          </ui-button>
        </div>
        <div class="mt-2 flex flex-wrap gap-2">
          <ui-button variant="primary" size="xs" (activate)="sent.emit()" data-testid="discord-dm-sent">I sent it</ui-button>
          <ui-button variant="ghost" size="xs" [loading]="busy()" (activate)="start()">New code</ui-button>
        </div>
      } @else if (!connectable()) {
        <p class="mt-1 text-gray-600 dark:text-gray-400" data-testid="discord-dm-unavailable">
          {{ botName() }} isn't connected to Discord right now, so it can't receive a link code. Resume it, or fix what the card above says,
          then link your DMs.
        </p>
      } @else {
        @if (pendingUntil(); as until) {
          <p class="mt-1 text-gray-600 dark:text-gray-400" data-testid="discord-dm-pending">
            A link code is waiting until {{ until | date: 'shortTime' }}. It's shown only once, so if you no longer have it, get a new one.
          </p>
        } @else {
          <p class="mt-1 text-gray-600 dark:text-gray-400">
            Talk to {{ botName() }} in Discord DMs. Only you can: you prove it is you by sending the bot a one-time code. You need to share
            a server with the bot to DM it.
          </p>
        }
        <ui-button class="mt-2" variant="primary" size="xs" [loading]="busy()" (activate)="start()" data-testid="discord-dm-start">
          {{ pendingUntil() ? 'New code' : 'Link my DMs' }}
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

  readonly unrestrictedWarning = UNRESTRICTED_WARNING;

  readonly bot = input.required<DiscordBot>();
  /** The bot's dm binding, once the DMs are linked. */
  readonly binding = input<DiscordBinding | null>(null);
  /** The owner says the code was sent: the tab reloads its bindings to show the link. */
  readonly sent = output<void>();
  /** The dm binding was removed (its id). */
  readonly unlinked = output<string>();
  /** The dm binding changed (acknowledged, or tried again), as the server returned it. */
  readonly changed = output<DiscordBinding>();

  readonly link = signal<DiscordDmLink | null>(null);
  readonly busy = signal(false);
  readonly copied = signal(false);
  readonly error = signal<string | null>(null);

  /** Only a connected bot can receive the code. */
  readonly connectable = computed(() => this.bot().status === 'active');

  /** When a code started earlier (before a reload, say) stops working; null when none is waiting. */
  readonly pendingUntil = computed(() => {
    const until = this.bot().dm_link_expires_at;
    return until && new Date(until).getTime() > Date.now() ? until : null;
  });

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

  async tryAgain(b: DiscordBinding): Promise<void> {
    await this.run(
      async () => this.changed.emit(await firstValueFrom(this.discord.updateBinding(b.id, { reactivate: true }))),
      'Could not try the DMs again.',
    );
  }

  async setAcknowledged(b: DiscordBinding, box: HTMLInputElement): Promise<void> {
    await saveCheckbox(box, on =>
      this.run(
        async () => this.changed.emit(await firstValueFrom(this.discord.updateBinding(b.id, { allow_unrestricted: on }))),
        'Could not update the DMs.',
      ),
    );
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

  /** Runs fn with the busy flag up; reports whether it succeeded (a failure is shown in the section). */
  private async run(fn: () => Promise<void>, fallback: string): Promise<boolean> {
    this.busy.set(true);
    this.error.set(null);
    try {
      await fn();
      return true;
    } catch (e) {
      this.error.set(apiErrorMessage(e, fallback));
      return false;
    } finally {
      this.busy.set(false);
    }
  }
}
