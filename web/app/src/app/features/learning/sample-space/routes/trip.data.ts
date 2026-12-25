import type { ChatMessage } from '../../../../core/models/message.model';
import { FILES, JOBS, PERSONALITIES, THREADS } from '../cast';
import { ago, find } from '../sample-route';
import { attachment } from './files.data';
import { jobs } from './jobs.data';
import { CONFIDENCE, memories } from './memory.data';
import { asked, call, jobRun, replied } from './message';

const TRIP = THREADS.trip;
const juno = PERSONALITIES.juno;

const priceWatch = find(jobs, JOBS.flights, 'Job');

/** The memory Juno saves in the last reply below. */
const CLASS_MEMORY = {
  id: '71c0bb12-0000-4000-8000-0000000000bb',
  content:
    'Elena and Robin are looking at a class at Kiln Street Studio: two hours, six people, proper chairs, $55 each. Mornings of 8 and 10 April.',
  at: ago(0, 4),
};
memories.push({
  id: CLASS_MEMORY.id,
  content: CLASS_MEMORY.content,
  level: 'thread',
  chat_id: TRIP,
  type: 'Context',
  status: 'active',
  provenance: 'user',
  confidence: CONFIDENCE.high,
  starred: false,
  created_at: CLASS_MEMORY.at,
  updated_at: CLASS_MEMORY.at,
});

const priceSearch = call(
  'web_search',
  { query: 'Kyoto daily budget two people small inn food trains April', recency: 'year', max_results: 3 },
  {
    query: 'Kyoto daily budget two people small inn food trains April',
    results: [
      {
        title: 'What a slow week in Kyoto costs',
        url: 'https://slowkyoto.example/what-a-week-costs',
        snippet: 'Two people who eat one proper meal a day and picnic for the rest spend about $80 a day on food.',
      },
      {
        title: 'Small inns by the river: prices in spring',
        url: 'https://riverside-inns.example/spring-prices',
        snippet: 'A ground-floor room for two is $150 to $190 a night in the second week of April, breakfast included.',
      },
      {
        title: 'Getting around by train and tram',
        url: 'https://kyoto-by-rail.example/tickets',
        snippet: 'Single rides are $2 to $3. A day out to Uji and back is about $6 each.',
      },
    ],
  },
);

const innPage = call(
  'fetch_page',
  { url: 'https://willow-river-inn.example/rooms', objective: 'steps at the entrance, ground-floor rooms, bed height' },
  {
    url: 'https://willow-river-inn.example/rooms',
    title: 'Rooms at the Willow River Inn',
    content:
      '# Rooms\n\nWe have seven rooms. Two are on the ground floor and look out on the garden.\n\n## Garden room, for two\n\n- $170 a night, breakfast at eight\n- futon or raised frame, please ask\n- bathroom with a rail\n\nThe river is two minutes from the door. The tram is five.\n\n## Getting in\n\nThe front door is always open until ten in the evening. Shoes off, slippers on.',
  },
);

const planWritten = call(
  'agent_file_write',
  {
    action: 'create',
    path: 'Kyoto plan.md',
    content: '# Kyoto, 6 to 13 April\n\nRobin and Elena. One quiet thing each morning, one nice meal a day, nothing after four.',
  },
  { success: true, action: 'create', file: { id: FILES.itinerary, path: 'Kyoto plan.md', bytes: 1604, lines: 41, editable: true } },
);

const CLASS_PAGE = 'https://kiln-street-studio.example/classes';
const LANE_PROMPT =
  'A narrow lane in Kyoto at dusk, paper lanterns lit, wet stones. Two people from behind, Robin and an older woman with white hair and a stick, walking slowly.';

const showpiece = [
  call(
    'web_search',
    { query: 'small pottery class Kyoto beginners chairs two hours April', recency: 'year', max_results: 4 },
    {
      query: 'small pottery class Kyoto beginners chairs two hours April',
      results: [
        {
          title: 'Classes at Kiln Street Studio',
          url: CLASS_PAGE,
          snippet: 'Six people, two hours, at a table. Mornings at half past nine.',
        },
        {
          title: 'Pottery in Kyoto if you cannot kneel',
          url: 'https://slowkyoto.example/pottery-sitting-down',
          snippet: 'Most studios use low stools. Three have proper tables, and one of those is on the flat side of the hill.',
        },
        {
          title: 'Throw a bowl in 45 minutes!',
          url: 'https://bowl-express.example/book',
          snippet: 'Groups of up to thirty. Free video of your session.',
        },
      ],
    },
  ),
  call(
    'fetch_page',
    { url: CLASS_PAGE, objective: 'dates 6 to 13 April, group size, seating, stairs, price' },
    {
      url: CLASS_PAGE,
      title: 'Classes at Kiln Street Studio',
      content:
        '# Morning class\n\nTwo hours, six people at most. We work at a table and there are chairs with backs.\n\n- $55 for each person: clay, glaze, firing\n- one step at the door\n- we post your bowls home about three weeks later, included\n\n## April\n\nPlaces left on the **8th** and the **10th**, both at half past nine.\n\n## Good to know\n\nNo experience needed. Please, no filming in the workshop: the potters are shy and so is the cat.',
    },
  ),
  call(
    'generate_image',
    { prompt: LANE_PROMPT, count: 1, quality: 'medium', aspect_ratio: 'square', filename_prefix: 'Lantern lane' },
    {
      success: true,
      prompt: LANE_PROMPT,
      quality: 'medium',
      aspect_ratio: 'square',
      count: 1,
      provider: 'openai',
      images: [{ name: 'Lantern lane.png', file_type: 'image/png' }],
    },
  ),
  call(
    'create_memory',
    { content: CLASS_MEMORY.content, scope: 'Chat' },
    { success: true, memory_id: CLASS_MEMORY.id, content: CLASS_MEMORY.content, scope: 'Chat' },
  ),
];

/** The main thread: a trip that grows from a booked flight to a plan. */
export const TRIP_MESSAGES: ChatMessage[] = [
  asked(
    TRIP,
    ago(9, 5, 12),
    'I did it. I booked the flights. Kyoto with Mum, 6 to 13 April, $860 each. She cried, the good kind, and then she asked if they have coffee there.',
  ),
  replied(
    TRIP,
    ago(9, 5, 11),
    { who: juno, face: 'happy' },
    `They have coffee. They also have opinions about it, so she'll fit right in.

What does she want to see most? The real answer, not the polite one.`,
  ),
  asked(TRIP, ago(9, 4, 50), "Gardens. And anything made of clay. She asked if there are kilns, and then pretended she hadn't."),
  replied(
    TRIP,
    ago(9, 4, 49),
    { who: juno, face: 'content', sizes: { history_turn: 180, memory_context: 510 } },
    `There's a whole hill of potters there. One of the old houses still has its kiln out the back, and you can walk right up to it.

How is the new knee with stairs?`,
  ),
  asked(
    TRIP,
    ago(8, 20),
    'Slow. Flat is fine, a few steps are fine, long stairs are a no. And she hates crowds, so no queueing for a gate everybody has already photographed.',
  ),
  replied(
    TRIP,
    ago(8, 19, 59),
    { who: juno, face: 'thinking', sizes: { history_turn: 360, memory_context: 480 } },
    `Then this is the shape of every day:

- one quiet thing in the morning, right when it opens
- a bench every half hour
- one nice meal, sitting down
- nothing after four

It sounds lazy. It's how you still like each other on the last day.`,
  ),
  asked(TRIP, ago(8, 3), 'Deal. Is $2,400 silly for the two of us, now that the flights are paid?'),
  replied(
    TRIP,
    ago(8, 2, 59),
    { who: juno, face: 'thinking', sizes: { history_turn: 610, tool_result: 8430 }, calls: [priceSearch] },
    `Not silly. Comfortable, as long as nobody discovers lacquerware.

| For the two of you | Dollars |
| --- | ---: |
| Small inn, 7 nights | about 1,200 |
| Food, 80 a day | 560 |
| Trains and trams | 130 |
| Gardens, and something with clay | 180 |
| **Left over** | **330** |

The inn is the one I'm guessing at. Or were you thinking of buses?`,
    { bookmarked: true },
  ),
  asked(TRIP, ago(8, 1, 9), 'Trains. The last time I took a bus for two hours, I needed a bench for the next two.'),
  replied(
    TRIP,
    ago(8, 1, 8),
    { who: juno, face: 'content', sizes: { history_turn: 940, history_tool_calls: 8870 } },
    `Trains it is. I've written that down in ink.

Find an inn you like the look of, and I'll check it for stairs.`,
    { checkpoint_completed_at: ago(8, 1) },
  ),
  asked(
    TRIP,
    ago(5, 20),
    'Home from nights, so be gentle. Three inns left. One has fourteen stairs up to the door. One is "very popular", and when Mum says that it\'s a warning. The third is small, by the river, with a ground-floor room, $1,190 for the week.',
  ),
  replied(
    TRIP,
    ago(5, 19, 59),
    {
      who: juno,
      face: 'thinking',
      sizes: { checkpoint_summary: 210, history_turn: 470, tool_result: 4180 },
      calls: [innPage],
    },
    `The third one. It just doesn't say how many steps there are at the front door, and the photo is suspiciously cropped. Send them this:

> Hello! My mother has a new knee. How many steps are there up to your door, and is there a rail? And could we have the raised frame instead of a futon on the floor?

Then go to sleep. It'll still be Kyoto at four o'clock.`,
  ),
  asked(
    TRIP,
    ago(4, 22),
    'Two steps AND a handrail. Raised frame, no problem. I booked it before I could think of something wrong with it.',
  ),
  replied(
    TRIP,
    ago(4, 21, 59),
    { who: juno, face: 'happy', sizes: { checkpoint_summary: 210, history_turn: 830, history_tool_calls: 4690 } },
    `Good. That was the hard part, and you did it in your dressing gown.

$340 is still free. Don't mention it to your mum, she'll turn it into cups.`,
  ),
  asked(
    TRIP,
    ago(1, 3, 12),
    "Priya says yes to feeding Miso. She'd like to be paid in lemon cake. And Mum asked, very casually, if somebody her age could still make a bowl over there. Can you put the whole plan in one place?",
  ),
  replied(
    TRIP,
    ago(1, 3, 11),
    {
      who: juno,
      face: 'content',
      sizes: { checkpoint_summary: 210, history_turn: 1240, history_tool_calls: 4690, memory_context: 590, tool_result: 5840 },
      calls: [planWritten],
    },
    `It's in **Kyoto plan.md**: one line a day, and a way out for the knee on every one of them.

I've pencilled in a morning for clay. Two hours at most, and on chairs. She taught it for thirty-one years, she knows what a low stool does to a person.

Write Priya a note about the vacuum, will you? Miso won't bring it up.`,
    { checkpoint_completed_at: ago(1, 3) },
  ),
  asked(
    TRIP,
    ago(0, 4, 2),
    'Can you find that class? A small one, where she can get her hands dirty and nobody films her. And paint me a little street over there in the evening, with lanterns and the two of us in it. I want to print it for her fridge.',
  ),
  replied(
    TRIP,
    ago(0, 4),
    {
      who: juno,
      face: 'in-love',
      sizes: { checkpoint_summary: 260, history_turn: 380, history_tool_calls: 620, tool_result: 2910, user_message: 90 },
      calls: showpiece,
    },
    `Found one she'll like. [Kiln Street Studio](${CLASS_PAGE}) takes six people at a time, for two hours, at a proper table with proper chairs. It's $55 each, and they fire the bowls and post them home. Filming isn't allowed. Neither is bothering the cat.

It says no experience needed, so let's not tell them who's coming.

They have places on the 8th and the 10th. The plan has clay on the 10th. Shall we keep it? By then she'll have seen the old kiln, and she'll have notes.

And here's your street, with the two of you in it. You're not in a hurry. I made sure.`,
    { attachments: [attachment(FILES.lane)] },
  ),
  // The price watch posts here on Saturdays.
  replied(
    TRIP,
    priceWatch.last_run_at ?? ago(6),
    {
      who: PERSONALITIES.atlas,
      face: 'content',
      sizes: { system_prompt: 1410, scratchpad: 190, checkpoint_summary: 210, history_turn: 330 },
    },
    "$884 each today, on the airline's own page. That's $24 more than you paid, so there is nothing to claim back.",
    { job_run: jobRun(priceWatch) },
  ),
];
