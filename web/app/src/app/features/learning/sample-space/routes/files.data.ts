import type { ChatContextReason, FileAttachment, FileAttachmentPersonalityRef } from '../../../../core/models/file-attachment.model';
import { EXPRESSION_KEYS, picture, portraitId } from '../art';
import { FILES, PERSONALITIES, THREADS } from '../cast';
import { ago, find } from '../sample-route';

export const DRAFT = `# The Lamp at Skerry Point

*Third draft*

## One

Ansa Rook lit the lamp at ten past four, because in November that was when the day gave up.

She wrote it in the log. *Lamp lit 16:10. Wind south-west, five. Nothing passing.* She had written some version of that line four thousand times, and in eleven years nobody had come to read it.

The light went round. Every twelve seconds the sea was there again, grey and busy, minding its own business.

It was a slow night, so she did what she did on slow nights. She put her hand on the shutter, and between one turn and the next she sent a word out into the dark. It was not a signal. There was no one to signal to. It was only a word, in long and short, the way her father had taught her at the kitchen table with a torch and the lid of a biscuit tin.

*Hello*, said the lamp.

She let go of the shutter, made tea, and forgot about it.

## Two

The answer came three nights later.

It was low on the water, north of the rocks, where there is no land and the chart says forty fathoms. Short, short, long. A pause, as if someone was checking the spelling.

*Is it cold up there*

Ansa stood with the cup in her hand until the tea had stopped steaming. Then she did what she would have done if a neighbour had knocked. She straightened her jumper, and she put her hand on the shutter.

*Yes*, she wrote. *But the stove is good.*

## Three

She did not put it in the log. She got as far as the time and the wind, and then the pen waited above the page, and she found that she did not want anybody to come and read it after all.

---

**Notes**

- She never asks who. She asks everything else.
- The biscuit tin lid comes back at the end.
- Next: the night the answer comes before she asks.
`;

const ITINERARY = `# Kyoto, 6 to 13 April

Robin and Elena. One quiet thing each morning, one nice meal a day, nothing after four.

| Day | In the morning | The nice meal | If the knee says no |
| --- | --- | --- | --- |
| 6 April | Land, train to the inn, shoes off | Soup near the inn | Bed |
| 7 April | Botanical garden, right when it opens | Tofu lunch, sitting down | The bench by the pond |
| 8 April | A potter's old house, with the kiln out the back | Noodles | A taxi, it's ten minutes |
| 9 April | Philosopher's Path, the flat half | Vegetable tempura | Tea and people-watching |
| 10 April | Pottery class, two hours, on chairs | Cake counts as a meal today | Elena will not say no to this one |
| 11 April | Train to Uji, tea fields and a tea house | Green tea everything | The riverbank |
| 12 April | Nothing. On purpose. | The good place, booked for half past twelve | Still nothing |
| 13 April | Pack, one last walk by the river | Rice balls for the train | |

## Money

For the two of us, flights apart.

| What | Dollars |
| --- | ---: |
| Inn by the river, 7 nights | 1,190 |
| Food, about 80 a day | 560 |
| Trains and trams | 130 |
| Pottery class and gardens | 180 |
| **Planned** | **2,060** |
| **Left of 2,400** | **340** |

## Good to know

- Trains and trams over buses. There is always a seat if we go after nine.
- A small card in Japanese: no meat, no fish, no fish stock, thank you.
- Ground-floor room, futon on a raised frame. Asked and confirmed.
- Priya has the key and feeds Miso. The vacuum stays in the cupboard.
`;

/** Weekly electricity readings, up to last Sunday: the nights at work are the dear weeks. */
function meterReadings(): string {
  const weeks: [used: number, dryerLoads: number, shift: 'days' | 'nights'][] = [
    [61, 2, 'days'],
    [87, 6, 'nights'],
    [59, 2, 'days'],
    [90, 6, 'nights'],
    [63, 3, 'days'],
    [92, 7, 'nights'],
    [60, 2, 'days'],
    [89, 6, 'nights'],
    [64, 3, 'days'],
    [94, 7, 'nights'],
    [62, 2, 'days'],
    [91, 6, 'nights'],
  ];
  let reading = 18_204;
  const rows = weeks.map(([used, loads, shift], i) => {
    reading += used;
    return [ago((weeks.length - i) * 7).slice(0, 10), reading, used, loads, shift].join(',');
  });
  return ['week_ending,meter_kwh,used_kwh,dryer_loads,shift', ...rows].join('\n') + '\n';
}

const text = (content: string, type: string) => new Blob([content], { type });

/** What is in each file, by id. Pictures are drawn when first asked for. */
export const contents = new Map<string, Blob>([
  [FILES.draft, text(DRAFT, 'text/markdown')],
  [FILES.itinerary, text(ITINERARY, 'text/markdown')],
  [FILES.energy, text(meterReadings(), 'text/csv')],
]);

export const contentOf = (id: string): Blob | undefined => contents.get(id) ?? picture(id);

const JUNO: FileAttachmentPersonalityRef = { id: PERSONALITIES.juno, name: 'Juno' };
const ATLAS: FileAttachmentPersonalityRef = { id: PERSONALITIES.atlas, name: 'Atlas' };
const MARLOW: FileAttachmentPersonalityRef = { id: PERSONALITIES.marlow, name: 'Marlow' };

function file(id: string, name: string, type: string, made: string, by: FileAttachmentPersonalityRef, extra: Partial<FileAttachment>) {
  const row: FileAttachment = {
    id,
    user_id: 'sample-robin',
    name,
    file_type: type,
    personalities: [by],
    content_version: 1,
    size_bytes: contents.get(id)?.size,
    created_at: made,
    ...extra,
  };
  return row;
}

const painted = { source: 'generated', origin: 'agent' } as const;

/** Every file and picture of the account, newest first. */
export const files: FileAttachment[] = [
  file(FILES.lane, 'Lantern lane.png', 'image/png', ago(0, 4), JUNO, {
    ...painted,
    chat_id: THREADS.trip,
    description: 'A narrow lane in Kyoto at dusk, paper lanterns lit, wet stones, nobody in a hurry',
  }),
  file(FILES.itinerary, 'Kyoto plan.md', 'text/markdown', ago(1, 3, 11), JUNO, {
    ...painted,
    chat_id: THREADS.trip,
    content_version: 4,
    updated_at: ago(0, 5),
    description: 'Day by day, with the money and a way out for tired knees',
  }),
  file(FILES.miso, 'Miso, head of packing.png', 'image/png', ago(1, 4), JUNO, {
    ...painted,
    chat_id: THREADS.packing,
    description: 'A grey cat asleep on a packed suitcase, one sock escaping',
  }),
  file(FILES.draft, 'The Lamp.md', 'text/markdown', ago(24), MARLOW, {
    ...painted,
    chat_id: THREADS.story,
    content_version: 7,
    updated_at: ago(1, 5),
    description: 'The story so far',
  }),
  file(FILES.energy, 'meter-readings.csv', 'text/csv', ago(4, 3), ATLAS, {
    source: 'imported',
    origin: 'user',
    chat_id: THREADS.energy,
    description: 'Twelve weeks of meter readings, dryer loads and shifts',
  }),
  file(FILES.lighthouse, 'Skerry Point at night.png', 'image/png', ago(16), MARLOW, {
    ...painted,
    chat_id: THREADS.story,
    description: 'The lighthouse at Skerry Point at night, its beam over the water, one small light answering',
  }),
  file(FILES.bowl, 'Tea bowl for Mum.png', 'image/png', ago(33), JUNO, {
    ...painted,
    description: 'A clay tea bowl with a blue glaze that runs a little, steam rising',
  }),
];

/** Files the portraits of a personality in its folder of the gallery, as a real set is. */
export function addPortraits(personalityId: string, name: string, made: string): void {
  for (const key of EXPRESSION_KEYS) {
    files.push(
      file(
        portraitId(personalityId, key),
        `expression-${key}.png`,
        'image/png',
        made,
        { id: personalityId, name },
        {
          ...painted,
          personality_id: personalityId,
          folder: `expressions/${name.toLowerCase()}`,
        },
      ),
    );
  }
}
addPortraits(PERSONALITIES.juno, 'Juno', ago(75));
addPortraits(PERSONALITIES.atlas, 'Atlas', ago(75));
addPortraits(PERSONALITIES.marlow, 'Marlow', ago(75));

/** The record of a file, as a message carries it in its `attachments`. */
export const attachment = (id: string): FileAttachment => find(files, id, 'File');

/** Why a thread sees a file. */
export const reasonFor = (row: FileAttachment): ChatContextReason =>
  row.origin === 'agent' ? 'agent_written' : 'attached_since_checkpoint';
