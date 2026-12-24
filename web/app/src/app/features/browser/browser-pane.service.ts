import { Injectable, computed, effect, inject, signal, untracked } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { ChatTurnToolCall } from '../../core/models/job.model';
import { apiErrorMessage } from '../../core/utils/api-error.helpers';
import { ContextPanelService } from '../chat/services/context-panel.service';
import { FileWorkspaceService } from '../file-workspace/file-workspace.service';
import { BrowserApiService, BrowserInfo, BrowserStatus } from './browser-api.service';

export const BROWSER_TOOL = 'browser';
const HIDDEN_KEY = 'browserPane.hidden.v1';
const HIDDEN_MAX = 50;

/** Whether a browser call may have opened or closed the browser. */
function movesBrowser(call: ChatTurnToolCall): boolean {
  try {
    const action = (JSON.parse(call.input ?? '') as { action?: string }).action;
    return action === 'open' || action === 'close';
  } catch {
    return true; // A cut-off preview: look.
  }
}

/**
 * The browser beside the thread (ADR 0x066): whether the thread being viewed has one open, and
 * whether and where its pane is shown. It shares the file workspace's column: on a large screen
 * docked there, with the file one click away; below that over the thread.
 */
@Injectable({ providedIn: 'root' })
export class BrowserPaneService {
  private readonly api = inject(BrowserApiService);
  private readonly workspace = inject(FileWorkspaceService);
  private readonly contextPanel = inject(ContextPanelService);

  private readonly _chatId = signal<string | null>(null);
  private readonly _enabled = signal(false);
  private readonly _browser = signal<BrowserInfo | null>(null);
  private readonly _open = signal(false);
  private readonly _expanded = signal(false);
  private readonly _starting = signal(false);
  private readonly _error = signal<string | null>(null);
  private readonly front = signal<'browser' | 'file'>('browser');

  readonly chatId = this._chatId.asReadonly();
  /** Whether this server offers a browser at all. */
  readonly enabled = this._enabled.asReadonly();
  /** The thread's open browser. */
  readonly browser = this._browser.asReadonly();
  /** The pane is shown (perhaps behind a docked file). */
  readonly open = this._open.asReadonly();
  readonly expanded = this._expanded.asReadonly();
  readonly starting = this._starting.asReadonly();
  /** Why the browser didn't open. */
  readonly error = this._error.asReadonly();
  /** Who the browser is shared with, by name. */
  readonly agentName = signal('The agent');
  /** The thread has a question or an approval waiting, which a pane over the thread covers. */
  readonly answerNeeded = signal(false);

  readonly dockedOpen = computed(() => this._open() && this.workspace.band() === 'large' && !this._expanded());
  readonly floatingOpen = computed(() => this._open() && !this.dockedOpen());
  /** A file is docked too, so the column has a switch. */
  readonly sharesColumn = computed(() => this.dockedOpen() && this.workspace.dockedOpen());
  /** The pane is what the docked column shows. */
  readonly inFront = computed(() => this.dockedOpen() && (!this.workspace.dockedOpen() || this.front() === 'browser'));

  /** Counts requests, so only the newest answer for the thread on screen is used. */
  private request = 0;
  private personOpened = false;
  /** Browsers the person put away: they come back only when asked for. */
  private readonly hidden = new Set<string>(readHidden());
  private readonly seenCalls = new Set<string>();

  constructor() {
    effect(() => {
      if (this.workspace.fileId()) untracked(() => this.front.set('file'));
    });
  }

  /** Follows the thread on screen; null when there is none. */
  setChat(chatId: string | null): void {
    if (chatId === this._chatId()) return;
    this.request++;
    this._chatId.set(chatId);
    this._browser.set(null);
    this._open.set(false);
    this._expanded.set(false);
    this._starting.set(false);
    this._error.set(null);
    this.answerNeeded.set(false);
    this.seenCalls.clear();
    if (chatId) void this.refresh();
  }

  /** Looks up the thread's browser, and shows one the person hasn't seen where there is room beside the thread. */
  async refresh(): Promise<void> {
    const chatId = this._chatId();
    if (!chatId) return;
    const request = ++this.request;
    try {
      const status = await firstValueFrom(this.api.status(chatId));
      if (request === this.request) this.adopt(status);
    } catch {
      // Nothing to show: the next turn or visit looks again.
    }
  }

  /**
   * The running turn's tool calls, from the job the chat already polls. The agent's calls are the
   * only sign that it opened a browser.
   */
  followCalls(calls: readonly ChatTurnToolCall[]): void {
    let look = false;
    for (const call of calls) {
      if (call.name !== BROWSER_TOOL || call.status === 'running' || this.seenCalls.has(call.id)) continue;
      this.seenCalls.add(call.id);
      look ||= !this._browser() || movesBrowser(call);
    }
    if (look) void this.refresh();
  }

  /** Shows the browser, opening one if the thread has none. */
  show(): void {
    this.personOpened = true;
    this.reveal();
    const id = this._browser()?.id;
    if (id) this.setHidden(id, false);
    else void this.start();
  }

  /** The chat's browser button: shows it, brings it in front of a file, or puts it away. */
  toggle(): void {
    if (this.floatingOpen() || this.inFront()) this.hide();
    else this.show();
  }

  showFile(): void {
    this.front.set('file');
  }

  /** Puts the pane away. The browser stays open. */
  hide(): void {
    const id = this._browser()?.id;
    if (id) this.setHidden(id, true);
    this._open.set(false);
    this._expanded.set(false);
    this._error.set(null);
  }

  toggleExpanded(): void {
    this._expanded.update(on => !on);
  }

  /** Whether the pane that is appearing was asked for just now, so it may take the focus. Asked once. */
  takePersonOpened(): boolean {
    const was = this.personOpened;
    this.personOpened = false;
    return was;
  }

  async start(): Promise<void> {
    const chatId = this._chatId();
    if (!chatId || this._starting()) return;
    const request = ++this.request;
    this._starting.set(true);
    this._error.set(null);
    try {
      const status = await firstValueFrom(this.api.open(chatId));
      if (request === this.request) this.adopt(status);
    } catch (error) {
      if (request === this.request) this._error.set(apiErrorMessage(error, 'The browser couldn’t be opened. Try again in a moment.'));
    } finally {
      if (chatId === this._chatId()) this._starting.set(false);
    }
  }

  /** Closes the browser for good, and the pane with it. */
  async end(): Promise<void> {
    const chatId = this._chatId();
    if (!chatId) return;
    const request = ++this.request;
    try {
      await firstValueFrom(this.api.close(chatId));
    } catch (error) {
      if (request === this.request) this._error.set(apiErrorMessage(error, 'The browser couldn’t be closed. Try again in a moment.'));
      return;
    }
    if (request !== this.request) return;
    this._browser.set(null);
    this.hide();
  }

  /** The live view found the browser gone: the agent closed it, or it went unused for too long. */
  gone(id: string): void {
    if (this._browser()?.id === id) this._browser.set(null);
  }

  private adopt(status: BrowserStatus): void {
    this._enabled.set(status.enabled);
    this._browser.set(status.browser);
    this._error.set(null);
    const id = status.browser?.id;
    if (!id || this._open() || this.hidden.has(id) || this.workspace.band() !== 'large') return;
    this.reveal();
    // Someone is in the middle of editing that file.
    if (this.workspace.dockedOpen() && this.workspace.unsaved()) this.front.set('file');
  }

  private reveal(): void {
    this._open.set(true);
    this.front.set('browser');
    this.contextPanel.hideForOpenFile();
  }

  private setHidden(id: string, hidden: boolean): void {
    if (hidden) this.hidden.add(id);
    else this.hidden.delete(id);
    try {
      globalThis.sessionStorage?.setItem(HIDDEN_KEY, JSON.stringify([...this.hidden].slice(-HIDDEN_MAX)));
    } catch {
      // Storage can be unavailable; it still holds for this visit.
    }
  }
}

function readHidden(): string[] {
  try {
    const stored: unknown = JSON.parse(globalThis.sessionStorage?.getItem(HIDDEN_KEY) ?? '[]');
    return Array.isArray(stored) ? stored.filter(id => typeof id === 'string') : [];
  } catch {
    return [];
  }
}
