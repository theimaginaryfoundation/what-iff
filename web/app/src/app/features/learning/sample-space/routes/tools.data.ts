import type { ToolMeta } from '../../../../core/services/tool.service';

/** What the Tools tab lists, with the words of internal/agent/tools/catalog.go (HumanDescription and UserGuide), in its order. */
export const TOOLS: readonly ToolMeta[] = [
  {
    name: 'web_search',
    description: 'Look up current information (news, scores, prices, releases) and read web pages you share or it finds.',
    guide:
      'Ask for recent results only (past day, week, month or year), or limit it to certain sites. It can also read a page you paste in, or one it finds.',
    group: 'activities',
  },
  {
    name: 'update_scratchpad',
    description: "Add to this personality's working notes, which carry over to every thread with this personality.",
    guide:
      'Your personality keeps their own notes here: your preferences, their tone and their habits. Changes carry over to every thread with this personality (sandboxed threads keep their own). Ask to have something noted, or for a change in how they behave.',
    group: 'memory',
  },
  {
    name: 'create_memory',
    description:
      'Save useful information to memory for this thread or across future threads, and add facts about people, places and projects to their entity pages.',
    guide:
      "Ask to remember a fact or preference. Say if it's only for this thread. A fact about someone or something is also added to their page under Memories > Entities; pages you edited yourself are never changed this way.",
    group: 'memory',
  },
  {
    name: 'archive_memory',
    description: 'Archive a wrong or outdated memory so it is no longer recalled. Nothing is deleted; you can restore it.',
    guide:
      'Tell your personality a memory is wrong or out of date ("I moved out of Berlin") and it archives it. Nothing is deleted: restore it from the Archived view, or Undo in Merge history, which shows the reason. Starred memories stay.',
    group: 'memory',
  },
  {
    name: 'list',
    description: 'Browse available models, personalities, skills, files, threads, jobs, and MCP servers.',
    guide:
      "Browses your threads (including archived and imported ones), files, scheduled jobs, personalities, skills, models and this thread's MCP servers. Ask for threads about a topic, then read one with Find Context.",
    group: 'system',
  },
  {
    name: 'run_subagent',
    description: 'Run a focused sub-agent with an optional personality, model, or skills and return its result.',
    guide:
      'Hands one task to a helper, optionally with a different personality, model or skills, and brings back the answer. The helper sees only the task, not this thread. Good for a second opinion, or heavy research a smaller, cheaper model can do.',
    group: 'automation',
  },
  {
    name: 'move_files',
    description: 'Sort gallery files into folders, or rename them.',
    guide:
      'Moves images and other files into gallery folders such as "charts", or back out, and renames them. Ask it to tidy recurring files ("put this week\'s charts in a charts folder") or to give meaningless file names useful ones. Only labels change.',
    group: 'files',
  },
  {
    name: 'generate_image',
    description: 'Create an image from a written description. Choose your default model.',
    guide:
      'Creates up to 4 images at a time. Choose square, landscape or portrait, and low, medium or high quality (higher quality costs more). Ask for a few options or a specific style.',
    group: 'activities',
  },
  {
    name: 'generate_expressions',
    description: 'Generate expression portraits for this personality as candidates the user keeps or discards.',
    guide:
      'Makes up to nine expression portraits (happy, sad, smug...) for this personality, in the style of its cover or an image you name. They show as a card in the chat where you keep or discard each one. Uses image credits.',
    group: 'activities',
  },
  {
    name: 'create_agent_job',
    description:
      'Create a one-time, recurring or repeated task using natural-language timing. Run it in the current or a new thread, optionally with a different model or skills.',
    guide:
      'Schedules a one-time or repeating task in plain language ("in 2 hours", "every weekday at 8am", "every 30 minutes, 5 times"). It can post in this thread or its own, with a chosen model or skills. Manage jobs under Config > Jobs.',
    group: 'automation',
  },
  {
    name: 'update_agent_job',
    description: 'Change an existing scheduled task: its timing, wording, thread, model or skills, or pause and resume it.',
    guide:
      'Edits a job that already exists instead of making a new one: "move my morning check-in to 9", "post that reminder in this thread instead", "pause the weekly summary". You can see every change under Config > Jobs.',
    group: 'automation',
  },
  {
    name: 'agent_file_read',
    description: 'Read a text file front to back, or pull out the section under a heading.',
    guide:
      'Reads your text files and the ones your personalities keep (notes, journals, drafts) in full, a page at a time, or jumps to one section by its heading. It never changes your files.',
    group: 'files',
  },
  {
    name: 'agent_file_write',
    description: "Create and change the personality's own text files: notes, journals, drafts and checklists.",
    guide:
      'Lets a personality keep its own files: create, add to, edit, copy, move or delete them. They show in your gallery. Of your files, it can only edit the text of one you mention it in a comment on.',
    group: 'files',
  },
  {
    name: 'diagram',
    description: 'Create and change draw.io diagrams by element: boxes, connectors, swimlanes and notes.',
    guide:
      'Lets a personality draw diagrams you can open and edit in your files: flowcharts, process maps with swimlanes, sketches with notes. It lays out new ones itself, and of your diagrams it only changes one you mention it in a comment on.',
    group: 'files',
  },
  {
    name: 'file_comments',
    description: 'Read, reply to, add and resolve comments on your files.',
    guide:
      'Lets a personality take part in the comments on your files: read the threads, reply where you mention it, comment on the text it is about, and resolve threads once they are dealt with. Comments show beside the file and as links on its messages.',
    group: 'files',
  },
  {
    name: 'entity_get',
    description: 'Look up entity pages about people, places and projects by name or name prefix, following their [[links]].',
    guide:
      'Reads the short wiki pages your personalities keep about people, places, projects and other things, by name, or lists the names that start with a few letters. Pages link to each other, so it can follow a trail. See and edit them under Memories > Entities.',
    group: 'memory',
  },
  {
    name: 'entity_write',
    description: 'Write, update, add to or delete an entity page about a person, place, project or other thing.',
    guide:
      'Rewrites, condenses or deletes the short linked pages about people, places and projects (new facts reach them through memories). Pages follow memory pinning. A page an agent deletes is archived, and you can restore it under Memories > Entities.',
    group: 'memory',
  },
  {
    name: 'create_personality',
    description: 'Create a new personality, after you approve its name and prompt.',
    guide:
      'Ask for a new personality and describe who they should be. You see the exact name and prompt before anything is created, and nothing happens until you approve it.',
    group: 'setup',
  },
  {
    name: 'update_personality',
    description: "Change this personality's own prompt, name or expression labels, after you approve the exact change.",
    guide:
      'Ask the personality to change how it behaves for good, rename itself or relabel its expressions. You see a before and after of every change and nothing is saved until you approve it. Prompt changes can be undone from Memory Manager > Compaction log.',
    group: 'setup',
  },
  {
    name: 'enable_connectors',
    description: 'Turn on one of your installed connectors for this thread when a task needs it, after you approve.',
    guide:
      "When you ask for something one of your connectors can do but it isn't on in this thread, the agent can ask to turn it on. You approve each one, unless you've set that connector to let agents turn it on without asking.",
    group: 'setup',
  },
  {
    name: 'create_mode',
    description: 'Create a new mode for this personality, after you approve it.',
    guide:
      'When a thread settles into a kind of work that will come up again (cooking, system design, writing), the personality can propose a mode for it: its standing context, skills and model. You see the whole mode and nothing is created until you approve it.',
    group: 'setup',
  },
  {
    name: 'update_mode',
    description: "Add to a mode's context and skills as it learns; edits, renames and model changes need your approval.",
    guide:
      'Keeps your modes current: the personality adds facts that matter in a mode ("gluten-free household" in Cooking) and attaches skills, and tells you. Changing or removing anything, renaming or changing the model shows you a before and after to approve.',
    group: 'setup',
  },
  {
    name: 'create_skill',
    description: 'Save how you want a recurring task done as a skill, after you approve it.',
    guide:
      'When you explain how you like something done (a shopping list, a Slack post, a report format), the personality can offer to save it as a skill and load it whenever that task comes up again. You see the skill and nothing is saved until you approve it.',
    group: 'setup',
  },
  {
    name: 'update_skill',
    description: "Add to a skill's instructions when it was missing something; edits need your approval.",
    guide:
      "When a skill turns out to be missing a step, the personality adds it and tells you. Rewriting or removing instructions, or renaming the skill, shows you a before and after to approve. It never changes a skill's connectors or permissions.",
    group: 'setup',
  },
  {
    name: 'find_context',
    description: 'Search or read your memories, files, thread summaries and past threads.',
    guide:
      'Ask a question about past threads, memories or files and get an answer with sources. It can also catch up on your other threads since you last talked, read a whole thread or file, look back over a time range, show bookmarks, or say where a memory came from.',
    group: 'memory',
  },
];

/** Only in threads with a personality that is in Discord and Slack. */
export const RELAY_TOOLS: readonly ToolMeta[] = [
  {
    name: 'post_to_discord',
    description: "Post a reply to one of this personality's connected Discord channels.",
    guide:
      'When this personality has a Discord bot, ask it to post its reply to a channel, e.g. "post that to #general". The reply is posted exactly as it appears here.',
    group: 'activities',
  },
  {
    name: 'post_to_slack',
    description: "Post a reply to one of this personality's connected Slack channels.",
    guide:
      'When this personality is connected to Slack, ask it to post its reply to a channel, e.g. "post that to #general on Slack". The reply is posted exactly as it appears here.',
    group: 'activities',
  },
];
