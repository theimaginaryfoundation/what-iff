import { Injectable, inject, signal } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { ChatService } from '../../../core/services/chat.service';
import { apiErrorMessage } from '../../../core/utils/api-error.helpers';

const SAVE_DEBOUNCE_MS = 500;

@Injectable({ providedIn: 'root' })
export class ScratchpadService {
  private readonly chatService = inject(ChatService);

  readonly loading = signal(false);
  readonly status = signal<'idle' | 'saving' | 'saved' | 'error'>('idle');
  readonly error = signal<string | null>(null);
  readonly value = signal('');
  readonly summary = signal('');

  /**
   * The chat being shown and whether its text has edits no save has picked up. Replaced when
   * another chat is opened, so a save that finishes later can tell its chat is gone.
   */
  private opened: { readonly chatId: string | null; dirty: boolean } = { chatId: null, dirty: false };
  private canSave = false;
  private saveTimer: ReturnType<typeof setTimeout> | null = null;
  /** The last save still on its way to the server, or null. */
  private inFlight: Promise<void> | null = null;

  async load(chatId: string | null, canSave: boolean): Promise<void> {
    // Text typed inside the debounce belongs to the chat shown until now: save it before moving on.
    this.cancelPending();
    if (this.opened.dirty) void this.persist();
    if (chatId !== this.opened.chatId) this.opened = { chatId, dirty: false };
    const opened = this.opened;
    this.canSave = canSave;
    this.status.set('idle');
    this.error.set(null);
    if (!chatId) {
      this.value.set('');
      this.summary.set('');
      return;
    }

    this.loading.set(true);
    try {
      // The next chat can share this scratchpad (same personality), so read it after the save.
      if (this.inFlight) await this.inFlight;
      if (this.opened !== opened) return;
      // The save failed: its error is showing and the text is only here, so keep it.
      if (opened.dirty) return;
      const context = await firstValueFrom(this.chatService.getChatContext(chatId));
      if (this.opened !== opened) return;
      this.value.set(context.active_scratchpad ?? '');
      this.summary.set(context.summary ?? '');
      opened.dirty = false;
    } catch (error) {
      if (this.opened !== opened) return;
      this.error.set(apiErrorMessage(error, 'Failed to load scratchpad'));
    } finally {
      if (this.opened === opened) {
        this.loading.set(false);
      }
    }
  }

  updateDraft(next: string): void {
    this.value.set(next);
    this.opened.dirty = true;
    this.status.set('idle');
    this.error.set(null);
    this.scheduleSave();
  }

  /**
   * Re-pull server context after a background checkpoint updated the scratchpad/summary.
   * Skips when the user has unsaved local edits or a save is in flight so we never
   * clobber in-progress input.
   */
  async refresh(): Promise<void> {
    if (!this.opened.chatId || this.opened.dirty || this.status() === 'saving') return;
    await this.load(this.opened.chatId, this.canSave);
  }

  async saveNow(): Promise<void> {
    this.cancelPending();
    await this.persist();
  }

  dispose(): void {
    this.cancelPending();
  }

  private scheduleSave(): void {
    this.cancelPending();
    this.saveTimer = setTimeout(() => {
      this.saveTimer = null;
      void this.persist();
    }, SAVE_DEBOUNCE_MS);
  }

  /** Saves the text as it is now. Saves go out one at a time, so an older one never lands last. */
  private async persist(): Promise<void> {
    const opened = this.opened;
    if (!opened.chatId || !this.canSave) return;

    const text = this.value();
    // Cleared as the save starts, so typing during it marks the text dirty again.
    opened.dirty = false;
    this.status.set('saving');
    this.error.set(null);
    const save = this.sendSave(opened, opened.chatId, text, this.inFlight);
    this.inFlight = save;
    await save;
    if (this.inFlight === save) this.inFlight = null;
  }

  private async sendSave(opened: { dirty: boolean }, chatId: string, text: string, previous: Promise<void> | null): Promise<void> {
    if (previous) await previous;
    try {
      await firstValueFrom(this.chatService.patchChatContext(chatId, { active_scratchpad: text }));
      if (this.opened !== opened || opened.dirty) return;
      this.status.set('saved');
    } catch (error) {
      if (this.opened !== opened) {
        this.error.set('Your last change to the scratchpad in the previous thread could not be saved.');
        return;
      }
      opened.dirty = true;
      this.status.set('error');
      this.error.set(apiErrorMessage(error, 'Failed to save scratchpad'));
    }
  }

  private cancelPending(): void {
    if (this.saveTimer) {
      clearTimeout(this.saveTimer);
      this.saveTimer = null;
    }
  }
}
