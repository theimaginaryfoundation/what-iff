import type { SearchResponse, SearchResult, SearchSectionType } from '../../../../core/models/search.model';
import type { SampleRoute } from '../sample-route';
import { files } from './files.data';
import { memories } from './memory.data';
import { personalities } from './personalities.data';
import { skills } from './skills.data';
import { CHATS } from './threads.data';

interface Item {
  readonly id: string;
  readonly label: string;
  readonly text?: string | null;
  readonly route: string;
}

/** What the command palette can find. Read at each search, so it knows what changed in this visit. */
const SECTIONS: readonly [SearchSectionType, () => Item[]][] = [
  ['chat', () => CHATS.map(c => ({ id: c.id, label: c.name ?? '', route: `/chat/${c.id}` }))],
  ['personality', () => personalities.map(p => ({ id: p.id, label: p.name, text: p.system_prompt, route: `/personality/${p.id}` }))],
  ['ritual', () => skills.map(s => ({ id: s.id, label: s.name, text: s.description, route: `/skills/${s.id}` }))],
  ['memory', () => memories.map(m => ({ id: m.id, label: m.content, route: `/memories/${m.id}` }))],
  ['image', () => files.map(f => ({ id: f.id, label: f.name, text: f.description, route: '/gallery' }))],
];

export const SEARCH_ROUTES: readonly SampleRoute[] = [
  [
    'GET /search',
    ({ query }): SearchResponse => {
      const wanted = (query.get('query') ?? '').trim().toLowerCase();
      const limit = Number(query.get('limit_per_type')) || 5;
      const hits = (type: SearchSectionType, items: Item[]): SearchResult[] =>
        items
          .filter(item => `${item.label} ${item.text ?? ''}`.toLowerCase().includes(wanted))
          .slice(0, limit)
          .map(({ id, label, text, route }) => ({ id, label, description: text?.slice(0, 120), route, icon_type: type, score: 1 }));
      return { query: wanted, sections: SECTIONS.map(([type, items]) => ({ type, results: hits(type, items()) })) };
    },
  ],
];
