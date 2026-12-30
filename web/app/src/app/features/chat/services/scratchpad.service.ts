import { HttpErrorResponse } from '@angular/common/http';
import { Injectable, inject, signal } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { ChatContext } from '../../../core/models/chat.model';
import { ChatService } from '../../../core/services/chat.service';
import { apiErrorMessage } from '../../../core/utils/api-error.helpers';

const SAVE_DEBOUNCE_MS = 500;
const LOST_EDIT_NOTICE = 'Your last scratchpad edit could not be saved before the scratchpad changed.';

/**
 * Which scratchpad a thread shows. The same thread shows another one when it changes personality,
 * leaves its sandbox, or loses the shared sandbox it was in.
 */
export interface ScratchpadTarget {
  chatId: string;
  personalityId: string | null;
  sandboxed: boolean;
  /** The shared sandbox the thread is in, whose threads write to one scratchpad; null for none. */
  groupId: string | null;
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
  /**
   * The last save was refused because the notes changed since the edit was made from them. The typed
   * text stays, unsaved, until the person has {@link showStored} replace it.
   */
  readonly conflict = signal(false);

  private target: ScratchpadTarget | null = null;
  /** The answer the text was loaded from; it says whose scratchpad a save belongs to. */
  private source: ChatContext | null = null;
  /** The text the server last gave or took, which the edit on screen was made from (`edited_from`). */
  private storedText = '';
  /** What a save of sandbox notes sent when no answer came: it may be stored by now or not. Null when every save was answered. */
  private unansweredText: string | null = null;
  private canSave = false;
  private dirty = false;
  private saveTimer: ReturnType<typeof setTimeout> | null = null;
  private saving: Promise<void> | null = null;
  /** Bumped by each load, so only the newest one's answer is shown. */
  private loadToken = 0;
  /** Bumped by whatever makes a quiet re-read's answer older than what is on screen. */
  private rereadToken = 0;
  /** An edit had to be dropped; said once the next scratchpad is on screen. */
  private lostEdit = false;

  /** Shows the scratchpad of `target`, saving an edit still waiting to be saved first. */
  async load(target: ScratchpadTarget | null, canSave: boolean): Promise<void> {
    const token = ++this.loadToken;
    this.rereadToken++;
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
    this.conflict.set(false);
    if (!target) {
      this.loading.set(false);
      return;
    }

    try {
      const context = await firstValueFrom(this.chatService.getChatContext(target.chatId));
      if (token !== this.loadToken) return;
      this.show(context);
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
    this.rereadToken++;
    if (this.conflict()) return;
    this.status.set('idle');
    this.error.set(null);
    this.scheduleSave();
  }

  /**
   * Reads the scratchpad and summary again, because the agent or another thread may have changed them.
   * What is on screen stays there meanwhile, and stays for good when the person has unsaved text or
   * starts typing before the answer comes.
   */
  async refresh(): Promise<void> {
    if (!this.target || this.dirty || this.saving) return;
    if (!this.loaded()) return this.reload();
    const token = ++this.rereadToken;
    try {
      const context = await firstValueFrom(this.chatService.getChatContext(this.target.chatId));
      if (token === this.rereadToken) this.show(context);
    } catch {
      // Nobody asked for this read, and the notes on screen are still the last ones known.
    }
  }

  /** After a {@link conflict}: shows the notes as they are stored now. What was typed is gone once they are here. */
  async showStored(): Promise<void> {
    if (!this.target || !this.conflict()) return;
    const token = ++this.rereadToken;
    try {
      const context = await firstValueFrom(this.chatService.getChatContext(this.target.chatId));
      if (token !== this.rereadToken) return;
      this.dirty = false;
      this.conflict.set(false);
      this.error.set(null);
      this.status.set('idle');
      this.show(context);
    } catch (error) {
      if (token === this.rereadToken) this.error.set(apiErrorMessage(error, 'Failed to load scratchpad'));
    }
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

  private show(context: ChatContext): void {
    const text = context.active_scratchpad ?? '';
    this.source = context;
    this.storedText = text;
    this.unansweredText = null;
    this.summary.set(context.summary ?? '');
    if (this.value() === text) return;
    this.value.set(text);
    this.status.set('idle');
  }

  private async persist(): Promise<void> {
    const source = this.source;
    // A refused save would only be refused again: the edit is still made from the old notes.
    if (!source || !this.canSave || this.conflict()) return;
    this.error.set(null);
    if (!this.dirty) {
      // Nothing was typed, so what is stored is this text or something newer.
      this.status.set('saved');
      return;
    }

    const text = this.value();
    this.rereadToken++;
    this.status.set('saving');
    try {
      const answer = await (isSandboxScratchpad(source) ? this.sendToSandbox(source, text) : this.send(source, text));
      if (this.value() === text) {
        this.dirty = false;
        // With the notes other threads added while this was typed.
        this.storedText = answer.active_scratchpad ?? text;
        this.value.set(this.storedText);
        this.status.set('saved');
      } else {
        // Text typed while the save was running still has to be saved; its own timer does that. It was
        // typed after `text`, not after notes the server added to it, which the next save keeps again.
        this.storedText = text;
        this.status.set('idle');
      }
    } catch (error) {
      this.status.set('error');
      this.error.set(apiErrorMessage(error, 'Failed to save scratchpad'));
      if (isConflict(error)) {
        this.conflict.set(true);
        this.cancelPending();
      }
    }
  }

  private send(source: ChatContext, text: string, editedFrom?: string): Promise<ChatContext> {
    return firstValueFrom(
      this.chatService.patchChatContext(source.chat_id, {
        active_scratchpad: text,
        personality_id: source.personality_id,
        context_scope: source.context_scope,
        ...(editedFrom !== undefined && { edited_from: editedFrom }),
      }),
    );
  }

  /**
   * In a sandbox the server refuses an edit of anything but the notes it has, give or take what was added
   * to them. After a save without an answer they may be the text it sent, so they are read before the next
   * one says what it was made from. When they could come from either text it is the longer one: the other
   * is only its beginning, and the rest would count as added by someone else.
   */
  private async sendToSandbox(source: ChatContext, text: string): Promise<ChatContext> {
    if (this.unansweredText !== null) {
      const { active_scratchpad: stored } = await firstValueFrom(this.chatService.getChatContext(source.chat_id));
      const candidates = [this.storedText, this.unansweredText].filter(made => isSameOrAddedTo(stored ?? '', made));
      candidates.sort((a, b) => withoutBlankEnd(b).length - withoutBlankEnd(a).length);
      if (candidates.length > 0) this.storedText = candidates[0];
    }
    this.unansweredText = text;
    try {
      const answer = await this.send(source, text, this.storedText);
      this.unansweredText = null;
      return answer;
    } catch (error) {
      if (isRefusal(error)) this.unansweredText = null;
      throw error;
    }
  }

  /**
   * An edit whose save failed can be sent much later, after something else (a checkpoint, another
   * device) wrote to the scratchpad. It is sent without being asked for only if that did not happen.
   * In a sandbox the server decides: it keeps notes added meanwhile and refuses anything else.
   */
  private async isSafeToSend(): Promise<boolean> {
    if (this.status() !== 'error' || !this.source || isSandboxScratchpad(this.source)) return true;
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
  return a?.chatId === b?.chatId && a?.personalityId === b?.personalityId && a?.sandboxed === b?.sandboxed && a?.groupId === b?.groupId;
}

function isSandboxScratchpad(context: ChatContext): boolean {
  return context.context_scope === 'sandbox';
}

/**
 * Whether `stored` is `text`, or `text` with notes added after it, blank ends aside: the server's own rule
 * for keeping them (`notesAddedSince` in internal/datastore/personality_scratchpad.go).
 */
function isSameOrAddedTo(stored: string, text: string): boolean {
  const start = withoutBlankEnd(text);
  const added = stored.slice(start.length);
  return stored.startsWith(start) && (start === '' || added.trim() === '' || /^\r?\n/.test(added));
}

function withoutBlankEnd(text: string): string {
  return text.replace(/[ \t\r\n]+$/, '');
}

/** The HTTP status of a failed request, 0 when no answer came. ChatService keeps the response as the cause. */
function statusOf(error: unknown): number {
  return error instanceof Error && error.cause instanceof HttpErrorResponse ? error.cause.status : 0;
}

/** Whether the server answered that it did not save. */
function isRefusal(error: unknown): boolean {
  const status = statusOf(error);
  return status >= 400 && status < 500;
}

/** Whether the server refused a save because of what is stored now. */
function isConflict(error: unknown): boolean {
  return statusOf(error) === 409;
}
