import type { ChatMessage } from '../../../../core/models/message.model';
import { JOBS, MOMENTS, PERSONALITIES, THREADS } from '../cast';
import { ago, find } from '../sample-route';
import { LAST_LETTER_AT, LETTER_CHANGED_AT, LETTER_PROMPT, LETTER_PROMPT_BEFORE, jobs } from './jobs.data';
import { MEMORIES, memories } from './memory.data';
import { asked, call, jobRun, replied } from './message';

const juno = PERSONALITIES.juno;
const letterJob = find(jobs, JOBS.letter, 'Job');
const morningJob = find(jobs, JOBS.morning, 'Job');

/** So many days and hours before or after a time. */
function from(time: string, days: number, hours = 0): string {
  return new Date(Date.parse(time) + (days * 24 + hours) * 3_600_000).toISOString();
}

function letter(weeksAgo: number, prompt: string, message: string): ChatMessage {
  return replied(
    THREADS.letter,
    from(LAST_LETTER_AT, -7 * weeksAgo),
    { who: juno, face: 'content', sizes: { history_turn: 540 } },
    message,
    {
      job_run: { ...jobRun(letterJob), prompt },
    },
  );
}

const jobMade = call(
  'create_agent_job',
  { title: letterJob.title, prompt: LETTER_PROMPT_BEFORE, schedule_input: letterJob.schedule_input },
  { success: true, agent_job_id: letterJob.id, title: letterJob.title, schedule_input: letterJob.schedule_input, status: 'active' },
);
const jobChanged = call(
  'update_agent_job',
  { job_id: letterJob.id, prompt: LETTER_PROMPT },
  {
    success: true,
    agent_job_id: letterJob.id,
    updated: ['prompt'],
    title: letterJob.title,
    prompt: LETTER_PROMPT,
    schedule_input: letterJob.schedule_input,
    timezone: letterJob.timezone,
    follows_user_timezone: true,
    schedule_type: letterJob.schedule_type,
    status: 'active',
    next_run_at: letterJob.next_run_at,
    thread_id: THREADS.letter,
  },
);
const joke = find(memories, MEMORIES.vacuumPresent, 'Memory');

/** "Sunday letters": what the weekly job writes, and Robin answering. */
export const LETTER_MESSAGES: ChatMessage[] = [
  asked(
    THREADS.letter,
    ago(38, 0, 50),
    'Could you write me a letter every Sunday? A real one, about my week. With the shifts I keep forgetting that things happened.',
  ),
  replied(
    THREADS.letter,
    ago(38, 0, 49),
    { who: juno, face: 'happy', calls: [jobMade] },
    "Every Sunday at six, then. I'll go through what you told me and write down the good bits. You bring the tea.",
    { id: MOMENTS.jobMade },
  ),
  letter(
    2,
    LETTER_PROMPT_BEFORE,
    `Dear Robin,

Not much happened this week, and I'm going to tell you all of it.

You worked three days and complained about one of them, which is a good week. On Tuesday you made soup for four and ate it alone over three days. By Thursday you were calling it "the soup" in a certain tone.

Choir was on Thursday too. The altos have the tune for once, and you all sounded so surprised that you stopped singing it.

Your mum has found a cup from 1987 that she doesn't remember making. She's proud of it and annoyed with the handle.

Miso sat in the box the lamp came in. The lamp is still on the floor. It's a nice box.

Still open: the lamp, the bulb in the hall, and the landlord's message. Coming up: nights from Monday, so eat something green while you can.

Juno`,
  ),
  asked(THREADS.letter, from(LAST_LETTER_AT, -14, 13), "It IS a nice box. Thank you, I'd forgotten the cup."),
  replied(
    THREADS.letter,
    from(LAST_LETTER_AT, -14, 13.02),
    { who: juno, face: 'happy', sizes: { history_turn: 890 } },
    'She sent you four photos of the handle. I think she wants you to be annoyed with it as well.',
  ),
  letter(
    1,
    LETTER_PROMPT_BEFORE,
    `Dear Robin,

It was a full one, so get a cup of something and sit down.

Work first. Three nights, and then the day when you said you'd sleep and cleaned the oven instead. The new colleague has found the good pens, which means everybody has now found the good pens. You said the ward was quiet on the last night, and then remembered that nobody is supposed to say that out loud.

At choir the altos were asked to be "less careful". You've been thinking about it ever since. Wen brought cake, and it was gone before the break.

At home, Miso pushed a pen off the desk, then another pen, then the small plant. The plant is fine. It lives on the shelf now, where the pens used to be.

Your mum rang twice. Once about her knee, which is behaving, and once to ask if you're eating. You said yes. I've seen what you call dinner after a night shift, and I'll allow it.

Still open: the bulb in the hall, the library book, the landlord's message, and the parcel downstairs that isn't yours. Coming up: choir, a dentist you've moved twice, and a free Saturday that I would like you to leave alone.

That's all of it, I think. Write back when you've slept.

Juno`,
  ),
  asked(
    THREADS.letter,
    from(LAST_LETTER_AT, -7, 14),
    'I loved this, and it took me two trains and a lunch break to read. Could they be shorter? One good thing, one loose end, one thing to look forward to. And no lists, lists feel like work.',
  ),
  replied(
    THREADS.letter,
    LETTER_CHANGED_AT,
    { who: juno, face: 'content', sizes: { history_turn: 1480, tool_result: 420 }, calls: [jobChanged] },
    `Done, I rewrote the job. 120 words at most, no lists, and one question at the end so that you have something to answer.

The oven would have made it in either way.`,
    { id: MOMENTS.jobChanged },
  ),
  letter(
    0,
    LETTER_PROMPT,
    `Dear Robin,

You booked the flights. For as long as I've known you, Kyoto was "one day", and now the day has a date. Your mum cried, so it counts double.

The bulb in the hall is still out. It has been in three letters now, and I'm starting to think of it as a friend.

Thursday is choir, and you finally know the alto line in the second half. Sing it like you know it.

What did Miso break this week? You went quiet when I asked.

Juno`,
  ),
  asked(THREADS.letter, ago(2, 4, 12), "Home. Twelve hours. Please don't ask me anything."),
  replied(
    THREADS.letter,
    ago(2, 4, 11),
    { who: juno, face: 'tired', sizes: { history_turn: 1720 } },
    `I won't. There's soup in the freezer, and whatever it is can wait until you've slept.

Good night, Robin.`,
    { checkpoint_completed_at: ago(2, 4) },
  ),
  asked(
    THREADS.letter,
    ago(1, 1, 6),
    'Priya vacuumed next door for twenty minutes. Miso is behind the washing machine and has not come out.',
  ),
  replied(
    THREADS.letter,
    ago(1, 1, 5),
    { who: juno, face: 'sad', sizes: { checkpoint_summary: 170, history_turn: 60 } },
    'Twenty minutes is a long war. Put the good biscuits by the door and look the other way. Pride lasts about an hour.',
  ),
  asked(
    THREADS.letter,
    ago(0, 19, 2),
    'Out after fifty minutes. Should I get Miso a vacuum cleaner for the birthday, so they can make up?',
  ),
  replied(
    THREADS.letter,
    ago(0, 19),
    {
      who: juno,
      face: 'happy',
      sizes: { checkpoint_summary: 170, history_turn: 190 },
      calls: [
        call(
          'create_memory',
          { content: joke.content, scope: 'User' },
          { success: true, memory_id: joke.id, content: joke.content, scope: 'User' },
        ),
      ],
    },
    "A small one, with a bow. I'll write it down.",
  ),
];

function briefing(daysAgo: number, face: 'tired' | 'content', message: string, unread = false): ChatMessage {
  return replied(
    THREADS.morning,
    from(morningJob.last_run_at ?? ago(0), -daysAgo),
    { who: juno, face, sizes: { history_turn: 260, tool_result: 640 } },
    message,
    {
      job_run: jobRun(morningJob),
      read_status: unread ? 'unread' : 'read',
    },
  );
}
const yesterday = from(morningJob.last_run_at ?? ago(0), -1);

/** "Morning briefing": what the daily job writes. */
export const MORNING_MESSAGES: ChatMessage[] = [
  briefing(
    2,
    'tired',
    `You worked last night, so this is a good night. Curtains, phone in the kitchen, up at three.

Nothing needs you before then.`,
  ),
  briefing(
    1,
    'content',
    `Dentist at 10:20. Leave at ten and take the tram, there's nowhere to park.

Worth doing today: the message to your landlord. It's four lines, and it has been waiting for four weeks.

Rain from noon. The coat, not the jacket.`,
  ),
  asked(THREADS.morning, from(yesterday, 0, 1.2), 'Sent it from the tram. He answered in two words.'),
  replied(
    THREADS.morning,
    from(yesterday, 0, 1.22),
    { who: juno, face: 'happy', sizes: { history_turn: 420 } },
    "Four weeks for two words. I hope they were good ones. That's the day done, everything else is extra.",
  ),
  briefing(
    0,
    'content',
    `Nothing fixed until four, when your mum rings about the trip. She'll have a list.

Worth doing today: the library book. It's due tomorrow, and it's on top of the fridge.

No rain. Miso has the window, so the desk is yours.`,
    true,
  ),
];
