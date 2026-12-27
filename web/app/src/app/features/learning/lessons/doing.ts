import { guidePath } from '../../../core/constants/guides.constants';
import type { Lesson } from '../learning.model';
import { FILES, JOBS, MODES, MOMENTS, SKILLS, THREADS } from '../sample-space/cast';
import { inPanel, inThreadSettings } from './stops';

export const CONNECTORS: Lesson = {
  id: 'connectors',
  chapter: 'doing',
  title: 'Connect your other apps',
  summary: 'Give it your calendar or notes, and talk to it from Discord or Slack.',
  minutes: 3,
  guide: guidePath('mcp-connectors'),
  tryIt: { label: 'Add your first connector', route: '/integrations' },
  stops: [
    {
      id: 'list',
      route: '/integrations',
      anchor: 'connectorList',
      title: 'Connectors are its hands',
      body: 'Each one links another service, so your personalities can use it. Robin has a calendar and a notes app.',
    },
    {
      id: 'add',
      route: '/integrations',
      anchor: 'connectorForm',
      title: 'Adding one',
      body: 'Name it, describe it and paste the address from the service (look for "MCP server" in its help). Add a token if it needs one and press Create. If it has its own login, sign in after that. You decide what it may do when nobody is watching.',
    },
    {
      id: 'thread',
      route: `/chat/${THREADS.trip}`,
      ...inPanel('Tools', 'threadConnectors', ['threadConnectorsClosed']),
      title: 'Switched on per thread',
      body: 'A connector works in the threads you attach it to. If a task needs one that is off, your personality can ask you to turn it on.',
    },
    {
      id: 'discord',
      route: '/integrations?tab=discord',
      anchor: 'discordChannel',
      open: ['discordTab'],
      title: 'Take a personality to Discord',
      body: "Juno has a bot in Robin's family server. Tag it there and it answers. One thread here keeps those exchanges, walled off from Robin's own memories and chats. You decide who may tag it, and whether it may post without asking.",
    },
    {
      id: 'slack',
      route: '/integrations?tab=slack',
      anchor: 'slackChannel',
      open: ['slackTab'],
      title: 'Slack works the same way',
      body: 'A channel there, a walled-off thread here. No Slack tab in your own WhatIff? Then it is not switched on for your server yet.',
    },
  ],
};

export const JOBS_LESSON: Lesson = {
  id: 'jobs',
  chapter: 'doing',
  title: 'Let it work while you are away',
  summary: 'Scheduled jobs: a prompt, a time, and a thread to read the result in.',
  minutes: 3,
  guide: guidePath('advanced-features'),
  tryIt: { label: 'Set up your first job', route: '/agent-jobs' },
  stops: [
    {
      id: 'list',
      route: '/agent-jobs',
      anchor: 'jobCard',
      title: 'Three things Robin never has to ask for',
      body: 'A letter every Sunday, a plan every morning, and an eye on flight prices. Run one now, pause it, or open it to change it.',
    },
    {
      id: 'prompt',
      route: `/agent-jobs/${JOBS.letter}`,
      anchor: 'jobPrompt',
      title: 'What it should do',
      body: "Write it the way you would ask in chat. The job uses the personality's memories and notes, so it already knows you.",
    },
    {
      id: 'schedule',
      route: `/agent-jobs/${JOBS.letter}`,
      anchor: 'jobSchedule',
      title: 'When, in your own words',
      body: '"Every Sunday at 6pm" is all it takes. You can also skip this page and ask in a thread: "Remind me on Friday to call the vet."',
    },
    {
      id: 'overrides',
      route: `/agent-jobs/${JOBS.letter}`,
      anchor: 'jobOverrides',
      title: 'Who does it, and with what',
      body: 'A job can use its own personality, model and reasoning, and the thread keeps its own. Have Marlow drop in on a thread you share with Juno, or give a simple daily check a small model.',
    },
    {
      id: 'result',
      route: `/chat/${THREADS.letter}?checkpoint=${MOMENTS.jobMade}`,
      anchor: 'jobChip',
      title: 'Results arrive in a thread',
      body: 'Each run is a normal message, so you can answer it. The label shows which job wrote it.',
      tryThis: 'Open the label to see what the job asked.',
    },
    {
      id: 'improve',
      route: `/chat/${THREADS.letter}?checkpoint=${MOMENTS.jobChanged}`,
      anchor: 'updateJobCall',
      title: 'It can rewrite its own job',
      body: "Robin asked for a shorter letter, so Juno changed the job's prompt itself. It does not ask first for this, but the row shows exactly what changed.",
    },
  ],
};

export const SKILLS_MODES: Lesson = {
  id: 'skills-modes',
  chapter: 'doing',
  title: 'Teach it how you work',
  summary: 'Skills for one task, modes for a whole way of working, and how it writes its own.',
  minutes: 3,
  guide: guidePath('advanced-features'),
  tryIt: { label: 'Write your first skill', route: '/skills' },
  stops: [
    {
      id: 'skills',
      route: '/skills',
      anchor: 'skillCard',
      title: 'A skill: how to do one thing',
      body: "Explain something once, save it, and never explain it again. Robin's packing list knows about the bad knee and the camera.",
    },
    {
      id: 'activation',
      route: `/skills/${SKILLS.packing}`,
      anchor: 'skillActivation',
      title: 'Who can use it',
      body: 'Type /skill in the message box to pick one. Your personality can also pick it up by itself when a task calls for it.',
    },
    {
      id: 'modes',
      route: '/mode',
      anchor: 'modeCard',
      title: 'A mode: a way of working',
      body: 'A mode changes how a personality replies for as long as it is on. Leave it on Auto and the personality switches by itself.',
    },
    {
      id: 'mode-edit',
      route: `/mode/${MODES.deepWork}`,
      anchor: 'modeModal',
      close: 'modeClose',
      title: 'It can bring a model along',
      body: 'This one adds an instruction, two skills and a stronger model. When Juno switches to it, the thread moves to that model and stays on it. If you turn it on yourself, pick the model too.',
    },
    {
      id: 'learns',
      route: `/chat/${THREADS.packing}?checkpoint=${MOMENTS.skillSaved}`,
      anchor: 'createSkillCall',
      title: 'It learns your way',
      body: 'Say "do it like this from now on" and Juno offers to save it as a skill. New skills and rewrites wait for your yes. Small additions go straight in, and you can see them here.',
    },
  ],
};

export const MAKING: Lesson = {
  id: 'making',
  chapter: 'doing',
  title: 'Search, paint and write together',
  summary: 'Web search, pictures and documents, all inside the conversation.',
  minutes: 2,
  guide: guidePath('images-and-gallery'),
  tryIt: { label: 'Ask for a picture', route: '/chat' },
  stops: [
    {
      id: 'search',
      route: `/chat/${THREADS.trip}`,
      anchor: 'toolCalls',
      open: ['toolCallsToggle'],
      title: 'It looks things up',
      body: 'Ask about something recent and it searches the web and reads the pages. Small models can do this too, so there is no need for a big one. Open the row for the sources.',
    },
    {
      id: 'picture',
      route: `/chat/${THREADS.trip}`,
      anchor: 'picture',
      title: 'It paints',
      body: 'Describe a picture, or give it one of yours to change. Open a picture and choose "Mark up" to circle the part you mean.',
    },
    {
      id: 'document',
      route: `/chat/${THREADS.story}?file=${FILES.draft}`,
      anchor: 'fileWorkspace',
      title: 'Write in the same document',
      body: 'Files open beside the conversation: text, spreadsheets, PDFs, slides. Edit it yourself, or type @Marlow in a comment to get an answer. On a phone you can read files, and editing needs a bigger screen.',
    },
    {
      id: 'gallery',
      route: '/gallery',
      anchor: 'gallery',
      title: 'It is all kept here',
      body: 'Every picture and file from every thread, in one place. Your personality can open them again: import your own photos, then ask it to find one and tell you what it sees.',
    },
  ],
};

export const THINKING: Lesson = {
  id: 'thinking',
  chapter: 'doing',
  title: 'When it needs to think harder',
  summary: 'Three dials for hard problems, and how to turn them up only where they pay off.',
  minutes: 3,
  guide: guidePath('advanced-reasoning'),
  tryIt: { label: 'Turn a dial in a thread of yours', route: '/chat' },
  stops: [
    {
      id: 'reasoning',
      route: `/chat/${THREADS.trip}`,
      ...inThreadSettings('reasoning'),
      title: 'Reasoning: think before answering',
      body: 'A higher setting helps with puzzles, plans and tricky questions. It is slower and costs more, and everyday chat is usually fine without it.',
    },
    {
      id: 'agent-loop',
      route: `/chat/${THREADS.trip}`,
      ...inThreadSettings('agentLoop'),
      title: 'Advanced: work in steps',
      body: 'Standard answers in one go. Advanced makes a plan and works through it, which suits a real task with several parts. A quick question costs about the same either way. A long task costs more, because more work gets done.',
    },
    {
      id: 'notes',
      route: `/chat/${THREADS.energy}`,
      anchor: 'workingNotes',
      open: ['workingNotesClosed'],
      title: 'You can follow its work',
      body: 'Atlas was asked why the power bill went up. The plan, each step and every tool it used are folded into the reply.',
    },
    {
      id: 'depth',
      route: `/chat/${THREADS.trip}`,
      ...inThreadSettings('contextDepth'),
      title: 'Extended: remember more at once',
      body: 'It looks up earlier conversations with the same personality before each reply, and holds on to more of this one. That gives the model a lot more to read, so every reply costs more. Save it for a big project that spans many threads.',
    },
    {
      id: 'modes',
      route: `/mode/${MODES.deepWork}`,
      anchor: 'modeReasoning',
      close: 'modeClose',
      title: 'Turn it up only where it pays off',
      body: 'A mode can set reasoning and Advanced while it is on, and so can a scheduled job. Your everyday threads stay quick and cheap.',
    },
  ],
};
