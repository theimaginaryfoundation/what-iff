/**
 * Placeholder name a thread gets when it is created without one; the agent replaces it with a
 * generated name after the first reply. Keep in sync with `defaultChatName` in internal/agent/message.go.
 */
export const DEFAULT_THREAD_NAME = 'New thread';
import { ContextDepth, ContextDepthUpdate } from './context-depth.model';
import { AgentLoop, AgentLoopUpdate, ReasoningEffort, ReasoningEffortUpdate } from './turn-settings.model';

/** How much of the account a thread may read; see `Chat.context_scope`. */
export type ContextScope = 'account' | 'sandbox';

/** Whether a thread is sandboxed: the one check every sandbox rule in the UI asks. */
export function isSandboxed(chat: Pick<Chat, 'context_scope'> | null | undefined): boolean {
  return chat?.context_scope === 'sandbox';
}

export interface Chat {
  /** Whether this chat's replies are read aloud as they arrive; null follows the personality (ADR 0x052). */
  voice_autoplay?: boolean | null;
  id: string;
  user_id: string;
  name: string;
  unread_count?: number;
  last_message_time?: string;
  model_id?: string;
  model_name?: string;
  personality_id?: string;
  personality_name?: string;
  disabled_tools?: string[];
  tags?: string[];
  is_favorite?: boolean;
  /** When true, thread is in the archive (hidden from default lists). */
  archived?: boolean;
  /** UUID of the effective mood currently used for generation. */
  active_mood_id?: string | null;
  /** True when chat mood policy is Auto; false when manually pinned. */
  is_auto_mood?: boolean;
  /**
   * Lazy-summarization lifecycle for imported threads:
   * '' (none) | 'pending' | 'processing' | 'ready' | 'failed'. Set when an imported thread is
   * opened for the first time after being restored (unarchived); its summary is then generated in the background.
   */
  rehydration_state?: string;
  /**
   * How much of the account the thread may read. `sandbox`: it can't read anything outside itself
   * (no memories made elsewhere, other conversations, scratchpad, or account-wide
   * files/jobs/skills/personalities), only files uploaded to it, and it starts with its heavier
   * tools off and no connectors. Chosen when the thread is created; a thread can leave the sandbox
   * later, never enter one. Absent on older responses = `account`.
   */
  context_scope?: ContextScope;
  /**
   * The thread's own reasoning effort (ADR 0x026), which wins over an active mode's (what-iff#764).
   * Null when the thread sets none: each turn then uses the active mode's, then its personality's,
   * then the account default (none of those in a sandboxed thread). An agent job's overrides
   * everything. See `resolveEffectiveTurnSettings`.
   */
  reasoning_effort?: ReasoningEffort | null;
  /** The thread's own agent loop, resolved like `reasoning_effort`. Null when the thread sets none. */
  agent_loop?: AgentLoop | null;
  /** The thread's own context depth (ADR 0x056); null inherits the personality's (not in a sandbox). */
  context_depth?: ContextDepth | null;
  created_at: string;
  updated_at: string;
}

/** A thread's place among its forks (`GET /chat/{id}/lineage`). */
export interface ThreadLineage {
  /** The thread it was forked from; null for a thread that is not a fork. */
  parent: {
    id: string;
    /** Absent when the thread was deleted, which still makes this one a fork. */
    name?: string;
    deleted: boolean;
    /** Lists that thread's messages from before this one's first; absent when there are none. */
    earlier_messages_cursor?: string;
  } | null;
  /** The threads forked off it, newest first. */
  branches: ThreadBranch[];
}

export interface ThreadBranch {
  id: string;
  name: string;
  /** The message in this thread it was forked from. */
  forked_from_message_id?: string;
}

export interface ChatFilters {
  name?: string;
  search?: string;
  tag?: string;
  personality_id?: string;
  is_favorite?: boolean;
  /** When true, list archived threads only. When false or omitted, active threads only. */
  archived?: boolean;
  /** When true, leave out threads with no messages yet; the server lists those first. */
  has_messages?: boolean;
  min_date?: string;
  max_date?: string;
  /** Filter to chats imported from this source (e.g. 'openai', 'anthropic'). */
  source?: string;
  /** Comma-separated chat IDs to restrict results to (max 200). */
  ids?: string;
}

export interface CreateChatRequest {
  name: string;
  last_message_time?: string;
  /** Optional. Personality UUID to assign to the new chat. Must be owned by the user. */
  personality_id?: string;
  /** Optional. Active model UUID to assign to the new chat. */
  model_id?: string;
  tags?: string[];
  is_favorite?: boolean;
  /** Optional. `sandbox` creates the thread sandboxed; the default is `account`. */
  context_scope?: ContextScope;
  /** Optional: the new thread's own value. Omit to leave it unset, so turns inherit it. */
  reasoning_effort?: ReasoningEffort | null;
  /** Optional: the new thread's own value. Omit to leave it unset, so turns inherit it. */
  agent_loop?: AgentLoop | null;
  /** Optional: the new thread's own context depth. Omit to inherit the personality's. */
  context_depth?: ContextDepth | null;
}

export interface PatchChatRequest {
  name?: string;
  last_message_time?: string;
  model_id?: string;
  personality_id?: string;
  disabled_tools?: string[];
  tags?: string[];
  is_favorite?: boolean;
  /** Set effective active mood for generation. */
  active_mood_id?: string | null;
  /** Set selection policy: true=Auto, false=manual. */
  is_auto_mood?: boolean;
  /** Set to true to explicitly clear the active mood (Auto mood). */
  clear_active_mood?: boolean;
  archived?: boolean;
  /** `account` leaves the sandbox. A thread can only be sandboxed when it is created. */
  context_scope?: ContextScope;
  /** Change the thread's reasoning effort. Omit to keep; `''` clears it. */
  reasoning_effort?: ReasoningEffortUpdate;
  /** Change the thread's agent loop. Omit to keep; `''` clears it. */
  agent_loop?: AgentLoopUpdate;
  /** Change the thread's context depth. Omit to keep; `''` clears it. */
  context_depth?: ContextDepthUpdate;
}

export interface ChatContext {
  chat_id: string;
  /** Whose scratchpad `active_scratchpad` is; absent when the chat has no personality. */
  personality_id?: string;
  /** `sandbox` when it is the sandboxed thread's own scratchpad. */
  context_scope?: ContextScope;
  active_scratchpad: string;
  summary: string;
}

export interface PatchChatContextRequest {
  /** The `personality_id` and `context_scope` the text was read with: the save is refused if the chat uses another scratchpad. */
  personality_id?: string;
  context_scope?: ContextScope;
  active_scratchpad: string;
}
