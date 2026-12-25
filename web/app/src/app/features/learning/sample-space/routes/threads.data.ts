import type { Chat } from '../../../../core/models/chat.model';
import type { Model } from '../../../../core/models/model.model';
import { PERSONALITIES, THREADS } from '../cast';
import { ago } from '../sample-route';
import { EVERYDAY_MODEL, STRONG_MODEL } from './account';

/** Old chats brought over from another app, besides `THREADS.sourdough`. Nothing else links to them. */
export const IMPORTED = {
  japanese: '5a3b1c00-0000-4000-8000-0000000001b1',
  movingDay: '5a3b1c00-0000-4000-8000-0000000001b2',
  nightShifts: '5a3b1c00-0000-4000-8000-0000000001b3',
} as const;

function chat(id: string, name: string, created_at: string, extra: Partial<Chat>): Chat {
  return {
    id,
    user_id: 'sample-robin',
    name,
    tags: [],
    is_favorite: false,
    archived: false,
    is_auto_mood: true,
    unread_count: 0,
    context_scope: 'account',
    created_at,
    updated_at: created_at,
    ...extra,
  };
}

function thread(
  id: string,
  name: string,
  personality: string,
  created_at: string,
  extra: Partial<Chat> = {},
  model: Model = EVERYDAY_MODEL,
): Chat {
  return chat(id, name, created_at, { personality_id: personality, model_id: model.id, ...extra });
}

/** An import belongs to nobody in the cast, and it keeps the dates it came with. */
const imported = (id: string, name: string, days: number): Chat => chat(id, name, ago(days), { archived: true });

/** Robin's threads. What depends on other data (names, last message, unread) is filled in when they are read. */
export const CHATS: Chat[] = [
  thread(THREADS.newFriend, 'Someone to practise with', PERSONALITIES.juno, ago(0, 0, 14)),
  thread(THREADS.morning, 'Morning briefing', PERSONALITIES.juno, ago(34)),
  thread(THREADS.trip, 'Kyoto with Mum', PERSONALITIES.juno, ago(9, 5, 13), { is_favorite: true, tags: ['travel', 'trip'] }),
  thread(THREADS.packing, 'Packing for April', PERSONALITIES.juno, ago(1, 5), { tags: ['trip'] }),
  thread(THREADS.story, 'The Lamp at Skerry Point', PERSONALITIES.marlow, ago(24, 0, 5), { is_favorite: true, tags: ['writing'] }),
  thread(THREADS.letter, 'Sunday letters', PERSONALITIES.juno, ago(38, 1)),
  thread(THREADS.energy, 'Why is the power bill up?', PERSONALITIES.atlas, ago(4, 3, 5), { tags: ['home'] }, STRONG_MODEL),
  thread(THREADS.surprise, "Mum's birthday", PERSONALITIES.juno, ago(5, 2, 10), { context_scope: 'sandbox' }),
  thread(THREADS.choir, 'Choir, #rehearsals', PERSONALITIES.juno, ago(19), { context_scope: 'sandbox', tags: ['choir'] }),
  thread(THREADS.family, 'The Family, #kyoto', PERSONALITIES.juno, ago(9), { context_scope: 'sandbox', tags: ['trip'] }),
  imported(THREADS.sourdough, 'Sourdough starter rescue', 432),
  imported(IMPORTED.japanese, 'Hiragana in two weeks?', 467),
  imported(IMPORTED.nightShifts, 'Sleeping after night shifts', 511),
  imported(IMPORTED.movingDay, 'Moving day checklist', 548),
];
