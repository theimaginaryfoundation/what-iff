---
title: How Context Works
heading: How Context Works in WhatIff
summary: What fills the context window, what carries between threads, and how to inspect what your AI actually sees.
description: How context works in WhatIff: what goes in the context window, what transfers between threads, and how to inspect what your AI sees.
intro: What fills the context window, what carries between threads, and how to inspect what your AI actually sees.
section: memory-and-context
order: 20
editions: [oss, hosted]
covers: [web/app/src/app/features/chat/components/context-panel, web/app/src/app/features/chat/services/chat-branching.service.ts]
---

Context is the active working set your model sees on each turn. WhatIff treats context as an engineered system, not a black box, so you can inspect and reason about it as conversations grow.

If you are new to WhatIff, start with [Getting Started](getting-started.md) for the UI tour. This guide goes deeper on what actually fills the window and how compaction keeps long threads usable.

![Context panels showing summary, scratchpad, and memory surfaces](images/how-context-works/context-1.png)
*Summary, scratchpad, and memory panels give you a live view of continuity state.*

## What goes into a turn

Each response is assembled from layered context segments. Together they define what the model can know, recall, and act on in that moment:

- **System instructions:** base platform rules plus your personality prompt.
- **Scratchpad and summary:** durable notes and a rolling snapshot of where the thread stands.
- **Recent messages:** turns since the latest checkpoint window.
- **Retrieved memories:** semantically matched entries pulled in for this turn.
- **Retrieved context:** short notes on people, places and things you mention, and, with [Extended context depth](#context-depth), related earlier conversations and files looked up before the turn.
- **Expression context (when enabled):** the last expression used, its image, description, and the rationale for selecting it.
- **Mode and tools (when active):** Mode configuration and relevant tool context for the current turn.

Most of these artifacts are visible in the UI. That makes debugging much easier than guessing why the model responded a certain way.

## <a id="context-depth"></a>Context depth: Standard or Extended

Context depth sets how much WhatIff looks up for your personality *before* each reply:

- **Standard** (the default): recent messages, memories, and short notes on people and things you mention. If you name someone or something that has an [entity page](agent-files-and-entities.md), a short note from it comes along automatically.
- **Extended:** also looks up related earlier conversations with the same personality, matching entity pages and relevant files before each turn, and keeps a longer stretch of the conversation in view. Replies take a little longer to start and <!-- slot: extended-cost -->cost more, because<!-- /slot --> there's more for the model to read.

Extended is worth it for long-running work where the past matters: an ongoing project, a story you've been writing for months, a personality that should just *know* what you talked about last week. For quick questions, Standard is plenty.

### Where to set it

- **For one thread:** open the thread-settings button in the message box (the same place as reasoning effort and agent loop) and pick **Context depth**. **Inherit** follows the personality. When a thread runs on Extended, the button says so.
- **For a personality:** on its page, under **Thread settings**, set **Context depth** to **Standard (default)** or **Extended**. Every thread with that personality uses it unless the thread picks its own.

A few things always run at Standard: scheduled jobs, webhook messages, and Discord and Slack replies. A [sandboxed thread](sandboxed-threads.md) only uses its own setting and never looks anything up across your account.

Want to see what was fetched? The thread's context breakdown has a **Retrieved context** segment listing what came in before the turn and how much room it took.

## Compaction and checkpoints

As a thread grows, WhatIff compacts prior turns into durable continuity artifacts instead of replaying every token forever. Checkpoints are the boundary where older chat history is summarized and folded into thread state.

Current checkpoint behavior (subject to change as the system evolves):

- **Initial cadence:** first checkpoint after 5 assistant messages.
- **Ongoing cadence:** then every 20 assistant messages.
- **Token safeguard:** when images or large chat blocks push total context toward roughly 30k tokens, WhatIff may checkpoint early to keep per-turn cost predictable.

Checkpoint markers appear in the chat timeline so you can see exactly when compaction happened.

> **Note:** post-turn checkpoint work runs asynchronously. Markers and updated panels may appear shortly after the assistant response lands.

![Checkpoint marker at the bottom of the chat timeline](images/how-context-works/context-2.png)
*A checkpoint marker in the chat timeline marks where compaction occurred.*

> **Note:** after summarization, the last few turns from the prior period are carried forward, word for word, to preserve conversational continuity: up to three turns on Standard, and with [Extended context depth](#context-depth) up to sixteen, within a size limit, so a long reply is trimmed in the middle rather than crowding the others out. Each checkpoint carries the tail of the stretch it just summarized, so the carried turns always move forward with the conversation.

## Branching a thread

To try a conversation another way without losing the original, start a branch. Hover a message:

- **What if…** on one of your messages starts a branch just before it and puts your words back in the message box, so you can say it differently.
- **Branch** on a reply starts a branch that carries on from that reply.

The branch opens as a new thread, marked with a branch icon in the thread lists, and the original stays as it was. A message you branched from shows how many branches came off it; open one from there.

A branch does not copy the whole thread. It starts from the summary of an earlier checkpoint and copies only the messages since then: the stretch before the last checkpoint and everything after it. Older turns reach the model through that summary, and the banner at the top of the branch says "earlier messages are summarized". **View the original at this point** opens the original thread at the message you branched from.

A short thread, with fewer than two checkpoints before the branch point, is copied in full. So is a thread imported from elsewhere; if its summary covers turns after the branch point, the branch writes its own summary first and the banner says it is catching up.

A branch keeps the thread's model, personality, tools and settings, and a sandboxed thread's branch stays sandboxed. It does not copy file attachments or memories saved in the thread.

## Why this architecture matters

Checkpointing is not just a cost optimization. It is what makes long-running companions practical.

- **Long threads stay usable:** continuity survives without unbounded raw replay. Some users run 1,000+ turn, multi-month conversations without issue.
- **Costs stay predictable:** context growth is managed, so the 100th request in a thread costs about the same as the first.
- **Behavior stays inspectable:** summary, scratchpad, and memory views show which turns the model still sees directly and which have been summarized.

When a reply feels like it "forgot" something, check the panels first. Often the detail was summarized, not retrieved, or lives in scratchpad/memory rather than recent message history.

## Next steps

You now know what fills each turn and how compaction shapes long conversations. These guides cover the systems that build on top of that foundation:

- [Expressions](expressions.md): Understand how expression images are chosen each turn and how they appear in the context stack.
<!-- slot: next-costs -->
- [Providers & Models](providers-and-models.md): Choose the models that read all this, including the one that writes the summaries.
<!-- /slot -->
