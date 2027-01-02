import {
  Chat,
  ChatContext,
  CreateChatRequest,
  DEFAULT_THREAD_NAME,
  PatchChatRequest,
  isSandboxed,
} from '../../../../core/models/chat.model';
import type { AgentPromptResponse } from '../../../../core/models/job.model';
import type { ChatMessage, ChatMessageResponse, CreateChatMessageRequest, MessageBookmark } from '../../../../core/models/message.model';
import { PERSONALITIES } from '../cast';
import { SampleError, SampleRoute, ago, find, paged, remove } from '../sample-route';
import { EVERYDAY_MODEL, MODELS } from './account';
import { IMPORT_SUMMARIES } from './imports.data';
import { asked } from './message';
import { MESSAGES, messagesOf } from './messages.data';
import { personalities } from './personalities.data';
import { activeIn, add, answerPrompt, answerTo, cancel, jobOf } from './replies';
import { SANDBOX_NOTES, SCRATCHPADS } from './scratchpads';
import { SUMMARIES } from './summaries';
import { CHATS } from './threads.data';

for (const chat of CHATS) {
  const last = messagesOf(chat.id).at(-1)?.sent_at ?? chat.created_at;
  Object.assign(chat, { last_message_time: last, updated_at: last });
}

const one = (id: string): Chat => find(CHATS, id, 'Chat');
const message = (id: string): ChatMessage => find(MESSAGES, id, 'Message');
const isUnread = (m: ChatMessage): boolean => m.read_status === 'unread';

const shown = (chat: Chat): Chat => ({
  ...chat,
  personality_name: personalities.find(p => p.id === chat.personality_id)?.name,
  model_name: MODELS.find(m => m.id === chat.model_id)?.display_name,
  unread_count: messagesOf(chat.id).filter(isUnread).length,
});

function list(query: URLSearchParams): Chat[] {
  const [name, search, tag, personality, ids] = ['name', 'search', 'tag', 'personality_id', 'ids'].map(key =>
    query.get(key)?.toLowerCase(),
  );
  const [from, until] = ['min_date', 'max_date'].map(key => query.get(key));
  return CHATS.filter(
    c =>
      c.archived === (query.get('archived') === 'true') &&
      (!query.has('is_favorite') || c.is_favorite === (query.get('is_favorite') === 'true')) &&
      (query.get('has_messages') !== 'true' || messagesOf(c.id).length > 0) &&
      (!query.has('source') || c.id in IMPORT_SUMMARIES) &&
      (!personality || c.personality_id === personality) &&
      (!ids || ids.split(',').includes(c.id)) &&
      (!tag || c.tags?.includes(tag)) &&
      (!from || c.updated_at >= from) &&
      (!until || c.updated_at <= until) &&
      [c.name, ...(c.tags ?? [])]
        .join('\n')
        .toLowerCase()
        .includes(search ?? name ?? ''),
  )
    .sort((a, b) => b.updated_at.localeCompare(a.updated_at))
    .map(shown);
}

export function createThread({
  name,
  personality_id = PERSONALITIES.juno,
  model_id = EVERYDAY_MODEL.id,
  ...rest
}: CreateChatRequest): Chat {
  const chat: Chat = {
    tags: [],
    is_favorite: false,
    context_scope: 'account',
    ...rest,
    id: crypto.randomUUID(),
    user_id: 'sample-robin',
    name: name || DEFAULT_THREAD_NAME,
    personality_id,
    model_id,
    archived: false,
    is_auto_mood: true,
    created_at: ago(0),
    updated_at: ago(0),
  };
  CHATS.push(chat);
  return shown(chat);
}

function change(chat: Chat, { clear_active_mood, reasoning_effort, agent_loop, context_depth, ...rest }: PatchChatRequest): Chat {
  Object.assign(chat, rest);
  if (clear_active_mood) chat.active_mood_id = null;
  // '' clears a setting, so that the thread follows its personality again.
  if (reasoning_effort !== undefined) chat.reasoning_effort = reasoning_effort || null;
  if (agent_loop !== undefined) chat.agent_loop = agent_loop || null;
  if (context_depth !== undefined) chat.context_depth = context_depth || null;
  if (rest.archived === false) readIn(chat);
  return shown(chat);
}

/** An import that comes back from the archive is read through and summed up, once. */
function readIn(chat: Chat): void {
  const summary = IMPORT_SUMMARIES[chat.id];
  if (!summary || chat.rehydration_state) return;
  SUMMARIES[chat.id] = summary;
  Object.assign(chat, { rehydration_state: 'ready', personality_id: PERSONALITIES.juno, model_id: EVERYDAY_MODEL.id });
}

function context(chat: Chat): ChatContext {
  const notes = isSandboxed(chat) ? SANDBOX_NOTES[chat.id] : SCRATCHPADS[chat.personality_id ?? ''];
  return { chat_id: chat.id, active_scratchpad: notes ?? '', summary: SUMMARIES[chat.id] ?? '' };
}

function writeNotes(chat: Chat, text: string): ChatContext {
  if (isSandboxed(chat)) SANDBOX_NOTES[chat.id] = text;
  else if (chat.personality_id) SCRATCHPADS[chat.personality_id] = text;
  return context(chat);
}

function markRead(messages: readonly ChatMessage[]): { updated_count: number } {
  const unread = messages.filter(isUnread);
  for (const m of unread) m.read_status = 'read';
  return { updated_count: unread.length };
}

function send(chat: Chat, { message: text, attachments, rituals }: CreateChatMessageRequest): ChatMessageResponse {
  if (chat.name === DEFAULT_THREAD_NAME) chat.name = text.split(/\s+/).slice(0, 6).join(' ').slice(0, 40);
  const sent = { ...asked(chat.id, ago(0), text, { attachments, rituals }), id: crypto.randomUUID() };
  add(sent);
  return started(sent.id, answerTo(chat, sent).job.id);
}

const started = (id: string, job_id: string): ChatMessageResponse => ({ id, job_id, type: 'chat_message' });

const bookmark = ({ id, origin, message: text, sent_at }: ChatMessage): MessageBookmark => ({
  id,
  origin,
  snippet: text.replace(/[*#>|\n]+/g, ' ').slice(0, 120),
  sent_at,
});

function deleteThread(id: string): void {
  for (const m of messagesOf(id)) remove(MESSAGES, m.id);
  remove(CHATS, id);
}

export const THREAD_ROUTES: readonly SampleRoute[] = [
  ['GET /chat', ({ query }) => paged(list(query), query)],
  ['POST /chat', ({ body }) => createThread(body as unknown as CreateChatRequest)],
  ['POST /chat/mark-all-read', () => markRead(MESSAGES)],
  ['GET /chat/:id', ({ params }) => shown(one(params['id']))],
  ['PATCH /chat/:id', ({ params, body }) => change(one(params['id']), body)],
  ['PUT /chat/:id', ({ params, body }) => change(one(params['id']), body)],
  ['DELETE /chat/:id', ({ params }) => deleteThread(params['id'])],
  ['GET /chat/:id/lineage', ({ params }) => one(params['id']) && { parent: null, branches: [] }],
  ['POST /chat/:id/mark-read', ({ params }) => markRead(messagesOf(params['id']))],
  ['POST /chat/:id/rehydrate', ({ params }) => change(one(params['id']), {})],
  ['GET /chat/:id/context', ({ params }) => context(one(params['id']))],
  ['PATCH /chat/:id/context', ({ params, body }) => writeNotes(one(params['id']), String(body['active_scratchpad']))],
  ['GET /chat/:id/background-notices', () => []],

  [
    'GET /chat/:id/chat-message',
    ({ params, query }) => {
      const [search, origin] = [query.get('search')?.toLowerCase() ?? '', query.get('origin')];
      const found = messagesOf(params['id']).filter(m => (!origin || m.origin === origin) && m.message.toLowerCase().includes(search));
      return paged(found.reverse(), query);
    },
  ],
  ['POST /chat/:id/chat-message', ({ params, body }) => send(one(params['id']), body as unknown as CreateChatMessageRequest)],
  ['GET /chat/chat-message/:id', ({ params }) => message(params['id'])],
  [
    'POST /chat/:id/chat-message/:message/retry',
    ({ params }) => started(params['message'], answerTo(one(params['id']), message(params['message'])).job.id),
  ],
  [
    'PATCH /chat/:id/chat-message/:message/bookmark',
    ({ params, body }) => Object.assign(message(params['message']), { bookmarked: body['bookmarked'] === true }),
  ],
  [
    'GET /chat/:id/bookmarks',
    ({ params }) =>
      messagesOf(params['id'])
        .filter(m => m.bookmarked)
        .map(bookmark),
  ],

  // The app asks for one only after its generator, which is switched off here.
  ['POST /chat/:id/welcome-message', () => undefined],
  [
    'GET /chat/:id/export',
    () => {
      throw new SampleError(409, 'This is the sample space, so the export is switched off. It works in your own account.');
    },
  ],
  ['GET /chat/:id/active-job', ({ params }) => activeIn(params['id'])],
  [
    'POST /chat/:id/prompts/:prompt/answer',
    ({ params, body }) => answerPrompt(params['id'], params['prompt'], body as unknown as AgentPromptResponse),
  ],
  ['GET /job/:id', ({ params }) => jobOf(params['id'])],
  ['POST /job/:id/cancel', ({ params }) => cancel(params['id'])],
];
