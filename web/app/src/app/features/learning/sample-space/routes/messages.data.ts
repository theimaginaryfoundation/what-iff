import type { ChatMessage } from '../../../../core/models/message.model';
import { ENERGY_MESSAGES } from './energy.data';
import { IMPORTED_MESSAGES } from './imports.data';
import { LETTER_MESSAGES, MORNING_MESSAGES } from './letter.data';
import { CHOIR_MESSAGES, FAMILY_MESSAGES, NEW_FRIEND_MESSAGES, PACKING_MESSAGES, SURPRISE_MESSAGES } from './small-threads.data';
import { STORY_MESSAGES } from './story.data';
import { TRIP_MESSAGES } from './trip.data';

/** Every message of every thread, oldest first. */
export const MESSAGES: ChatMessage[] = [
  ...IMPORTED_MESSAGES,
  ...STORY_MESSAGES,
  ...LETTER_MESSAGES,
  ...TRIP_MESSAGES,
  ...SURPRISE_MESSAGES,
  ...ENERGY_MESSAGES,
  ...CHOIR_MESSAGES,
  ...FAMILY_MESSAGES,
  ...MORNING_MESSAGES,
  ...PACKING_MESSAGES,
  ...NEW_FRIEND_MESSAGES,
].sort((a, b) => a.sent_at.localeCompare(b.sent_at));

export const messagesOf = (chatId: string): ChatMessage[] => MESSAGES.filter(m => m.chat_id === chatId);
