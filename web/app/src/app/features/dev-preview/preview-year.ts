import { YearDay, YearInReview, YearPersonality } from '../../core/models/year-review.model';

/**
 * Sample data for "Your year" in the UI preview. `/year/2026` is a full year, `/year/2025` one that
 * began in late December with a single personality, and every other year is empty.
 */
export function previewYear(year: number, firstThreadId: string): YearInReview {
  if (year === 2026) return fullYear(firstThreadId);
  if (year === 2025) return decemberJoiner(firstThreadId);
  return blank(year);
}

function blank(year: number): YearInReview {
  return {
    year,
    timezone: 'Europe/Berlin',
    messages_sent: 0,
    messages_received: 0,
    threads_started: 0,
    days_talked: 0,
    days: [],
    longest_streak: null,
    busiest_day: null,
    hours: Array.from({ length: 24 }, () => 0),
    favorite_hour: null,
    favorite_weekday: null,
    personalities: [],
    personality_count: 0,
    first_message: null,
    longest_thread: null,
    made: { memories: 0, images: 0, files: 0, entities: 0 },
    has_earlier_year: false,
  };
}

/** A plain drawn face on a colour, so portraits can be judged without a server. */
function portrait(sky: string, coat: string, skin: string): string {
  const svg =
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><rect width="100" height="100" fill="${sky}"/>` +
    `<circle cx="50" cy="42" r="20" fill="${skin}"/><path d="M12 100c2-28 18-36 38-36s36 8 38 36z" fill="${coat}"/>` +
    `<path d="M29 40c0-18 10-25 21-25s21 7 21 25c-6-9-12-12-21-12s-15 3-21 12z" fill="${coat}"/></svg>`;
  return `data:image/svg+xml,${encodeURIComponent(svg)}`;
}

function person(id: string, name: string, messages: number, first: string, cover: string | null, accent: string): YearPersonality {
  return { id, name, messages, first_message_on: first, cover_image_id: null, cover_image_url: cover, accent_color: accent };
}

function fullYear(firstThreadId: string): YearInReview {
  const days: YearDay[] = [];
  // A small fixed generator, so the sample looks the same on every load.
  let seed = 7;
  const next = () => (seed = (seed * 16807) % 2147483647) / 2147483647;
  for (let t = Date.UTC(2026, 0, 2); t <= Date.UTC(2026, 11, 22); t += 86_400_000) {
    const date = new Date(t).toISOString().slice(0, 10);
    const month = Number(date.slice(5, 7));
    const inStreak = date >= '2026-03-03' && date <= '2026-03-25';
    const away = date >= '2026-08-08' && date <= '2026-08-23';
    if (away || (!inStreak && next() > (month < 3 ? 0.55 : 0.7))) continue;
    days.push({ date, messages: date === '2026-06-14' ? 214 : 4 + Math.floor(next() ** 2 * 110) });
  }
  const total = days.reduce((sum, d) => sum + d.messages, 0);
  const sent = Math.floor(total * 0.49);
  return {
    ...blank(2026),
    messages_sent: sent,
    messages_received: total - sent,
    threads_started: 84,
    days_talked: days.length,
    days,
    longest_streak: { days: 23, start: '2026-03-03', end: '2026-03-25' },
    busiest_day: { date: '2026-06-14', messages: 214 },
    hours: [96, 31, 8, 0, 0, 2, 41, 188, 240, 162, 120, 131, 210, 176, 118, 104, 122, 190, 236, 301, 388, 452, 497, 260],
    favorite_hour: 22,
    favorite_weekday: 2,
    personalities: [
      person('atlas', 'Atlas', Math.floor(total * 0.52), '2026-01-02', portrait('#c9d8f0', '#33415f', '#e8b996'), '#5b7fd1'),
      person('wren', 'Wren', Math.floor(total * 0.21), '2026-01-19', portrait('#f3dcc4', '#8a4b2f', '#c98f6b'), '#c2703d'),
      person('ivo', 'Ivo of the Long Winter', Math.floor(total * 0.13), '2026-04-07', null, '#3f8f7a'),
      person('marlow', 'Marlow', Math.floor(total * 0.07), '2026-05-30', portrait('#d9ead3', '#3e5c3a', '#f1cfb2'), '#5a8a52'),
      person('juno', 'Juno', 212, '2026-09-12', null, '#a2528f'),
    ],
    personality_count: 7,
    first_message: {
      date: '2026-01-02',
      chat_id: firstThreadId,
      chat_name: 'The garden, again',
      personality_name: 'Atlas',
      excerpt: 'Morning. The frost got the rosemary after all. Where would you start, if you had one bed and a free Saturday?',
    },
    longest_thread: { chat_id: firstThreadId + '-long', name: 'A slow book about lighthouses', messages: 1240 },
    made: { memories: 87, images: 42, files: 12, entities: 9 },
    has_earlier_year: true,
  };
}

function decemberJoiner(firstThreadId: string): YearInReview {
  return {
    ...blank(2025),
    messages_sent: 14,
    messages_received: 15,
    threads_started: 1,
    days_talked: 3,
    days: [
      { date: '2025-12-19', messages: 11 },
      { date: '2025-12-20', messages: 4 },
      { date: '2025-12-22', messages: 14 },
    ],
    longest_streak: { days: 2, start: '2025-12-19', end: '2025-12-20' },
    busiest_day: { date: '2025-12-22', messages: 14 },
    hours: [0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 3, 7, 2, 0, 0],
    favorite_hour: 20,
    favorite_weekday: 1,
    personalities: [person('wren', 'Wren', 29, '2025-12-19', portrait('#f3dcc4', '#8a4b2f', '#c98f6b'), '#c2703d')],
    personality_count: 1,
    first_message: {
      date: '2025-12-19',
      chat_id: firstThreadId,
      chat_name: 'Hello',
      personality_name: 'Wren',
      excerpt: 'Hi. I am not sure what to say first.',
    },
    longest_thread: { chat_id: firstThreadId, name: 'Hello', messages: 29 },
    made: { memories: 1, images: 0, files: 0, entities: 0 },
  };
}
