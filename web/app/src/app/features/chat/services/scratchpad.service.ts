import { Injectable, inject, signal } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { ChatContext } from '../../../core/models/chat.model';
import { ChatService } from '../../../core/services/chat.service';
import { apiErrorMessage } from '../../../core/utils/api-error.helpers';

const SAVE_DEBOUNCE_MS = 500;
const LOST_EDIT_NOTICE = 'Your last scratchpad edit could not be saved before the scratchpad changed.';

/**
 * Which scratchpad a thread shows. The same thread shows another one when it changes personality or
 * leaves its sandbox.
 */
export interface ScratchpadTarget {
  chatId: string;
  personalityId: string | null;
  sandboxed: boolean;
}

@Injectable({ providedIn: 'root' })
export class ScratchpadService {
  private readonly chatService = inject(ChatService);

  readonly loading = signal(false);
  /** False until the text on screen is the thread's stored text: before that there is nothing safe to edit or save. */
  readonly loaded = signal(false);
  readonly status = signal<'idle' | 'saving' | 'saved' | 'error'>('idle');
  readonly error = signal<string | null>(null);
  readonly value = signal('');
  readonly summary = signal('');

  private target: ScratchpadTarget | null = null;
  /** The answer the text was loaded from; it says whose scratchpad a save belongs to. */
  private source: ChatContext | null = null;
  /** The text the server last gave or took, which the edit on screen was made from. */
  private storedText = '';
  private canSave = false;
  private dirty = false;
  private saveTimer: ReturnType<typeof setTimeout> | null = null;
  private saving: Promise<void> | null = null;
  /** Bumped by each load, so only the newest one's answer is shown. */
  private loadToken = 0;
  /** An edit had to be dropped; said once the next scratchpad is on screen. */
  private lostEdit = false;

  /** Shows the scratchpad of `target`, saving an edit still waiting to be saved first. */
  async load(target: ScratchpadTarget | null, canSave: boolean): Promise<void> {
    const token = ++this.loadToken;
    this.loading.set(true);
    // Saved before reading: threads with the same personality share a scratchpad, so the answer
    // would otherwise miss the edit.
    if (this.dirty || this.saving) {
      if (await this.isSafeToSend()) await this.saveNow();
      if (token !== this.loadToken) return;
    }
    const previous = this.target;
    this.target = target;
    this.canSave = canSave;
    if (this.dirty && isSameTarget(previous, target)) {
      // The save failed and the thread still shows this scratchpad: keep the edit and its error.
      this.loading.set(false);
      return;
    }
    if (this.dirty) this.lostEdit = true;
    this.dirty = false;
    this.source = null;
    this.loaded.set(false);
    this.value.set('');
    this.summary.set('');
    this.status.set('idle');
    this.error.set(null);
    if (!target) {
      this.loading.set(false);
      return;
    }

    try {
      const context = await firstValueFrom(this.chatService.getChatContext(target.chatId));
      if (token !== this.loadToken) return;
      this.source = context;
      this.storedText = context.active_scratchpad ?? '';
      this.value.set(this.storedText);
      this.summary.set(context.summary ?? '');
      this.loaded.set(true);
      if (this.lostEdit) this.error.set(LOST_EDIT_NOTICE);
      this.lostEdit = false;
    } catch (error) {
      if (token !== this.loadToken) return;
      this.error.set(apiErrorMessage(error, 'Failed to load scratchpad'));
    }
    this.loading.set(false);
  }

  /** Loads the current thread's scratchpad again, e.g. after a load that failed. */
  async reload(): Promise<void> {
    await this.load(this.target, this.canSave);
  }

  updateDraft(next: string): void {
    this.value.set(next);
    this.dirty = true;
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
    if (!this.target || this.dirty || this.saving) return;
    await this.reload();
  }

  async saveNow(): Promise<void> {
    this.cancelPending();
    // One save at a time, so an older text can never land after a newer one.
    if (this.saving) {
      while (this.saving) await this.saving;
      if (!this.dirty) return;
    }
    const save = this.persist();
    this.saving = save;
    await save;
    this.saving = null;
  }

  private scheduleSave(): void {
    this.cancelPending();
    this.saveTimer = setTimeout(() => {
      this.saveTimer = null;
      void this.saveNow();
    }, SAVE_DEBOUNCE_MS);
  }

  private async persist(): Promise<void> {
    const source = this.source;
    if (!source || !this.canSave) return;

    const text = this.value();
    this.status.set('saving');
    this.error.set(null);
    try {
      await firstValueFrom(
        this.chatService.patchChatContext(source.chat_id, {
          active_scratchpad: text,
          personality_id: source.personality_id,
          context_scope: source.context_scope,
        }),
      );
      this.storedText = text;
      // Text typed while the save was running still has to be saved; its own timer does that.
      if (this.value() === text) this.dirty = false;
      this.status.set(this.dirty ? 'idle' : 'saved');
    } catch (error) {
      this.status.set('error');
      this.error.set(apiErrorMessage(error, 'Failed to save scratchpad'));
    }
  }

  /**
   * An edit whose save failed can be sent much later, after something else (a checkpoint, another
   * device) wrote to the scratchpad. It is sent without being asked for only if that did not happen.
   */
  private async isSafeToSend(): Promise<boolean> {
    if (this.status() !== 'error' || !this.source) return true;
    try {
      const { active_scratchpad: stored = '' } = await firstValueFrom(this.chatService.getChatContext(this.source.chat_id));
      // The edit itself is there when the save arrived but its answer did not.
      return stored === this.storedText || stored === this.value();
    } catch {
      return false;
    }
  }

  private cancelPending(): void {
    if (this.saveTimer) {
      clearTimeout(this.saveTimer);
      this.saveTimer = null;
    }
  }
}

function isSameTarget(a: ScratchpadTarget | null, b: ScratchpadTarget | null): boolean {
  return a?.chatId === b?.chatId && a?.personalityId === b?.personalityId && a?.sandboxed === b?.sandboxed;
}
