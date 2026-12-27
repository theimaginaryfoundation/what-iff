import { HttpInterceptorFn, HttpRequest, HttpResponse } from '@angular/common/http';
import { Provider } from '@angular/core';
import { of } from 'rxjs';

import { environment } from '../../../environments/environment';
import { Chat } from '../../core/models/chat.model';
import { ChatMessage } from '../../core/models/message.model';
import { THREAD_ACTIONS, ThreadActions } from '../chat/thread-actions';
import { FIRST_THREAD_ID, PREVIEW_MODELS, PreviewThread, createPreviewThreads, previewCheckpoints } from './preview-data';
import { clearPreviewGroups, isPreviewSharedSandbox, respondToChatGroups } from './preview-groups';

/**
 * Dev-only stand-in for the API, so the real app screens can be shown with sample threads and no
 * server, database or account. It is switched on per browser tab by visiting `/thread-preview`.
 * While on, every API request is answered here and none leaves the browser.
 */
const FLAG = 'whatiff-ui-preview';
const STORE = 'whatiff-ui-preview-threads';
const NOW = '2026-12-16T09:00:00.000Z';

export function isUiPreview(): boolean {
  return sessionStorage.getItem(FLAG) === '1';
}

/** Turns the preview on with fresh sample data and a placeholder session, then loads the chat screen. */
export function startUiPreview(): void {
  sessionStorage.setItem(FLAG, '1');
  sessionStorage.removeItem(STORE);
  clearPreviewGroups();
  // Only marks the tab as signed in; no server issued it or would accept it.
  sessionStorage.setItem('access_token', 'ui-preview');
  location.replace(`/chat/${FIRST_THREAD_ID}`);
}

const personality = {
  id: 'atlas',
  name: 'Atlas',
  system_prompt: 'Sample personality for the UI preview.',
  auto_pin_memories: false,
  cover_image_id: null,
  cover_image_url: null,
  created_at: NOW,
  updated_at: NOW,
};

function load(): PreviewThread[] {
  const saved = sessionStorage.getItem(STORE);
  if (saved) return JSON.parse(saved) as PreviewThread[];
  return createPreviewThreads().map(t => ({
    ...t,
    chat: { ...t.chat, personality_id: personality.id, personality_name: personality.name, model_id: PREVIEW_MODELS[0].id },
  }));
}

function save(threads: PreviewThread[]): void {
  sessionStorage.setItem(STORE, JSON.stringify(threads));
}

/** The threads a `GET /chat` asks for. Naming ids finds archived ones too, as the API does. */
function filterChats(chats: Chat[], params: URLSearchParams): Chat[] {
  const ids = params.get('ids')?.split(',');
  const archived = params.get('archived') === 'true';
  const starred = params.get('is_favorite') === 'true';
  const group = params.get('group_id');
  return chats
    .filter(c => (ids ? ids.includes(c.id) : !!c.archived === archived))
    .filter(c => !starred || c.is_favorite)
    .filter(c => !group || (c.group_id ?? 'none') === group);
}

/** `POST /chat`. A thread started in a shared sandbox is sandboxed, whatever the request says. */
function createChat(body: Record<string, unknown>): Chat {
  const at = new Date().toISOString();
  return {
    id: crypto.randomUUID(),
    user_id: 'preview-user',
    name: 'New thread',
    personality_id: personality.id,
    personality_name: personality.name,
    model_id: PREVIEW_MODELS[0].id,
    created_at: at,
    updated_at: at,
    ...body,
    group_id: (body['group_id'] as string) || null,
    ...(isPreviewSharedSandbox(body['group_id']) ? { context_scope: 'sandbox' as const } : {}),
  };
}

/** `PATCH /chat/{id}`. An empty group_id takes the thread out of its folder, and leaving the sandbox takes it out of a shared one. */
function patchChat(chat: Chat, body: Record<string, unknown>): void {
  const leavesShared = body['context_scope'] === 'account' && isPreviewSharedSandbox(chat.group_id);
  Object.assign(chat, body);
  if (leavesShared || !chat.group_id) chat.group_id = null;
}

function page<T>(results: T[]) {
  return { results, total_count: results.length, page: 1 };
}

function respond(req: HttpRequest<unknown>): unknown {
  const url = new URL(req.urlWithParams, location.origin);
  const path = url.pathname.slice(new URL(environment.apiUrl, location.origin).pathname.length);
  const [root, id, child, childId, leaf] = path.split('/').filter(Boolean);
  const body = (req.body ?? {}) as Record<string, unknown>;
  const read = req.method === 'GET';
  const threads = load();
  const thread = threads.find(t => t.chat.id === id);
  const chats = threads.map(t => t.chat);

  if (root === 'user' && id === 'profile') {
    return { id: 'preview-user', username: 'preview', email: 'preview@localhost', first_name: 'Preview', created_at: NOW, updated_at: NOW };
  }
  if (root === 'user-preferences' || (root === 'user' && id === 'preferences')) {
    return {
      user_id: 'preview-user',
      default_model_id: PREVIEW_MODELS[0].id,
      default_personality_id: personality.id,
      favorite_model_ids: [],
    };
  }
  if (root === 'model') return PREVIEW_MODELS;
  if (root === 'utility-models') return { accounts_choose: false, roles: [] };
  // Lists the app reads as arrays, not pages. Anything else unknown below answers with a page or {}.
  if (root === 'speech' || root === 'background-notices') return [];
  if (root === 'provider-access') return { keys_from: 'deployment', providers: ['openai'], custom_addresses: false };
  if (root === 'personality') {
    if (!id) return page([personality]);
    if (id === personality.id && !child) return personality;
    return [];
  }

  if (root === 'memory' && id === 'compaction-events') {
    const message = url.searchParams.get('assistant_message_id');
    const chat = url.searchParams.get('chat_id');
    return page(previewCheckpoints().filter(e => (!message || e.assistant_message_id === message) && (!chat || e.chat_id === chat)));
  }

  if (root === 'chat-groups') {
    const answer = respondToChatGroups(req.method, id, body, chats);
    save(threads);
    return answer;
  }

  if (root === 'chat') {
    if (!id) {
      if (read) return page(filterChats(chats, url.searchParams));
      const created = createChat(body);
      save([{ chat: created, messages: [] }, ...threads]);
      return created;
    }
    if (!thread) return {};
    if (!child) {
      if (req.method === 'DELETE') save(threads.filter(t => t !== thread));
      else if (!read) {
        patchChat(thread.chat, body);
        save(threads);
      }
      return thread.chat;
    }
    if (child === 'chat-message') {
      const message = thread.messages.find(m => m.id === childId);
      if (leaf === 'bookmark' && message) {
        message.bookmarked = req.method === 'DELETE' ? false : body['bookmarked'] !== false;
        save(threads);
        return message;
      }
      // Newest first, as the API returns them.
      if (read && !childId) return page([...thread.messages].reverse());
      return {};
    }
    if (child === 'bookmarks') {
      return thread.messages
        .filter(m => m.bookmarked)
        .map(m => ({ id: m.id, origin: m.origin, snippet: m.message.replace(/[*`_#]/g, '').slice(0, 80), sent_at: m.sent_at }));
    }
    if (child === 'context') return { chat_id: id, active_scratchpad: '', summary: 'Sample summary for the UI preview.' };
    if (child === 'mcp-servers' || child === 'available-mcp-servers' || child === 'loaded-skills' || child === 'expression-runs') return [];
  }

  return read ? page([]) : {};
}

export const previewInterceptor: HttpInterceptorFn = (req, next) => {
  if (!isUiPreview() || !req.url.startsWith(environment.apiUrl)) return next(req);
  return of(new HttpResponse({ status: 200, body: respond(req), url: req.url }));
};

/** Fork and Re-run over the sample data. Both reload, so every part of the screen reads the change. */
const previewThreadActions: ThreadActions = {
  fork(message: ChatMessage): void {
    const threads = load();
    const source = threads.find(t => t.chat.id === message.chat_id);
    if (!source) return;
    const id = crypto.randomUUID();
    const end = source.messages.findIndex(m => m.id === message.id) + 1;
    threads.push({
      chat: { ...source.chat, id, name: `${source.chat.name} (fork)`, is_favorite: false },
      messages: source.messages.slice(0, end).map((m, i) => ({ ...m, id: `${id}-${i + 1}`, chat_id: id })),
    });
    save(threads);
    location.assign(`/chat/${id}`);
  },
  rerun(message: ChatMessage): void {
    const threads = load();
    const target = threads.find(t => t.chat.id === message.chat_id)?.messages.find(m => m.id === message.id);
    if (!target) return;
    target.message = `${target.message}\n\n_Re-run sample._`;
    save(threads);
    location.reload();
  },
};

export const previewProviders: Provider[] = isUiPreview() ? [{ provide: THREAD_ACTIONS, useValue: previewThreadActions }] : [];
