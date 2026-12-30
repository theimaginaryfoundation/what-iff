---
title: Memory & Context
heading: Memory & Context: How Your AI Remembers
summary: How your personality remembers: the prompt, the scratchpad, memories and summaries, plus tips for saving, recalling and switching models mid-thread.
description: How your WhatIff personality remembers: the personality prompt, the scratchpad, memories, summaries and checkpoints, plus tips for saving, recalling and switching models without losing your thread.
intro: The personality prompt, the scratchpad, memories and summaries: what each one does, how they work together, and the small tricks that make your personality feel like it's always been there.
section: memory-and-context
order: 10
editions: [oss, hosted]
redirect_from: [building-continuity]
covers: [web/app/src/app/features/memory, web/app/src/app/features/chat/components/checkpoint-details, web/app/src/app/features/chat/components/slash-menu, web/app/src/app/features/chat/components/model-picker, internal/memorysave]
---

Here's a secret about AI models: on their own, they don't remember anything. Every time you send a message, the model starts from a blank page. It only "knows" what's handed to it in that moment, which is called its **context**.

So when your personality remembers your dog's name, your book's plot or that you hate early meetings, that's WhatIff at work. Before every reply, it gathers the right pieces from what it has saved, packs them into a briefing, and hands that to the model. This guide walks through those pieces, so you know where things live and how to nudge them.

> **The short version:** your personality's *character* lives in its prompt, its *notes about you* live in the scratchpad, *facts* live in memories, and *the story so far* lives in each thread's summary. You can look at, and edit, every one of them.

## <a id="the-pieces"></a>The Pieces of Every Reply

Each time your personality answers, WhatIff builds its briefing from these layers, in roughly this order:

<!-- table: The layers of context WhatIff sends with every reply, who writes each one and how far it reaches. -->
| Piece | What it's for | Who writes it | Where it reaches |
| --- | --- | --- | --- |
| Personality prompt | Who your personality *is*: voice, values, habits. | You | Every thread with that personality |
| Thread summary | The story of this thread so far, in brief. | WhatIff, at checkpoints | This thread |
| Scratchpad | Your personality's own notes about you and what you're working on. | Your personality (and you) | Every thread with that personality, except [sandboxed ones](sandboxed-threads.md) |
| Recent messages | The conversation since the last checkpoint, word for word. | You both | This thread |
| Memories | Specific facts, pulled in when they're relevant to what you just said. | Your personality, automatically or when asked (and you) | Depends on the memory: one thread, one personality, or everywhere |
| Files, mode and expression | Files you've attached, the thread's active [mode](advanced-features.md), and the last [expression](expressions.md), when you're using them. | You | This thread |
| Your message | What you just said, with when you said it, and after a break of an hour or more, how long it's been since the last message. | You | This reply |

Because this briefing is rebuilt fresh for every single reply, nothing is locked inside one model's head. That's what makes the tricks later in this guide possible.

## <a id="personality-prompt"></a>The Personality Prompt: Who They Are

The personality prompt (called the **System prompt** in the app) is your personality's core. It's sent with every message in every one of its threads, so it's the right place for things that should *always* be true: how it talks, what it cares about, how it likes to work with you.

To edit it, open **Personalities** in the sidebar, pick your personality, and select **Edit** on the **System prompt** card. There's room for up to 25,000 characters, though most great prompts are far shorter.

![The System prompt card on a personality's page, showing a short prompt that describes the personality's voice and way of working, with an Edit button](images/memory-and-context/personality-prompt@2x.png)
*The System prompt card on a personality's page.*

- **Describe character, not facts about you.** "You're warm and a little cheeky" belongs here. "Sam is vegetarian" belongs in memories or the scratchpad, where it can be kept up to date.
- **Changed it and regret it?** Every edit is kept, including changes your personality made with your approval. Open the **Memory Manager**, go to **Compaction log**, and expand **Personality prompt changes** to see before-and-after versions and **Restore previous**. That's the one place prompt history lives; [Personalities](personalities.md#prompt-history) walks through it.

## <a id="scratchpad"></a>The Scratchpad: Their Notebook About You

The scratchpad is your personality's own notebook: who you are, what you're working on, what you like, and anything it has learned about working with you. Think of it as the sticky notes on its desk.

The important part: **there's one scratchpad per personality, shared by all of its threads.** Mention your new job in one thread, and once it's in the scratchpad, your personality knows about it in every other thread too. That's the main way context crosses between conversations. [Sandboxed threads](sandboxed-threads.md) are the exception: each keeps a scratchpad of its own, or one between them in a [shared sandbox](sandboxed-threads.md#shared).

![The Scratchpad tab beside a thread, titled Vix's Scratchpad, with notes about Sam, a note that it autosaves and is shared by every thread with this personality, and Copy to composer and Save now buttons](images/memory-and-context/scratchpad-tab@2x.png)
*The Scratchpad tab, open beside a thread.*

The scratchpad gets updated in three ways:

- **At every checkpoint** (more on those [below](#checkpoints)), your personality reads back over the conversation and refreshes its notes.
- **Whenever you ask.** "Put in your notes that I've switched to night shifts" or "update your scratchpad: the book is now called *The Lighthouse Keeper*" works right away.
- **By you, directly.** Open the **Scratchpad** tab beside any thread (the notebook icon on the right) and type. It autosaves. You can also edit it on the personality's page.

Made a mess? Every version is kept. In the **Memory Manager**, open **Compaction log**, choose a checkpoint's **Details**, and use **Revert to this** on the scratchpad.

> **Good to know:** since the scratchpad is shared, if you're chatting with the same personality in two threads at once, the most recent update wins. Usually that's what you want. If something important disappears, it'll be in the history.

## <a id="memories"></a>Memories: The Facts They Keep

Where the scratchpad is a notebook, memories are a filing cabinet. Each memory is one fact: "Sam is vegetarian," "the Japan trip is in April," "Sam prefers trains to planes." There can be thousands, and only the relevant ones come out for any given reply.

### How memories get made

- **Automatically.** At each checkpoint, your personality picks out the lasting facts from the conversation and files them. If a fact is already there, it's folded into the existing memory instead of being saved twice. A new fact about a particular person, place or thing also goes on its [entity page](agent-files-and-entities.md#memories-to-pages).
- **When you ask.** Just say "remember that…" and it saves the memory right then. You'll see a **create memory** step on the reply.
- **By hand.** Use **Add memory** in a thread's Memories tab or in the Memory Manager.

![A thread called Japan trip with a Summary bar under the title, a Scratchpad and summary updated divider between messages, and a create memory step after the user asks Vix to remember that they prefer quiet temples](images/memory-and-context/thread-checkpoint@2x.png)
*Asking to remember something saves it on the spot. The divider above marks a checkpoint.*

### Where a memory applies

Every memory has a reach, shown as a badge:

- **User:** used in threads with *every* personality. Good for facts about you.
- **Personality:** used only by one personality. Good for keeping, say, a work persona and a creative partner apart. Switch on **Auto-pin new User memories** on a personality's page to make this the default for its new memories.
- **Thread:** used only in the thread it came from. Good for project details that won't matter anywhere else.

When you ask your personality to remember something, it's usually a User memory (or Personality, if auto-pin is on) unless you say otherwise. "Remember, just for this thread, that we're using the 14-day pass" keeps it local.

![The Memories tab beside a thread, with a Sandbox card, This thread and Global tabs, and two thread memories about the Japan trip, each with edit and delete links](images/memory-and-context/memories-tab@2x.png)
*The Memories tab shows this thread's memories and your User ones (called Global in this older screenshot).*

### How memories come back

Before each reply, WhatIff looks at what you just said, searches your memories by *meaning* (not exact words), and brings in up to five of the most relevant ones. Ask about dinner plans and "Sam is vegetarian" comes along, even if you never said the word "vegetarian." Small talk like "thanks!" skips the search entirely.

### The Memory Manager

For the full view, open **Memories** from the Config side of the sidebar, or select **Manage all memories** in a thread. The **Memory Manager** lets you search, filter by personality, date or source, and edit, move, star, archive or delete anything.

![The Memory Manager with Memories, Merge history and Compaction log tabs, a search box, filters for personality, dates, sort and source, User, Thread, Summaries and Archived tabs, and memory cards with Global and Personality badges and confidence levels](images/memory-and-context/memory-manager@2x.png)
*The Memory Manager: every memory, with its reach and how confident your personality is about it. User memories were called Global in this older screenshot.*

- **Archive** takes a memory out of use without deleting it. Archived memories are never used in replies.
- **Star** a memory to keep it as it is. Your personality can't reword or archive a starred memory, and combining similar memories never removes one: the others are folded into it. You can still edit, archive or delete it yourself.
- **Merge history** shows where similar memories were combined, with **Undo** if it got it wrong.
- A **3×**-style tag means the same fact came up several times, so your personality is surer of it.

### <a id="extraction-log"></a>Checked, corrected and logged (experimental)

Want your personality to be more careful at checkpoints? Turn on **Check, correct and log memories at checkpoints** under **Memory (experimental)** in **Profile & Settings**. It's off unless you switch it on. With it on, at each checkpoint your personality:

- **checks** what it already has saved before saving anything new, so you get fewer near-duplicates;
- **corrects** a memory that the conversation shows is wrong (the old wording is kept in the log);
- **archives** a memory that's no longer true. You can undo that from **Merge history**. Starred memories and summaries are never touched;
- **writes down** what it did and what it chose to skip.

That record appears in the Memory Manager's **Compaction log**, as an **Extraction log** on each checkpoint. Each line says what happened (**Checked**, **Saved**, **Corrected**, **Archived**, **Skipped**, or a **Note**), with **View memory** links where a memory changed. The log is only a record: your personality never reads it as a memory.

Even with this setting off, a checkpoint that puts memories on [entity pages](agent-files-and-entities.md#memories-to-pages) has an **Extraction log** listing each page: **New page**, **Added to**, **No change** (the page already says it), or **Page skipped** with the reason.

To see it without leaving the thread, select the **Scratchpad & summary updated** divider. To jump straight to a thread's log, use the log button on the thread's Summary bar, or **Compaction log** in the summary window.

### <a id="loaded-context"></a>What a checkpoint saw

Each checkpoint in the **Compaction log** also records what your personality had in front of it for that stretch of the thread. **Loaded memories** lists the memories. **Other loaded context** lists everything else it pulled in, grouped as **Entities**, **Conversation summaries**, **Files** and **Conversation excerpts**. Each item says whether it was fetched for you before the reply or read with a tool, and shows an excerpt of what came back. That makes the log a fair record of what the summary was written from. Checkpoints from before this was recorded show only the memories.

## <a id="checkpoints"></a>Checkpoints: How Long Threads Stay Light

If WhatIff sent the whole conversation with every reply, long threads would get slower, pricier and eventually too big for the model. Instead, it takes a **checkpoint** every so often, a bit like a friend pausing to jot down what you've covered.

At a checkpoint, your personality:

1. **Refreshes the scratchpad** with anything new it learned about you.
2. **Files new memories** from the conversation.
3. **Rewrites the thread summary**, folding the older messages into it. It writes dates rather than "tomorrow" or "tonight", and notes when the conversation last spoke, so the summary stays true however long the thread waits.

From then on, it sees the summary instead of those older messages, plus the last few turns from before the checkpoint so the conversation doesn't feel like it skipped a beat. You'll see a small **Scratchpad & summary updated** divider in the thread when one happens. Select it to see what that checkpoint did: the memories it saved or merged, what changed in the summary and scratchpad, and its [extraction log](#extraction-log). **Open the full record** takes you to the same checkpoint in the **Compaction log**, where you can restore an earlier version. Checkpoints from before records were kept say so instead.

Checkpoints happen after the first 5 replies in a thread, then every 20 replies after that. If a conversation gets heavy (lots of long messages, images or files), one can come a little early.

![The Summary: Japan trip dialog, explaining that older turns are compressed into this summary and sent in their place, followed by a short summary of the trip planning so far](images/memory-and-context/summary-modal@2x.png)
*Select the **Summary** bar under a thread's title to read the whole summary.*

> **Nothing is thrown away.** Summarizing only changes what's *sent* to the model. Every message is still in the thread for you to scroll back through, and your personality can still go and look things up in it (see the next section).

## <a id="looking-back"></a>Looking Things Up

Memories come in automatically, but your personality can also go digging on purpose. It has a **Find Context** tool that searches your memories, files, thread summaries and past conversations, and comes back with an answer and where it found it. You don't need to know any of that; just ask naturally:

- "What did we decide about the ryokan last week?"
- "What do you remember about my sister?"
- "Go back to where we first talked about the lighthouse ending."

It can read your other threads, too. Type `/thread` in the message box to attach one, then say something like "read our Lighthouse Keeper thread and pick up where we left off." Bookmarked a message? Ask it to check your bookmarks.

It can look at pictures as well. Ask for one from your [Gallery](images-and-gallery.md#gallery), like "find the photo of our garden and tell me what's in bloom", and it opens the picture itself. It finds pictures by their names, so a clear name helps. A model marked **Can't see images** can't do this.

Been busy in other threads? Ask "what have I been up to since we last talked?" and it lists the threads that were active in the meantime, with any of your personalities, and the last thing each side said. You can name a time instead, like "what happened in my other threads in the last 3 days?" It works in scheduled jobs too, which makes for a handy daily recap. Threads that other people can write in, like a connected [Discord channel](discord.md), can't use this, and neither can [sandboxed threads](sandboxed-threads.md).

## <a id="switching-models"></a>Switching Models Without Losing the Thread

Because the briefing is rebuilt from scratch for every reply, **you can switch models at any point in a thread** and keep everything: the prompt, the summary, the scratchpad, the memories and the recent conversation all come along. Pick a different model from the button at the bottom-left of the message box and carry on. Each briefing also names the model and the reasoning effort in use, so you can ask your personality what it's running on.

![The model picker opened from the message box, grouped by vendor: GPT, Claude, Gemini and DeepSeek](images/memory-and-context/model-picker@2x.png)
*The model picker lives in the message box. Switch whenever you like.*

Some ways people use this:

- Brainstorm with a fast, inexpensive model, then switch to a stronger one for the final draft.
- Get a second opinion: ask the same question of another model, in the same thread, with the same context.
- Try a new model on a conversation you already know well, to see how it handles your personality.

A few things to keep in mind: models have different personalities of their own, so your personality may sound slightly different on each (a detailed prompt helps keep it consistent). A model marked **Can't see images** won't receive pictures from the thread. And a model's private "thinking" isn't passed on to the next one; only what it actually said is.

## <a id="see-it"></a>See Exactly What It Sees

Curious what went into a reply? Hover over any of your personality's replies (on a phone, tap it) and select the layers button, **Context** (or the layers icon on the right), to open the **Turn context** view. It shows how big that reply's briefing was, and how much of it came from each piece: the system prompt, the summary, the scratchpad, memories, history, tools and your message.

![The Context tab showing Turn context: 14,820 of 30,000 tokens, 49 percent full, broken down into Tool definitions, History, System prompt, Memories, Checkpoint summary, Scratchpad and Your message](images/memory-and-context/context-xray@2x.png)
*The Turn context view breaks a reply's briefing down, piece by piece.*

Once a thread has a few replies, a small chart under the total shows how the briefing grew from one reply to the next. Each column is a reply, colored by where its context came from. Point at one to read its numbers, or select it to see that reply's full breakdown. A dot under a column means older turns were folded into the summary just before it, which is why the columns drop there. It covers up to 40 of the replies loaded in the thread, so scrolling back to load older messages adds more. On a phone, swipe the chart sideways to see them all.

For the deeper, more technical tour of this view, see [How Context Works](how-context-works.md).

## <a id="tips"></a>Tips and Tricks

You never need special commands. Plain language works. Here's a cheat sheet:

<!-- table: Things you can say to your personality and what happens. -->
| Say something like… | What happens |
| --- | --- |
| "Remember that I'm allergic to peanuts." | Saves a User memory, used with every personality. |
| "Remember, just for this thread, that…" | Saves a Thread memory that stays here. |
| "Add to your notes that I prefer bullet points." | Updates the scratchpad, so every thread with this personality knows. |
| "What do you remember about Priya?" | Searches memories and past threads, and tells you what it found. |
| "What were we talking about last Tuesday?" | Looks back over that stretch of time. |
| "What have I been up to since we last talked?" | Lists your other threads that were active since your last message here. |
| "Read our trip thread and catch up." | Reads another thread (attach it with `/thread` to be sure it picks the right one). |

### <a id="slash-commands"></a>Or say it in a slash

Type `/` at the start of the message box to see these. Each one opens a picker or a card; none of them sends a message.

<!-- table: Slash commands you can type in the message box. -->
| Type | What it does |
| --- | --- |
| `/thread` | Attach another thread your personality can read. Best way to make sure it picks the right one. |<!-- slot: usage-command --><!-- /slot -->
| `/mode` | Pick the thread's [mode](advanced-features.md#modes), or choose **Auto** to let your personality switch modes itself. `/mood` works too. |
| `/skill` | Add a saved skill to the message you're writing. |
| `/personality` | Switch the thread to a different personality. |
| `/gallery` | Attach an image from your [Gallery](images-and-gallery.md). |
| `/attach` | Upload a file from your device. |
| `/emoji` | Insert an emoji. |

<!-- slot: usage-note -->
<!-- /slot -->

- **To correct something, just say so.** Tell your personality a memory is wrong or out of date and it can archive it, which you can undo from **Merge history**. It can't delete memories; to remove one for good, use the Memory Manager. Check the scratchpad too; a stale line there will keep coming back until it's gone.
- **Start fresh threads freely.** A new thread starts with a clean conversation but the same personality, scratchpad and memories, so it still knows you. New topic, new thread is a great habit.
- **Long threads are fine, too.** Thanks to checkpoints, the 500th reply in a thread costs about the same as the 50th. No need to start over just because a thread got long.
- **Tidy the scratchpad now and then.** It's the most powerful piece you can edit. A minute of pruning keeps your personality focused on what matters now.
- **Bring your history with you.** Chats imported from ChatGPT or Claude land in your **Archived** threads. Your personality can search them right away, and opening one prepares it with a summary and a starter set of memories.
- **Want a clean room?** A [sandboxed thread](sandboxed-threads.md) keeps the personality prompt but reads only its own conversation: it keeps a scratchpad of its own instead of your personality's, and sees no memories from anywhere else. Handy for role-play, experiments or conversations with other people. If one conversation won't be enough, start them in a [shared sandbox](sandboxed-threads.md#shared), where they keep one scratchpad between them.

## <a id="troubleshooting"></a>When It "Forgets" Something

It happens. Before re-explaining, a quick look usually finds the reason:

- **Is it saved anywhere?** Search the Memory Manager. If it isn't there or in the scratchpad, it may have only been in an older part of the conversation. Ask your personality to look it up, or just tell it again and say "remember that."
- **Is it in the right place?** A Thread memory won't show up in other threads, and a Personality memory won't show up with other personalities. Use **Move** in the Memory Manager to widen it.
- **Is it archived?** Archived memories are never used. Check the **Archived** tab.
- **Is the thread sandboxed?** A shield at the top means it can't see your memories or your personality's main scratchpad, on purpose. Threads in a [shared sandbox](sandboxed-threads.md#shared-what) do share their notes, but not their memories or conversations.
- **Is it the wrong version of the fact?** Edit the memory or the scratchpad line. Correcting it at the source beats arguing with it in chat.

## Next Steps

- [How Context Works](how-context-works.md): the technical side of the context window, checkpoints and the Turn context view.
- [Expressions](expressions.md): give your personality a face that changes with the conversation.
- [Skills, Modes & Jobs](advanced-features.md): skills, modes, scheduled jobs and sub-agents.
