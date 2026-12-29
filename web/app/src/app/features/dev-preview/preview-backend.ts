import { HttpInterceptorFn, HttpRequest, HttpResponse } from '@angular/common/http';
import { Provider } from '@angular/core';
import { of } from 'rxjs';

import { environment } from '../../../environments/environment';
import { ChatMessage } from '../../core/models/message.model';
import { THREAD_ACTIONS, ThreadActions, ThreadLineage } from '../chat/thread-actions';
import { FIRST_THREAD_ID, PREVIEW_MODELS, PreviewThread, createPreviewThreads, previewCheckpoints } from './preview-data';

/**
 * Dev-only stand-in for the API, so the real app screens can be shown with sample threads and no
 * server, database or account. It is switched on per browser tab by visiting `/thread-preview`.
 * While on, every API request is answered here and none leaves the browser.
 */
const FLAG = 'whatiff-ui-preview';
const STORE = 'whatiff-ui-preview-threads';
const NOW = '2026-12-16T09:00:00.000Z';
const JOB_PREFIX = 'preview-job-';

export function isUiPreview(): boolean {
  return sessionStorage.getItem(FLAG) === '1';
}

/** Turns the preview on with fresh sample data and a placeholder session, then loads the chat screen. */
export function startUiPreview(): void {
  sessionStorage.setItem(FLAG, '1');
  sessionStorage.removeItem(STORE);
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

  // Every job in the preview finished the moment it was asked for.
  if (root === 'job' && id?.startsWith(JOB_PREFIX)) {
    return { id, job_type: 'chat_message', status: 'complete', result_id: id.slice(JOB_PREFIX.length), created_at: NOW, updated_at: NOW };
  }

  if (root === 'chat') {
    if (id === 'chat-message') return threads.flatMap(t => t.messages).find(m => m.id === child) ?? {};
    if (!id) {
      const archived = url.searchParams.get('archived') === 'true';
      const starred = url.searchParams.get('is_favorite') === 'true';
      return page(threads.map(t => t.chat).filter(c => !!c.archived === archived && (!starred || c.is_favorite)));
    }
    if (!thread) return {};
    if (!child) {
      if (req.method === 'DELETE') save(threads.filter(t => t !== thread));
      else if (!read) {
        Object.assign(thread.chat, body);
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
      if (req.method === 'POST' && !childId) {
        const sent = sampleTurn(thread, String(body['message'] ?? ''));
        save(threads);
        return sent;
      }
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

/** "Branch - Name", then "Branch 2 - Name": a branch of a branch keeps the original's name. */
function forkName(source: string, threads: PreviewThread[]): string {
  const original = source.replace(/^Branch( \d+)? - /, '');
  const taken = new Set(threads.map(t => t.chat.name));
  let name = `Branch - ${original}`;
  for (let n = 2; taken.has(name); n++) name = `Branch ${n} - ${original}`;
  return name;
}

/** Adds the person's message and a sample reply to a thread, answering as the send endpoint does. */
function sampleTurn(thread: PreviewThread, text: string) {
  const at = new Date().toISOString();
  const base = { chat_id: thread.chat.id, read_status: 'read', sent_at: at } as const;
  const userId = crypto.randomUUID();
  const replyId = crypto.randomUUID();
  thread.messages.push(
    { ...base, id: userId, origin: 'User', message: text },
    {
      ...base,
      id: replyId,
      origin: 'Assistant',
      message: `Sample reply in “${thread.chat.name}”. Nothing was sent to a model.`,
      generation_model: PREVIEW_MODELS[0].name,
    },
  );
  thread.chat.last_message_time = at;
  return { id: userId, job_id: `${JOB_PREFIX}${replyId}`, type: 'chat_message' };
}

/**
 * Fork and Re-run over the sample data. Both reload, so every part of the screen reads the change.
 * A branch copies through the chosen reply into a new thread and leaves bookmarks behind, as the API
 * does (ADR 0x063). The name is ours, sent as the API's `name`: branches are numbered, never stacked.
 */
const previewThreadActions: ThreadActions = {
  fork(message: ChatMessage): void {
    const threads = load();
    const source = threads.find(t => t.chat.id === message.chat_id);
    if (!source) return;
    const id = crypto.randomUUID();
    const end = source.messages.findIndex(m => m.id === message.id) + 1;
    threads.unshift({
      forkedFrom: source.chat.id,
      chat: {
        ...source.chat,
        id,
        name: forkName(source.chat.name, threads),
        is_favorite: false,
        last_message_time: new Date().toISOString(),
      },
      messages: source.messages.slice(0, end).map(m => ({ ...m, id: crypto.randomUUID(), chat_id: id, bookmarked: false })),
    });
    save(threads);
    location.assign(`/chat/${id}`);
  },
  lineage(chatId: string): ThreadLineage {
    const threads = load();
    const from = threads.find(t => t.chat.id === chatId)?.forkedFrom;
    const parent = threads.find(t => t.chat.id === from);
    return {
      parent: from ? { id: from, name: parent?.chat.name ?? '', deleted: !parent } : null,
    };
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
