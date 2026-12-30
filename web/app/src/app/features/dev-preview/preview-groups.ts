import { ChatGroup, isSharedSandbox } from '../../core/models/chat-group.model';
import { Chat, ContextScope } from '../../core/models/chat.model';
import { createPreviewGroups } from './preview-data';

/** The preview's folders and shared sandboxes: `/chat-groups`, kept beside the sample threads. */

type StoredGroup = ReturnType<typeof createPreviewGroups>[number];

const STORE = 'whatiff-ui-preview-groups';

export function clearPreviewGroups(): void {
  sessionStorage.removeItem(STORE);
}

function load(): StoredGroup[] {
  const saved = sessionStorage.getItem(STORE);
  return saved ? (JSON.parse(saved) as StoredGroup[]) : createPreviewGroups();
}

function save(groups: StoredGroup[]): void {
  sessionStorage.setItem(STORE, JSON.stringify(groups));
}

function counted(group: StoredGroup, chats: readonly Chat[]): ChatGroup {
  const inIt = chats.filter(chat => chat.group_id === group.id);
  const archived = inIt.filter(chat => chat.archived).length;
  return { ...group, thread_count: inIt.length - archived, archived_count: archived };
}

export function isPreviewSharedSandbox(id: unknown): boolean {
  return isSharedSandbox(load().find(group => group.id === id));
}

/** Answers a `/chat-groups` request. Deleting one takes its threads out of it, and making one around a thread
 * puts that in it, in `chats` itself. */
export function respondToChatGroups(method: string, id: string | undefined, body: Record<string, unknown>, chats: Chat[]): unknown {
  const groups = load();
  const now = new Date().toISOString();

  if (method === 'POST') {
    const created: StoredGroup = {
      id: crypto.randomUUID(),
      name: String(body['name']),
      context_scope: (body['context_scope'] as ContextScope | undefined) ?? 'account',
      hidden: false,
      created_at: now,
      updated_at: now,
    };
    save([...groups, created]);
    const around = chats.find(chat => chat.id === body['from_chat_id']);
    if (around) around.group_id = created.id;
    return counted(created, chats);
  }

  const group = groups.find(g => g.id === id);
  if (!group) {
    return { results: groups.map(g => counted(g, chats)).sort((a, b) => a.name.localeCompare(b.name)) };
  }
  if (method === 'DELETE') {
    save(groups.filter(g => g !== group));
    for (const chat of chats) if (chat.group_id === group.id) chat.group_id = null;
    return null;
  }
  if (body['name'] !== undefined) group.name = String(body['name']);
  if (body['hidden'] !== undefined) group.hidden = body['hidden'] === true;
  group.updated_at = now;
  save(groups);
  return counted(group, chats);
}
