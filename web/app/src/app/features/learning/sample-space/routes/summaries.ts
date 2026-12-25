import { THREADS } from '../cast';

/** The trip as Juno summed it up at the first checkpoint, before there was an inn. */
export const TRIP_SUMMARY_BEFORE = `Robin and their mother Elena are going to Kyoto from 6 to 13 April. Flights are booked at $860 each.

Elena has a new knee and hates crowds, so they agreed on a shape for every day: one quiet thing in the morning, one nice meal, nothing after four. The budget is $2,400 for the two of them, flights apart.

Next: find an inn. Ground floor, near the river, small enough that somebody knows their names.`;

/** The summary of each thread by id. The thread, the Summaries tab and the compaction log share this one text. */
export const SUMMARIES: Record<string, string> = {
  [THREADS.trip]: `Robin and their mother Elena are going to Kyoto from 6 to 13 April. Flights are paid, $860 each.

They looked at three places to stay and booked the small inn by the river: a ground-floor room, seven nights, $1,190. With food, trains, gardens and a pottery class the plan comes to about $2,060 of the $2,400, so $340 is still free.

Every day has one quiet thing in the morning and one nice meal, and stops at four. Places with long stairs were crossed off, and so was anything Elena called "very popular". Priya feeds Miso.

Still open: which morning for the pottery class.`,
  [THREADS.letter]: `Every Sunday at six Juno writes Robin a letter about the week. The first ones were long. Robin likes them best when they pick one or two things, and answers most of them, usually on Monday, often about Miso.

Robin is on nights every other week, so in those weeks the letter waits quietly and asks for nothing.`,
  [THREADS.story]: `Robin and Marlow are writing "The Lamp at Skerry Point". Ansa Rook has kept the light alone for eleven years. On a slow night she sends the word "Hello" with the shutter, and three nights later something answers from where there is no land.

Agreed: the answers are never explained, and Ansa never asks who. Two short scenes are written. Next: what she puts in the log about it, if anything.`,
};
