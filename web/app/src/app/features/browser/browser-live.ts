import { HttpErrorResponse } from '@angular/common/http';
import { signal } from '@angular/core';

import type { BrowserControl } from './browser-api.service';

/** What the agent last did. x and y are in the page's own pixels, set when point is. */
export interface BrowserActivity {
  label: string;
  point?: boolean;
  x?: number;
  y?: number;
  at: string;
}

export interface BrowserTab {
  id: string;
  url: string;
  title: string;
  active: boolean;
}

export interface BrowserState {
  url: string;
  title: string;
  can_back: boolean;
  can_forward: boolean;
  tabs: BrowserTab[];
  control: BrowserControl;
  activity?: BrowserActivity;
  /** The agent may act on this site without asking, big steps excepted. */
  approved?: boolean;
}

/** A message box the page opened. */
export interface BrowserDialog {
  kind: 'alert' | 'confirm' | 'prompt' | 'beforeunload' | string;
  message: string;
  default: string;
}

/** A drop-down's choices ('' for one that can't be picked) and where it is: left, top, width, height. */
export interface BrowserList {
  options: string[];
  rect: [number, number, number, number];
}

/** What a right click was on, for the menu the page itself can't show. */
export interface BrowserMenu {
  text: string;
  url: string;
}

/** What the live view sends: see liveInput in internal/browser/live.go. */
export type BrowserMessage =
  | { type: 'resize'; width: number; height: number }
  | {
      type: 'mouse';
      event: 'move' | 'down' | 'up' | 'wheel';
      x: number;
      y: number;
      dx?: number;
      dy?: number;
      button?: 'left' | 'middle' | 'right';
      buttons?: number;
      click_count?: number;
      modifiers?: number;
    }
  | { type: 'key'; event: 'down' | 'up'; key: string; code: string; key_code: number; text?: string; modifiers?: number }
  | { type: 'text'; text: string }
  | { type: 'navigate'; url: string }
  | { type: 'copy' | 'back' | 'forward' | 'reload' | 'forget_site' }
  | { type: 'tab' | 'close_tab'; tab: string }
  | { type: 'control'; control: BrowserControl }
  | { type: 'dialog'; accept: boolean; text?: string }
  | { type: 'choose'; option: number };

/**
 * connecting: no picture yet. live: connected. reconnecting: lost, trying again by itself. failed:
 * gave up trying. closed: the browser itself is gone.
 */
export type BrowserLiveStatus = 'connecting' | 'live' | 'reconnecting' | 'failed' | 'closed';

export interface BrowserLiveOptions {
  url: string;
  ticket: () => Promise<string>;
  /** Draws a picture. The next one is asked for once it settles. */
  draw: (picture: Blob) => Promise<void>;
  copied: (text: string) => void;
  document: Document;
  socket?: (url: string) => WebSocket;
}

/** Waits before each attempt to reconnect; after the last one the person has to ask. */
const RETRY_MS = [300, 1000, 2000, 4000, 8000, 15000];
const STEADY_MS = 5000;
const NOTICE_MS = 8000;

/** Page sizes the server takes (minViewWidth and the rest in live.go). */
export function clampPageSize(width: number, height: number): { width: number; height: number } {
  return { width: Math.min(1600, Math.max(320, Math.round(width))), height: Math.min(1400, Math.max(240, Math.round(height))) };
}

/**
 * One live view of a shared browser: pictures and state in, input out, over a WebSocket opened with
 * a single-use ticket. It reconnects by itself, and holds its picture requests while the app is in
 * the background.
 */
export class BrowserLive {
  readonly status = signal<BrowserLiveStatus>('connecting');
  readonly state = signal<BrowserState | null>(null);
  readonly dialog = signal<BrowserDialog | null>(null);
  readonly list = signal<BrowserList | null>(null);
  readonly menu = signal<BrowserMenu | null>(null);
  /** Something that didn't work ("that address isn't allowed"), shown for a moment. */
  readonly notice = signal<string | null>(null);

  private socket: WebSocket | null = null;
  private size: { width: number; height: number } | null = null;
  /** Counts connections, so one that was replaced or stopped is ignored. */
  private run = 0;
  private attempts = 0;
  private liveSince: number | null = null;
  private stopped = false;
  private ackOwed = false;
  private retryTimer: ReturnType<typeof setTimeout> | null = null;
  private noticeTimer: ReturnType<typeof setTimeout> | null = null;

  constructor(private readonly opts: BrowserLiveOptions) {
    opts.document.addEventListener('visibilitychange', this.onVisibility);
    void this.connect();
  }

  send(message: BrowserMessage | { type: 'ack' }): void {
    if (this.socket?.readyState === 1) this.socket.send(JSON.stringify(message));
  }

  /** The room there is for the page, which the page is then laid out in. */
  resize(width: number, height: number): void {
    const next = clampPageSize(width, height);
    if (next.width === this.size?.width && next.height === this.size.height) return;
    this.size = next;
    this.send({ type: 'resize', ...next });
  }

  answerDialog(accept: boolean, text = ''): void {
    this.dialog.set(null);
    this.send({ type: 'dialog', accept, text });
  }

  choose(option: number): void {
    this.list.set(null);
    this.menu.set(null);
    this.send({ type: 'choose', option });
  }

  /** Tries again now, after it gave up or without waiting for the next attempt. */
  retry(): void {
    if (this.stopped || this.status() === 'closed') return;
    this.attempts = 0;
    void this.connect();
  }

  stop(): void {
    this.stopped = true;
    this.opts.document.removeEventListener('visibilitychange', this.onVisibility);
    this.drop();
    if (this.noticeTimer) clearTimeout(this.noticeTimer);
  }

  private async connect(): Promise<void> {
    this.drop();
    const run = this.run;
    let ticket: string;
    try {
      ticket = await this.opts.ticket();
    } catch (error) {
      if (run !== this.run) return;
      if (error instanceof HttpErrorResponse && error.status === 404) this.end();
      else this.lost();
      return;
    }
    if (run !== this.run) return;
    const socket = this.opts.socket?.(this.opts.url) ?? new WebSocket(this.opts.url);
    socket.binaryType = 'blob';
    this.socket = socket;
    socket.onopen = () => {
      if (run !== this.run) return;
      socket.send(JSON.stringify({ type: 'ticket', ticket }));
      if (this.size) this.send({ type: 'resize', ...this.size });
    };
    socket.onmessage = event => {
      if (run === this.run) this.receive(event.data, run);
    };
    socket.onclose = () => {
      if (run === this.run) this.lost();
    };
  }

  private receive(data: unknown, run: number): void {
    if (typeof data !== 'string') {
      this.connected();
      void this.opts
        .draw(data as Blob)
        .catch(() => {}) // A damaged picture: the next one replaces it.
        .then(() => {
          if (run !== this.run) return;
          if (this.opts.document.hidden) this.ackOwed = true;
          else this.send({ type: 'ack' });
        });
      return;
    }
    const message = JSON.parse(data) as { type: string; reason?: string; message?: string; text?: string; url?: string };
    switch (message.type) {
      case 'state':
        this.connected();
        this.state.set(message as unknown as BrowserState);
        break;
      case 'dialog': {
        const dialog = message as Partial<BrowserDialog>;
        this.dialog.set({ kind: dialog.kind ?? 'alert', message: dialog.message ?? '', default: dialog.default ?? '' });
        break;
      }
      case 'dialog_closed':
        this.dialog.set(null);
        break;
      case 'options': {
        const list = message as Partial<BrowserList>;
        if (list.options?.length) this.list.set({ options: list.options, rect: list.rect ?? [0, 0, 0, 0] });
        break;
      }
      case 'menu':
        if (message.text || message.url) this.menu.set({ text: message.text ?? '', url: message.url ?? '' });
        break;
      case 'copied':
        if (message.text) this.opts.copied(message.text);
        break;
      case 'error':
        this.say(message.message ?? 'That didn’t work.');
        break;
      case 'closed':
        // A refused ticket or a failure on the way is worth another try; a browser that is gone isn't.
        if (message.reason === 'gone') this.end();
        else this.lost();
        break;
    }
  }

  say(text: string): void {
    this.notice.set(text);
    if (this.noticeTimer) clearTimeout(this.noticeTimer);
    this.noticeTimer = setTimeout(() => this.notice.set(null), NOTICE_MS);
  }

  private connected(): void {
    this.liveSince ??= Date.now();
    this.status.set('live');
  }

  private lost(): void {
    // One that held for a while starts the waits over; one that keeps failing at once doesn't.
    if (this.liveSince !== null && Date.now() - this.liveSince > STEADY_MS) this.attempts = 0;
    this.drop();
    if (this.stopped) return;
    const wait = RETRY_MS[this.attempts++];
    if (wait === undefined) {
      this.status.set('failed');
      return;
    }
    if (this.status() !== 'connecting') this.status.set('reconnecting');
    this.retryTimer = setTimeout(() => void this.connect(), wait);
  }

  private end(): void {
    this.drop();
    this.status.set('closed');
  }

  /** Leaves the current connection and anything planned. */
  private drop(): void {
    this.run++;
    if (this.retryTimer) clearTimeout(this.retryTimer);
    this.retryTimer = null;
    this.ackOwed = false;
    this.liveSince = null;
    this.dialog.set(null);
    this.list.set(null);
    this.menu.set(null);
    const socket = this.socket;
    this.socket = null;
    socket?.close();
  }

  private readonly onVisibility = (): void => {
    if (this.opts.document.hidden) return;
    if (this.ackOwed) {
      this.ackOwed = false;
      this.send({ type: 'ack' });
    }
    // A phone drops connections in the background; don't make the person wait for the next attempt.
    if (this.status() === 'failed' || this.status() === 'reconnecting') this.retry();
  };
}
