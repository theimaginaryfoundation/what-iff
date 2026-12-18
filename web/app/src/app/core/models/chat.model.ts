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
   * The thread's own reasoning effort (ADR 0x026). Null when the thread sets none: each turn then
   * uses its personality's, then the account default (neither in a sandboxed thread). An active
   * mode's value overrides it for a turn (not in a sandboxed thread), and an agent job's overrides
   * everything. See `resolveEffectiveTurnSettings`.
   */
  reasoning_effort?: ReasoningEffort | null;
  /** The thread's own agent loop, resolved like `reasoning_effort`. Null when the thread sets none. */
  agent_loop?: AgentLoop | null;
  /** The thread's own context depth (ADR 0x056); null inherits the personality's (not in a sandbox). */
  context_depth?: ContextDepth | null;
  /** Set on "What if…" branches: the thread this chat was branched from (may since be deleted). */
  forked_from_chat_id?: string;
  /** Set on branches: the message in the parent thread where this branch diverged. */
  forked_from_message_id?: string;
  created_at: string;
  updated_at: string;
}

/** Request body for `POST /chat/{id}/fork`. */
export interface ForkChatRequest {
  message_id: string;
  /** Keep the branch-point message (default true); false ends the branch just before it. */
  include_message?: boolean;
  name?: string;
}

/**
 * Where a branch's context comes from (ADR 0x063). `checkpoint`: older turns are in its summary and
 * were not copied. `thread_start`: everything from the start of the thread was copied, no summary.
 * `full_prefix`: the parent had no usable checkpoint log, so the whole prefix was copied.
 */
export type ForkContextSource = 'checkpoint' | 'thread_start' | 'full_prefix';

export interface ForkChatResponse {
  chat: Chat;
  copied_messages: number;
  /** How many of the parent's thread memories the branch got its own copies of. */
  copied_memories: number;
  context_from: ForkContextSource;
  /** The parent message the copy starts at; absent when nothing was copied. */
  copied_from_message_id?: string;
}

/** A thread branched directly off another thread. */
export interface ChatBranchSummary {
  id: string;
  name: string;
  forked_from_message_id?: string;
  last_message_time?: string;
  created_at: string;
}

/** `GET /chat/{id}/lineage`: where a thread came from and what branched off it. */
export interface ChatLineage {
  parent: {
    id: string;
    message_id?: string;
    /** Empty when the parent was deleted. */
    name?: string;
    deleted: boolean;
    /** The branch left out the parent's earliest messages: they reach it only through its summary. */
    earlier_messages_summarized?: boolean;
  } | null;
  branches: ChatBranchSummary[];
}

export interface ChatFilters {
  name?: string;
  search?: string;
  tag?: string;
  personality_id?: string;
  is_favorite?: boolean;
  /** When true, list archived threads only. When false or omitted, active threads only. */
  archived?: boolean;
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

export interface UpdateChatRequest {
  name: string;
  last_message_time?: string;
  model_id?: string;
  personality_id?: string;
  disabled_tools?: string[];
  tags?: string[];
  is_favorite?: boolean;
  /** Only `account` is accepted on an existing thread (leaving the sandbox). */
  context_scope?: ContextScope;
  /** Omit to keep; `''` clears. */
  reasoning_effort?: ReasoningEffortUpdate;
  /** Omit to keep; `''` clears. */
  agent_loop?: AgentLoopUpdate;
  /** Omit to keep; `''` clears. */
  context_depth?: ContextDepthUpdate;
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
  active_scratchpad: string;
  summary: string;
}

export interface PatchChatContextRequest {
  active_scratchpad: string;
}
