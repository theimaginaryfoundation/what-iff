import type { AgentEntity } from '../../../../core/models/agent-entity.model';
import type {
  BatchCreateMemoryInput,
  BatchCreateMemoryResponse,
  BatchDeleteMemoryInput,
  BatchDeleteMemoryResponse,
  BatchPatchMemoryInput,
  BatchPatchMemoryResponse,
  CreateMemoryInput,
  Memory,
  MemoryPatch,
  MemoryScopeMoveInput,
} from '../../../../core/models/memory.model';
import { normalizeEntityName } from '../../../memory/helpers/entity.helpers';
import { SampleRoute, ago, find, paged, remove } from '../sample-route';
import { CONFIDENCE, memories } from './memory.data';
import { AUDIT_ROUTES, closeArchive } from './memory-log';
import { compactionEvents } from './memory-log.data';
import { pages } from './memory-pages.data';
import { SUMMARIES } from './summaries';
import { CHATS } from './threads.data';

const one = (id: string): Memory => find(memories, id, 'Memory');

/** A memory as the API sends it: with the name its thread has now. */
const shown = (memory: Memory): Memory => ({ ...memory, chat_name: CHATS.find(chat => chat.id === memory.chat_id)?.name });

/** The Summaries tab lists the summary of each thread among the memories, read-only. */
function summaries(): Memory[] {
  return Object.entries(SUMMARIES).map(([chat_id, content]) => {
    const { created_at } = compactionEvents.find(e => e.chat_id === chat_id) ?? { created_at: ago(1) };
    return {
      id: `summary-${chat_id}`,
      chat_id,
      content,
      level: 'summary',
      type: 'Context',
      status: 'active',
      provenance: 'user',
      confidence: CONFIDENCE.high,
      starred: false,
      created_at,
      updated_at: created_at,
    };
  });
}

function list(query: URLSearchParams): Memory[] {
  const [status, level, scope, chat, pinned] = ['status', 'level', 'scope', 'chat_id', 'pinned_personality_id'].map(key => query.get(key));
  const [starred, provenance, from, until] = ['starred', 'provenance', 'min_date', 'max_date'].map(key => query.get(key));
  const pinnedToAny = query.getAll('personality_ids');
  const text = (query.get('query') ?? '').toLowerCase();
  const found = (level === 'summary' ? summaries() : memories).filter(
    m =>
      m.status === (status ?? 'active') &&
      (!level || m.level === level) &&
      (scope !== 'User' || m.level === 'global' || m.level === 'personality') &&
      (scope !== 'Chat' || m.level === 'thread') &&
      (!chat || m.chat_id === chat) &&
      (!pinned || m.pinned_personality_id === pinned) &&
      (!pinnedToAny.length || pinnedToAny.includes(m.pinned_personality_id ?? '')) &&
      (query.get('global_only') !== 'true' || !m.pinned_personality_id) &&
      (!starred || String(m.starred) === starred) &&
      (!provenance || m.provenance === provenance) &&
      (!from || m.created_at >= from) &&
      (!until || m.created_at <= until) &&
      m.content.toLowerCase().includes(text),
  );
  const sort = query.get('sort');
  if (sort === 'created_asc') return found.sort((a, b) => a.created_at.localeCompare(b.created_at));
  if (sort === 'updated_desc') return found.sort((a, b) => b.updated_at.localeCompare(a.updated_at));
  return found.sort((a, b) => b.created_at.localeCompare(a.created_at));
}

function create({ confidence = 'medium', ...input }: CreateMemoryInput): Memory {
  const memory: Memory = {
    type: 'Context',
    status: 'active',
    provenance: 'user',
    starred: false,
    ...input,
    id: crypto.randomUUID(),
    confidence: CONFIDENCE[confidence],
    created_at: ago(0),
    updated_at: ago(0),
  };
  memories.push(memory);
  return shown(memory);
}

function patch(id: string, { confidence, ...change }: MemoryPatch): Memory {
  const memory = Object.assign(one(id), change, { updated_at: ago(0) });
  if (confidence) memory.confidence = CONFIDENCE[confidence];
  if (change.status === 'active') closeArchive(memory);
  return shown(memory);
}

/** Moves a memory between everybody, one personality and one thread. It keeps the thread it came from. */
function move(id: string, { level, chat_id, personality_id }: MemoryScopeMoveInput): Memory {
  const memory = one(id);
  memory.level = level;
  memory.chat_id = level === 'thread' ? chat_id : memory.chat_id;
  memory.pinned_personality_id = level === 'personality' ? personality_id : null;
  memory.updated_at = ago(0);
  return shown(memory);
}

function listPages(query: URLSearchParams): AgentEntity[] {
  const text = (query.get('query') ?? '').toLowerCase();
  const personality = query.get('personality_id');
  return pages
    .filter(
      p =>
        !!p.archived_at === (query.get('archived') === 'true') &&
        (query.get('global_only') !== 'true' || !p.pinned_personality_id) &&
        (!personality || p.pinned_personality_id === personality) &&
        `${p.title}\n${p.body}`.toLowerCase().includes(text),
    )
    .sort((a, b) => b.updated_at.localeCompare(a.updated_at));
}

/** What the cast remembers, the pages it keeps, and the record of what it did to them. */
export const MEMORY_ROUTES: readonly SampleRoute[] = [
  ['GET /memory/entities', ({ query }) => paged(listPages(query), query)],
  [
    'POST /memory/entities/resolve',
    ({ body }) => {
      const names = (body['names'] as string[]).map(normalizeEntityName);
      return { results: pages.filter(p => !p.archived_at && names.includes(p.key)) };
    },
  ],
  [
    'PATCH /memory/entities/:id',
    ({ params, body }) => Object.assign(find(pages, params['id'], 'Entity'), { body: body['body'], updated_at: ago(0) }),
  ],
  [
    'POST /memory/entities/:id/restore',
    ({ params }) => Object.assign(find(pages, params['id'], 'Entity'), { archived_at: undefined, updated_at: ago(0) }),
  ],
  ['DELETE /memory/entities/:id', ({ params }) => remove(pages, params['id'])],

  ...AUDIT_ROUTES,

  [
    'GET /memory',
    ({ query }) => {
      const page = paged(list(query), query);
      return { ...page, results: page.results.map(shown) };
    },
  ],
  ['POST /memory', ({ body }) => create(body as unknown as CreateMemoryInput)],
  [
    'POST /memory/batch',
    ({ body }): BatchCreateMemoryResponse => {
      const results = (body as unknown as BatchCreateMemoryInput).items.map(create);
      return { results, created_count: results.length, failed: [] };
    },
  ],
  [
    'POST /memory/batch/patch',
    ({ body }): BatchPatchMemoryResponse => {
      const { ids, patch: change } = body as unknown as BatchPatchMemoryInput;
      const results = ids.map(id => patch(id, change));
      return { results, updated_count: results.length };
    },
  ],
  [
    'POST /memory/batch/delete',
    ({ body }): BatchDeleteMemoryResponse => {
      const { ids } = body as unknown as BatchDeleteMemoryInput;
      ids.forEach(id => remove(memories, id));
      return { deleted_count: ids.length };
    },
  ],
  ['GET /memory/:id', ({ params }) => shown(one(params['id']))],
  ['PATCH /memory/:id', ({ params, body }) => patch(params['id'], body as MemoryPatch)],
  [
    'PUT /memory/:id/pin',
    ({ params, body }) => {
      const personality_id = (body['pinned_personality_id'] as string | null) ?? undefined;
      return move(params['id'], { level: personality_id ? 'personality' : 'global', personality_id });
    },
  ],
  ['POST /memory/:id/scope', ({ params, body }) => move(params['id'], body as unknown as MemoryScopeMoveInput)],
  ['DELETE /memory/:id', ({ params }) => remove(memories, params['id'])],
];
