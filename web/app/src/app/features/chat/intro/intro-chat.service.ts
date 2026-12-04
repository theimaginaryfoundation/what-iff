import { Injectable, inject } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { Chat } from '../../../core/models/chat.model';
import { ChatService } from '../../../core/services/chat.service';
import { UserPreferencesService } from '../../../core/services/user-preferences.service';
import { INTRO_CHAT_NAME } from './intro-starters';

/**
 * Drops a brand-new account straight into a chat with its starter (guide) personality.
 *
 * New-account onboarding on the server may install a starter personality and record it on the
 * account's preferences (`starter_personality_id`). When such an account opens /chat with no
 * thread to return to and has no threads at all, this opens one with the guide, so the first
 * thing a new person sees is a conversation rather than a setup screen. Accounts without a
 * starter (deployments that install none, older accounts) keep the usual flow.
 */
@Injectable({ providedIn: 'root' })
export class IntroChatService {
  private readonly chatService = inject(ChatService);
  private readonly preferences = inject(UserPreferencesService);

  /** Starters already tried in this app session, so a failure is not retried on every visit. */
  private readonly tried = new Set<string>();
  private inFlight: Promise<Chat | null> | null = null;

  /**
   * Opens the intro thread when the account should get one, or resolves null. Never rejects:
   * anything going wrong just leaves the person on the normal empty /chat.
   */
  openIntroChat(): Promise<Chat | null> {
    this.inFlight ??= this.resolve().finally(() => {
      this.inFlight = null;
    });
    return this.inFlight;
  }

  /** Whether the thread is with the account's starter personality, so the intro starters apply. */
  isIntroThread(chat: Pick<Chat, 'personality_id'> | null | undefined, starterPersonalityId: string | null | undefined): boolean {
    return !!chat?.personality_id && !!starterPersonalityId && chat.personality_id === starterPersonalityId;
  }

  private async resolve(): Promise<Chat | null> {
    try {
      const prefs = await firstValueFrom(this.preferences.getUserPreferences());
      const starterId = prefs?.starter_personality_id?.trim();
      if (!starterId || this.tried.has(starterId)) {
        return null;
      }
      this.tried.add(starterId);
      const page = await firstValueFrom(this.chatService.listChatsPage(1, 1));
      const existing = page?.total_count ?? page?.results?.length ?? 0;
      if (existing > 0) {
        return null;
      }
      // Fails (and so falls back to the normal page) when the starter has since been deleted.
      return await firstValueFrom(this.chatService.createChat({ name: INTRO_CHAT_NAME, personality_id: starterId }));
    } catch (error) {
      console.warn('Could not open the intro chat', error);
      return null;
    }
  }
}
