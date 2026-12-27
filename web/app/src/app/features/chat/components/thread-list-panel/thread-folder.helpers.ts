import { ChatGroup, isSharedSandbox } from '../../../../core/models/chat-group.model';
import { ThreadListScope } from '../../../../core/services/thread-list.service';

/** How many of a folder's threads a Thread Manager tab holds; null on Jobs, which the server does not count. */
export function folderThreadCount(folder: ChatGroup, tab: ThreadListScope): number | null {
  switch (tab) {
    case 'active':
      return folder.thread_count;
    case 'archived':
      return folder.archived_count;
    default:
      return null;
  }
}

/** A folder chip's accessible name: what its icon and its bare number stand for, in words. */
export function folderChipLabel(folder: ChatGroup, tab: ThreadListScope): string {
  const parts = [folder.name];
  if (isSharedSandbox(folder)) parts.push('Shared sandbox');
  const count = folderThreadCount(folder, tab);
  if (count !== null) parts.push(`${count} ${tab === 'archived' ? 'archived ' : ''}thread${count === 1 ? '' : 's'}`);
  return parts.join(', ');
}

/** Why the table is empty with a folder chosen. `narrowed`: other filters are on too, so the folder itself may not be empty. */
export function folderEmptyMessage(folder: ChatGroup, tab: ThreadListScope, narrowed: boolean): string {
  const name = `“${folder.name}”`;
  if (narrowed) return `No threads found in ${name}.`;
  switch (tab) {
    case 'archived':
      return `No archived threads in ${name}.`;
    case 'jobs':
      return `No threads with a scheduled job in ${name}.`;
    default:
      return folder.archived_count > 0 ? `No active threads in ${name} (${folder.archived_count} archived).` : `No threads in ${name} yet.`;
  }
}
