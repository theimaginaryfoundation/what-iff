import { HttpClient } from '@angular/common/http';
import { Injectable, computed, inject, signal } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { environment } from '../../../../environments/environment';
import {
  SandboxDoor,
  SandboxDoorItem,
  SandboxDoorPreview,
  SandboxDoorRuling,
  SandboxDoorSettings,
} from '../../../core/models/sandbox-door.model';

/** The door of the sandboxed thread that is open in the chat (ADR 0x067), or null where there is none. */
@Injectable({ providedIn: 'root' })
export class ThreadDoorService {
  private readonly http = inject(HttpClient);

  private readonly _door = signal<SandboxDoor | null>(null);
  private readonly _failed = signal(false);
  private chatId: string | null = null;
  /** Counts what may have changed the door, so that a load which began before it cannot undo it on screen. */
  private changes = 0;

  /** Null while it is not known, too: that is not the same as a closed door. */
  readonly door = this._door.asReadonly();
  /** The last load failed. */
  readonly failed = this._failed.asReadonly();
  readonly waiting = computed(() => (this._door()?.items ?? []).filter(i => i.status === 'waiting'));
  readonly decided = computed(() => (this._door()?.items ?? []).filter(i => i.status === 'let_in' || i.status === 'kept_out'));
  readonly held = computed(() => (this._door()?.items ?? []).filter(i => i.status === 'held'));

  /** Loads the thread's door; null clears it. A failed load leaves what is shown for the same thread. */
  async load(chatId: string | null): Promise<void> {
    if (chatId !== this.chatId) this._door.set(null);
    this.chatId = chatId;
    this._failed.set(false);
    if (!chatId) return;
    const change = ++this.changes;
    try {
      const door = await firstValueFrom(this.http.get<SandboxDoor>(this.url(chatId)));
      if (change === this.changes) this.show(chatId, door);
    } catch (error) {
      if (chatId === this.chatId) this._failed.set(true);
      throw error;
    }
  }

  /** Loads the thread's door again, unless the person moved to another thread meanwhile. */
  async refresh(chatId: string): Promise<void> {
    if (chatId === this.chatId) await this.load(chatId);
  }

  async save(chatId: string, settings: SandboxDoorSettings, rulings: SandboxDoorRuling[] = []): Promise<void> {
    this.show(chatId, await firstValueFrom(this.http.put<SandboxDoor>(this.url(chatId), { ...settings, rulings })));
  }

  /** Tries a rule on the account's latest memories. Nothing is saved and nothing comes in. */
  async preview(chatId: string, settings: Omit<SandboxDoorSettings, 'open'>): Promise<SandboxDoorPreview> {
    return firstValueFrom(this.http.post<SandboxDoorPreview>(`${this.url(chatId)}/preview`, settings));
  }

  /** Saves the owner's answer about a memory at the door. */
  async decide(chatId: string, item: SandboxDoorItem, allow: boolean): Promise<void> {
    const saved = await firstValueFrom(
      this.http.put<SandboxDoorItem>(`${this.url(chatId)}/items/${item.id}`, { content: item.content, allow }),
    );
    this.changeItems(chatId, items => items.map(i => (i.id === saved.id ? saved : i)));
  }

  /** Takes an answer back: the rule decides about that memory again. */
  async forget(chatId: string, item: SandboxDoorItem): Promise<void> {
    await firstValueFrom(this.http.delete<void>(`${this.url(chatId)}/items/${item.id}`));
    this.changeItems(chatId, items => items.filter(i => i.id !== item.id));
  }

  private url(chatId: string): string {
    return `${environment.apiUrl}/chat/${chatId}/sandbox-door`;
  }

  private changeItems(chatId: string, change: (items: SandboxDoorItem[]) => SandboxDoorItem[]): void {
    const door = this._door();
    if (door) this.show(chatId, { ...door, items: change(door.items) });
  }

  /** Ignores an answer that arrives after the person moved to another thread. */
  private show(chatId: string, door: SandboxDoor): void {
    if (chatId !== this.chatId) return;
    this.changes++;
    this._door.set(door);
  }
}
