import { PERSONALITIES } from '../cast';
import type { SampleRoute } from '../sample-route';
import { CHATS } from './threads.data';
import { RELAY_TOOLS, TOOLS } from './tools.data';

/** Which of them a thread has switched off is on the thread itself (`disabled_tools`). */
export const TOOL_ROUTES: readonly SampleRoute[] = [
  [
    'GET /tools',
    ({ query }) => {
      const personality = CHATS.find(c => c.id === query.get('chat_id'))?.personality_id;
      return personality === PERSONALITIES.juno ? [...TOOLS, ...RELAY_TOOLS] : TOOLS;
    },
  ],
];
