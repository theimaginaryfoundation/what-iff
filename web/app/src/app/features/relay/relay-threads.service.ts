import { Injectable, Signal, computed, inject } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { ChatGroup } from '../../core/models/chat-group.model';
import { Chat, isSandboxed } from '../../core/models/chat.model';
import { ChatGroupService } from '../../core/services/chat-group.service';
import { ChatService } from '../../core/services/chat.service';
import { needsRelayAcknowledgement } from '../discord/discord.service';
import { SharedSandboxLookupService } from '../../core/services/shared-sandbox-lookup.service';

/** The part of a channel's binding (Discord, Slack or Buzz) that says what its thread opens to the channel. */
export interface RelaySandboxBinding {
  chat_id: string;
  /** False for a thread that needs the owner's acknowledgement, one in a shared sandbox included. */
  chat_sandboxed?: boolean;
  /** The owner's acknowledgement. */
  allow_unrestricted: boolean;
}

/** The threads a channel can be connected to, and what each opens to the people in it. Shared by the relay tabs. */
@Injectable({ providedIn: 'root' })
export class RelayThreadsService {
  private readonly chats = inject(ChatService);
  private readonly groups = inject(ChatGroupService);
  private readonly lookup = inject(SharedSandboxLookupService);

  /** A persona's existing threads, once the shared sandboxes they are in are known. */
  async list(personalityId: string): Promise<Chat[]> {
    const page = await firstValueFrom(this.chats.listChatsPage(1, 50, { personality_id: personalityId }));
    const threads = page.results ?? [];
    await this.lookup.loadGroupsOf(threads);
    return threads;
  }

  /** The shared sandbox a listed thread is in; null for none, or when that could not be read. */
  sharedSandboxOf(thread: Pick<Chat, 'group_id'>): ChatGroup | null {
    return this.groups.sharedSandboxOf(thread) ?? null;
  }

  needsAcknowledgement(thread: Pick<Chat, 'context_scope' | 'group_id'>): boolean {
    return needsRelayAcknowledgement(thread, this.sharedSandboxOf(thread));
  }

  /** A thread's name in a list to choose from, with what matters for a channel. */
  optionLabel(thread: Chat): string {
    if (!isSandboxed(thread)) return `${thread.name} (not sandboxed)`;
    return `${thread.name} ${this.sharedSandboxOf(thread) ? '(shared sandbox)' : '(sandboxed)'}`;
  }

  /**
   * Finds out which of the threads that need an acknowledgement are in a shared sandbox, which their
   * bindings do not say. Call it in an injection context.
   */
  followBindings(bindings: Signal<readonly RelaySandboxBinding[]>): void {
    this.lookup.follow(
      computed(() =>
        bindings()
          .filter(b => b.chat_sandboxed === false)
          .map(b => b.chat_id),
      ),
    );
  }

  /** The shared sandbox a followed binding's thread is in; null for none, or when it could not be read. */
  sharedSandboxOfBinding(binding: RelaySandboxBinding): ChatGroup | null {
    return this.lookup.of(binding.chat_id) ?? null;
  }
}
