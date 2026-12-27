import { guidePath } from '../../../core/constants/guides.constants';
import type { Lesson } from '../learning.model';
import { PERSONALITIES, THREADS } from '../sample-space/cast';
import { inPanel } from './stops';

export const HISTORY: Lesson = {
  id: 'history',
  chapter: 'basics',
  title: 'Bring your history with you',
  summary: 'Move your ChatGPT or Claude chats in, and take everything out whenever you like.',
  minutes: 2,
  tryIt: { label: 'Import your own chats', route: '/data' },
  stops: [
    {
      id: 'import',
      route: '/data',
      anchor: 'importBox',
      title: 'Bring your old chats',
      body: 'Give it the export file from ChatGPT or Claude. Titles, dates and what you both wrote come over; pictures and attached files do not. The tips say where each app keeps its export.',
    },
    {
      id: 'archived',
      route: '/chat',
      anchor: 'archivedThread',
      open: ['closeThread', 'archivedTab'],
      title: 'They wait in Archived',
      body: 'Imported chats stay out of your way until you want one. Restore one and open it, and WhatIff reads it through, sums it up and picks out memories, so you can carry on where you left off.',
    },
    {
      id: 'cards',
      route: '/personality',
      anchor: 'importCard',
      title: 'Characters can move too',
      body: 'Have a character card in SillyTavern format? Many apps and sites use it. Import the card here and the character joins your cast. Any personality can be exported as a card too.',
    },
    {
      id: 'export',
      route: '/data',
      anchor: 'exportCard',
      title: 'Nothing is locked in',
      body: 'Pack your conversations, personalities and memories into one ZIP whenever you like. Pictures and files have an export of their own, just below. To bring a ZIP back, use Restore: it skips whatever you already have, so importing the same one twice is safe.',
    },
  ],
};

export const THREAD: Lesson = {
  id: 'threads',
  chapter: 'basics',
  title: 'Around a thread',
  summary: 'Find your way around a conversation, and see what happened in it.',
  minutes: 3,
  tryIt: { label: 'Tidy your own threads', route: '/chat', threadList: true },
  stops: [
    {
      id: 'manager',
      route: '/chat',
      anchor: 'threadManager',
      open: ['closeThread'],
      title: 'Every thread in one list',
      body: 'Search, tag, star or archive. A star keeps a thread at the top of the sidebar.',
      tryThis: 'Search for "trip". It looks at tags as well as titles.',
    },
    {
      id: 'tool-calls',
      route: `/chat/${THREADS.trip}`,
      anchor: 'toolCalls',
      open: ['toolCallsToggle'],
      title: 'See what it did',
      body: 'Each time a personality uses a tool, a row appears above its reply.',
      tryThis: 'Open "web search" to see what was asked and what came back.',
    },
    {
      id: 'summary',
      route: `/chat/${THREADS.trip}`,
      anchor: 'summaryBar',
      title: 'Long threads stay light',
      body: 'Now and then the older messages are folded into this summary, and the model gets the summary instead. Nothing is deleted. Scroll up and it is all still there.',
    },
    {
      id: 'tools',
      route: `/chat/${THREADS.trip}`,
      ...inPanel('Tools', 'activityTools', ['activityToolsClosed']),
      title: 'Decide what it may use',
      body: 'These are the tools Juno has here. Untick one and it is off in this thread, and only in this thread.',
    },
    {
      id: 'options',
      route: `/chat/${THREADS.trip}`,
      anchor: 'chatOptionsMenu',
      open: ['chatOptions'],
      title: 'Everything you can add',
      body: 'Attach a file, let it read another thread, use a skill, or start a drawing. Typing / in the message box brings up most of these too.',
    },
    {
      id: 'private',
      route: `/chat/${THREADS.trip}`,
      anchor: 'privateThread',
      open: ['newThread'],
      close: 'modalClose',
      phone: { anchor: 'privateThread', open: ['menuButton', 'newThread'], close: 'modalClose' },
      title: 'Keep a thread to itself',
      body: 'Tick this and the new thread cannot see your memories, files or other conversations, and its memories are used nowhere else. It is not a secret, though: your other threads can still look up what was said in it. You choose this when the thread starts.',
    },
  ],
};

export const MEMORY: Lesson = {
  id: 'memory',
  chapter: 'basics',
  title: 'How it remembers you',
  summary: 'Notes, memories and pages: what it keeps about you, and where to change it.',
  minutes: 3,
  guide: guidePath('memory-and-context'),
  tryIt: { label: 'See what it knows about you', route: '/memories' },
  stops: [
    {
      id: 'scratchpad',
      route: `/chat/${THREADS.trip}`,
      ...inPanel('Scratchpad', 'scratchpad'),
      title: 'The scratchpad: its notes about you',
      body: 'One page per personality, shared by every thread you have with it. Juno keeps it up to date as you talk. You can write here too, and it saves as you type.',
    },
    {
      id: 'thread-memories',
      route: `/chat/${THREADS.trip}`,
      ...inPanel('Memories', 'threadMemories'),
      title: 'Memories: one fact each',
      body: '"This thread" holds facts that only matter here. "User" holds facts about you that go wherever you go.',
      tryThis: 'Switch between the two tabs.',
    },
    {
      id: 'recall',
      route: `/chat/${THREADS.trip}`,
      ...inPanel('Tools', 'memoryTools', ['memoryToolsClosed']),
      title: 'It looks things up by itself',
      body: 'Memories that fit your message are added to it automatically. When that is not enough, Find Context searches your memories, files and past threads. You just ask: "What did we decide about the hotel?"',
    },
    {
      id: 'catch-up',
      route: `/chat/${THREADS.trip}`,
      ...inPanel('Tools', 'memoryTools', ['memoryToolsClosed']),
      title: 'It can catch up on your other threads',
      body: 'Find Context reads whole threads too: type /thread to hand it one. Or ask "What have I been up to since we last talked?" for the latest from your other threads, whoever they are with. And it opens photos from your Gallery, to look at them with you.',
    },
    {
      id: 'manager',
      route: '/memories?scope=user',
      anchor: 'memoryCard',
      title: 'All of it, in one place',
      body: 'The label shows how far a memory reaches: User is every personality, Personality is just one, Thread is just that thread. Edit or move any of them.',
    },
    {
      id: 'entities',
      route: '/memories?status=entities',
      anchor: 'entityCard',
      title: 'People and places get a page',
      body: 'What it learns about the people, places and projects in your life collects on short pages that link to each other.',
    },
  ],
};

export const PERSONALITY: Lesson = {
  id: 'personalities',
  chapter: 'basics',
  title: 'Personalities and their faces',
  summary: 'Who you talk to, how they look, and how to make a new one just by asking.',
  minutes: 3,
  guide: guidePath('personalities'),
  tryIt: { label: 'Make one of your own', route: '/personality' },
  stops: [
    {
      id: 'cast',
      route: '/personality',
      anchor: 'cast',
      title: 'Your cast',
      body: 'Juno for every day, Marlow for stories, Atlas for numbers. Each keeps its own notes about you. You pick one when you start a thread, and can switch to another at any time.',
    },
    {
      id: 'prompt',
      route: `/personality/${PERSONALITIES.juno}`,
      anchor: 'systemPrompt',
      title: 'Who they are, in plain words',
      body: 'The system prompt describes the character. It goes along with every message, so this is the place to change how they talk to you.',
    },
    {
      id: 'expressions',
      route: `/personality/${PERSONALITIES.juno}`,
      anchor: 'expressions',
      title: 'A face for every mood',
      body: 'After each reply, Juno picks the portrait that fits. Generate a set, use your own pictures, or switch "Images in chat" off if you prefer plain text.',
    },
    {
      id: 'auto-pin',
      route: `/personality/${PERSONALITIES.juno}`,
      anchor: 'autoPin',
      title: 'Memories only Juno uses',
      body: 'With this on, new memories about you from your talks with Juno are used by Juno only. The others can still look up the threads themselves.',
    },
    {
      id: 'ask',
      route: `/chat/${THREADS.newFriend}`,
      anchor: 'approvalCard',
      title: 'Or just ask',
      body: 'Ask for a new personality in any thread, or ask one to change itself. You see exactly what will be saved, and nothing happens until you approve.',
      tryThis: 'Approve it, then look at the cast again.',
    },
  ],
};
