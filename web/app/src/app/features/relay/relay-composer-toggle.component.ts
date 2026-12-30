import { ChangeDetectionStrategy, Component, computed, effect, inject, input, signal, untracked } from '@angular/core';
import { RouterLink } from '@angular/router';
import { Observable, firstValueFrom } from 'rxjs';

import { apiErrorMessage } from '../../core/utils/api-error.helpers';
import { saveCheckbox } from '../../core/utils/checkbox.helpers';
import { ContextPanelService } from '../chat/services/context-panel.service';
import { CheckboxComponent } from '../../shared/ui/checkbox/checkbox.component';
import { ChevDownIconComponent } from '../../shared/ui/icons';
import { RelayThreadsService } from './relay-threads.service';
import { SharedSandboxLookupService } from '../../core/services/shared-sandbox-lookup.service';

/** The part of a relay binding the composer toggle reads. */
export interface RelayComposerBinding {
  id: string;
  status: string;
  /** The owner's acknowledgement that the bound thread is not sandboxed on its own. */
  allow_unrestricted: boolean;
}

/** One relay's API for a thread: the Discord, Buzz and Slack services each fit it. */
export interface RelayChatApi<B extends RelayComposerBinding> {
  available(): Observable<boolean>;
  chatState(chatId: string): Observable<{ bindings: B[]; pending_binding_ids: string[] }>;
  setPostNextReply(chatId: string, bindingId: string, on: boolean): Observable<void>;
}

/** What a relay's composer toggle says and where it reads from. */
export interface RelayComposerSource<B extends RelayComposerBinding> {
  api: RelayChatApi<B>;
  /** The relay's name, as the Integrations tab is labelled ("Discord"). */
  platform: string;
  /** The Integrations tab id ("discord"); also the prefix of the data-testids. */
  tab: string;
  /** What starts a turn from the relay, for the paused note: "tags" or "mentions". */
  triggers: string;
  /** "#general · Home" for a binding. */
  label(binding: B): string;
  /** After "Post the next reply to #channel": " on Buzz", say. */
  toggleSuffix?: string;
  /** Another way out of the paused state, after "until you acknowledge it": ", or move the channel…,". */
  pausedRemedy?: string;
}

/**
 * Above the composer in a relay thread: "Post the next reply to #channel". Off by default and not
 * sticky; the server consumes it with the next reply (or it expires). Renders nothing outside the
 * relay's threads, or when the relay is off for the user. Also says when the relay's mentions are
 * paused because the thread left the sandbox, or is in a shared one, without the owner's
 * acknowledgement. Each relay wraps it with its own source (app-discord-composer-toggle,
 * app-buzz-composer-toggle, app-slack-composer-toggle), and chat-page renders those next to the
 * composer.
 */
@Component({
  selector: 'app-relay-composer-toggle',
  standalone: true,
  imports: [CheckboxComponent, ChevDownIconComponent, RouterLink],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    @let s = source();
    <div class="row">
      @if (pausedBindings().length > 0) {
        @let sandbox = sharedSandbox();
        <p class="paused" role="status" [attr.data-testid]="s.tab + '-paused-note'">
          {{ sandbox ? 'This thread is in the shared sandbox “' + sandbox.name + '”' : 'This thread is no longer sandboxed' }}, so
          {{ s.platform }} {{ s.triggers }} in
          @for (b of pausedBindings().slice(0, collapseAbove + 1); track b.id) {
            <strong>{{ s.label(b) }}</strong>{{ $last ? '' : ', ' }}
          }
          {{ pausedBindings().length > collapseAbove + 1 ? 'and ' + (pausedBindings().length - collapseAbove - 1) + ' more ' : '' }}are
          paused until you acknowledge it{{ s.pausedRemedy ?? '' }} in
          <a [routerLink]="['/integrations']" [queryParams]="{ tab: s.tab }">Integrations → {{ s.platform }}</a
          >.
        </p>
      }
      @if (collapsible()) {
        <button
          type="button"
          class="toggle__option toggle__summary"
          [class.toggle__option--on]="armed().length > 0"
          [attr.data-testid]="s.tab + '-composer-toggle-summary'"
          [attr.aria-expanded]="expanded()"
          [attr.aria-controls]="expanded() ? s.tab + '-composer-toggle-list' : null"
          (click)="expanded.set(!expanded())"
        >
          <span class="toggle__text">
            @if (armed().length > 0) {
              Next reply posts to
              @for (b of armed(); track b.id) {
                <strong>{{ s.label(b) }}</strong>{{ $last ? '' : ', ' }}
              }
              {{ s.toggleSuffix ?? '' }}
            } @else {
              Post the next reply to {{ s.platform }}…
              <span class="toggle__count">{{ bindings().length }} channels</span>
            }
          </span>
          <ui-chev-down-icon class="toggle__chevron" [class.toggle__chevron--open]="expanded()" [size]="14" />
        </button>
      }
      @if (bindings().length > 0 && (!collapsible() || expanded())) {
        <div
          class="toggle"
          [class.toggle--list]="collapsible()"
          [id]="s.tab + '-composer-toggle-list'"
          [attr.data-testid]="s.tab + '-composer-toggle'"
        >
          @for (b of bindings(); track b.id) {
            <label class="toggle__option" [class.toggle__option--on]="pending().has(b.id)" [class.toggle__option--disabled]="saving()">
              <ui-checkbox [checked]="pending().has(b.id)" [disabled]="saving()" (change)="toggle(b, $any($event.target))" />
              <span class="toggle__text"
                >Post the next reply to <strong>{{ s.label(b) }}</strong>{{ s.toggleSuffix ?? '' }}</span
              >
            </label>
          }
        </div>
      }
      @if (error(); as message) {
        <p class="error" role="alert" [attr.data-testid]="s.tab + '-composer-toggle-error'">{{ message }}</p>
      }
    </div>
  `,
  styles: [
    `
      /* Lined up with the composer's message box below it (chat-composer: same insets and width). */
      :host {
        display: block;
        padding: 0 3.25rem 0 1rem;
      }
      @media (max-width: 1023px) {
        :host {
          padding-right: 1rem;
        }
      }
      .row {
        margin: 0 auto;
        width: min(100%, 720px);
      }
      .paused {
        background: color-mix(in srgb, var(--color-warning) 10%, transparent);
        border: 1px solid color-mix(in srgb, var(--color-warning) 40%, var(--color-border-base));
        border-radius: 0.5rem;
        color: var(--color-text-primary);
        font-size: 0.75rem;
        margin: 0 0 0.5rem;
        overflow-wrap: anywhere;
        padding: 0.5rem 0.75rem;
      }
      .paused a {
        color: var(--color-accent, var(--color-text-primary));
        text-decoration: underline;
      }
      .error {
        color: var(--color-danger);
        font-size: 0.75rem;
        margin: 0 0 0.5rem;
      }
      .toggle {
        display: flex;
        flex-wrap: wrap;
        gap: 0.5rem;
        margin-bottom: 0.5rem;
      }
      .toggle--list {
        max-height: 9rem;
        overflow-y: auto;
      }
      .toggle__summary {
        margin-bottom: 0.5rem;
        max-width: 100%;
        text-align: left;
      }
      .toggle__summary.toggle__option--on {
        border-radius: 0.75rem;
      }
      .toggle__count {
        opacity: 0.8;
      }
      .toggle__chevron {
        flex-shrink: 0;
        transition: transform 120ms ease;
      }
      .toggle__chevron--open {
        transform: rotate(180deg);
      }
      .toggle__option {
        align-items: center;
        background: var(--color-surface-base);
        border: 1px solid var(--color-border-base);
        border-radius: 999px;
        color: var(--color-text-muted);
        cursor: pointer;
        display: inline-flex;
        font-size: 0.75rem;
        gap: 0.5rem;
        padding: 0.3rem 0.75rem 0.3rem 0.5rem;
        transition:
          background 120ms ease,
          border-color 120ms ease,
          color 120ms ease;
      }
      .toggle__option:hover {
        border-color: color-mix(in srgb, var(--color-accent) 55%, var(--color-border-base));
      }
      .toggle__option--on {
        background: color-mix(in srgb, var(--color-accent) 12%, transparent);
        border-color: var(--color-accent);
        color: var(--color-text-primary);
      }
      .toggle__option--disabled {
        cursor: progress;
        opacity: 0.6;
      }
      .toggle__text strong {
        font-weight: 600;
      }
    `,
  ],
})
export class RelayComposerToggleComponent<B extends RelayComposerBinding> {
  private readonly contextPanel = inject(ContextPanelService);
  private readonly relayThreads = inject(RelayThreadsService);
  private readonly sandboxLookup = inject(SharedSandboxLookupService);

  readonly source = input.required<RelayComposerSource<B>>();

  readonly bindings = signal<B[]>([]);
  /**
   * Bindings the relay will not answer right now: the thread is not sandboxed on its own (read live
   * from the panel's chat, so leaving the sandbox shows this at once) and the owner has not
   * acknowledged the binding. Nothing is posted to the relay about it, so this is where the owner
   * learns.
   */
  readonly pausedBindings = computed(() => {
    const chat = this.contextPanel.activeChat();
    if (!chat || !this.relayThreads.needsAcknowledgement(chat)) return [];
    return this.bindings().filter(b => !b.allow_unrestricted);
  });
  /** The shared sandbox the thread is in, for the paused note; null when it is not sandboxed. */
  readonly sharedSandbox = computed(() => {
    const chat = this.contextPanel.activeChat();
    return chat && this.relayThreads.sharedSandboxOf(chat);
  });
  readonly pending = signal<ReadonlySet<string>>(new Set());
  /** Up to this many channels each get their own toggle in view; more fold behind one summary (#625). */
  readonly collapseAbove = 2;
  readonly collapsible = computed(() => this.bindings().length > this.collapseAbove);
  readonly expanded = signal(false);
  /** Where the next reply will go. The summary names every one, so folding never hides a destination. */
  readonly armed = computed(() => this.bindings().filter(b => this.pending().has(b.id)));
  readonly saving = signal(false);
  /** Why the last toggle did not save; cleared by the next toggle or a reload of the thread. */
  readonly error = signal<string | null>(null);

  constructor() {
    // Reload when the thread changes, when it leaves its sandbox (the server then withdraws its
    // bindings' acknowledgements), and when a new reply lands (the server consumes the pending post
    // with that reply, so the toggle resets).
    let shownChatId: string | null = null;
    const scope = computed(() => this.contextPanel.activeChat()?.context_scope);
    effect(() => {
      const chatId = this.contextPanel.activeChatId();
      scope();
      this.contextPanel.latestBreakdown();
      untracked(() => {
        if (chatId !== shownChatId) {
          // Nothing of the last thread stays: its channels would arm posts from this one.
          this.expanded.set(false);
          this.bindings.set([]);
          this.pending.set(new Set());
          this.saving.set(false);
        }
        shownChatId = chatId;
        this.error.set(null);
        void this.load(chatId);
      });
    });
  }

  private async load(chatId: string | null): Promise<void> {
    const api = this.source().api;
    const available = !!chatId && (await firstValueFrom(api.available()));
    if (!this.isActive(chatId)) return;
    if (!chatId || !available) {
      this.bindings.set([]);
      return;
    }
    try {
      const state = await firstValueFrom(api.chatState(chatId));
      if (!this.isActive(chatId)) return;
      this.bindings.set(state.bindings.filter(b => b.status === 'active'));
      this.pending.set(new Set(state.pending_binding_ids));
      const chat = this.contextPanel.activeChat();
      if (chat && this.bindings().some(b => !b.allow_unrestricted)) await this.sandboxLookup.loadGroupsOf([chat]);
    } catch {
      if (this.isActive(chatId)) this.bindings.set([]);
    }
  }

  /** Whether the chat is still the one on screen; an answer for one the person has left is dropped. */
  private isActive(chatId: string | null): boolean {
    return this.contextPanel.activeChatId() === chatId;
  }

  async toggle(b: B, box: HTMLInputElement): Promise<void> {
    const chatId = this.contextPanel.activeChatId();
    if (!chatId) return;
    const platform = this.source().platform;
    this.saving.set(true);
    this.error.set(null);
    try {
      const saved = await saveCheckbox(box, async on => {
        try {
          await firstValueFrom(this.source().api.setPostNextReply(chatId, b.id, on));
        } catch (e) {
          if (!this.isActive(chatId)) return false;
          // Say so: an untick that did not save means the next reply is still posted.
          this.error.set(
            apiErrorMessage(
              e,
              on ? `Could not set the next reply to post on ${platform}.` : `Could not stop the next reply from posting on ${platform}.`,
            ),
          );
          return false;
        }
        if (!this.isActive(chatId)) return true;
        const next = new Set(this.pending());
        if (on) next.add(b.id);
        else next.delete(b.id);
        this.pending.set(next);
        return true;
      });
      // The box is back where it was; reload in case the server did act on it after all.
      if (!saved && this.isActive(chatId)) await this.load(chatId);
    } finally {
      if (this.isActive(chatId)) this.saving.set(false);
    }
  }
}
