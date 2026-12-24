import { DOCUMENT } from '@angular/common';
import { HttpClient } from '@angular/common/http';
import { Injectable, inject } from '@angular/core';
import { Observable, firstValueFrom, map } from 'rxjs';

import { environment } from '../../../environments/environment';

/** Who may use the browser: the agent and the person, or only the person. */
export type BrowserControl = 'agent' | 'user';

export interface BrowserInfo {
  id: string;
  control: BrowserControl;
  created_at: string;
}

export interface BrowserStatus {
  /** False where the server has no browser to offer: nothing about it is shown then. */
  enabled: boolean;
  browser: BrowserInfo | null;
}

/**
 * The live view's WebSocket address for an API base, which is a path on the app's own origin
 * (`/api`) or a full address (`https://api.example.com/api`, as in the phone apps).
 */
export function browserLiveUrl(apiUrl: string, pageUrl: string): string {
  const url = new URL(apiUrl, pageUrl);
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
  url.pathname = `${url.pathname.replace(/\/+$/, '')}/browser/live`;
  url.search = '';
  url.hash = '';
  return url.toString();
}

/** The shared browser's endpoints (ADR 0x066). A thread has at most one open browser. */
@Injectable({ providedIn: 'root' })
export class BrowserApiService {
  private readonly http = inject(HttpClient);
  private readonly document = inject(DOCUMENT);

  status(chatId: string): Observable<BrowserStatus> {
    return this.http.get<BrowserStatus>(this.url(chatId));
  }

  /** Opens the thread's browser, or returns the one already open. */
  open(chatId: string, url?: string): Observable<BrowserStatus> {
    return this.http.post<BrowserStatus>(this.url(chatId), url ? { url } : {});
  }

  /** Closes the browser for good, with everything it held. */
  close(chatId: string): Observable<void> {
    return this.http.delete<void>(this.url(chatId));
  }

  /** A single-use ticket for one connection to the live view. */
  ticket(chatId: string): Promise<string> {
    return firstValueFrom(this.http.post<{ ticket: string }>(`${this.url(chatId)}/ticket`, {}).pipe(map(r => r.ticket)));
  }

  liveUrl(): string {
    return browserLiveUrl(environment.apiUrl, this.document.location.href);
  }

  private url(chatId: string): string {
    return `${environment.apiUrl}/chat/${chatId}/browser`;
  }
}
