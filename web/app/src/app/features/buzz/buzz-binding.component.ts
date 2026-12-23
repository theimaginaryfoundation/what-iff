import { ChangeDetectionStrategy, Component, computed, inject, input, signal } from '@angular/core';
import { DatePipe } from '@angular/common';
import { RouterLink } from '@angular/router';
import { firstValueFrom } from 'rxjs';

import { ConfirmationService } from '../../core/services/confirmation.service';
import { saveCheckbox } from '../../core/utils/checkbox.helpers';
import { RELAY_POST_WITHOUT_ASKING_HINT } from '../relay/relay-copy';
import { RelayBindingThreadComponent, RelayThreadMove } from '../relay/relay-binding-thread.component';
import { RelayIdChipsComponent } from '../relay/relay-id-chips.component';
import {
  BUZZ_EMPTY_ALLOW_NOTE,
  BUZZ_PUBKEYS,
  BUZZ_UNRESTRICTED_WARNING,
  BuzzBinding,
  BuzzService,
  UpdateBuzzBindingRequest,
  buzzBindingLabel,
} from './buzz.service';
import { BuzzTabState } from './buzz-tab.state';
import { BUZZ_UI, buzzStatusClass } from './buzz-ui';
import { CheckboxComponent } from '../../shared/ui/checkbox/checkbox.component';

/** The binding settings shown as checkboxes. */
type BindingFlag = 'allow_unrestricted' | 'inbound_enabled' | 'answer_agents' | 'post_without_asking';

/** Editable access lists (hex pubkeys) for one binding, until saved. */
interface AccessDraft {
  allow: string[];
  deny: string[];
}

/**
 * One connected channel: its status, whether the relay thread is sandboxed, whether mentions are
 * answered (and from other agents), who may mention the persona, and disconnect.
 */
@Component({
  selector: 'app-buzz-binding',
  standalone: true,
  imports: [CheckboxComponent, DatePipe, RouterLink, RelayBindingThreadComponent, RelayIdChipsComponent],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    @let b = binding();
    <div class="border-b border-gray-100 p-4 last:border-b-0 dark:border-gray-700/60" data-testid="buzz-binding">
      <div class="flex flex-wrap items-start justify-between gap-3">
        <div class="min-w-0">
          <div class="text-sm font-medium text-gray-900 dark:text-white">{{ label() }}</div>
          <div class="mt-1 flex flex-wrap items-center gap-2 text-xs text-gray-500 dark:text-gray-400">
            <span [class]="ui.chip + ' ' + statusClass(b.status)">{{ b.status === 'active' ? 'Connected' : 'Broken' }}</span>
            @if (b.chat_sandboxed === true) {
              <span [class]="ui.chip + ' ' + statusClass('active')" data-testid="buzz-binding-sandboxed">Sandboxed thread</span>
            } @else if (b.chat_sandboxed === false) {
              <span [class]="ui.chip + ' ' + statusClass('needs_access')" data-testid="buzz-binding-unsandboxed">
                {{ b.allow_unrestricted ? 'Not sandboxed (acknowledged)' : 'Not sandboxed: paused' }}
              </span>
            }
            @if (!b.allow_pubkeys.length) {
              <span [class]="ui.chip + ' ' + statusClass('disabled')" data-testid="buzz-binding-open-to-anyone"
                >Open to anyone in the channel</span
              >
            }
            <a [class]="ui.link" [routerLink]="['/chat', b.chat_id]">Open relay thread</a>
            @if (personalityId(); as personaId) {
              <app-relay-binding-thread
                [bindingId]="b.id"
                [currentChatId]="b.chat_id"
                [personalityId]="personaId"
                [newThreadName]="newThreadName()"
                [warning]="unrestrictedWarning"
                testIdPrefix="buzz-binding"
                [save]="saveThreadMove"
                (moved)="state.putBinding($event)"
              />
            }
            @if (b.last_activity_at) {
              <span>Last activity {{ b.last_activity_at | date: 'short' }}</span>
            }
          </div>
          @if (b.last_error) {
            <p [class]="ui.error">{{ b.last_error }}</p>
          }
          @if (b.chat_sandboxed === false) {
            <label class="mt-2 flex max-w-xl items-start gap-2 text-xs text-amber-900 dark:text-amber-200">
              <ui-checkbox
                class="mt-0.5"
                [checked]="b.allow_unrestricted"
                [disabled]="state.busy()"
                (change)="setFlag('allow_unrestricted', $any($event.target))"
                testId="buzz-binding-ack"
              />
              <span>This thread is not sandboxed. {{ unrestrictedWarning }} Until this is ticked, mentions here are not answered.</span>
            </label>
          }
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <label class="inline-flex items-center gap-2 text-xs text-gray-700 dark:text-gray-300">
            <ui-checkbox
              [checked]="b.inbound_enabled"
              [disabled]="state.busy()"
              (change)="setFlag('inbound_enabled', $any($event.target))"
              testId="buzz-binding-inbound"
            />
            Answer when mentioned
          </label>
          @if (b.status === 'broken') {
            <button
              type="button"
              [class]="ui.secondary"
              [disabled]="state.busy()"
              (click)="update({ reactivate: true })"
              data-testid="buzz-binding-reactivate"
            >
              Try again
            </button>
          }
          <button type="button" [class]="ui.danger" [disabled]="state.busy()" (click)="disconnect()" data-testid="buzz-binding-remove">
            Disconnect
          </button>
        </div>
      </div>
      <label class="mt-2 flex max-w-xl items-start gap-2 text-xs text-gray-700 dark:text-gray-300">
        <ui-checkbox
          class="mt-0.5"
          [checked]="b.answer_agents"
          [disabled]="state.busy()"
          (change)="setFlag('answer_agents', $any($event.target))"
          testId="buzz-binding-agents"
        />
        <span>
          Answer other agents
          <span class="block text-gray-500 dark:text-gray-400">
            Off by default. Agents may mention the persona a few times in a row; then it wraps up, and a person has to speak before it
            answers agents again.
          </span>
        </span>
      </label>
      <label class="mt-2 flex max-w-xl items-start gap-2 text-xs text-gray-700 dark:text-gray-300">
        <ui-checkbox
          class="mt-0.5"
          [checked]="b.post_without_asking"
          [disabled]="state.busy()"
          (change)="setFlag('post_without_asking', $any($event.target))"
          testId="buzz-binding-post-without-asking"
        />
        <span>
          Agents may post here without asking
          <span class="block text-gray-500 dark:text-gray-400">{{ postWithoutAskingHint }}</span>
        </span>
      </label>
      <details class="mt-3 text-xs text-gray-700 dark:text-gray-300">
        <summary class="cursor-pointer select-none">Who can mention the persona here</summary>
        <p class="mt-2 text-gray-500 dark:text-gray-400">
          Buzz public keys (npub or hex). Press Enter, comma or Space after each key, or paste a whole list. An empty allow list means
          anyone in the channel, and deny always wins. Each answer is a turn on your account, in a channel other people can read.
        </p>
        @if (!draft().allow.length) {
          <p class="mt-2 font-medium text-amber-800 dark:text-amber-300" data-testid="buzz-empty-allow-note">
            Allow list is empty: {{ emptyAllowNote }}
          </p>
        }
        <div class="mt-2 grid grid-cols-1 gap-3 md:grid-cols-2">
          <div>
            <span class="mb-1 block text-gray-600 dark:text-gray-400">Allow</span>
            <app-relay-id-chips
              [kind]="pubkeys"
              label="Allowed Buzz public keys"
              placeholder="Anyone, until you add a key…"
              [ids]="draft().allow"
              (idsChange)="setDraft('allow', $event)"
            />
          </div>
          <div>
            <span class="mb-1 block text-gray-600 dark:text-gray-400">Deny</span>
            <app-relay-id-chips
              [kind]="pubkeys"
              label="Denied Buzz public keys"
              placeholder="Nobody blocked…"
              [ids]="draft().deny"
              (idsChange)="setDraft('deny', $event)"
            />
          </div>
        </div>
        <button
          type="button"
          class="mt-2"
          [class]="ui.primary"
          [disabled]="state.busy()"
          (click)="saveAccess()"
          data-testid="buzz-binding-save-access"
        >
          Save
        </button>
      </details>
    </div>
  `,
})
export class BuzzBindingComponent {
  private readonly buzz = inject(BuzzService);
  private readonly confirm = inject(ConfirmationService);
  readonly state = inject(BuzzTabState);

  readonly binding = input.required<BuzzBinding>();
  readonly communityName = input<string | undefined>(undefined);

  readonly ui = BUZZ_UI;
  readonly pubkeys = BUZZ_PUBKEYS;
  readonly statusClass = buzzStatusClass;
  readonly unrestrictedWarning = BUZZ_UNRESTRICTED_WARNING;
  readonly postWithoutAskingHint = RELAY_POST_WITHOUT_ASKING_HINT;
  readonly emptyAllowNote = BUZZ_EMPTY_ALLOW_NOTE;
  private readonly edited = signal<AccessDraft | null>(null);
  /** The persona whose Buzz identity joined the binding's community: a moved binding's new thread is for it. */
  readonly personalityId = computed(
    () => this.state.agents().find(a => a.communities.some(c => c.id === this.binding().community_id))?.personality_id ?? '',
  );
  /** The name the server gives a new binding's thread ("Buzz · #general", or the community's name without a channel); "Buzz" with neither. */
  readonly newThreadName = computed(() => {
    const channel = this.binding().channel_name.trim().replace(/^#/, '');
    const place = channel ? `#${channel}` : (this.communityName() ?? this.binding().community_name ?? '').trim();
    return place ? `Buzz · ${place}` : 'Buzz';
  });
  /** Moves the binding to another relay thread, for app-relay-binding-thread. */
  readonly saveThreadMove = (id: string, body: RelayThreadMove) => this.buzz.updateBinding(id, body);

  label(): string {
    return buzzBindingLabel(this.binding(), this.communityName());
  }

  draft(): AccessDraft {
    return this.edited() ?? { allow: this.binding().allow_pubkeys, deny: this.binding().deny_pubkeys };
  }

  setDraft(key: keyof AccessDraft, keys: string[]): void {
    this.edited.set({ ...this.draft(), [key]: keys });
  }

  /**
   * Saves one of the binding's checkboxes. A failure is shown at the top of the tab and the box
   * goes back to the saved value (the binding did not change, so Angular would not redraw it).
   * box is the `<ui-checkbox>`'s inner input: its (change) re-emits the native event, so
   * `$event.target` is that input, not the component.
   */
  async setFlag(key: BindingFlag, box: HTMLInputElement): Promise<void> {
    await saveCheckbox(box, on => this.update({ [key]: on }));
  }

  async update(body: UpdateBuzzBindingRequest): Promise<boolean> {
    return this.state.run(
      async () => this.state.putBinding(await firstValueFrom(this.buzz.updateBinding(this.binding().id, body))),
      'Could not update the channel.',
    );
  }

  async saveAccess(): Promise<void> {
    const d = this.draft();
    const ok = await this.state.run(
      async () =>
        this.state.putBinding(
          await firstValueFrom(this.buzz.updateBinding(this.binding().id, { allow_pubkeys: d.allow, deny_pubkeys: d.deny })),
        ),
      'Could not save who can mention the persona.',
    );
    if (ok) this.edited.set(null);
  }

  async disconnect(): Promise<void> {
    const ok = await this.confirm.confirm({
      title: 'Disconnect channel',
      message: `Stop relaying ${this.label()}? The relay thread stays in your thread list.`,
      confirmText: 'Disconnect',
      type: 'danger',
    });
    if (!ok) return;
    await this.state.run(async () => {
      await firstValueFrom(this.buzz.removeBinding(this.binding().id));
      this.state.removeBinding(this.binding().id);
    }, 'Could not disconnect the channel.');
  }
}
