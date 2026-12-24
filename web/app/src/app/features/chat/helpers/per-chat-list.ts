import { signal } from '@angular/core';

/**
 * A list kept separately for each chat, such as the files waiting in a chat's composer: what is added
 * in one thread stays there when the person opens another. Lives as long as its owner.
 */
export class PerChatList<T> {
  private readonly byChat = signal<ReadonlyMap<string, readonly T[]>>(new Map());
  private readonly empty: readonly T[] = [];

  /** The chat's list; empty when there is no chat. Reactive when read in a template, computed or effect. */
  for(chatId: string | null | undefined): readonly T[] {
    return (chatId && this.byChat().get(chatId)) || this.empty;
  }

  update(chatId: string, change: (current: readonly T[]) => readonly T[]): void {
    this.byChat.update(all => {
      const next = new Map(all);
      const list = change(all.get(chatId) ?? this.empty);
      if (list.length > 0) next.set(chatId, list);
      else next.delete(chatId);
      return next;
    });
  }
}
