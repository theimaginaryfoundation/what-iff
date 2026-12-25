import { guidePath } from '../../../core/constants/guides.constants';
import type { Lesson } from '../learning.model';
import { THREADS } from '../sample-space/cast';
import { inPanel } from './stops';

/** The one everybody is offered: what makes this different from other chat apps, in two minutes. */
export const FIRST_LOOK: Lesson = {
  id: 'first-look',
  chapter: 'first',
  title: 'First look',
  summary: 'What this is, and what makes it different from other chat apps.',
  minutes: 2,
  guide: guidePath('getting-started'),
  tryIt: { label: 'Start a chat of your own', route: '/chat' },
  stops: [
    {
      id: 'welcome',
      route: `/chat/${THREADS.trip}`,
      title: 'It looks like a chat app. Look closer.',
      body: "This is Robin's WhatIff. Robin is made up, and so is everything in here, so click whatever you like. Nothing is saved, and nothing touches your own account.",
    },
    {
      id: 'personality',
      route: `/chat/${THREADS.trip}`,
      anchor: 'threadHeader',
      title: 'You talk to someone',
      body: "This is Juno, one of Robin's personalities. Each has its own voice, look and notes about you. Keep one for everything, or a whole cast.",
    },
    {
      id: 'notes',
      route: `/chat/${THREADS.trip}`,
      ...inPanel('Scratchpad', 'scratchpad'),
      title: 'It keeps notes about you',
      body: 'Juno writes this page about Robin and reads it before every reply. That is how it still knows you next month.',
      tryThis: 'Change a line. You can always correct what it thinks it knows.',
    },
    {
      id: 'tools',
      route: `/chat/${THREADS.trip}`,
      anchor: 'toolCalls',
      open: ['toolCallsToggle'],
      title: 'It does things, not just talk',
      body: 'For this reply Juno searched the web, read a page, painted a picture and saved a memory. Every step is listed, so you can check it.',
    },
    {
      id: 'model',
      route: `/chat/${THREADS.trip}`,
      anchor: 'modelPicker',
      title: 'Start with a small model',
      body: 'The personality is separate from the model that powers it. Your notes and memories go to every model, so a small, cheap one is often plenty for everyday chat. Switch up when something is hard.',
    },
    {
      id: 'jobs',
      route: '/agent-jobs',
      anchor: 'jobCard',
      title: 'It works while you are away',
      body: 'Every Sunday at six, Juno writes Robin a letter about the week. A job is a prompt and a time, both in plain words.',
    },
    {
      id: 'memories',
      route: '/memories?scope=user',
      anchor: 'memoryCard',
      title: 'You can see it all, and fix it',
      body: 'Everything it remembers is listed here. Change it, archive it, or see where it came from. When it tidies up by itself, you can look at what changed and put it back.',
    },
  ],
};
