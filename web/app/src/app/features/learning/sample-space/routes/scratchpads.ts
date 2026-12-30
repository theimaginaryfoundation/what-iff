import { PERSONALITIES, THREADS } from '../cast';

/** Juno's notes from before the last checkpoint of the trip. "Revert to this" in the compaction log brings them back. */
export const JUNO_NOTES_BEFORE = `# Robin

- Nurse, nights every other week. After a night shift: short answers, nothing that needs deciding.
- Vegetarian. Trains over buses, always.
- Genmaicha, not coffee.
- Alto in the Riverside Choir. Rehearsals on Thursdays.
- Flat on Harbour Street with Miso, a grey cat at war with the vacuum cleaner.
- One question at a time. Robin will say so if I forget.

## Kyoto with Elena, 6 to 13 April
- Flights booked, $860 each.
- Elena's new knee: no long stairs, sit down every half hour.
- Elena likes gardens and anything made of clay. Hates crowds.
- One quiet thing each morning, one nice meal a day, nothing after four.
- $2,400 for the two of them, flights apart.
- Still looking for an inn: ground floor, near the river.`;

/** What she made of them at that checkpoint. The line about Elena's knee got lost. */
export const JUNO_NOTES = `# Robin

- Nurse, nights every other week. After a night shift: short answers, nothing that needs deciding.
- Vegetarian. Trains over buses, always.
- Genmaicha, not coffee.
- Alto in the Riverside Choir. Rehearsals on Thursdays.
- Flat on Harbour Street with Miso, a grey cat at war with the vacuum cleaner.
- One question at a time. Robin will say so if I forget.

## Kyoto with Elena, 6 to 13 April
- Flights booked, $860 each.
- Elena likes gardens and anything made of clay. Hates crowds.
- One quiet thing each morning, one nice meal a day, nothing after four.
- $2,400 for the two of them, flights apart. About $340 of it is still free.
- Inn by the river booked, ground-floor room, seven nights.
- Priya feeds Miso. Write her a note about the vacuum.
- Still open: which morning for the pottery class.`;

/** The scratchpad of each personality by id. All its threads, the compaction log and its own page share this one text. */
export const SCRATCHPADS: Record<string, string> = {
  [PERSONALITIES.juno]: JUNO_NOTES,
  [PERSONALITIES.atlas]: `# Robin

- Wants the sums shown, then the answer in one line.
- Nights every other week, so the household runs at odd hours. Check that before blaming an appliance.
- Flat on Harbour Street since last autumn. Electric heating and an old tumble dryer that came with the place.
- Meter readings: meter-readings.csv, one row a week.
- Kyoto flights: paid, $860 each. The price watch is done.`,
  [PERSONALITIES.marlow]: `# Robin, and The Lamp at Skerry Point

- Robin writes after night shifts. The tired drafts are often the good ones.
- Wants less explaining. If a line says what the reader already feels, cut it.
- The keeper is Ansa Rook. Eleven years alone at Skerry Point.
- Rule we agreed on: the answers in the light are never explained.
- Draft: The Lamp.md. Next is the night the answer comes before she asks.`,
};

/** A private thread has notes of its own, by the id of the thread. */
export const SANDBOX_NOTES: Record<string, string> = {
  [THREADS.surprise]: `- Robin's mum turns 70 in June. She thinks it's a quiet lunch.
- It is a garden party with her old pottery students. Eleven so far.
- She hates crowds: a chair of her own, and a door she can close.
- One of the students bakes. The cake will be a kiln.`,
  [THREADS.choir]: `- This thread is the #rehearsals channel. Several people write here.
- Lists for dates and jobs. Wen usually knows who has the key.`,
  [THREADS.family]: `- This thread is the #kyoto channel in the family's server. Elena is the one travelling.
- Aunt Rosa has been there and has tips. Keep them for Elena.`,
};
