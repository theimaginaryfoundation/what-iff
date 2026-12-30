import type { ContextScope } from './chat.model';

/** The longest name of a folder or shared sandbox. Keep in sync with `MaxChatGroupNameRunes` in internal/models/chat_group.go. */
export const CHAT_GROUP_NAME_MAX = 80;

/**
 * A named set of threads (ADR 0x069): a folder, which only organizes, or a shared sandbox, whose
 * threads are all sandboxed and share one scratchpad per personality. Not to be confused with
 * `ThreadGroup` (thread-list.helpers.ts), the date headings of a thread list.
 */
export interface ChatGroup {
  id: string;
  name: string;
  /** `account` is a folder, `sandbox` a shared sandbox. Fixed when it is created. */
  context_scope: ContextScope;
  /** Taken out of the sidebar by the owner. The Thread Manager still shows it. */
  hidden: boolean;
  /** Threads in it that are not archived. */
  thread_count: number;
  archived_count: number;
  created_at: string;
  updated_at: string;
}

/** Whether a group is a shared sandbox rather than a folder: the one check the UI asks. */
export function isSharedSandbox(group: Pick<ChatGroup, 'context_scope'> | null | undefined): boolean {
  return group?.context_scope === 'sandbox';
}

/** What the UI calls a group: "folder" or "shared sandbox". */
export function chatGroupNoun(group: Pick<ChatGroup, 'context_scope'>): 'folder' | 'shared sandbox' {
  return isSharedSandbox(group) ? 'shared sandbox' : 'folder';
}
