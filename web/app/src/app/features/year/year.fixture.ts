import { YearInReview } from '../../core/models/year-review.model';

/** A small, complete year for the specs; override what a test is about. */
export function aYear(over: Partial<YearInReview> = {}): YearInReview {
  return {
    year: 2026,
    timezone: 'UTC',
    messages_sent: 1200,
    messages_received: 1208,
    threads_started: 12,
    days_talked: 40,
    days: [
      { date: '2026-03-01', messages: 4 },
      { date: '2026-03-02', messages: 40 },
    ],
    longest_streak: { days: 9, start: '2026-03-01', end: '2026-03-09' },
    busiest_day: { date: '2026-03-02', messages: 40 },
    hours: Array.from({ length: 24 }, (_, h) => (h === 22 ? 50 : 10)),
    favorite_hour: 22,
    favorite_weekday: 2,
    personalities: [
      { id: 'p1', name: 'Atlas', cover_image_id: null, cover_image_url: null, messages: 2000, first_message_on: '2026-03-01' },
      { id: 'p2', name: 'Wren', cover_image_id: null, cover_image_url: null, messages: 1, first_message_on: '2026-03-02' },
    ],
    personality_count: 5,
    first_message: { date: '2026-03-01', chat_id: 'c1', chat_name: 'The garden', personality_name: 'Atlas', excerpt: 'Morning.' },
    longest_thread: { chat_id: 'c2', name: 'Lighthouses', messages: 1240 },
    made: { memories: 3, images: 2, files: 0, entities: 0 },
    has_earlier_year: false,
    ...over,
  };
}
