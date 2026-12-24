import { HttpErrorResponse } from '@angular/common/http';
import { provideZonelessChangeDetection } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { of, throwError } from 'rxjs';

import { ConnectorSignInService } from './connector-sign-in.service';
import { MCPServerService } from './mcp-server.service';

/** Channels of one browser: a message reaches every other open one of the same name. */
class FakeChannel {
  static open: FakeChannel[] = [];
  onmessage: ((event: { data: unknown }) => void) | null = null;
  constructor(readonly name: string) {
    FakeChannel.open.push(this);
  }
  postMessage(data: unknown): void {
    for (const other of FakeChannel.open)
      if (other !== this && other.name === this.name) other.onmessage?.({ data: structuredClone(data) });
  }
  close(): void {
    FakeChannel.open = FakeChannel.open.filter(c => c !== this);
  }
}

describe('ConnectorSignInService', () => {
  const finishOAuth = vi.fn();
  const url = (state: string) => `https://auth.example.com/authorize?client_id=c&state=${state}`;

  /** The service of another tab, with its own injector. */
  function tab(): ConnectorSignInService {
    TestBed.resetTestingModule();
    TestBed.configureTestingModule({
      providers: [provideZonelessChangeDetection(), { provide: MCPServerService, useValue: { finishOAuth } }],
    });
    return TestBed.inject(ConnectorSignInService);
  }

  beforeEach(() => {
    vi.useFakeTimers();
    vi.stubGlobal('BroadcastChannel', FakeChannel);
    FakeChannel.open = [];
    finishOAuth.mockReset();
  });
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('finishes a sign-in in the tab that started it', async () => {
    finishOAuth.mockReturnValue(of({ success: true, message: 'ok', redirect_url: 'https://app.example.com/' }));
    tab().expectAnswer(url('mine'));
    const answer = { state: 'mine', code: 'c' };
    expect(await tab().handOver(answer)).toEqual({ success: true, message: 'ok' });
    expect(finishOAuth).toHaveBeenCalledExactlyOnceWith(answer);
  });

  it('leaves a sign-in that this browser did not start alone', async () => {
    tab().expectAnswer(url('mine'));
    const result = tab().handOver({ state: 'theirs', code: 'c' });
    await vi.advanceTimersByTimeAsync(2000);
    expect(await result).toBeNull();
    expect(finishOAuth).not.toHaveBeenCalled();
  });

  it('takes an answer once, and passes on why it failed', async () => {
    finishOAuth.mockReturnValue(throwError(() => new HttpErrorResponse({ status: 403, error: { error: 'started from another account' } })));
    tab().expectAnswer(url('mine'));
    expect(await tab().handOver({ state: 'mine' })).toEqual({ success: false, message: 'started from another account' });
    const again = tab().handOver({ state: 'mine' });
    await vi.advanceTimersByTimeAsync(2000);
    expect(await again).toBeNull();
    expect(finishOAuth).toHaveBeenCalledTimes(1);
  });

  it('takes the answer again when the server could not be reached', async () => {
    finishOAuth.mockReturnValueOnce(throwError(() => new HttpErrorResponse({ status: 0 })));
    finishOAuth.mockReturnValueOnce(of({ success: true, message: 'ok', redirect_url: 'https://app.example.com/' }));
    tab().expectAnswer(url('mine'));
    expect(await tab().handOver({ state: 'mine' })).toMatchObject({ success: false, retry: true });
    expect(await tab().handOver({ state: 'mine' })).toEqual({ success: true, message: 'ok' });
  });

  it('does without channels', async () => {
    vi.stubGlobal('BroadcastChannel', undefined);
    const service = tab();
    service.expectAnswer(url('mine'));
    expect(await service.handOver({ state: 'mine' })).toBeNull();
  });
});
