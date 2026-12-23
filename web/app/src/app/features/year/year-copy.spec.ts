import * as copy from './year-copy';
import { aYear } from './year.fixture';

const december = new Date(2026, 11, 20);
const june = new Date(2026, 5, 20);

describe('year copy', () => {
  it('opens with who, how much and when', () => {
    expect(copy.opening(aYear(), december)).toBe(`You, Atlas and 4 others exchanged ${(2408).toLocaleString()} messages this year.`);
    expect(copy.opening(aYear(), new Date(2027, 0, 3))).toContain('messages in 2026.');
    expect(copy.opening(aYear({ personality_count: 2 }), december)).toContain('You, Atlas and Wren exchanged');
    expect(copy.opening(aYear({ personality_count: 1 }), december)).toContain('You and Atlas exchanged');
    expect(copy.opening(aYear({ personality_count: 0, personalities: [] }), december)).toContain('You exchanged');
  });

  it('does not claim an exchange when nothing came back', () => {
    const alone = aYear({ messages_sent: 1, messages_received: 0 });
    expect(copy.opening(alone, december)).toBe('You sent 1 message this year.');
    expect(copy.openingDetail(alone)).toBeNull();
  });

  it('uses singular words for one', () => {
    expect(copy.calendarHeadline(aYear({ days_talked: 1 }))).toBe('You talked on one day.');
    expect(copy.personLine(aYear().personalities[1])).toMatch(/^1 message, on /);
    expect(copy.madeHeadline(aYear({ made: { memories: 1, images: 0, files: 0, entities: 0 } }))).toBe('Together you saved 1 memory.');
  });

  it('counts the personalities it does not name', () => {
    expect(copy.morePeople(aYear())).toBe('And 3 more.');
    expect(copy.morePeople(aYear({ personality_count: 3 }))).toBe('And one more.');
    expect(copy.morePeople(aYear({ personality_count: 2 }))).toBeNull();
  });

  it('calls an hour a habit only after enough days and messages', () => {
    expect(copy.rhythmHeadline(aYear())).toMatch(/^You wrote most around .+ on a Tuesday\.$/);
    expect(copy.hasHabits(aYear({ days_talked: 3 }))).toBe(false);
    expect(copy.hasHabits(aYear({ messages_sent: 12 }))).toBe(false);
  });

  it('leads with the streak or busiest day when there is no habit, and does not repeat it', () => {
    const few = aYear({ days_talked: 4 });
    expect(copy.rhythmHeadline(few)).toContain('9 days in a row');
    expect(copy.rhythmLines(few)).toEqual([copy.busiestDay(few)]);
    expect(copy.rhythmHeadline(aYear({ days_talked: 1, longest_streak: { days: 1, start: '2026-03-01', end: '2026-03-01' } }))).toBeNull();
  });

  it('keeps a sandboxed thread to its date and length', () => {
    const r = aYear({ first_message: { date: '2026-03-01' }, longest_thread: { messages: 1240 } });
    expect(copy.firstMessageHeadline(r)).not.toContain('with a message to');
    expect(copy.longestThread(r)).toEqual({ before: `Your longest thread ran to ${(1240).toLocaleString()} messages.`, after: '' });
  });

  it('says so when the first thread became the longest, and nothing about a short one', () => {
    expect(copy.longestThread(aYear({ longest_thread: { chat_id: 'c1', name: 'The garden', messages: 20 } }))?.before).toContain(
      'That thread became your longest',
    );
    expect(copy.longestThread(aYear({ longest_thread: { chat_id: 'c2', name: 'Hi', messages: 4 } }))).toBeNull();
  });

  it('lists only what was made, and links to where it is kept', () => {
    const r = aYear({ made: { memories: 3, images: 2, files: 1, entities: 1 } });
    expect(copy.madeHeadline(r)).toBe('Together you made 2 images and 1 file, and saved 3 memories and 1 page of notes.');
    expect(copy.madePlaces(r).map(p => p.name)).toEqual(['Gallery', 'Memories']);
    expect(copy.madeHeadline(aYear({ made: { memories: 0, images: 0, files: 0, entities: 0 } }))).toBeNull();
  });

  it('speaks of a year that is not over yet as "so far"', () => {
    expect(copy.title(2026, june)).toBe('Your 2026 so far');
    expect(copy.title(2026, december)).toBe('Your 2026');
    expect(copy.closing(2026, june)).toBe('The rest of the year is still to come.');
  });
});
