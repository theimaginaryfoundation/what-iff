import { HttpErrorResponse } from '@angular/common/http';

import { browserLiveUrl } from './browser-api.service';
import { BrowserLive, BrowserLiveOptions } from './browser-live';

class FakeSocket {
  readyState = 0;
  binaryType = '';
  sent: Record<string, unknown>[] = [];
  onopen: (() => void) | null = null;
  onmessage: ((event: { data: unknown }) => void) | null = null;
  onclose: (() => void) | null = null;
  send(data: string): void {
    this.sent.push(JSON.parse(data));
  }
  close(): void {
    this.readyState = 3;
  }
  open(): void {
    this.readyState = 1;
    this.onopen?.();
  }
  receive(message: unknown): void {
    this.onmessage?.({ data: message instanceof Blob ? message : JSON.stringify(message) });
  }
  types(): unknown[] {
    return this.sent.map(m => m['type']);
  }
}

const state = { type: 'state', url: 'https://a.test/', title: 'A', can_back: false, can_forward: false, tabs: [], control: 'agent' };

describe('browserLiveUrl', () => {
  it('works from a path on the app’s origin and from a full address', () => {
    expect(browserLiveUrl('/api', 'https://app.test/chat/1?file=2#x')).toBe('wss://app.test/api/browser/live');
    expect(browserLiveUrl('http://localhost:8080/api', 'http://localhost:4200/')).toBe('ws://localhost:8080/api/browser/live');
    expect(browserLiveUrl('https://api.app.test/api/', 'https://localhost/')).toBe('wss://api.app.test/api/browser/live');
  });
});

describe('BrowserLive', () => {
  let sockets: FakeSocket[];
  let ticket: ReturnType<typeof vi.fn<() => Promise<string>>>;
  let draw: ReturnType<typeof vi.fn<(picture: Blob) => Promise<void>>>;
  let copied: ReturnType<typeof vi.fn<(text: string) => void>>;
  let hidden: boolean;
  let live: BrowserLive;
  const flush = () => vi.advanceTimersByTimeAsync(0);
  const last = () => sockets[sockets.length - 1];

  function start(): void {
    live = new BrowserLive({
      url: 'ws://x/live',
      ticket,
      draw,
      copied,
      document,
      socket: () => {
        const socket = new FakeSocket();
        sockets.push(socket);
        return socket as unknown as WebSocket;
      },
    } satisfies BrowserLiveOptions);
  }

  beforeEach(() => {
    vi.useFakeTimers();
    sockets = [];
    hidden = false;
    let n = 0;
    ticket = vi.fn(async () => `t${++n}`);
    draw = vi.fn(async () => {});
    copied = vi.fn();
    vi.spyOn(document, 'hidden', 'get').mockImplementation(() => hidden);
  });

  afterEach(() => {
    live.stop();
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it('sends the ticket first, then the size it was given meanwhile', async () => {
    start();
    live.resize(100, 5000);
    await flush();
    last().open();
    expect(last().sent).toEqual([
      { type: 'ticket', ticket: 't1' },
      { type: 'resize', width: 320, height: 1400 },
    ]);
    expect(live.status()).toBe('connecting');
    last().receive(state);
    expect(live.status()).toBe('live');
    expect(live.state()?.title).toBe('A');
    live.resize(100, 5000); // The same size again.
    expect(last().types()).toEqual(['ticket', 'resize']);
  });

  it('asks for the next picture only once this one is drawn, and not from the background', async () => {
    start();
    await flush();
    last().open();
    let drawn!: () => void;
    draw.mockImplementationOnce(() => new Promise<void>(resolve => (drawn = resolve)));
    last().receive(new Blob(['1']));
    await flush();
    expect(last().types()).toEqual(['ticket']);
    drawn();
    await flush();
    expect(last().types()).toEqual(['ticket', 'ack']);

    draw.mockRejectedValueOnce(new Error('damaged'));
    last().receive(new Blob(['2']));
    await flush();
    expect(last().types()).toEqual(['ticket', 'ack', 'ack']);

    hidden = true;
    last().receive(new Blob(['3']));
    await flush();
    expect(last().types()).toHaveLength(3);
    hidden = false;
    document.dispatchEvent(new Event('visibilitychange'));
    expect(last().types()).toHaveLength(4);
  });

  it('reconnects with a new ticket and its size, and gives up after a while until asked', async () => {
    start();
    live.resize(800, 600);
    await flush();
    last().open();
    last().receive(state);
    last().onclose?.();
    expect(live.status()).toBe('reconnecting');
    expect(live.state()?.title).toBe('A'); // The last picture and address stay up meanwhile.
    await vi.advanceTimersByTimeAsync(300);
    expect(sockets).toHaveLength(2);
    last().open();
    expect(last().sent[0]).toEqual({ type: 'ticket', ticket: 't2' });
    expect(last().sent[1]).toEqual({ type: 'resize', width: 800, height: 600 });

    for (let i = 0; i < 10; i++) {
      last().onclose?.();
      await vi.advanceTimersByTimeAsync(20_000);
    }
    expect(live.status()).toBe('failed');
    const before = sockets.length;
    live.retry();
    await flush();
    expect(sockets).toHaveLength(before + 1);
  });

  it('tries again after a refused ticket, but not when the browser is gone', async () => {
    start();
    await flush();
    last().open();
    last().receive({ type: 'closed', reason: 'ticket' });
    await vi.advanceTimersByTimeAsync(300);
    expect(sockets).toHaveLength(2);
    last().open();
    last().receive(state);
    last().receive({ type: 'closed', reason: 'gone' });
    last().onclose?.();
    await vi.advanceTimersByTimeAsync(60_000);
    expect(live.status()).toBe('closed');
    expect(sockets).toHaveLength(2);
  });

  it('is closed when there is no browser to get a ticket for', async () => {
    ticket.mockRejectedValue(new HttpErrorResponse({ status: 404 }));
    start();
    await flush();
    expect(live.status()).toBe('closed');
  });

  it('stays stopped', async () => {
    start();
    await flush();
    const socket = last();
    live.stop();
    expect(socket.readyState).toBe(3);
    socket.onclose?.();
    await vi.advanceTimersByTimeAsync(60_000);
    expect(sockets).toHaveLength(1);
  });

  it('keeps the page’s message box, choices, copies and notices', async () => {
    start();
    await flush();
    last().open();
    last().receive({ type: 'dialog', kind: 'confirm', message: 'Really?' });
    expect(live.dialog()).toEqual({ kind: 'confirm', message: 'Really?', default: '' });
    live.answerDialog(true);
    expect(live.dialog()).toBeNull();
    expect(last().sent.at(-1)).toEqual({ type: 'dialog', accept: true, text: '' });

    last().receive({ type: 'options', options: ['Small', ''], rect: [1, 2, 3, 4] });
    expect(live.list()).toEqual({ options: ['Small', ''], rect: [1, 2, 3, 4] });
    live.choose(0);
    expect(live.list()).toBeNull();
    expect(last().sent.at(-1)).toEqual({ type: 'choose', option: 0 });

    last().receive({ type: 'copied', text: 'bread' });
    expect(copied).toHaveBeenCalledWith('bread');
    last().receive({ type: 'menu' });
    expect(live.menu()).toBeNull();
    last().receive({ type: 'menu', url: 'https://example.com/x' });
    expect(live.menu()).toEqual({ text: '', url: 'https://example.com/x' });
    last().receive({ type: 'error', message: 'Not allowed' });
    expect(live.notice()).toBe('Not allowed');
    await vi.advanceTimersByTimeAsync(8000);
    expect(live.notice()).toBeNull();
  });
});
