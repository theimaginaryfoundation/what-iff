import { Injectable, computed, inject } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { Chat } from '../../../core/models/chat.model';
import { ChatService } from '../../../core/services/chat.service';
import { StarterOnboardingService } from '../../../core/services/starter-onboarding.service';
import { UserPreferencesService } from '../../../core/services/user-preferences.service';
import { INTRO_CHAT_NAME, INTRO_STARTERS, StarterPrompt } from './intro-starters';

/**
 * Drops a brand-new account straight into a chat with its starter (guide) personality.
 *
 * New-account onboarding (ADR 0x057) installs the starter personality the account chose and
 * records it on the account's preferences (`starter_personality_id`). When such an account opens /chat with no
 * thread to return to and has no threads at all, this opens one with the guide, so the first
 * thing a new person sees is a conversation rather than a setup screen. Accounts without a
 * starter (deployments that install none, older accounts) keep the usual flow.
 */
@Injectable({ providedIn: 'root' })
export class IntroChatService {
  private readonly chatService = inject(ChatService);
  private readonly preferences = inject(UserPreferencesService);
  private readonly onboarding = inject(StarterOnboardingService);
  private startersRequested = false;

  /** The intro thread's chips: the chosen starter's (from the onboarding catalogue), else the generic set. */
  readonly starters = computed<readonly StarterPrompt[]>(() => {
    const chosen = this.onboarding.state()?.starters;
    return chosen?.length ? chosen : INTRO_STARTERS;
  });

  /**
   * Reads the chosen starter's chips once, if a choice made in this session has not already. A
   * cached "pending" state is read again: the choice may have been made in another tab while
   * this one still showed the chooser.
   */
  loadStarters(): void {
    const known = this.onboarding.state();
    if (this.startersRequested || (known && known.status !== 'pending')) return;
    this.startersRequested = true;
    this.onboarding.load().subscribe(state => {
      // Not read this time: ask again on the next visit.
      if (state.unreachable) this.startersRequested = false;
    });
  }

  /** Starters already tried in this app session, so a failure is not retried on every visit. */
  private readonly tried = new Set<string>();
  private inFlight: Promise<Chat | null> | null = null;

  /**
   * Opens the intro thread when the account should get one, or resolves null. Never rejects:
   * anything going wrong just leaves the person on the normal empty /chat.
   * `afterChoice` is for the moment a starter has just been chosen: an account that already has
   * threads (it came back through the personalities page's "add" card) still gets one with it.
   */
  openIntroChat(options: { afterChoice?: boolean } = {}): Promise<Chat | null> {
    this.inFlight ??= this.resolve(options.afterChoice ?? false).finally(() => {
      this.inFlight = null;
    });
    return this.inFlight;
  }

  /** Whether the thread is with the account's starter personality, so the intro starters apply. */
  isIntroThread(chat: Pick<Chat, 'personality_id'> | null | undefined, starterPersonalityId: string | null | undefined): boolean {
    return !!chat?.personality_id && !!starterPersonalityId && chat.personality_id === starterPersonalityId;
  }

  private async resolve(afterChoice: boolean): Promise<Chat | null> {
    try {
      const prefs = await firstValueFrom(this.preferences.getUserPreferences());
      const starterId = prefs?.starter_personality_id?.trim();
      if (!starterId || this.tried.has(starterId)) {
        return null;
      }
      this.tried.add(starterId);
      if (!afterChoice) {
        const page = await firstValueFrom(this.chatService.listChatsPage(1, 1));
        const existing = page?.total_count ?? page?.results?.length ?? 0;
        if (existing > 0) {
          return null;
        }
      }
      // Another tab, or this page before a reload, may already be creating it: the thread list
      // above cannot show a thread whose create has not landed yet.
      if (!this.claimCreation(starterId)) {
        return null;
      }
      // Fails (and so falls back to the normal page) when the starter has since been deleted.
      return await firstValueFrom(this.chatService.createChat({ name: INTRO_CHAT_NAME, personality_id: starterId }));
    } catch (error) {
      console.warn('Could not open the intro chat', error);
      return null;
    }
  }

  /**
   * A short cross-tab lease on creating the intro thread for this starter, so two tabs (or a
   * reload while the create is in flight) cannot each create one. It expires, so it does not
   * change what happens later (an account that deletes every thread still gets a fresh one).
   * Without storage it always claims.
   */
  private claimCreation(starterId: string): boolean {
    const key = `${INTRO_CLAIM_KEY_PREFIX}${starterId}`;
    try {
      const storage = globalThis.localStorage;
      if (!storage) return true;
      const claimedAt = Number(storage.getItem(key));
      const now = Date.now();
      if (claimedAt > 0 && now - claimedAt >= 0 && now - claimedAt < INTRO_CLAIM_TTL_MS) {
        return false;
      }
      storage.setItem(key, String(now));
    } catch {
      // Storage unavailable (private mode, quota): fall back to this tab's own guard.
    }
    return true;
  }
}

const INTRO_CLAIM_KEY_PREFIX = 'introChatClaim:';
/** Long enough to cover a slow create, short enough not to outlive it. */
const INTRO_CLAIM_TTL_MS = 2 * 60 * 1000;
