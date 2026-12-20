# ADR 0x063: Thread forking and the n-1 checkpoint context rule

- **Status:** Proposed
- **Date:** 2026-12-17
- **Deciders:** What Iff maintainers
- **Builds on:** checkpoint summaries and the compaction log (`CompactionEvent`, `CheckpointSnapshot`), lazy rehydration of imported threads
- **PR:** see the pull request that adds this file

## Context

People want to try a conversation another way without losing the original: re-ask a question differently, or carry on from a reply in a new direction.
That is a branch (a fork) of a thread at a message.

The first design copied the whole thread up to the branch point.
That has two problems.
A long thread copies hundreds of messages into a thread that will never send them to a model: turns before the current checkpoint window are only ever read through the checkpoint summary.
And it needs a summary that covers exactly the shared history: the parent's live summary usually covers turns after the branch point, so the branch had to be summarized again in the background, and its first turn waited for that.

The parent already has what a branch needs.
Every checkpoint is recorded as a `CompactionEvent` with the reply whose turn tripped it (`assistant_message_id`, the boundary) and the summary it wrote (`new_summary_id`, a `CheckpointSnapshot`).
Summaries are cumulative, so each one covers the whole thread up to its boundary.

## Decision

### 1. One fork in the datastore

`Datastore.ForkChat(ctx, userID, models.ForkChatParams) (*models.ForkChatResult, error)` creates the branch in one transaction.
`POST /chat/{id}/fork` calls it, and any other surface that branches a thread should call it too rather than copy messages itself.
Remote sync's own fork of a diverged mirror (`forkRemoteMirror`) records the same lineage.

Lineage is two plain nullable columns on `Chat`, `forked_from_chat_id` and `forked_from_message_id`, not edges, so a branch outlives its parent.
`GET /chat/{id}/lineage` returns the parent (flagged `deleted` when gone) and the branches taken off a thread.

### 2. The context rule: from the start of the previous segment

Checkpoints split a thread into **segments**: the messages up to and including a checkpoint's boundary reply,
then the next stretch, and so on. A branch copies, word for word, everything from the start of the segment
**before** the one it branches in, and starts from the summary of everything older.

For example, a thread of messages 0-41 with checkpoints after 5 and 25 has the segments 0-5, 6-25 and 26-41.
Branching at 30 copies 6-30 and starts from the summary written at 5 (covering 0-5). Branching at 26, the
first message of segment three, still copies 6-26. Branching anywhere in segment two (say at 25) copies 0-25
with no summary, since there is no older segment to summarize.

Why the whole previous segment:

- **Context.** The summary at the end of a segment is what the agent leans on, and on Extended context depth the
  carried-forward turns and retrieved context read raw messages from the segment before the current one. A
  branch that started at the newest checkpoint would have nothing of that segment to read.
- **Editing.** A surface that lets people edit past turns (the tenant turn API does) can edit what the branch
  copied and nothing older. Branching at 26 and finding no earlier turn to edit would be odd; with this rule
  the previous segment is always there. Edits to copied turns do not rewrite the base summary: that is the
  usual trade-off of editing history.

The mechanics:

Let T be the branch point, the pivot message's `sent_at`.
The branch copies through the pivot when `include_message` is set (carry on from a reply), otherwise strictly before it (re-ask a user message differently).

A checkpoint is **eligible** when its summary was written and its boundary is a live message strictly before the last copied message, so its summary covers only history the branch shares.
Events without a summary (failed or still running) are skipped, and so are events whose boundary is gone or superseded.
Several events on one boundary (a re-run checkpoint) count once, newest first.

With the eligible checkpoints sorted by boundary, the **base** is the second-to-last one (`forkExtraCheckpointSegments = 1`).
The branch gets:

- `checkpoint_summary` = the base's summary;
- copies of only the parent's live messages after the base boundary, through the branch point;
- `last_checkpoint_at` = one microsecond after the base boundary (the precision step `checkpointWindowStartAfter` uses), so its history window holds exactly the copied messages.

So the model sees one checkpoint segment of shared history word for word, plus whatever came after the newest checkpoint, and everything older as summary.
We chose n-1 rather than the newest checkpoint so a branch keeps recent turns verbatim: the tone and detail of the last few exchanges are what someone branching most wants to keep, and a summary loses them.
We chose it rather than a larger number because each extra segment is up to twenty more turns copied into every branch.

With fewer than two eligible checkpoints there is no base, and the branch copies from the start of the thread with no summary.
That is short by construction: at most the first checkpoint's five turns plus one segment.

The response says what happened: `copied_messages`, `copied_memories`, `context_from` (`checkpoint`, `thread_start` or `full_prefix`) and `copied_from_message_id`.
Lineage carries `earlier_messages_summarized`, true when the branch left out the parent's earliest messages, so a client can say that earlier messages are summarized.

This change is backend only: the API, the datastore and lineage. The first users are tenant services (a
tenant fork route builds on `ForkChat`). The app's branch UI comes later, wired into ongoing UX work, so the
behaviour can be tested through the API before it reaches people in the app.

### 3. Checkpoint cadence in the branch

The agent decides a checkpoint from replies since the last one: the chat's live reply count minus `checkpoint_user_message_count` (`decideCheckpoint`).
The branch's counter is the number of copied replies sent at or before the newest eligible checkpoint.
Its count since the last checkpoint is then the parent's at the branch point (the replies after that checkpoint), so its next checkpoint comes on the parent's cadence instead of on the first turn after forking, which a zero counter would cause.
A branch without a summary is held to the first-checkpoint threshold, as any thread without one is.

### 4. Fallback: threads without a usable checkpoint log

Imported and rehydrated threads, and threads from before the compaction log, can have a summary the log does not explain.
Copying them "from the start" would replay already-summarized history.
So when there is no base and the parent is imported, has a summary but no usable events, or its oldest event already started from a summary, the branch keeps the full-prefix behaviour (`context_from: full_prefix`): it copies everything up to the branch point, reuses the parent's summary when `last_checkpoint_at` is at or before the branch point, and otherwise is created with `rehydration_state = pending` and summarized by the rehydration job (without seeding memories, which the parent already extracted).
An imported thread with two eligible checkpoints uses the checkpoint rule: those summaries already include the import's.

### 5. What a branch copies

Thread settings: model (if still usable), personality, mood, disabled tools, tags, MCP servers, context scope (a sandboxed thread's branch stays sandboxed, with its own scratchpads copied), context depth, reasoning effort, agent loop and voice autoplay.
Messages: text, origin, `sent_at`, generation metadata, reasoning and run records, the memory-save flag, and each message's tool calls, re-pointed at the copies, so history tool-call replay works.
Superseded messages are never copied, and a superseded message is not a branch point.

Not copied: file attachments (their stored objects would be shared between threads), context items and snapshots, bookmarks and provider response ids.

### 6. Thread memories

The branch gets its own copies of the parent's thread memories from before the branch point, not shared rows.
A memory keeps changing after it is written (merges, edits, archiving, re-confirmation, deletes), and a branch is a "what if": sharing a row would let one thread change the other's memory, and a branch could not drop a memory without dropping it from the parent.
Sharing would also mean a memory-to-thread join that every thread-memory read (recall, listings, deletes, export, merging) would have to learn; a copy needs no schema change, and deleting the branch deletes its copies.

Only live thread-scoped memories are copied.
User-scoped and personality-pinned memories already reach the branch, the thread's summary memory belongs to the parent's checkpoint log (the branch's context comes from section 2), and inactive memories (merged away or archived) stay with the parent.

Memories do not record the message they came from, so the cut is by time against the last message the branch shares:

- a memory a checkpoint created (listed in its compaction event's `created_memories`) is copied when that checkpoint's boundary message is at or before it, because checkpoints run after their boundary and stamp their memories later;
- any other memory (saved by an agent in a turn, or by the user) is copied when it was created at or before it.

So a branch does not remember turns it does not have.
Copies keep `created_at` and `updated_at`, get the parent rows' stored embeddings (nothing is re-embedded), and get a fresh link group per parent group, so they stay linked to each other but not to the parent's memories.
Known limits: a memory created before the branch point but merged or edited later carries its later wording, and a memory an agent saved in the branch-point turn itself can fall either side of the cut.

## Consequences

- A branch of a long thread is small and is ready at once: no background summary, no wait on its first turn.
- The branch's first checkpoint re-reads the extra segment, which the parent already mined for memories at its own checkpoint; with the parent's thread memories copied, extraction finds those facts already saved and merges rather than duplicating them.
- The rule depends on the compaction log; pruning old events only moves more threads onto the fallback, never leaks history.
- Follow-ups: the app UI (branch actions, lineage banner, branch markers), copy attachments without sharing objects, copy context items, keep lineage through export and import, a branch tree view, and comparing branches.
