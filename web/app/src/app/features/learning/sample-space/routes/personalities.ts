import type {
  CreatePersonalityRequest,
  Personality,
  PersonalityExpression,
  UpdatePersonalityExpressionRequest,
  UpdatePersonalityRequest,
} from '../../../../core/models/personality.model';
import type { PersonalityGenFlow } from '../../../../core/models/personality-gen-flow.model';
import type { PersonalityVoice } from '../../../../core/models/speech.model';
import { SampleError, SampleRoute, ago, find, paged, remove } from '../sample-route';
import { logPromptChange } from './memory-log';
import { expressions, personalities } from './personalities.data';
import { SCRATCHPADS } from './scratchpads';
import { CHATS } from './threads.data';

const one = (id: string): Personality => find(personalities, id, 'Personality');

/** With what lives elsewhere: its notes, which the thread panel and the compaction log share, and its threads. */
function shown(p: Personality): Personality {
  const used = CHATS.filter(chat => chat.personality_id === p.id);
  const last = used.map(chat => chat.last_message_time ?? chat.updated_at).sort();
  return { ...p, scratchpad: SCRATCHPADS[p.id] ?? '', stats: { chat_count: used.length, last_used_at: last.at(-1) ?? null } };
}

function update(id: string, { scratchpad, ...changes }: UpdatePersonalityRequest): Personality {
  const personality = one(id);
  if (scratchpad !== undefined) SCRATCHPADS[id] = scratchpad;
  if (changes.system_prompt !== undefined && changes.system_prompt !== personality.system_prompt) {
    logPromptChange(id, personality.system_prompt, changes.system_prompt);
  }
  return shown(Object.assign(personality, changes, { updated_at: ago(0) }));
}

function list(query: URLSearchParams): Personality[] {
  const text = (query.get('query') ?? query.get('name') ?? '').toLowerCase();
  const ids = query.get('personality_ids')?.split(',');
  return personalities.filter(
    p => (!ids || ids.includes(p.id)) && (p.name.toLowerCase().includes(text) || p.system_prompt.toLowerCase().includes(text)),
  );
}

function create(request: CreatePersonalityRequest): Personality {
  const created: Personality = {
    ...request,
    id: crypto.randomUUID(),
    auto_pin_memories: false,
    cover_image_id: request.cover_image_id ?? null,
    cover_image_url: null,
    expressions_enabled: true,
    image_style: 'auto',
    created_at: ago(0),
    updated_at: ago(0),
    stats: { chat_count: 0, last_used_at: null },
  };
  personalities.push(created);
  return created;
}

function setExpression(id: string, key: string, change: UpdatePersonalityExpressionRequest): PersonalityExpression {
  const rows = (expressions[id] ??= []);
  let row = rows.find(r => r.expression_key === key);
  if (!row) {
    row = { expression_key: key, label: null, image_id: null, image_url: null, created_at: ago(0), updated_at: ago(0) };
    rows.push(row);
  }
  Object.assign(row, change, { updated_at: ago(0) });
  row.image_url = row.image_id ? `/api/image-gallery/${row.image_id}?size=full` : null;
  return row;
}

/** A SillyTavern character card, for "Export card". */
function card(id: string, format: string | null): Blob {
  if (format === 'png') throw new SampleError(409, 'The sample space only makes the plain card. Try "Export card".');
  const { name, system_prompt: description } = one(id);
  const data = { name, description, personality: '', scenario: '', first_mes: '', mes_example: '' };
  return new Blob([JSON.stringify({ spec: 'chara_card_v2', spec_version: '2.0', data }, null, 2)], { type: 'application/json' });
}

/** The answers given so far in the "Generate" questions. */
const draft: PersonalityGenFlow = {
  id: 'sample-draft',
  status: 'in_progress',
  current_step: 0,
  answers: {},
  generated_prompt: '',
  generated_about_me: '',
  generated_names: [],
  image_style: 'auto',
  created_at: ago(0),
  updated_at: ago(0),
};

export const PERSONALITY_ROUTES: readonly SampleRoute[] = [
  ['GET /personality', ({ query }) => paged(list(query).map(shown), query)],
  ['POST /personality', ({ body }) => create(body as unknown as CreatePersonalityRequest)],
  ['GET /personality/active-media-job', () => undefined],
  ['GET /personality/generate', () => draft],
  ['PUT /personality/generate/:id', ({ body }) => Object.assign(draft, body)],
  ['POST /personality/generate/:id/reset', () => Object.assign(draft, { current_step: 0, answers: {}, image_style: 'auto' })],
  ['GET /personality/generate/:id/active-job', () => undefined],
  ['GET /personality/:id', ({ params }) => shown(one(params['id']))],
  ['PUT /personality/:id', ({ params, body }) => update(params['id'], body as unknown as UpdatePersonalityRequest)],
  [
    'DELETE /personality/:id',
    ({ params }) => {
      if (personalities.length === 1) throw new SampleError(409, 'Someone has to stay.');
      remove(personalities, params['id']);
    },
  ],
  [
    'PUT /personality/:id/voice',
    ({ params, body }) => shown(Object.assign(one(params['id']), { voice: body as unknown as PersonalityVoice })),
  ],
  ['DELETE /personality/:id/voice', ({ params }) => shown(Object.assign(one(params['id']), { voice: null }))],
  ['GET /personality/:id/export/sillytavern', ({ params, query }) => card(params['id'], query.get('format'))],
  ['GET /personality/:id/expressions', ({ params }) => expressions[params['id']] ?? []],
  [
    'PUT /personality/:id/expressions/:key',
    ({ params, body }) => setExpression(params['id'], params['key'], body as UpdatePersonalityExpressionRequest),
  ],
  [
    'DELETE /personality/:id/expressions/:key',
    ({ params }) => {
      const rows = expressions[params['id']] ?? [];
      const index = rows.findIndex(r => r.expression_key === params['key']);
      if (index >= 0) rows.splice(index, 1);
    },
  ],
];
