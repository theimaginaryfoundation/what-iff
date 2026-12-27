import { HttpClient } from '@angular/common/http';
import { Injectable, inject } from '@angular/core';
import { Observable } from 'rxjs';

import { environment } from '../../../environments/environment';
import { ChatGroup } from '../../core/models/chat-group.model';
import { Chat, isSandboxed } from '../../core/models/chat.model';
import { relayAvailability } from '../relay/relay-availability';
import { RELAY_EMPTY_ALLOW_NOTE } from '../relay/relay-copy';
import { RelayIdKind } from '../relay/relay-id-chips.component';

/** Discord relay. Shapes mirror internal/models/discord.go. */

export type DiscordBotStatus = 'active' | 'invalid_token' | 'intent_disabled' | 'disabled';
export type DiscordBindingStatus = 'active' | 'broken';
/** A server channel, or the bot's DMs with its owner (linked with a code, see DiscordDmLink). */
export type DiscordBindingKind = 'channel' | 'dm';

export interface DiscordBot {
  id: string;
  personality_id: string;
  application_id: string;
  bot_user_id: string;
  bot_username: string;
  message_content: boolean;
  status: DiscordBotStatus;
  last_error?: string | null;
  /** When the pending DM link code stops working; absent when no link is pending. */
  dm_link_expires_at?: string | null;
  created_at: string;
  updated_at: string;
  invite_url: string;
}

export interface DiscordBinding {
  id: string;
  bot_id: string;
  chat_id: string;
  kind: DiscordBindingKind;
  /** Empty for a dm binding. */
  guild_id: string;
  channel_id: string;
  guild_name: string;
  channel_name: string;
  inbound_enabled: boolean;
  allow_user_ids: string[];
  deny_user_ids: string[];
  /** Whether other bots (other personas' among them) may start turns, within the relay's loop guard. */
  answer_agents: boolean;
  /** The persona may post here from its other threads without asking, though this one is sandboxed. */
  post_without_asking: boolean;
  /** Whether naming the bot (username, server nickname or persona's name) starts a turn, like a tag. Needs Message Content. */
  answer_name: boolean;
  /** Whether the bot joins conversations without being tagged, when the simple background model decides it has something to add. Needs Message Content. */
  listen: boolean;
  /** How many of those decisions the channel may use a day (UTC), 1 to MAX_LISTEN_DAILY_CHECKS. */
  listen_daily_checks: number;
  /**
   * The owner's acknowledgement that the bound thread is not sandboxed on its own: anyone allowed to
   * tag the bot can use what it reads. Without it the relay answers only threads that are.
   */
  allow_unrestricted: boolean;
  /**
   * Whether the bound thread is sandboxed on its own right now (computed by the API; absent when
   * unknown). False for one in a shared sandbox too, which needs the acknowledgement as well.
   */
  chat_sandboxed?: boolean;
  status: DiscordBindingStatus;
  last_error?: string | null;
  last_activity_at?: string | null;
  created_at: string;
  updated_at: string;
}

/** A started DM link: the owner sends the code to the bot in a Discord DM before it expires. */
export interface DiscordDmLink {
  code: string;
  expires_at: string;
}

export interface DiscordMessageLink {
  id: string;
  binding_id: string;
  direction: 'inbound' | 'outbound';
  chat_message_id?: string | null;
  discord_channel_id: string;
  posted_message_ids: string[];
  author_id?: string;
  author_name?: string;
  status: 'received' | 'pending' | 'sent' | 'failed';
  error?: string | null;
  created_at: string;
}

export interface DiscordChatState {
  bindings: DiscordBinding[];
  pending_binding_ids: string[];
  links: DiscordMessageLink[];
}

export interface DiscordGuild {
  id: string;
  name: string;
}

export interface DiscordChannel {
  id: string;
  name: string;
}

export interface CreateDiscordBindingRequest {
  bot_id: string;
  guild_id: string;
  guild_name: string;
  channel_id: string;
  channel_name: string;
  chat_id?: string | null;
  inbound_enabled?: boolean;
  allow_user_ids?: string[];
  deny_user_ids?: string[];
  /** Required to bind an existing thread that is not sandboxed on its own. */
  allow_unrestricted?: boolean;
}

export interface UpdateDiscordBindingRequest {
  chat_id?: string;
  inbound_enabled?: boolean;
  allow_user_ids?: string[];
  deny_user_ids?: string[];
  answer_agents?: boolean;
  post_without_asking?: boolean;
  answer_name?: boolean;
  listen?: boolean;
  listen_daily_checks?: number;
  /** Acknowledge (true) or withdraw (false) that the bound thread is not sandboxed on its own. */
  allow_unrestricted?: boolean;
  reactivate?: boolean;
}

/** The most listening decisions a channel may use a day (the API's limit). */
export const MAX_LISTEN_DAILY_CHECKS = 500;

/** What anyone allowed to tag the bot gets from a thread that is not sandboxed; shown wherever it is acknowledged. */
export const UNRESTRICTED_WARNING =
  'Anyone allowed to tag the bot can use what this thread reads: your name, memories, other conversations, files, scratchpad and tools.';

/** The note shown while a binding's allow list is empty. */
export const EMPTY_ALLOW_NOTE = RELAY_EMPTY_ALLOW_NOTE;

/** Discord user ids in the allow and deny chips: numbers only (Copy User ID, with Developer Mode on). */
export const DISCORD_USER_IDS: RelayIdKind = {
  parse: entry => (/^\d+$/.test(entry) ? entry : null),
  invalid: 'Discord user ids are numbers only (Copy User ID, with Developer Mode on).',
  inputMode: 'numeric',
};

/**
 * Whether a thread needs the owner's acknowledgement to be driven from Discord, Slack or Buzz: any
 * that is not sandboxed (an unset scope means not sandboxed), and one in a shared sandbox, whose notes
 * its other threads go by (ADR 0x069). Mirrors relaykit.RelayThreadOpenWithoutAcknowledgement.
 */
export function needsRelayAcknowledgement(thread: Pick<Chat, 'context_scope'>, sharedSandbox: ChatGroup | null): boolean {
  return !isSandboxed(thread) || sharedSandbox !== null;
}

/** "#general · Home" for a binding; "Direct messages" for the owner's DMs. */
export function bindingLabel(
  b: Pick<DiscordBinding, 'channel_name' | 'channel_id' | 'guild_name'> & Partial<Pick<DiscordBinding, 'kind'>>,
): string {
  if (b.kind === 'dm') return 'Direct messages';
  const channel = `#${b.channel_name || b.channel_id}`;
  return b.guild_name ? `${channel} · ${b.guild_name}` : channel;
}

/** API client for /api/discord (internal/discordplugin). */
@Injectable({ providedIn: 'root' })
export class DiscordService {
  private readonly http = inject(HttpClient);
  private readonly base = `${environment.apiUrl}/discord`;
  private availability$: Observable<boolean> | null = null;

  /**
   * Whether the server runs the relay. An operator can switch it off
   * (DISCORD_RELAY_ENABLED=false), and then /api/discord is not routed: a 404
   * here means off. Any other outcome means on (an error then shows where the
   * user can see it). Asked once per session.
   */
  available(): Observable<boolean> {
    if (!this.availability$) {
      this.availability$ = relayAvailability(this.http, `${this.base}/bindings`);
    }
    return this.availability$;
  }

  listBots(): Observable<DiscordBot[]> {
    return this.http.get<DiscordBot[]>(`${this.base}/bots`);
  }

  addBot(personalityId: string, token: string): Observable<DiscordBot> {
    return this.http.post<DiscordBot>(`${this.base}/bots`, { personality_id: personalityId, token });
  }

  updateBot(id: string, body: { token?: string; refresh?: boolean; enabled?: boolean }): Observable<DiscordBot> {
    return this.http.patch<DiscordBot>(`${this.base}/bots/${id}`, body);
  }

  removeBot(id: string): Observable<void> {
    return this.http.delete<void>(`${this.base}/bots/${id}`);
  }

  syncProfile(id: string): Observable<{ bot: DiscordBot; avatar_synced: boolean }> {
    return this.http.post<{ bot: DiscordBot; avatar_synced: boolean }>(`${this.base}/bots/${id}/sync-profile`, {});
  }

  /** Starts linking the owner's DMs with the bot; starting again replaces an earlier code. */
  startDmLink(botId: string): Observable<DiscordDmLink> {
    return this.http.post<DiscordDmLink>(`${this.base}/bots/${botId}/dm-link`, {});
  }

  listGuilds(botId: string): Observable<DiscordGuild[]> {
    return this.http.get<DiscordGuild[]>(`${this.base}/bots/${botId}/guilds`);
  }

  listChannels(botId: string, guildId: string): Observable<DiscordChannel[]> {
    return this.http.get<DiscordChannel[]>(`${this.base}/bots/${botId}/guilds/${guildId}/channels`);
  }

  listBindings(): Observable<DiscordBinding[]> {
    return this.http.get<DiscordBinding[]>(`${this.base}/bindings`);
  }

  addBinding(body: CreateDiscordBindingRequest): Observable<DiscordBinding> {
    return this.http.post<DiscordBinding>(`${this.base}/bindings`, body);
  }

  updateBinding(id: string, body: UpdateDiscordBindingRequest): Observable<DiscordBinding> {
    return this.http.patch<DiscordBinding>(`${this.base}/bindings/${id}`, body);
  }

  removeBinding(id: string): Observable<void> {
    return this.http.delete<void>(`${this.base}/bindings/${id}`);
  }

  chatState(chatId: string): Observable<DiscordChatState> {
    return this.http.get<DiscordChatState>(`${this.base}/chats/${chatId}`);
  }

  setPostNextReply(chatId: string, bindingId: string, on: boolean): Observable<void> {
    const url = `${this.base}/chats/${chatId}/pending/${bindingId}`;
    return on ? this.http.put<void>(url, {}) : this.http.delete<void>(url);
  }
}
