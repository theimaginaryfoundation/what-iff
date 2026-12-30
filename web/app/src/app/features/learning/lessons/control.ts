import { guidePath } from '../../../core/constants/guides.constants';
import type { Lesson } from '../learning.model';
import { THREADS } from '../sample-space/cast';
import { inPanel } from './stops';

export const MODELS: Lesson = {
  id: 'models',
  chapter: 'control',
  title: 'Pick a model, start small',
  summary: 'Why the biggest model is rarely the one you need, and how to switch.',
  minutes: 2,
  tryIt: { label: 'Try a small model', route: '/chat' },
  stops: [
    {
      id: 'picker',
      route: `/chat/${THREADS.trip}`,
      anchor: 'modelPicker',
      title: 'The model is just the engine',
      body: 'Switch it in the middle of a thread and Juno is still Juno, with the same notes and the same memories.',
    },
    {
      id: 'small',
      route: `/chat/${THREADS.trip}`,
      anchor: 'modelList',
      open: ['modelPicker'],
      title: 'Small models go a long way',
      body: 'A big model can cost many times more for the same reply. WhatIff brings your notes, memories and the story so far to all of them, so begin with a small one and move up when you notice you need it.',
    },
    {
      id: 'favourites',
      route: `/chat/${THREADS.trip}`,
      anchor: 'modelStar',
      open: ['modelPicker', { css: '.model-picker__vendor' }],
      title: 'Star the ones you like',
      body: 'Starred models sit under Favorites, one tap away in every thread. One small and one big is a good pair to start with.',
    },
    {
      id: 'default',
      route: `/chat/${THREADS.trip}`,
      anchor: 'chatDefaults',
      open: ['profileButton'],
      close: 'settingsClose',
      phone: { anchor: 'chatDefaults', open: ['menuButton', 'profileButton'], close: 'settingsClose' },
      title: 'What new threads start with',
      body: 'Set your everyday model here. You can still switch in any thread.',
    },
  ],
};

export const UNDO: Lesson = {
  id: 'undo',
  chapter: 'control',
  title: 'See what it did, and undo it',
  summary: 'Every change it makes by itself is written down, and most can be put back.',
  minutes: 3,
  guide: guidePath('memory-and-context'),
  tryIt: { label: 'Look at your own log', route: '/memories', queryParams: { tab: 'compaction-log' } },
  stops: [
    {
      id: 'log',
      route: `/memories?tab=compaction-log&chat=${THREADS.trip}`,
      anchor: 'checkpoint',
      title: 'The log of every tidy-up',
      body: 'Now and then WhatIff tidies a thread: it refreshes the scratchpad, saves new memories and updates the summary. Each time is listed here, with before and after side by side.',
    },
    {
      id: 'revert',
      route: `/memories?tab=compaction-log&chat=${THREADS.trip}`,
      anchor: 'scratchpadRevert',
      title: 'Scratchpad went wrong? Put it back',
      body: '"Revert to this" brings back the text as it was then. The scratchpad belongs to the personality, so it changes in all your threads with it.',
      tryThis: "Press it, and the line about Elena's knee is back in Juno's notes.",
    },
    {
      id: 'merge',
      route: '/memories?tab=merge-history',
      anchor: 'mergeUndo',
      title: 'Undo what it did to memories',
      body: 'Memories that say the same thing get merged, and a personality can archive one that is out of date. Both are listed here with an Undo, and an archived one says why.',
    },
    {
      id: 'prune',
      route: '/memories?scope=user',
      anchor: 'memoryMenu',
      open: ['memoryMenuButton'],
      close: 'memoryMenuClose',
      title: 'Prune a bad memory',
      body: 'Robin was joking about that vacuum cleaner. Archive takes a memory out of every reply, and you can bring it back later. Delete is for good.',
    },
    {
      id: 'prompt',
      route: '/memories?tab=compaction-log',
      anchor: 'promptChanges',
      open: ['promptChangesClosed'],
      title: 'Even who they are',
      body: 'Every change to a personality\'s prompt is kept here too, also the ones it asked for and you approved. "Restore previous" brings the old one back.',
    },
  ],
};

/** The open-source build's lesson on cost. A build with plans and credits brings its own (extensions/learning.ts). */
export const COST: Lesson = {
  id: 'cost',
  chapter: 'control',
  title: 'What a reply costs',
  summary: 'See what was sent to the model, and what makes a reply cheap or expensive.',
  minutes: 2,
  guide: guidePath('how-context-works'),
  tryIt: { label: 'Check one of your own replies', route: '/chat' },
  stops: [
    {
      id: 'gauge',
      route: `/chat/${THREADS.trip}`,
      ...inPanel('Context', 'contextGauge'),
      title: 'The briefing behind one reply',
      body: 'A model starts blank every time, so WhatIff sends it a briefing with each message. This is how big the last one was. Your provider charges you for what is read and what is written.',
    },
    {
      id: 'legend',
      route: `/chat/${THREADS.trip}`,
      ...inPanel('Context', 'contextLegend'),
      title: 'What was in it',
      body: 'The character, its notes, a few memories, the recent messages, your files, the tools it can use. Long messages and big files are usually what fills it up.',
    },
    {
      id: 'history',
      route: `/chat/${THREADS.trip}`,
      ...inPanel('Context', 'contextHistory'),
      title: 'It does not grow forever',
      body: 'Each column is one reply. When a thread gets heavy, older messages are folded into the summary and the next reply is light again. A long thread costs about the same as a short one.',
      tryThis: 'Click a column to see that reply.',
    },
    {
      id: 'model',
      route: `/chat/${THREADS.trip}`,
      anchor: 'modelPicker',
      title: 'The biggest saving is right here',
      body: 'The same briefing costs far less on a small model. Try one for everyday chat, and keep the big ones for the hard parts.',
    },
  ],
};
