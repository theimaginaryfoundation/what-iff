---
title: Skills, Modes & Jobs
summary: Skills, modes, scheduled jobs, and subagents for repeatable and delegated workflows.
description: Skills, modes, scheduled jobs and subagents: turn chats with your personality into repeatable, delegated workflows.
intro: Skills, modes, scheduled jobs, and subagents: building blocks for shifting WhatIff from reactive chat into repeatable, delegated workflows.
section: agents-and-tools
order: 20
editions: [oss, hosted]
redirect_from: [moods#modes]
covers: [web/app/src/app/features/agent-job, web/app/src/app/features/ritual, web/app/src/app/features/mood, internal/agentjobs]
---

Most day-to-day chatting lives in personalities, context, and expressions. This guide covers the layer above that: reusable instruction bundles, switchable behavior presets, proactive automation, and focused delegation when one assistant needs help from another.

To find them, select **Config** (the cogwheel) in the sidebar, then **Skills**, **Modes** or **Jobs**.

## Skills

![Overview of advanced feature surfaces in WhatIff](images/advanced-features/advanced-1.png)
*Skills, modes, jobs, and subagents extend what a personality can accomplish with WhatIff.*

Skills are reusable instruction bundles you can attach to a message, job, mode, or subagent call. Instead of rewriting the same preamble every thread, you can define the content once and invoke it from chat when you need it!

- **Create and organize:** build custom skills in the skills management area<!-- slot: find-skills --><!-- /slot -->.
- **Invoke from chat:** picker menus, slash commands, and configurable hotkeys all attach skills to the next message.
- **See before you send:** pending-skill chips in the composer show exactly which skills will apply.
- **Reuse everywhere:** link skills to modes and scheduled jobs so the same instructions carry into automated runs.
- **Let your personality use them:** a skill's **Who can activate it** setting decides whether your personality may load it by itself, and whether it's in the `/` picker.
- **Import and export:** **Import skill** takes a `SKILL.md` file or an Agent Skills zip, and the download button on a skill exports one.

![Skills management list and edit view](images/advanced-features/advanced-2.png)
*Skills management — create, edit, and organize reusable instruction bundles.*

> **Start small.** One or two skills for workflows you repeat weekly (research briefs, code review checklists, meeting prep) beats a library of vague templates. Then add more as you need them!

![Composer showing pending skill chips before send](images/advanced-features/advanced-3.png)
*Pending skill chips in the composer confirm what will run on the next message.*

## Modes

In an attended, non-sandboxed chat, you can ask your agent to create or update modes and skills. Creating a mode or skill, rewriting existing context or instructions, renaming, changing the mode model, detaching skills, or attaching connector-bearing skills requires your approval. The card shows the proposed changes, including the new mode's model, agent loop and reasoning effort. Simple additions to existing context or instructions and in-scope non-connector skill attachments can be saved without a card; the agent should tell you what it added. These tools are unavailable on unattended jobs, webhook runs and relay turns. You can review and edit saved settings on the Modes and Skills pages.

Modes let one personality adapt to different task profiles without duplicating the personality. Think of them as switchable behavior layers: a prompt snippet, optional model preference, and linked skills that load when the mode is active.

**Modes, moods: same thing.** Modes used to be called moods, and the old name still shows up in a few places: the API and webhook payloads (`generation_mood_name`), account exports, and the `/mode` picker, which also answers to `/mood`. If you see "mood" anywhere in WhatIff, it means a mode.

By default, a personality with more than one mode defined will automatically update to the mode that is most appropriate for the current conversation, based on the content of the message and the mode descriptions.

Using modes, you can let your personality automatically swap out context and model, allowing you to keep your context clean and autonomously change active model based on conversation cues

- **Name + description:** the selection signal — write intent cues (“use for technical implementation planning”) instead of vague labels.
- **Prompt snippet:** extra behavior context appended when the mode is active.
- **Recommended model:** optional model preference for cost/quality targets on this task type.
- **Linked skills:** capability hooks that shape which instructions and tools load in turn context.
- **Disabling auto:** Auto mode selection can be disabled by manually selecting a mode from the chat composer mode picker.

![Modes list and mode card overview](images/advanced-features/advanced-4.png)
*Modes list — each card is a behavior preset tied to a personality.*

### Auto vs manual selection

Each chat tracks an active mode and a policy flag:

- **Auto:** WhatIff can resolve and re-resolve the mode as the conversation shifts.
- **Manual:** you pin one mode for that thread until you change it.

If a selected mode becomes invalid (detached or deleted), auto policy can recover by selecting another valid mode.

![Mode edit form and active mode indicator in chat](images/advanced-features/advanced-5.png)
*Mode configuration and the active-mode indicator in chat.*

To see which model and mode wrote a past reply, hover over it (on a phone, tap it), then select **…**. The menu shows when it was **Sent**, and the **Model** and **Mode** used for that turn.

### Recommended usage patterns

- **Starter pattern:** 2–3 modes with clear descriptions and optional model recommendations.
- **Power pattern:** modes mapped to distinct skill stacks (research, planning, execution, review).
- **Iteration pattern:** update mode descriptions based on real misfires, then re-test in auto mode.

## Jobs

Jobs execute prompts on a schedule without you sitting in chat. Define the prompt and timing once, then let WhatIff run it on demand or on a recurring cadence. Jobs can post into dedicated threads or existing project threads.

- **Schedule:** describe it in plain language, like "every weekday at 9am", "tomorrow at 6pm" or "every 30 minutes, 5 times". **Preview schedule** lists the coming runs. Recurring jobs run at most every 5 minutes, and a job with a number of runs stops by itself after the last one.
- **Timezone:** a recurring job keeps its local time in the timezone you set. Tick **Follow me when I travel** to have it move with you.
- **Parameters:** put a placeholder like `{{topics}}` in the prompt and select **Add parameters** to define it, so you can change its value without rewriting the prompt. Every parameter needs a value before the job can run.
- **Lifecycle controls:** run now, pause/resume, edit prompt and schedule.
- **Linked skills:** attach the same reusable instructions you use in chat so each run starts with consistent context.
- **Overrides:** You can customize the model, personality, reasoning effort, agent loop, and thread the job will run in, enabling a lot of interesting configurations!

### Creating jobs

Jobs can be created in two different ways:

- **Ask:** personalities have the create-job tool and can generate instructions and a schedule. Just explain what you want.
- **Create manually:** jobs can be created from the job config panel.

![Job config panel for creating and editing jobs manually](images/advanced-features/advanced-7.png)
*Job config panel — create a job manually or update settings after it exists.*

Once created, jobs can be updated from the job panel, so you can change any setting or run them manually whenever you want.

### How often jobs can run

You can start up to **10 job runs in any 30 minutes**, across all your jobs together. Scheduled runs, runs you start with **Run now** and `background` messages from [webhooks](webhooks.md) all count, even if they fail or you stop them. Each one stops counting 30 minutes after it started.

At the limit, **Run now** tells you when to try again. A scheduled run may wait and retry a few minutes later; if there's still no room, it's skipped and a message in its thread says so. A job set to run only once is then marked as failed; give it a new time to run it after all. If that keeps happening, space your schedules out.

This isn't a limit on how many jobs run at the same time. Different jobs can overlap, but a job never runs twice at once.

![Job list menu with examples](images/advanced-features/advanced-8.png)
*Jobs panel — view your jobs and see the status of each.*

The page opens with **Active**, **Needs setup** and **Failed** ticked under **Status**. Paused and complete jobs are hidden, with a count and a **Show all** link under the list. Tick any mix of statuses you like; with none ticked, you see every job.

Jobs enable a lot of exciting use cases where your personality can think without you being there. Some things early users have come up with:

- Keep a recipe book and set up your personality to write a grocery list for you every week.
- Create a daily check-in and use it to track mood and todo lists.
- Set up a regular research task (like web searching for recent news) and have it run automatically.
- Queue up a message to send to your personality at a future time.

> **Anchor to a real routine.** The best first job mirrors something you already do on a calendar — a morning briefing, a weekly review, a standup summary.

## <a id="account-export"></a>Taking It All to Another Account

**Import & Export** makes a ZIP of your account that you can import into another one, or into your own server. It holds your threads and their [folders](getting-started.md#folders), personalities, memories, [entities](agent-files-and-entities.md), skills, modes and jobs, with their settings. After you choose the ZIP, tick what you want to bring in. An import only adds: anything you already have by the same name is kept as it is, and importing the same file twice doesn't make copies. A mode comes in beside yours of the same name if yours is set up for different personalities or skills.

Some things work differently afterwards:

- **Jobs come in paused.** Nothing runs until you resume a job from the Jobs page.
- **Sandboxed threads stay sandboxed.** Those from a [shared sandbox](sandboxed-threads.md#shared) come back together in one, with the notes they share.
- **Empty folders stay behind.** A folder or shared sandbox comes along with the threads in it, so one without any isn't in the file.
- **Connections stay behind.** Connectors, API keys, webhook tokens, chat relays, share links and any approvals you gave an agent are never in the file. Set them up again in the new account.
- **Images and files aren't in this ZIP.** The files export has them, including personality portraits and skill files. There's no import for those yet, so add the ones you want again by hand.
- **Your account settings aren't changed.** Preferences and default models stay as they are in the account you import into.

## Subagents

Subagents let your main assistant delegate focused tasks. They run with minimal delegated context — system prompt, scratchpad, and the delegated message — not full chat history. Results return to the main thread for orchestration.

Subagents are also a tool available to your personalities. The use cases for this can be subtle, but can be useful for:

- Great for decomposition and cost-aware execution strategies.
- The main agent can pass specific skills into a subagent call when the delegated task needs them.
- Subagent calls are inspectable in tool-call metadata.
<!-- slot: subagent-cost -->
- Subagents call the model separately, so your provider bills their calls on top of the reply's.
<!-- /slot -->

Generally personalities won't automatically use subagents unless there is a specific reason to, but you can manually invoke them from chat by asking.

## Pragmatic rollout order

1. Define one or two skills for workflows you repeat often.
2. Add modes that map those skills to task types on your main personality.
3. Launch one simple recurring job tied to a real routine.
4. Introduce subagent-heavy flows once costs and quality are predictable.
