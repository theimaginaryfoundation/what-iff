import type { Mood } from '../../../../core/models/mood.model';
import { RITUAL_SKILL_FIELD_DEFAULTS, type LoadedSkill, type Ritual } from '../../../../core/models/ritual.model';
import { THREADS } from '../cast';
import { SampleCall, SampleError, SampleRoute, ago, find, paged, remove } from '../sample-route';
import { DAY_PLAN_SKILL, modes, skillFiles, skills } from './skills.data';
import { CHATS } from './threads.data';

const skill = ({ params }: SampleCall): Ritual => find(skills, params['id'], 'Skill');
const mode = ({ params }: SampleCall): Mood => find(modes, params['id'], 'Mode');

/** The skills a personality took out by itself, by thread. */
const loaded: Record<string, Ritual[]> = {
  [THREADS.trip]: [DAY_PLAN_SKILL],
};

function matching(from: readonly Ritual[], query: URLSearchParams): Ritual[] {
  const search = (query.get('search') ?? query.get('name') ?? '').toLowerCase();
  const personalities = [...query.getAll('personality_ids'), ...query.getAll('personality_id')];
  const hotkeys = query.get('has_hotkeys');
  const sort = query.get('sort');
  const found = from.filter(
    s =>
      `${s.name} ${s.description} ${s.content}`.toLowerCase().includes(search) &&
      (query.get('global_only') !== 'true' || !s.personality_id) &&
      (!personalities.length || personalities.includes(s.personality_id ?? '')) &&
      (!hotkeys || !!s.hotkeys === (hotkeys === 'true')),
  );
  if (sort === 'created_desc') return found.sort((a, b) => b.created_at.localeCompare(a.created_at));
  if (sort === 'updated_desc') return found.sort((a, b) => b.updated_at.localeCompare(a.updated_at));
  return found.sort((a, b) => a.name.localeCompare(b.name));
}

/** Global skills, and those of the thread's own personality. */
function availableIn(chatId: string): Ritual[] {
  const personality = CHATS.find(c => c.id === chatId)?.personality_id;
  return skills.filter(s => !s.personality_id || s.personality_id === personality);
}

function createSkill(body: SampleCall['body']): Ritual {
  const created: Ritual = {
    ...RITUAL_SKILL_FIELD_DEFAULTS,
    id: crypto.randomUUID(),
    name: '',
    description: '',
    content: '',
    hotkeys: '',
    personality_id: null,
    created_at: ago(0),
    updated_at: ago(0),
    ...body,
  };
  skills.push(created);
  return created;
}

function createMode(body: SampleCall['body']): Mood {
  const created: Mood = {
    id: crypto.randomUUID(),
    name: '',
    description: '',
    prompt_snippet: '',
    image_ids: [],
    ritual_ids: [],
    personality_ids: [],
    created_at: ago(0),
    updated_at: ago(0),
    ...body,
  };
  modes.unshift(created);
  return created;
}

export const SKILL_ROUTES: readonly SampleRoute[] = [
  ['GET /ritual', ({ query }) => paged(matching(skills, query), query)],
  ['POST /ritual', ({ body }) => createSkill(body)],
  ['GET /ritual/:id', skill],
  ['PUT /ritual/:id', call => Object.assign(skill(call), call.body, { updated_at: ago(0) })],
  ['DELETE /ritual/:id', ({ params }) => remove(skills, params['id'])],
  ['GET /ritual/:id/files', ({ params }) => skillFiles[params['id']] ?? []],
  ['DELETE /ritual/:id/files/:file', ({ params }) => remove(skillFiles[params['id']] ?? [], params['file'])],
  [
    'GET /ritual/:id/export',
    () => {
      throw new SampleError(409, 'Exporting is switched off in the sample space. It works in your own account.');
    },
  ],
  ['GET /chat/:id/available-rituals', ({ params, query }) => paged(matching(availableIn(params['id']), query), query)],
  [
    'GET /chat/:id/loaded-skills',
    ({ params }): LoadedSkill[] => (loaded[params['id']] ?? []).map(({ id, slug, name, description }) => ({ id, slug, name, description })),
  ],
  ['DELETE /chat/:id/loaded-skills/:skill', ({ params }) => remove(loaded[params['id']] ?? [], params['skill'])],

  [
    'GET /mood',
    ({ query }) => {
      const name = query.get('name')?.toLowerCase() ?? '';
      return paged(
        modes.filter(m => m.name.toLowerCase().includes(name)),
        query,
      );
    },
  ],
  ['POST /mood', ({ body }) => createMode(body)],
  ['GET /mood/:id', mode],
  ['PUT /mood/:id', call => Object.assign(mode(call), call.body, { updated_at: ago(0) })],
  ['DELETE /mood/:id', ({ params }) => remove(modes, params['id'])],
  [
    'POST /mood/:id/personalities',
    call => {
      Object.assign(mode(call), call.body);
    },
  ],
];
