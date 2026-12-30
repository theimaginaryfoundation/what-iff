import { ChatGroup } from '../../../../core/models/chat-group.model';
import { SampleError, SampleRoute, ago, find, remove } from '../sample-route';
import { CHATS } from './threads.data';

/** Folders made during a visit; the sample space starts without any. */
const folders: Omit<ChatGroup, 'thread_count' | 'archived_count'>[] = [];

const one = (id: string) => find(folders, id, 'Folder');

function counted(folder: (typeof folders)[number]): ChatGroup {
  const inIt = CHATS.filter(chat => chat.group_id === folder.id);
  const archived_count = inIt.filter(chat => chat.archived).length;
  return { ...folder, thread_count: inIt.length - archived_count, archived_count };
}

function create({ name, context_scope }: Readonly<Record<string, unknown>>): ChatGroup {
  if (context_scope === 'sandbox') {
    throw new SampleError(409, 'This is the sample space, so shared sandboxes are switched off. They work in your own account.');
  }
  const folder = {
    id: crypto.randomUUID(),
    name: String(name),
    context_scope: 'account' as const,
    hidden: false,
    created_at: ago(0),
    updated_at: ago(0),
  };
  folders.push(folder);
  return counted(folder);
}

function deleteFolder(id: string): void {
  for (const chat of CHATS) if (chat.group_id === id) chat.group_id = null;
  remove(folders, id);
}

export const FOLDER_ROUTES: readonly SampleRoute[] = [
  ['GET /chat-groups', () => ({ results: folders.map(counted).sort((a, b) => a.name.localeCompare(b.name)) })],
  ['POST /chat-groups', ({ body }) => create(body)],
  ['PATCH /chat-groups/:id', ({ params, body }) => counted(Object.assign(one(params['id']), body))],
  ['DELETE /chat-groups/:id', ({ params }) => deleteFolder(params['id'])],
];
