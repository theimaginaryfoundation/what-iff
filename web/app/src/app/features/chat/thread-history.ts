import { Signal, signal } from '@angular/core';
import { Observable } from 'rxjs';
import { finalize, shareReplay, take, tap } from 'rxjs/operators';

import { ThreadLineage } from '../../core/models/chat.model';
import { ChatMessage } from '../../core/models/message.model';
import { ChatService } from '../../core/services/chat.service';
import { MessageService } from '../../core/services/message.service';
import { MESSAGE_JUMP_PAGE_SIZE, MESSAGE_LIST_PAGE_SIZE } from './chat.constants';

export interface ThreadHistoryDeps {
  chatService: ChatService;
  messageService: MessageService;
  /** The loaded messages. */
  messages: Signal<readonly ChatMessage[]>;
}

/**
 * What lies above the open thread's loaded messages, and where the thread sits among its forks.
 *
 * Older pages are walked by cursor. A fork copied only the recent part of the thread it came from
 * (ADR 0x063), so once its own messages run out the walk carries on into that thread, and from there
 * into the one before it. Those messages keep their own `chat_id`, which is how the list tells them
 * apart.
 *
 * Owned by ChatSessionService, which opens and closes it with the thread.
 */
export class ThreadHistory {
  private readonly _hasMore = signal(false);
  private readonly _loading = signal(false);
  private readonly _lineage = signal<ThreadLineage | null>(null);
  readonly hasMore = this._hasMore.asReadonly();
  readonly loading = this._loading.asReadonly();
  /** Where the thread was forked from and what was forked off it; null until it has loaded. */
  readonly lineage = this._lineage.asReadonly();

  private threadId: string | null = null;
  private lineage$: Observable<ThreadLineage> | null = null;
  /** The thread the next older page comes from, and the cursor to ask it with. */
  private next: { chatId: string; cursor: string } | null = null;

  constructor(private readonly deps: ThreadHistoryDeps) {}

  open(threadId: string): void {
    this.close();
    this.threadId = threadId;
    this.refreshLineage();
  }

  close(): void {
    this.threadId = null;
    this.lineage$ = null;
    this._lineage.set(null);
    this._loading.set(false);
    this.setNext(null);
  }

  /** Reads the thread's forks again: one may have been made, renamed or deleted elsewhere. */
  refreshLineage(): void {
    const threadId = this.threadId;
    if (!threadId) return;
    const lineage$ = this.deps.chatService.getLineage(threadId).pipe(shareReplay(1));
    this.lineage$ = lineage$;
    lineage$.subscribe({
      next: lineage => {
        if (this.lineage$ === lineage$) this._lineage.set(lineage);
      },
      error: () => {
        // Best-effort: the thread still reads without its fork links.
      },
    });
  }

  /** The thread's newest page is in: older ones start at its cursor. */
  startFrom(cursor: string | null | undefined): void {
    if (this.threadId) this.advance(this.threadId, cursor);
  }

  loadOlder(): void {
    if (this._loading()) return;
    this.fetch(MESSAGE_LIST_PAGE_SIZE)?.subscribe({ error: () => undefined });
  }

  /**
   * Loads successive older batches of the thread's own messages until `messageId` is in the list,
   * there is nothing older left, or a batch cap is hit. Resolves to whether the message is now
   * loaded. Powers jumping to a bookmark on an older, not-yet-loaded batch.
   *
   * Uses the larger jump batch so a far-back target resolves in a handful of roundtrips instead of
   * dozens of small pages. The cap is on *batches*, not messages, so with a 200-message batch it
   * still reaches thousands of messages back.
   */
  loadUntil(messageId: string, maxBatches = 40): Promise<boolean> {
    const threadId = this.threadId;
    const isLoaded = () => this.deps.messages().some(m => m.id === messageId);
    return new Promise<boolean>(resolve => {
      let remaining = maxBatches;
      const step = (): void => {
        const page = isLoaded() || this.next?.chatId !== threadId || remaining-- <= 0 ? null : this.fetch(MESSAGE_JUMP_PAGE_SIZE);
        if (!page) {
          resolve(isLoaded());
          return;
        }
        page.subscribe({
          next: () => (this.threadId === threadId ? step() : resolve(false)),
          error: () => resolve(isLoaded()),
        });
      };
      step();
    });
  }

  /** The next older page, or null when there is none. */
  private fetch(limit: number): Observable<unknown> | null {
    const threadId = this.threadId;
    const from = this.next;
    if (!threadId || !from) return null;
    this._loading.set(true);
    const { messageService } = this.deps;
    const page$ =
      from.chatId === threadId
        ? messageService.listMessages(threadId, 1, limit, undefined, from.cursor)
        : messageService.listOriginalMessages(threadId, from.chatId, limit, from.cursor);
    return page$.pipe(
      tap(response => {
        if (this.threadId === threadId && this.next === from) this.advance(from.chatId, response.next_cursor);
      }),
      finalize(() => {
        if (this.threadId === threadId) this._loading.set(false);
      }),
    );
  }

  /** Moves on to `cursor` in `chatId`, or, past its first message, into the thread it was forked from. */
  private advance(chatId: string, cursor: string | null | undefined): void {
    this.setNext(cursor ? { chatId, cursor } : null);
    if (cursor) return;
    const threadId = this.threadId;
    const lineage$ = chatId === threadId ? this.lineage$ : this.deps.chatService.getLineage(chatId);
    lineage$?.pipe(take(1)).subscribe({
      next: ({ parent }) => {
        // Another thread, or a page that turned up meanwhile, has its own way on.
        if (this.threadId !== threadId || this.next) return;
        if (parent?.earlier_messages_cursor) this.setNext({ chatId: parent.id, cursor: parent.earlier_messages_cursor });
      },
      error: () => {
        // Best-effort: the list just ends at the thread's own first message.
      },
    });
  }

  private setNext(next: { chatId: string; cursor: string } | null): void {
    this.next = next;
    this._hasMore.set(!!next);
  }
}
