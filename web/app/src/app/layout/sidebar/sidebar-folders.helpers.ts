import { ChatGroup } from '../../core/models/chat-group.model';
import { Chat } from '../../core/models/chat.model';

/** The most threads an open folder lists in the sidebar; the Thread Manager shows the rest. */
export const SIDEBAR_FOLDER_THREAD_LIMIT = 10;
export const OPEN_FOLDERS_KEY = 'sidebarOpenFolderIds';

/** A folder or shared sandbox with what the sidebar shows of its threads. */
export interface SidebarFolder {
  group: ChatGroup;
  /** Its latest active threads, at most {@link SIDEBAR_FOLDER_THREAD_LIMIT}. */
  threads: Chat[];
  /**
   * How many threads there are to show in all: with a filter on, those that match it. Null when more may
   * match than the sidebar was given.
   */
  total: number | null;
  unread: number;
}

/**
 * Sorts the sidebar's threads into their folders.
 * @param filtered whether `threads` leaves some out because of a filter; a folder's own count then
 * says nothing about how many there are to show
 * @param complete whether every thread that matches the filter is in `threads`
 */
export function sidebarFolders(
  groups: readonly ChatGroup[],
  threads: readonly Chat[],
  filtered: boolean,
  complete: boolean,
): SidebarFolder[] {
  const byGroup = new Map<string, Chat[]>();
  for (const thread of threads) {
    // The Thread Manager's other tabs load archived threads too, which a folder doesn't count.
    if (!thread.group_id || thread.archived) continue;
    const others = byGroup.get(thread.group_id);
    if (others) others.push(thread);
    else byGroup.set(thread.group_id, [thread]);
  }
  return groups.map(group => {
    const inFolder = (byGroup.get(group.id) ?? []).sort((a, b) => lastActivity(b) - lastActivity(a));
    const matching = complete || inFolder.length >= group.thread_count ? inFolder.length : null;
    return {
      group,
      threads: inFolder.slice(0, SIDEBAR_FOLDER_THREAD_LIMIT),
      total: filtered ? matching : Math.max(group.thread_count, inFolder.length),
      unread: inFolder.reduce((sum, thread) => sum + (thread.unread_count ?? 0), 0),
    };
  });
}

function lastActivity(thread: Chat): number {
  return Date.parse(thread.last_message_time ?? thread.updated_at) || 0;
}

/** The folders left open on this device. */
export function loadOpenFolderIds(): ReadonlySet<string> {
  try {
    const stored: unknown = JSON.parse(localStorage.getItem(OPEN_FOLDERS_KEY) ?? '[]');
    return new Set(Array.isArray(stored) ? stored.filter((id): id is string => typeof id === 'string') : []);
  } catch {
    return new Set();
  }
}

export function saveOpenFolderIds(ids: ReadonlySet<string>): void {
  try {
    localStorage.setItem(OPEN_FOLDERS_KEY, JSON.stringify([...ids]));
  } catch {
    // No storage (private mode, full): folders then stay open for as long as the page does.
  }
}
