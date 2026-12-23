---
title: Files & Entities
heading: Files & Entities: Your Personality's Own Notes and Wiki
summary: Let your personality keep its own notes and files, and build a wiki of the people, places and things in your world.
description: Let your personality keep its own working files and a linked wiki of the people, places and projects that come up: what the tools do, how to turn them on or off, and where you can see and edit everything they write.
intro: Give your personality a place for its own working files, and a wiki of the people, places and projects in your world.
section: memory-and-context
order: 40
editions: [oss, hosted]
covers: [web/app/src/app/features/chat/components/context-panel/tabs]
---

Your personality already has two places to keep things: [memories](memory-and-context.md#memories) (short facts it finds again by meaning) and the [scratchpad](memory-and-context.md#scratchpad) (a small notebook about you). Some things don't fit either. A running reading log is too long for a memory. Notes about your friend Dana, your sister's wedding and the café you both like are things to look up *by name*, and they point at each other.

That's what these tools are for. **Agent files** are text files your personality writes and keeps in your **Gallery**. **Entities** are short wiki pages, one per person, place, project or thing, linked together like `[[Dana Lee]]`. You can read and edit every one of them.

> **The short version:** files are for things you read front to back (a journal, a checklist, a draft). Entities are for things you look up by name (who Alex is, what Project Orchard is about). Both last across conversations, and both stay out of [sandboxed threads](sandboxed-threads.md).

## <a id="ideas"></a>Things You Can Do With Them

A few ideas to get you started. You don't need special words. Just ask in plain language.

- **Run a campaign wiki.** In a long role-play or tabletop game, ask your personality to keep a page for every NPC, town and faction: "Make an entity for the innkeeper we just met, and link her to \[\[Millbrook\]\]." Next session, "what do we know about the Ashen Order?" pulls up the page and follows its links.
- **Keep a reading list.** "Start a file called books/reading-list.md and add *The Lighthouse Keeper* as finished, four stars." Later: "Add the two you recommended yesterday to my reading list."
- **Remember the people in your life.** "Your friend Dana's birthday is in June and she's allergic to cats" lands on Dana's page, not in a pile of loose facts. When you mention Dana again, it can read her page first.
- **Keep a journal or a log.** A [scheduled job](advanced-features.md) can append what it found each morning to one file, so you have a running record instead of a stack of messages.
- **Work on a draft together.** Your personality can keep a draft as its own file and edit just the lines that change, instead of pasting the whole thing back every time.
- **Build from your own notes.** It can read your uploaded text files (Markdown, plain text, JSON, CSV and similar), or jump straight to one section by its heading. To change one, it makes its own copy and works on that, so your original is never touched.

## How It Works

### <a id="files"></a>Agent files

An agent file is an ordinary text file in your account. It shows up in your **Gallery** in whatever folder your personality chose (for example `notes/journal.md`), and you can move, rename or delete it like any other file. If you filter the Gallery by source, agent files are under **Imported**.

The rule that matters most: **your personality can only change files it made itself.** Everything else is read-only to it, including your uploads and other personalities' files. "Made itself" means the same personality, in any of its threads. In a thread with no personality, only that thread's own files count.

The one exception is up to you: mention your personality in a comment on one of your files, and it can edit that file's text in that thread until you revoke it. See [Letting it edit one of your files](file-workspace.md#comment-edits).

That rule doesn't apply to you. You can edit any of your files, agent files included, in the file workspace (see [Working on Files Together](file-workspace.md)). Your personality can keep changing its own files after you edit them.

### Entities

An entity is a short page about one subject: a person, a place, a pet, a project, a book. Pages read like a wiki: a few plain sentences or bullets of facts that will still be true next week, with other subjects linked by name, like "Alex works with \[\[Dana Lee\]\] on \[\[Project Orchard\]\]." Details about Dana go on Dana's page, not Alex's.

Your personality looks pages up by their **exact name**, ignoring capitalization and extra spaces, so "Alex Rivera" and "alex rivera" are the same page. When it isn't sure of the name, it can list the pages whose names start with a few letters ("Project…", "Alex…") and pick the right one, or ask you if several could fit.

### <a id="scope"></a>Who sees which entities

Entities follow the same rule as your memories, so there's nothing new to set up:

- If a personality has **Auto-pin new User memories** switched on (on its personality page), the entities it creates belong to it alone. Only that personality sees them.
- Otherwise, new entities are shared: every personality on your account sees them, and so do threads with no personality.
- If a shared page and a personality's own page have the same name, that personality sees its own.

Your personality doesn't choose; the toggle does. So however you've already set up memories for each personality, entities follow along. See [Memories: The Facts They Keep](memory-and-context.md#memories) for more on pinning.

Files work a little differently: any personality can *read* an agent file, but only the one that made it can *change* it.

### <a id="memories-to-pages"></a>Memories that land on pages

When your personality saves a memory about a particular person, place or thing, it also files that fact on the subject's page. Say "remember that Dana just moved to Lisbon" and you get a memory *and* a new line on Dana's page, which is created if it doesn't exist yet. One memory can be filed under up to three subjects, and a memory that links names like `[[Dana Lee]]` is filed on those pages too. The memory step on the reply tells you which pages were created, added to, left alone, or skipped and why.

The same happens at [checkpoints](memory-and-context.md#checkpoints), when your personality picks out lasting facts on its own: each new memory goes on the pages of the people, places and things it's about, and a page is created if there isn't one. To see which pages a checkpoint touched, open **Memories** > **Compaction log** and look at the checkpoint's **Extraction log**.

Pages link to each other as they grow. When a new line on a page names another person, place or project that already has a page (or one that is being filed in the same step), the first mention is turned into a `[[link]]` for you. A page never links to itself, names it already links aren't linked again, and a line gets at most four links, so pages stay readable. Your memory keeps its original wording; only the line on the page gets the links.

Some memories never go on a page:

- **Pages you edited last are left alone.** If you were the last to change a page, saving a memory won't touch it. Your wording wins.
- **Very long pages are skipped.** Past about 5,000 characters, the fact isn't added, and your personality is asked to tidy the page up first.
- **Thread memories and sandboxed threads** don't file onto pages, and neither do messages from people in chat apps like Discord.
- **Pages your personality deleted** aren't made again by a checkpoint while they're in the [archive](#archived). Your personality can still start the page again itself, by saving a memory about the subject in a thread.
- **Diary-style notes** ("Today we…", "This session…") stay memories only, because pages are for facts that will still be true next week.

## <a id="tools"></a>The Four Tools

Behind the scenes there are four tools, shown by these names in a thread's **Tools** tab and in **Tool call history**:

<!-- table: The agent file and entity tools and what each one does. -->
| Tool | What it does |
| --- | --- |
| **Agent File Read** | Reads a text file front to back, a page at a time, or jumps to the section under one heading. Works on your files and your personalities' files. It never changes anything. |
| **Agent File Write** | Creates the personality's own files, adds to them, edits a few lines, copies, moves or deletes them. It can only change files it made, or one of yours you mentioned it on in a comment; otherwise it copies yours first. |
| **Entity Get** | Looks up as many as five entity pages by name, or lists the names that start with a few letters, and follows their `[[links]]`. |
| **Entity Write** | Creates a page, rewrites it, adds a new fact to the end (creating the page if it doesn't exist yet), or deletes it. A page it deletes is archived, so you can bring it back. |

These are **tools your personality loads when it needs them**. Most replies never touch a file or an entity, so each tool stays out of the way until your personality wants it. Once loaded, it stays in the thread until a checkpoint finds it hasn't been used. You don't have to do anything.

Next to these four, the **Tools** tab also lists **File Comments**, which lets your personality read and answer comments on your files (it's what makes mentioning it in a comment work; see [Comments](file-workspace.md#comments)), and **Diagram**, for drawing and editing draw.io diagrams (see [Diagrams](images-and-gallery.md#diagrams)).

## <a id="setup"></a>Turning Them On and Off

### 1. They're on by default

All four tools are available in every ordinary thread. Just ask: "keep a file of our recipe ideas," "make an entity for my new manager," "what's on my reading list?" Your personality loads the tool it needs and gets going.

### 2. Switch one off for a thread

Open the thread's side panel, choose the **Tools** tab, and stay on **Available tools**. Under **Tools for this thread**, open **Files** or **Memory** (the entity tools are under Memory) and untick **Agent File Write**, **Entity Write** or any of the others. Typing "entity" or "file" in the search box finds them quickly, and hovering over one shows what you can ask it for. Unticking a tool turns it off for this thread only.

![The Tools tab beside a thread showing Agent File Read, Agent File Write, Entity Get and Entity Write, each ticked, with a one-line description under each name](images/agent-files-and-entities/tools-tab@2x.png)
*The four tools in a thread's Tools tab. Untick one to turn it off for this thread.*

Want your personality to read files and look things up, but never write? Leave **Agent File Read** and **Entity Get** ticked and untick the two Write tools.

### 3. See what it did

In the same **Tools** tab, switch to **Tool call history** to see each file and entity call in this thread. The thread's **Files** tab also lists the agent files made in this thread with an **Agent file** label, so you can open them right beside the chat.

## <a id="see-and-edit"></a>Seeing and Editing What It Writes

### <a id="edit-entities"></a>Entities: Memories > Entities

Open **Memories** from the Config side of the sidebar (or select **Manage all memories** in a thread) and choose the **Entities** tab, between **Thread** and **Summaries**. Each page is a card showing its name, a badge for whether it's shared or kept by one personality, and when it was last updated. Hover the badge to see "Every personality sees it" or "Only this personality sees it".

- **Search entities…** finds pages by name or by anything in their text, so "bouldering" finds Alex's page.
- **Personality** filters to one personality's pages, or to **User (every personality)** for the shared ones.
- Select a `[[link]]` inside a page to search for the page it points to.
- **Edit** opens the page's text. A counter shows how close you are to the 5,000-character limit; select **Save** when you're done.
- **Delete** asks "Delete this entity?" and then removes the page for good. Unlike your personality's deletes, *yours* aren't archived. If the subject comes up again, a new memory about it can start a new page.

![The Entities tab of the Memories page: a search box, Personality and Show filters, and cards for several entities with linked names in their text and Edit and Delete buttons](images/agent-files-and-entities/entities-tab@2x.png)
*Every entity your personalities keep, in Memories > Entities.*

![An entity card in edit mode, with its text in an editable box, a character counter reading out of 5000, and Cancel and Save buttons](images/agent-files-and-entities/entity-edit@2x.png)
*Fix a wrong fact yourself: Edit, change the text, Save.*

You can't create a new entity from this page yet. Ask your personality to make one, or edit one it already made.

### <a id="archived"></a>Restoring a deleted page

When your personality deletes an entity (because it was wrong, a duplicate or out of date), the page is archived, not gone. Your personality stops seeing it and its name is free again, but you can bring it back.

1. In **Memories** > **Entities**, set the **Show** dropdown above the cards to **Archived**. (This isn't the Memories page's separate **Archived** tab.)
2. Find the page. Each card shows when it was archived.
3. Select **Restore** to put it back, or **Delete forever** to remove it for good.

![The Entities tab with Show set to Archived, listing a page an agent deleted with its archive date and Restore and Delete forever buttons](images/agent-files-and-entities/entities-archived@2x.png)
*Pages your personality deleted wait here until you restore them or delete them for good.*

### <a id="edit-files"></a>Files: in your Gallery

Open an agent file in your **Gallery** to read it, or move, rename or delete it as you would any file. To edit one, open it in the file workspace (see [Working on Files Together](file-workspace.md)).

![The Gallery open on a notes folder holding journal.md and reading-list.md, two Markdown files a personality created](images/agent-files-and-entities/gallery-agent-files@2x.png)
*Agent files are ordinary files in your Gallery.*

A few things to know:

- If you delete or rename one of your personality's files, it will notice the next time it looks. Renaming doesn't take the file away from it.
- If you delete a personality, the files it made stay in your Gallery, but no personality can change them anymore. Entities that only that personality could see are deleted with it; shared ones stay.

## <a id="sandboxes"></a>Sandboxed Threads

A [sandboxed thread](sandboxed-threads.md) can't reach your files or the rest of your account, so all four tools are always off there. They show unticked in its **Tools** tab, and ticking them won't turn them on. A personality in a Discord channel, for example, can't read or write your entity pages or agent files, and nothing said in the sandbox ends up in them.

If you want your personality to keep notes about a sandboxed conversation, continue in an ordinary thread and tell it what to record there.

## Limits

<!-- table: Size and count limits for agent files and entities. -->
| What | Limit |
| --- | --- |
| File types an agent can create | Text only: `.md`, `.txt`, `.json`, `.jsonl`, `.yaml`, `.yml`, `.csv`, `.tsv`, `.toml`, `.xml`, `.html`, `.log`, and the diagram types `.mmd`, `.mermaid` and `.drawio`. A name with no extension becomes `.md`. |
| One file | Up to 1 MB. |
| Agent files per account | 1,000. Your own uploads don't count toward this. |
| One entity page | Up to 5,000 characters, with a name of up to 200 characters. |
| Reserved folder | The top-level `skills/` folder belongs to your skills; personalities can't write there. |

Agent files aren't indexed for search the way your uploads are. Your personality reads them front to back, or by heading, so it's worth giving long files clear Markdown headings.

## <a id="cost"></a>What It Costs

There's no separate charge. Reading and writing files and entities is part of the reply, billed like any other chat in that thread, or like any other job if a scheduled job does it. A page or file your personality reads stays in what it sends the model for about the next ten replies, so reading a very long file costs about the same as pasting it in. <!-- slot: cost -->See [How Context Works]<!-- /slot -->(how-context-works.md) for what goes into each reply.

## Tips

- **Name things the way you'd look them up.** Pages are matched by exact name, so "Alex" and "Alex Rivera" can end up as two pages. Ask your personality to use full names, and if a duplicate slips in, ask it to merge them and delete the extra one (you can restore it from **Archived** if that was a mistake).
- **Tell it where things go.** "Put that in the campaign/ folder" or "add that to Dana's page" keeps things tidy.
- **Correct it directly.** If a page is wrong, editing it yourself in **Memories** > **Entities** is the fastest fix. New memories won't overwrite your edit, because saving a memory never changes a page you edited last.
- **Your files are safe.** If you ask your personality to "fix" one of your uploaded files, it will make its own copy and change that. That's on purpose.

## Troubleshooting

<!-- table: Common situations with agent files and entities and what to do about each. -->
| If you see | Try this |
| --- | --- |
| "Another entity has this name now; edit or delete that one first" | While the page was archived, a new page took its name. Edit or delete the new one with the Entities tab's **Show** dropdown on **Active**, then **Restore** again. |
| **Save** is grayed out while editing an entity | The text is over 5,000 characters (the counter shows it). Trim it, or move some detail to another page and link it with `[[Name]]`. |
| Your personality says it can't change a file | That file is yours, or another personality's. It can read it, and it can copy it to a new file of its own and change the copy. To have it change the original, mention it in a comment on that file (see [Letting it edit one of your files](file-workspace.md#comment-edits)), or edit it yourself in the file workspace. |
| Your personality says it has hit the file limit | Your account holds 1,000 agent files. Delete ones you no longer need from the **Gallery**, or ask it to tidy up its own. |
| It doesn't use files or entities in a thread | Check the thread's **Tools** tab: the tools may be unticked there. If the thread is sandboxed, they can't be used at all. |
| A personality can't find a page you know exists | It may belong to a different personality. In **Memories** > **Entities**, check its badge; a page only one personality sees won't show up for the others. |

## Taking Entities to Another Account

Your [account export](advanced-features.md#account-export) includes every entity page, archived ones too, with the personality each page belongs to. On import, a page is added unless that personality (or your account, for a page everyone sees) already has one with the same name; then yours is kept as it is. A page that belongs to a personality you left out of the import is skipped, so it's never shown to the others by accident.

Agent files aren't in the account export. Get them with the separate files export.

## Coming Later

A few things aren't here yet: creating entities yourself from the Entities tab, seeing which pages link to a page, matching close names ("Alex R" finding "Alex Rivera"), letting a personality suggest changes to your own files for you to approve, and version history for agent files. Today, your personality only writes files and entities when it decides to or when you ask; they aren't filled in automatically at checkpoints.
