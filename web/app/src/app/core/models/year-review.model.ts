import { PersonalityThumbnailCircle } from './personality.model';

/** One person's year with their personalities (GET /user/year/{year}). Dates are YYYY-MM-DD in `timezone`. */
export interface YearInReview {
  year: number;
  timezone: string;
  messages_sent: number;
  messages_received: number;
  threads_started: number;
  days_talked: number;
  /** One entry for each day the person wrote on, in order. */
  days: YearDay[];
  longest_streak: { days: number; start: string; end: string } | null;
  busiest_day: YearDay | null;
  /** Messages the person wrote in each hour of the day, from midnight. */
  hours: number[];
  favorite_hour: number | null;
  /** 0 is Sunday. */
  favorite_weekday: number | null;
  /** The ones talked with most, at most five; `personality_count` is all of them. */
  personalities: YearPersonality[];
  personality_count: number;
  /** Only `date` is set when it was written in a sandboxed thread. */
  first_message: { date: string; chat_id?: string; chat_name?: string; personality_name?: string; excerpt?: string } | null;
  /** Without id and name when the thread is sandboxed. */
  longest_thread: { chat_id?: string; name?: string; messages: number } | null;
  made: { memories: number; images: number; files: number; entities: number };
  has_earlier_year: boolean;
}

export interface YearDay {
  date: string;
  messages: number;
}

export interface YearPersonality {
  id: string;
  name: string;
  cover_image_id: string | null;
  cover_image_url: string | null;
  thumbnail_circle?: PersonalityThumbnailCircle;
  accent_color?: string;
  messages: number;
  first_message_on: string;
}
