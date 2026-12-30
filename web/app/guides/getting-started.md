---
title: Getting Started
summary: Create your account, meet your first companion, and learn the basics of chatting in WhatIff.
description: Getting started with WhatIff: create your account, bring or build your first personality, and learn the basics of chatting.
intro: Create your account, bring or build your first personality, and learn the basics of chatting in WhatIff.
section: getting-started
order: 10
editions: [oss, hosted]
covers: [web/app/src/app/features/personality/personality-welcome, web/app/src/app/features/personality/personality-generate, web/app/src/app/features/provider-keys, web/app/src/app/features/chat/components/thread-list-panel, web/app/src/app/layout/sidebar/app-sidebar-folders.component.ts, web/app/src/app/layout/sidebar/app-sidebar-folders.component.html, web/app/src/app/features/personality/picker/new-thread-folder-field.component.ts, web/app/src/app/features/chat/components/thread-folder-dialogs, web/app/src/app/features/chat/services/thread-folders.service.ts, web/app/src/app/core/services/chat-group.service.ts, web/app/src/app/features/learning]
---

This guide walks you from a fresh account to a working conversation in one sitting. You will create a personality, send your first messages, learn how threads are organized, and see where WhatIff exposes the context behind each reply.

<!-- slot: provider-key -->
> **First, a provider key.** WhatIff runs on your own AI provider account. The first time you sign in it asks for an OpenAI key and which models you want to use. [Providers & Models](providers-and-models.md) walks you through it.
<!-- /slot -->

## Look around first

Want to see what WhatIff can do before you set anything up? Choose **See what it does first** in the key setup or **Show me around** on the card a new account sees when it adds a first personality and in its first chats, or open the **Learning center** with the graduation cap beside the help button.

A lesson is a tour of two or three minutes through a sample space: the real app, filled with the made-up data of someone called Robin. Click anything you like. Nothing there is saved, and nothing touches your own account. **Hide the tour and look around** gives you the whole screen, and **Leave the tour** takes you to the learning center.

Lessons can be done in any order, and the learning center remembers which ones you finished.

## 1) Create your first personality

Depending on how your WhatIff is set up, a new account may first see **What brings you here?** If you don't, start with the steps below. If you do, pick what fits (a companion, work, cooking, learning, writing, or just looking around), then pick one of the ready-made personalities for it (each card shows its portrait, or says **No pictures** if it chats in text only), and you land in a chat with them. They keep a short list of things to show you, and ask their first questions as tappable choices. If you'd rather build your own from scratch, choose **I'll set things up myself** to go to the steps below. You can sign out or go back from that page at any time.

WhatIff is personality-first. Instead of a generic assistant, you define the collaborator you want (tone, role, boundaries, and visual identity) before the first message is sent.

![Personality creation entry screen with Generate for Me and Import your own options](images/getting-started/getting-started-1.png)
*Choose how you want to define your first personality.*

There are two paths: **Generate a personality** (guided setup) and **Create manually** (write or paste a system prompt). Once you're set up, the Personalities page also lets you import a SillyTavern character card. [Personalities](personalities.md) covers all three in more detail.

### Create manually

If you already have a system prompt from another platform, paste it here and WhatIff will wire it into the full personality stack. Imported prompts often need light tuning once you see how they behave in real threads, but this is the fastest route when you are migrating an existing companion.

![Import your own prompt form](images/getting-started/getting-started-3.png)
*Paste an existing system prompt to skip the guided flow.*

### Generate a personality

This guided path helps new users turn a short description into a starting personality. WhatIff asks a short series of questions about the personality you want, then drafts a complete prompt, name suggestions, and starter visuals.

![Generate for Me questionnaire](images/getting-started/getting-started-2.png)
*The guided flow starts with a few high-level questions about your companion.*

Only the first question is required. Optional follow-ups help the generator produce a sharper result, but a brief vibe sketch is enough to get started. You can refine the prompt after you have real chat history to learn from.

A few practical tips while you fill out the form:

- **Start simple:** a short description of tone and role beats a novel-length spec on day one.
- **Decide on images up front:** WhatIff can generate a portrait and starter expression set automatically. If you prefer text-only chat, set **Image style** to **No Image**.
- **Later pages are optional:** treat them as tuning knobs once basics are working, not prerequisites.
- **Iterate from transcripts:** whether you import or generate, the best refinements usually come from how the personality behaves in actual conversations.

When you select **Generate now**, or **Generate Personality** on the last page, WhatIff drafts the personality prompt. Generation takes a few seconds. You will then see suggested names and a description of the result. If it is not quite right, select **Regenerate**, or select **Accept & create** and make additional personalities later.

> **Tip:** Portrait and expression generation use the description you provide. Adding visual details such as hair, clothing, mood, or setting improves results. You can also supply a reference image, which becomes the portrait and guides the look of the expressions.

![Personality description fields with visual details filled in](images/getting-started/getting-started-4.png)
*Visual details in the description help shape generated portraits and expressions.*

![Personality generation in progress](images/getting-started/getting-started-5.png)
*WhatIff drafts the prompt, name options, and starter assets in the background.*

![Completed personality with generated name and description](images/getting-started/getting-started-6.png)
*Review the result, adjust if needed, then save and start chatting.*

> **Best first move:** ship something good enough quickly, then tune from real transcripts. Iterating on live conversations beats over-designing the prompt upfront.

## 2) Run your first chat

After you save a personality, WhatIff opens a thread and you are live. No special setup ritual: start talking the way you would with a collaborator who already knows their role.

- Send a concrete first message: a task, a question, or a scenario you want to work through.
- Expression images may take a few turns to appear while starter assets finish generating in the background.
- Type and send messages as usual; context and continuity layers begin building as the conversation grows, and available tools can be invoked when needed.

![First chat thread with an opening message and companion reply](images/getting-started/getting-started-7.png)
*Your first thread opens immediately after personality creation.*

## 3) Learn thread management early

WhatIff separates quick navigation from full thread operations so your sidebar stays useful as history grows.

- **Sidebar:** starred and recent threads, and your folders, for fast switching during active work.
- **Thread Manager:** search, tags, folders, archive state, and bulk organization when you need the full picture. Select **All** above the sidebar's thread list to open it.

Building this habit early prevents the common "everything pinned in the left rail" problem once you have dozens of active conversations.

![The Thread Manager: Active, Jobs and Archived tabs and a search field, a row of buttons for All threads, two folders and New folder, and a table of five threads with their personality, folder, dates and tags](images/getting-started/thread-manager@2x.png)
*Use the Thread Manager when you need search and organization beyond recent threads.*

### <a id="folders"></a>Keep related threads in folders

A folder keeps the threads of one project, trip or story together. It only organizes: what your personality remembers and can read is the same inside a folder as outside it. A thread is in one folder at a time, or in none, and folders don't go inside other folders.

To make one, open the **Thread Manager** and select **New folder**. Give it a name, leave **Kind** on **Folder**, and select **Create**. (Starting a new thread anyway? Choose **New folder…** under **Folder** there.) Your folders are the buttons above the Thread Manager's table: select one to see only its threads, and **All threads** to see everything again. Once you have a folder, the sidebar gets a **Folders** section too, between **Starred Threads** and **Recent Threads**, with a **New folder** button of its own. Threads in a folder still show up under those two as well.

<!-- table: What you can do with folders, and how. -->
| You want to… | Do this |
| --- | --- |
| Start a thread in a folder | Select **+** beside the folder in the sidebar, or select the folder in the Thread Manager and then **New thread here**. You can also pick one under **Folder** whenever you start a new thread. |
| Move a thread in, out or to another folder | On a computer, drag the thread from the sidebar onto the folder. Or open the thread's **⋮** menu in the sidebar and select **Move to folder…**. Choose a folder, **No folder** or **New folder…**, then select **Move**. |
| Move several at once | Tick them in the Thread Manager and choose **Move to folder…** from the actions above the table. |
| See what's in a folder | Select it in the sidebar to open it. It lists its ten latest threads; for the rest, select **Show all**, or **Open in Thread Manager** in its **⋮** menu. |
| See which folder a thread is in | The Thread Manager shows the folder's name under the thread's title. Select it to move the thread. |
| Hide a folder from the sidebar | Select **Hide from sidebar** in its **⋮** menu. It keeps its threads and stays in the Thread Manager. To bring it back, select **Show hidden** (it says how many) below the sidebar's folders, then **Show in sidebar** in the folder's menu. |
| Rename or delete a folder | Use the **⋮** menu beside it in the sidebar, or select it in the Thread Manager and then **Rename** or **Delete**. Deleting a folder never deletes a thread: they stay in your list, outside any folder. |

![The Folders section of the sidebar: the Garden folder is open and lists two threads, with a plus button and a menu beside its name, and the Lisbon trip folder is closed](images/getting-started/sidebar-folders@2x.png)
*An open folder in the sidebar. The number beside a folder is how many threads it has, not counting archived ones.*

An account can have up to 200 folders, and a folder's name can be up to 80 characters long.

> **Want the threads to keep notes together, away from everything else?** The other **Kind** in that dialog is a **Shared sandbox**: a folder with a shield, for several private threads around one thing. See [Sharing One Sandbox Between Threads](sandboxed-threads.md#shared).

## 4) See what the model is working with

WhatIff exposes most of the context behind each reply, so you can inspect what the model saw instead of guessing why it responded a certain way.

- **Summary bar:** a compact snapshot of where the thread stands right now.
- **Scratchpad:** personality-level continuity notes that persist across conversations.
- **Memories:** what was recalled for this turn and what was stored for later.
- **Tools:** which capabilities are enabled for the conversation, along with the tool calls made during it.

You can also open a tool call right in the conversation. Select it to see what your personality asked for and what came back: search results as links, recalled memories as a list, a changed memory with the old and new wording marked. Long results are cut short until you select **Show all**, **View details** opens the call in a larger window, and **Raw** shows the exact data, with a **Copy** button.

These panels are worth opening on your first few threads. They make it much easier to debug odd replies, understand continuity behavior, and decide when to start a fresh thread versus continuing an existing one.

> **Bookmark tip:** opening WhatIff by its plain address continues your most recent thread. To bookmark that, save the address with `/chat/latest` at the end. A bookmark made inside a thread always opens that one thread. Any new message counts, so an active Discord channel's thread or a job's thread can be the most recent one.

![Conversation summary panel showing thread state](images/getting-started/getting-started-9.png)
*The summary bar shows a rolling snapshot of the current thread.*

![Scratchpad panel with personality-level continuity notes](images/getting-started/getting-started-10.png)
*The scratchpad holds durable notes that carry across threads for this personality.*

## Next steps

You have the core loop: create a personality, chat, organize threads, and inspect context. From here, these guides go deeper on the systems you just touched.

- [How Context Works in WhatIff](how-context-works.md): Understand what fills the context window each turn, what carries between threads, and how compaction shapes long conversations.
- [Expressions](expressions.md): Customize the visual language your personality uses in chat, from default sets to growing a shared library over time.
<!-- slot: next-costs -->
- [Providers & Models](providers-and-models.md): Add other providers or a model on your own computer, and choose which models do the background work.
<!-- /slot -->
