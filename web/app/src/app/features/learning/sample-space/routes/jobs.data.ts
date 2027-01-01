import type { AgentJob } from '../../../../core/models/agent-job.model';
import { JOBS, PERSONALITIES, THREADS } from '../cast';
import { ago } from '../sample-route';
import { lastRun, readSchedule } from './schedule';
import { DAY_PLAN_SKILL, PLAIN_WORDS_SKILL } from './skills.data';

/** What Robin wrote when the job was new. */
export const LETTER_PROMPT_BEFORE = `Every Sunday, write me a letter about my week.

Go through our threads from the last seven days and tell me what happened, what I got done, what I left open and what is coming up. Mention work, the choir, Mum and Miso. Keep it warm and personal, not like a report, and take all the room you need.`;

/** The shorter one Juno put in its place, when Robin asked for shorter letters (the "Sunday letters" thread). */
export const LETTER_PROMPT = `Write Robin a letter about their week. 120 words at most, no headings, no lists.

Look through this week's threads first. Then pick:
- one thing that went well
- one thing that is still open
- one thing to look forward to

Skip everything else, even if it is interesting. If the week was quiet, say so in two lines and stop.
Only write what really happened. If you are not sure, leave it out.
End with one question.`;

const MORNING_PROMPT = `Tell Robin what today looks like. Five lines at most.

Check the calendar first. Start with the first thing that has a fixed time, and say when to leave the house for it.
Then name the one thing that is worth doing today, and why today.
Mention the weather only if it changes the plan.

If last night was a night shift, skip all of this. Say good night, and what time to get up.`;

const FLIGHTS_PROMPT = `Look up today's price for our flights to Kyoto: two seats, out on 6 April, back on 13 April, the ones we booked.

We paid $860 each. If they are under $780 now, say that first and add the link, because then we can ask for the difference back.
Otherwise one line is enough: the price today and where you saw it.

Do not suggest other flights. We are done choosing.`;

const LETTER_SCHEDULE = 'Every Sunday at 6pm';
const MORNING_SCHEDULE = 'Every day at 7am';
const FLIGHTS_SCHEDULE = 'Every Saturday at 10am';

/** When the last letter was posted. */
export const LAST_LETTER_AT = lastRun(LETTER_SCHEDULE);
/** Robin asked for shorter letters the morning after the one before that. */
export const LETTER_CHANGED_AT = new Date(Date.parse(LAST_LETTER_AT) - (7 * 24 - 14.02) * 3_600_000).toISOString();

function job(
  id: string,
  input: string,
  rest: Pick<AgentJob, 'title' | 'prompt' | 'run_count' | 'created_at'> & Partial<AgentJob>,
): AgentJob {
  const { schedule_type, schedule, timezone, next_runs } = readSchedule(input);
  return {
    id,
    user_id: 'sample-robin',
    schedule_input: input,
    schedule_type,
    schedule,
    timezone,
    follow_user_timezone: true,
    effective_timezone: timezone,
    status: 'active',
    next_run_at: next_runs[0],
    last_run_at: lastRun(input),
    parameters: [],
    parameter_values: {},
    rituals: [],
    updated_at: rest.created_at,
    ...rest,
  };
}

export const jobs: AgentJob[] = [
  job(JOBS.letter, LETTER_SCHEDULE, {
    title: 'Sunday letter',
    prompt: LETTER_PROMPT,
    chat_id: THREADS.letter,
    personality_id: PERSONALITIES.juno,
    run_count: 5,
    rituals: [PLAIN_WORDS_SKILL],
    created_at: ago(38),
    updated_at: LETTER_CHANGED_AT,
  }),
  job(JOBS.morning, MORNING_SCHEDULE, {
    title: 'Morning briefing',
    prompt: MORNING_PROMPT,
    chat_id: THREADS.morning,
    personality_id: PERSONALITIES.juno,
    run_count: 34,
    rituals: [DAY_PLAN_SKILL],
    created_at: ago(34),
  }),
  job(JOBS.flights, FLIGHTS_SCHEDULE, {
    title: 'Flight price watch',
    prompt: FLIGHTS_PROMPT,
    chat_id: THREADS.trip,
    personality_id: PERSONALITIES.atlas,
    run_count: 1,
    created_at: ago(8),
  }),
];

/** What each job writes when somebody presses "Run now". */
export const RUN_BY_HAND: Record<string, string> = {
  [JOBS.letter]: `Dear Robin,

You asked for this one early, so it is a short week.

The packing is settled, in the sense that Miso has slept on it. Your mum can lift her own bag. She'll mention that at the airport, and then again on the plane.

The bulb in the hall is still out. I said nothing.

On Thursday you sing, and there is one free evening after that. Please waste it.

What are you going to eat first in Kyoto?

Juno`,
  [JOBS.morning]: `Second briefing today, so this is the short one.

Your mum rings at four, and she'll have a list. Until then nothing has a fixed time.

If you go out anyway, take the library book with you.`,
  [JOBS.flights]: "$879 each just now, on the airline's own page. That's $19 more than you paid, so there is still nothing to claim back.",
};

export const RUN_NOTHING = `This is where the answer lands.

Nobody works in the sample space, so I can only show you the place. In your own account, your job would have written here just now.`;
