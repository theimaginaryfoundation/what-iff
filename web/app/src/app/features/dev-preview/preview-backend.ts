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
/** How long a re-run takes, so its progress can be seen. */
const RERUN_MS = 6000;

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
  if (deliverReruns(threads)) save(threads);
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

  // A sent message is answered at once; a re-run stays in progress for a few seconds.
  if (root === 'job' && id?.startsWith(JOB_PREFIX)) {
    const replyId = id.slice(JOB_PREFIX.length);
    const job = { id, job_type: 'chat_message', created_at: NOW, updated_at: NOW };
    if (threads.some(t => t.pending?.replyId === replyId)) return { ...job, status: 'processing' };
    return { ...job, status: 'complete', result_id: replyId };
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
    if (child === 'active-job') {
      const pending = thread.pending;
      if (!pending) return {};
      const job_id = `${JOB_PREFIX}${pending.replyId}`;
      return { job_id, job_type: 'chat_message', status: 'processing', message_id: pending.userMessageId };
    }
    if (child === 'chat-message') {
      const message = threads.flatMap(t => t.messages).find(m => m.id === childId);
      if (leaf === 'bookmark' && message) {
        message.bookmarked = req.method === 'DELETE' ? false : body['bookmarked'] !== false;
        save(threads);
        return message;
      }
      if (read && !childId) return messagePage(withOriginalHistory(thread, threads), url.searchParams);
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

/** Adds the replies of re-runs whose time is up. */
function deliverReruns(threads: PreviewThread[]): boolean {
  let delivered = false;
  for (const thread of threads) {
    const pending = thread.pending;
    if (!pending || Date.now() < pending.readyAt) continue;
    thread.messages.push({
      id: pending.replyId,
      chat_id: thread.chat.id,
      origin: 'Assistant',
      read_status: 'read',
      sent_at: new Date().toISOString(),
      message: `Sample re-run reply (attempt ${pending.attempt}). Nothing was sent to a model.`,
      generation_model: PREVIEW_MODELS[0].name,
    });
    delete thread.pending;
    delivered = true;
  }
  return delivered;
}

/** The longest thread name the API takes. */
const MAX_NAME = 200;

/** "[fork]: Name", then "[fork 2]: Name": a fork of a fork keeps the original's name. */
function forkName(source: string, threads: PreviewThread[]): string {
  const original = source.replace(/^(\[fork( \d+)?\]: )+/, '');
  const taken = new Set(threads.map(t => t.chat.name));
  const named = (n: number) => [...`[fork${n > 1 ? ` ${n}` : ''}]: ${original}`].slice(0, MAX_NAME).join('');
  let n = 1;
  while (taken.has(named(n))) n++;
  return named(n);
}

/**
 * Where a fork's copies start: after the second-to-last checkpoint before the chosen reply, as the
 * API picks it (ADR 0x063). The fork has anything older as a summary.
 */
function copyStart(messages: readonly ChatMessage[], end: number): number {
  const checkpoints = messages.flatMap((m, i) => (m.checkpoint_completed_at && i < end - 1 ? [i] : []));
  return checkpoints.length > 1 ? checkpoints[checkpoints.length - 2] + 1 : 0;
}

/**
 * A thread's messages, oldest first, carrying on above a fork's first copy into the thread it came
 * from while that still exists. Those keep their own `chat_id`.
 */
function withOriginalHistory(thread: PreviewThread, threads: PreviewThread[]): ChatMessage[] {
  const parent = threads.find(t => t.chat.id === thread.forkedFrom);
  const first = thread.messages[0];
  if (!parent || !first) return thread.messages;
  return [...withOriginalHistory(parent, threads).filter(m => m.sent_at < first.sent_at), ...thread.messages];
}

/** One page of a thread, newest first, with a cursor while older messages are left. */
function messagePage(messages: readonly ChatMessage[], params: URLSearchParams) {
  const newestFirst = [...messages].reverse();
  const start = newestFirst.findIndex(m => m.id === params.get('cursor')) + 1;
  const results = newestFirst.slice(start, start + Number(params.get('limit') ?? 50));
  const more = start + results.length < newestFirst.length;
  return { ...page(results), total_count: messages.length, next_cursor: more ? results.at(-1)?.id : undefined };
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
 * A fork copies up to the chosen reply into a new thread, from `copyStart`, and leaves bookmarks
 * behind, as the API does (ADR 0x063). Forks are numbered, never stacked.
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
        created_at: new Date().toISOString(),
        last_message_time: new Date().toISOString(),
      },
      messages: source.messages
        .slice(copyStart(source.messages, end), end)
        .map(m => ({ ...m, id: crypto.randomUUID(), chat_id: id, bookmarked: false })),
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
  /** Only the latest reply. The old one goes, and the new one arrives a few seconds later. */
  rerun(message: ChatMessage): void {
    const threads = load();
    const thread = threads.find(t => t.chat.id === message.chat_id);
    const latest = thread?.messages.at(-1);
    const asked = thread?.messages.filter(m => m.origin === 'User').at(-1);
    if (!thread || !asked || latest?.id !== message.id || thread.pending) return;
    const attempt = Number(/attempt (\d+)/.exec(latest.message)?.[1] ?? 1) + 1;
    thread.messages.pop();
    thread.pending = { userMessageId: asked.id, replyId: crypto.randomUUID(), attempt, readyAt: Date.now() + RERUN_MS };
    save(threads);
    location.assign(`/chat/${thread.chat.id}`);
  },
};

export const previewProviders: Provider[] = isUiPreview() ? [{ provide: THREAD_ACTIONS, useValue: previewThreadActions }] : [];
