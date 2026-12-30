import { ChatGroup, isSharedSandbox } from '../../../core/models/chat-group.model';
import { ContextScope } from '../../../core/models/chat.model';

/** Where the new-thread form puts the thread: nowhere, in a folder or shared sandbox there is, or in one made for it. */
export type NewThreadFolder =
  | {
      kind: 'none';
      /** The one that was chosen, when it turned out to be deleted. */
      gone?: ChatGroup;
    }
  | { kind: 'existing'; group: ChatGroup }
  | { kind: 'new'; scope: ContextScope; name: string };

export const NO_FOLDER: NewThreadFolder = { kind: 'none' };

export function newThreadFolderOf(group: ChatGroup | null): NewThreadFolder {
  return group ? { kind: 'existing', group } : NO_FOLDER;
}

/** Whether the thread will be in a shared sandbox, and so sandboxed whatever the Private checkbox says. */
export function startsInSharedSandbox(folder: NewThreadFolder): boolean {
  if (folder.kind === 'existing') return isSharedSandbox(folder.group);
  return folder.kind === 'new' && folder.scope === 'sandbox';
}

/** Whether nothing is missing: a new folder needs a name. */
export function isFolderComplete(folder: NewThreadFolder): boolean {
  return folder.kind !== 'new' || !!folder.name.trim();
}
