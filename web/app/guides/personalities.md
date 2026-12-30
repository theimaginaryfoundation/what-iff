---
title: Personalities
summary: Create a personality (generate, write your own or import a card), edit its prompt and undo changes, portraits, auto-pin, and approving changes it suggests.
description: Create, edit and tune WhatIff personalities: generate, create manually or import a card, the System prompt and its history, portraits, expressions, auto-pin, and approving changes a personality suggests.
intro: Create the personalities you talk to, shape who they are, and undo changes when you need to.
section: getting-started
order: 20
editions: [oss, hosted]
covers: [web/app/src/app/features/personality, internal/stcard, web/app/src/app/features/year]
---

## <a id="what"></a>What a Personality Is

A personality is who you're talking to. Each one has its own name, its own personality prompt, its own notes about you (the scratchpad), its own look, and optionally its own voice. Threads belong to a personality, so what it learns in one thread is there in the next.

You can have as many as you like: a writing partner, a study buddy, a calm friend for late-night thinking. They share your User memories but keep their own scratchpads and Personality memories. [Memory & Context](memory-and-context.md) explains how those pieces fit together.

Everything below lives on the **Personalities** page in the sidebar.

## <a id="create"></a>Creating a Personality

The Personalities page has three ways to start, plus ready-made starters:

- **Generate:** answer a few questions and WhatIff drafts the personality for you. Only the first question is required. You'll also pick an **Image style** for its portrait (or **No Image**), and you can upload a **Reference Image** to use as the portrait instead of generating one. On **Meet Your New Personality**, check the name, portrait and prompt, then select **Accept & create**, or use **Regenerate**, **Edit answers** or **Start over**.
- **Create Manually:** give it a **Name** and a **System prompt** and you're done. Good when you already know exactly who you want, or you're bringing a prompt from somewhere else.
- **Import card:** bring in a SillyTavern character card (`.json` or `.png`). A PNG card's picture becomes the cover image, and any character-book entries come along as files the personality can look things up in.

- **Pick a starter:** a ready-made personality for what you came for (a companion, work, cooking, learning, writing). If your WhatIff offers starters, new accounts see them first. Later, select the dashed **Add a personality** card at the end of your personalities (or the empty page's **Pick a starter** button) to see the options again. A starter you add this way is added beside your others and doesn't change your default.

<!-- slot: find-shared -->
<!-- /slot -->

**Or just ask.** In any thread, you can say "make me a new personality who's a patient Spanish tutor." Your personality drafts it and shows you the name and prompt in an approval card. Nothing is created until you select **Approve**. See [Letting a Personality Change Itself](#ask) below.

## <a id="page"></a>The Personality Page

Select a personality's card to open a quick editor, or choose **Expand editor** for the full page. At the top you'll find **Use in new thread**, **Make default** (new threads start with your default personality), **Export card**, and **Delete**.

### <a id="system-prompt"></a>The System prompt

The **System prompt** card holds the personality prompt: who they are and how they talk. It's sent with every message in every one of their threads. Select **Edit** to change it. There's room for 25,000 characters, though the best prompts are usually much shorter. [Memory & Context](memory-and-context.md#personality-prompt) has tips on what belongs here and what belongs in memories.

### <a id="prompt-history"></a>Undoing a prompt change

Every change to a personality prompt is kept, whether you made it or your personality did. To go back:

1. Open the **Memory Manager** and go to the **Compaction log** tab.
2. Open the **Personality prompt changes** section (it starts collapsed). You can filter it to one personality.
3. Each change shows the prompt **Before** and **After**. Select **Restore previous** to put the Before version back.

A restore is saved as a new change, so you can undo the undo the same way. The Compaction log is the only place prompt history lives; the personality page doesn't have its own history view.

### Portrait

The portrait is the picture on the personality's card. To change it, open the quick editor and use **Upload photo** or **Select from gallery** (newest images first; **Load more** shows older ones), then drag the circle on the portrait to frame the face, or its corner handle to resize it. **Thumbnail preview** shows the result.

### Scratchpad

The scratchpad is the personality's notebook about you, shared by all of its threads. You can read and edit it here, then select **Save changes**. [Memory & Context](memory-and-context.md#scratchpad) explains how it gets updated.

### <a id="auto-pin"></a>Auto-pin new User memories

Turn this on and any new memory about you that's saved while you're talking to this personality is pinned to it, so only this personality will see it. Handy for a personality you share very personal things with, or one you use for a separate part of your life. It only affects new memories. Existing ones keep their scope, and you can move them in the Memory Manager.

### Expressions

The **Expressions** section shows each expression slot and its image:

- **Generate** makes a 3×3 grid of new portraits. Name each one, optionally add a reference image, then **Keep** or **Discard** each before you save. You can regenerate just the ones you discarded.
- **+ Add expression** adds a slot. Each slot has **Replace**, **Clear**, a **Label / when to use** note, and a delete button.
- **Images in chat** turns expression images on or off for this personality. It's on for a new personality.

Your personality can also make expressions for itself when you ask ("make yourself a sleepy face and a proud one"). A card in the thread shows the new portraits so you can keep or discard each. <!-- slot: expression-cost -->Your image provider bills each one; portraits<!-- /slot --> you don't keep are deleted after a week. [Expressions](expressions.md) covers how your personality picks one for each reply.

### <a id="other-settings"></a>Voice, files and thread settings

- **Voice:** give the personality a voice so its replies can be read aloud. See [Voice](voice.md).
- **Attachments:** upload reference files the personality can search in any of its threads, such as a style guide or the notes for a world you're building. Up to 40 files, 10 MB each.
- **Thread settings:** the default **Reasoning effort**, **Agent loop** and **Context depth** for this personality's threads. Leave them as they are unless this personality needs something different. [Reasoning & Advanced Mode](advanced-reasoning.md) explains the first two, and [How Context Works](how-context-works.md#context-depth) the third.
- **Background model:** the model that saves this personality's memories, summarizes its long threads, names them and picks expressions. **Default** <!-- slot: background-model-default -->uses your [Background Models](providers-and-models.md#background-models)<!-- /slot -->. If the model you pick stops being available, Default takes over.
- **Modes** are attached to personalities from the Modes page. See [Skills, Modes & Jobs](advanced-features.md#modes).

## <a id="ask"></a>Letting a Personality Change Itself

Your personality can suggest changes to itself, and create new personalities, but only with your OK. When it wants to, an **Approval required** card appears in the thread:

- **Creating a personality:** the card shows the new name and the full prompt.
- **Changing itself:** a personality can change its own prompt, its name, its accent colour, whether expression images show, and its expression labels. The card shows exactly what changes: prompt edits as a line-by-line before and after, short values as old → new.

Select **Approve** to save it or **Deny** to say no. You can also **Add a note for the agent** to explain why, or to ask for something slightly different. If you don't answer within about 10 minutes, it counts as a no and nothing changes.

A few rules keep this safe:

- A personality can only change *itself*, never another personality.
- It isn't available in [sandboxed threads](sandboxed-threads.md), scheduled jobs or webhook runs. It only works when you're there to approve.
- A personality made this way starts without a portrait or expressions. Add those from its page.
- Changed your mind later? Prompt changes can be undone from the Compaction log, as described in [Undoing a prompt change](#prompt-history).

[Questions & Approvals](approvals-and-questions.md) has more on approval cards in general.

**Tip:** this is a nice way to tune a personality from real conversations. When something it says lands just right (or badly wrong), say "update your prompt so you always…" and review the change.

## <a id="your-year"></a>Your Year Together

**Your year** is a page about the year you and your personalities had: the days you talked, who you talked with most, when you tend to write, how the year began, and what you made together. Only you can see it.

To open it, go to **Profile & Settings** and select **Open** next to **Your year**. From 15 December to 31 January, the Personalities page also has a card that takes you there. The **×** on the card hides it until the next year.

- Select a day on the calendar to see how many messages it had. With a keyboard, move to the calendar and use the arrow keys. **Read it month by month** gives the same thing as a table.
- A year is there as soon as you've written a message in it. Before December, this year's page says "so far".
- Messages count on the day you wrote them, in your own timezone. Imported conversations count on their original dates; ones that came without dates are left out.
- Each reply counts for the personality that wrote it, even if you've since given the thread to another. If WhatIff can't tell who that was (a personality you've deleted, or sometimes one you've renamed), the reply counts in the totals but not under anyone's name.
- [Sandboxed threads](sandboxed-threads.md) are included in the numbers, but their names and messages are never shown here. Deleted threads aren't counted.

## <a id="sharing"></a>Sharing and Backing Up

- **Export card** saves the personality as a SillyTavern-compatible `.json` card. If it has a cover image, **Export PNG card** makes a picture card too. Either one can be imported back into WhatIff, or into other apps that read character cards.
<!-- slot: share -->
- To share with other WhatIff users, send them the exported file; they can import it from their Personalities page.
<!-- /slot -->
