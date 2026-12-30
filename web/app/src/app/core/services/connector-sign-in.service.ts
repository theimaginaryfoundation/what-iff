import { Injectable, inject } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { MCPServerSignInAnswer } from '../models/mcp-server.model';
import { apiErrorMessage } from '../utils/api-error.helpers';
import { mayFinishLater } from '../utils/connector-sign-in-answer';
import { MCPServerService } from './mcp-server.service';

const CHANNEL = 'connector-sign-in';
const TAKEN_WITHIN_MS = 1500;
const FINISHED_WITHIN_MS = 60_000;

/** How the tab that started a sign-in finished it for the tab the provider came back to. */
interface HandedOverSignIn {
  success: boolean;
  message: string;
  /** The answer was not used up: handing it over again may work. */
  retry?: boolean;
}

type Message =
  | { kind: 'answer'; answer: MCPServerSignInAnswer }
  | { kind: 'taken'; state: string }
  | ({ kind: 'finished'; state: string } & HandedOverSignIn);

/**
 * Finishes a sign-in between two tabs of this browser. A provider opened in a new tab comes back to
 * that tab, which has no session where sessions belong to one tab. The tab that started the sign-in
 * has one, so the answer is handed to it. It takes only answers to sign-ins it started itself.
 */
@Injectable({ providedIn: 'root' })
export class ConnectorSignInService {
  private readonly api = inject(MCPServerService);
  private readonly started = new Set<string>();
  private listening: BroadcastChannel | null = null;

  /** Offers to finish the sign-in at authorizationUrl, which this tab started. */
  expectAnswer(authorizationUrl: string): void {
    const state = new URL(authorizationUrl).searchParams.get('state');
    if (!state || typeof BroadcastChannel === 'undefined') return;
    this.started.add(state);
    if (this.listening) return;
    const channel = new BroadcastChannel(CHANNEL);
    channel.onmessage = (event: MessageEvent<Message>) => {
      if (event.data?.kind === 'answer') void this.take(channel, event.data.answer);
    };
    this.listening = channel;
  }

  /** Asks the tab that started the sign-in to finish it; null when no open tab did. */
  handOver(answer: MCPServerSignInAnswer): Promise<HandedOverSignIn | null> {
    if (typeof BroadcastChannel === 'undefined') return Promise.resolve(null);
    return new Promise(resolve => {
      const channel = new BroadcastChannel(CHANNEL);
      const end = (result: HandedOverSignIn | null) => {
        clearTimeout(timer);
        channel.close();
        resolve(result);
      };
      let timer = setTimeout(() => end(null), TAKEN_WITHIN_MS);
      channel.onmessage = (event: MessageEvent<Message>) => {
        const message = event.data;
        if (message?.kind === 'taken' && message.state === answer.state) {
          clearTimeout(timer);
          timer = setTimeout(
            () => end({ success: false, message: 'This is taking longer than expected. Check the connector in the tab you started from.' }),
            FINISHED_WITHIN_MS,
          );
        } else if (message?.kind === 'finished' && message.state === answer.state) {
          end({ success: message.success, message: message.message, retry: message.retry });
        }
      };
      channel.postMessage({ kind: 'answer', answer } satisfies Message);
    });
  }

  private async take(channel: BroadcastChannel, answer: MCPServerSignInAnswer): Promise<void> {
    const state = answer?.state;
    if (!this.started.delete(state)) return;
    channel.postMessage({ kind: 'taken', state } satisfies Message);
    let result: HandedOverSignIn;
    try {
      const { success, message } = await firstValueFrom(this.api.finishOAuth(answer));
      result = { success, message };
    } catch (error: unknown) {
      result = { success: false, message: apiErrorMessage(error, 'Could not finish the sign-in.') };
      if (mayFinishLater(error)) {
        this.started.add(state);
        result.retry = true;
      }
    }
    channel.postMessage({ kind: 'finished', state, ...result } satisfies Message);
  }
}
