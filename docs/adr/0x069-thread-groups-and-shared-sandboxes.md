# ADR 0x069: Folders for threads, and shared sandboxes

- **Status:** Proposed
- **Date:** 2026-12-27
- **Deciders:** What Iff maintainers
- **Builds on:** sandboxed threads (`Chat.context_scope`, `docs/ARCHITECTURE_SUMMARY.md`), and [ADR 0x063](0x063-thread-forking-context.md), which waits for sandboxes that hold several threads
- **PR:** see the pull request that adds this file

## Context

Two things are missing from the way threads are kept.

An account with many threads has only stars, tags and search to keep them apart.
There is no place to put the threads of one project.

And a sandbox holds exactly one thread.
A sandboxed thread reads nothing outside itself and nothing it learns leaves, which is what someone wants for a game, a character or a piece of work that should not mix with the rest.
But such a thing outgrows one thread: a second session starts with nothing, because the first one's notes are behind its own wall.

## Decision

### 1. One group, two kinds

A `ChatGroup` is a named group of an account's threads.
Its `context_scope`, fixed when it is created, says what it does:

- `account`: a **folder**. It organizes and nothing else.
- `sandbox`: a **shared sandbox**. Every thread in it is sandboxed, and they keep one scratchpad between them.

A thread is in at most one group (`Chat.group_id`), and groups do not nest.
Two groups may have the same name.
An account can have 200.

One table serves both because everything a person does with them is the same: name it, see its threads, start a thread in it, delete it.
The kind reuses `ContextScope`, the type a thread's own scope has, so a later scope needs no new concept.

### 2. A thread enters a shared sandbox only by being created in it

This is the rule sandboxes already have.
A thread that has read the account would carry what it read to the others, and one that has had other people in it would bring what they said into the shared notes.
So `POST /chat` with a shared sandbox's `group_id` makes a sandboxed thread, and moving a thread into one is refused, whether or not that thread is itself sandboxed.

A thread leaves a shared sandbox only by leaving the sandbox (`context_scope: account`), which can not be undone.
It then reads the account like any thread, and the notes stay with the others.

There is one exception: a shared sandbox can be made around a thread that is sandboxed on its own (`from_chat_id` on `POST /chat-groups`).
That thread becomes its first, and the notes it kept for itself become the shared ones.
Nothing is merged and nobody else's thread is there yet, so the reasons above don't apply at that moment.
They do for what comes later: if other people have been in the thread, what they said may be in the notes that new threads start from.
The owner decides that, and a channel tied to the thread pauses until they agree that people there reach the shared notes (section 6).

Folders have no such rule.
Any thread moves in and out of one, a sandboxed one too, and stays what it was.

### 3. Only the scratchpad is shared

The threads of a shared sandbox read and write one scratchpad per personality.
Everything else stays each thread's own: its conversation, memories, files, tools, connectors and settings.
A thread in a shared sandbox still can not read the thread next to it.

The scratchpad is the right thing to share first.
It is short, the personality keeps it on purpose, it is in front of the model on every turn, and the owner can read and edit all of it in one place.
Sharing memories or conversations would mean widening every rule that now asks "was this made in this thread?", and is a separate decision (issue #374 describes one).

It is one scratchpad per personality, as everywhere else, since the notes are the personality's own.
Two personalities in one shared sandbox do not see each other's.

Shared notes are in `chat_group_scratchpads`, a table of its own beside `sandbox_scratchpads`.
Making the existing table's chat optional would have been smaller, but an older build started on that database after a rollback writes rows by chat and would fail on the ones without.

### 4. Writing one scratchpad from several threads

- **Notes a personality adds** are appended under a lock on the group's row, so two threads adding at once both keep theirs.
  Every path that needs both locks the group before the thread.
- **A checkpoint** rewrites the scratchpad from the version it read when it began.
  Notes added meanwhile are kept, as before.
  If another thread rewrote it meanwhile, the later rewrite is dropped: what that thread would have added is also in the summary and memories its checkpoint goes on to write, while the first thread's notes would be gone for good.
- **The owner's edits** are saved as whole text while they type, last write wins.
  In a sandbox a save can now say what it was edited from (`edited_from`): notes added since are kept after the edit, and any other change refuses the save (409) instead of being undone.
  The web app always says it.
- **Undoing a checkpoint** puts the notes back for every thread in the sandbox, as it does for every thread of a personality outside one, and the app says so.

The model is told that the scratchpad is shared, that some notes may come from conversations it can not see, and at a checkpoint not to drop what it does not recognize.

### 5. Deleting

Deleting a folder or a shared sandbox never deletes a thread.
The threads of a shared sandbox stay sandboxed, each on its own from then on with a copy of the shared notes: nothing they could read is lost, and nothing they could not read opens up.

A folder or shared sandbox can also be hidden (`hidden`), which only takes it out of the sidebar.
It is kept on the server, so it holds on every device.

A shared sandbox whose last thread is gone stays, with its notes, until it is deleted.

### 6. Channels

A sandboxed thread can be connected to a Discord, Slack or Buzz channel without a warning, because people there reach only that thread.
In a shared sandbox they also reach the notes the owner's other threads go by, and can put words in them.
So such a thread needs the owner's acknowledgement, like a thread that is not sandboxed, with its own wording.
The rule is read on every message.
The acknowledgement covers those notes only, so a thread leaving its sandbox takes it back: the channel pauses until the owner agrees to the whole account being in reach.

A thread the server creates for a channel is still sandboxed on its own.

### 7. What follows the group

- A branch of a thread in a folder starts in the same folder.
  Sandboxed threads still can not be branched: ADR 0x063 says such a branch should join its parent's sandbox, which is now possible and left for its own change.
- The account export carries each conversation's group and the shared notes, and an import puts the threads back together.
  A group without threads is not exported.
- Threads made by the server (jobs, webhooks, channels, imports from elsewhere) are in no group.
- There is no agent tool for groups.
  They are the owner's own arrangement, and an agent that could create threads in a shared sandbox could choose who reads what.

## Consequences

- `GET /chat` lists the same threads as before, grouped or not; `group_id` narrows it.
- Every rule that asks `Chat.IsSandboxed()` holds in a shared sandbox without a change.
  Only the scratchpad and the channel rule ask the new `Chat.SharesSandbox()`.
- Owners may expect a memory saved in one thread to be known in the next.
  The app says that only the notes are shared.
- Follow-ups: branching inside a sandbox, and `edited_from` for scratchpads outside a sandbox, which have the same last-write-wins gap.

## Alternatives considered

- **Tags as folders.** Threads already have tags, but a tag can not own a scratchpad or decide what a thread may read, and a thread has many.
- **Folder paths, as in the gallery.** A path label exists only while something carries it, so an empty shared sandbox and its notes could not.
- **Sharing memories as well.** See section 3.
- **Letting a lone sandboxed thread move in.** Simple to allow and hard to take back: its notes would have to merge with the shared ones, and nobody could tell afterwards who had been in it.
