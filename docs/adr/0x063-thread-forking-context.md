# ADR 0x063: Thread forking from the previous checkpoint segment

- **Status:** Proposed
- **Date:** 2026-12-17
- **Deciders:** What Iff maintainers
- **Builds on:** checkpoint summaries and the compaction log (`CompactionEvent`, `CheckpointSnapshot`)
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

This change is backend only: the API, the datastore and lineage.
The first users are tenant services (a tenant fork route builds on `ForkChat`).
The app's branch UI comes later, wired into UX work that is in progress, so forking can be tested through the API before people use it in the app.

### 2. Lineage, and deleting a parent

Lineage is two plain nullable columns on `Chat`, `forked_from_chat_id` and `forked_from_message_id`, not edges.
`GET /chat/{id}/lineage` returns the parent (flagged `deleted` when gone) and the branches taken off a thread.

A branch owns everything it was given: its copied messages, its summary text and its copied memories.
Deleting the parent removes none of that, so the branch keeps working and can scroll back through every turn it copied.
The turns before the copied segment are not in the branch; it has them as summary only.
While the parent exists, a client can still show them: scrolling back past the start of a branch can continue into the parent's messages before the branch point (lineage gives the parent and `forked_from_message_id`), seamlessly or as a link back to the original.
Deleting the parent takes those turns with it, since they only ever existed in the parent.
So a client that deletes a thread with branches (lineage lists them) should warn that branches will lose those older turns, and offer archiving instead, which keeps them.
The delete API itself does not change (no confirmation flag): the warning and the scroll-back belong to the UI follow-up, and the API already gives a client what it needs.

### 3. The context rule: from the start of the previous segment

Checkpoints split a thread into **segments**: the messages up to and including a checkpoint's boundary reply (the reply whose turn tripped the checkpoint), then the next stretch, and so on.
A branch copies, word for word, everything from the start of the segment **before** the one it branches in, and starts from the summary of everything older.

For example, a thread of messages 0-41 with checkpoints after 5 and 25 has the segments 0-5, 6-25 and 26-41.

- Branching at 30 copies 6-30 and starts from the summary written at 5, which covers 0-5.
- Branching at 26, the first message of segment three, still copies 6-26.
- Branching anywhere in segment two (say at 25) copies 0-25 with no summary, since there is no older segment to summarize.

We carry one extra segment (n-1) rather than starting at the newest checkpoint for two reasons:

1. **Carried-over turns.** After a checkpoint, the last turns of the segment it just summarized are carried forward word for word (up to three, or sixteen on Extended context depth), and extended context reads that segment's raw messages.
   A branch needs the whole previous segment copied to fetch those without anything else muddying them.
2. **Editing.** People will be able to edit turns up to one summary period back: it would be odd if, right after a checkpoint, you could not edit the message just before it.
   A branch therefore needs that period too, and nothing older: branching at 26 lets you edit 6-26, but not 0-5, which only reach the branch as summary.
   Editing a copied turn does not rewrite the summary the branch started from; that is the usual trade-off of changing history.

We do not carry more than one because each extra segment is up to twenty more turns copied into every branch, with no reason above that needs them.

### 4. How the range is chosen

The range is chosen by position in the thread, not by comparing timestamps.
`ForkChat` lists the parent's live (not superseded) messages in thread order, the order they are shown and sent to the model in (`sent_at`, then id), and works on positions in that list:

- The branch point is the pivot's position. The branch copies through it when `include_message` is set (carry on from a reply), otherwise up to the message before it (re-ask a user message differently).
- Each checkpoint's boundary is the position of its boundary reply. A checkpoint whose boundary is no longer in the list (taken back or regenerated), or that never finished writing its summary, is ignored.
- If a checkpoint was re-run on the same reply, only the latest run is used, so a re-run never counts as an extra segment.
- A checkpoint is **eligible** when its boundary comes before the last copied message, so its summary covers only history the branch shares.
- The **base** is the second-to-last eligible checkpoint (`forkExtraCheckpointSegments = 1`). If its summary is missing, the next older one is used, which copies more but never leaks history the branch does not share.

The branch gets the base's summary as `checkpoint_summary` and copies of the messages from the one after the base boundary through the last copied message.
With fewer than two eligible checkpoints there is no base, and the branch copies from the start of the thread with no summary; that is short by construction, at most the first checkpoint's five turns plus one segment.

Two things are still times, because what they work with has no position:

- The agent's history window is a timestamp pointer, `last_checkpoint_at`. The branch's is set just after the base boundary's `sent_at` (one microsecond, the precision step `checkpointWindowStartAfter` uses), so the window holds exactly the copies, which keep their `sent_at`.
- Memories do not record the message they came from, so the memory cut (section 8) is by time against the last copied message.

The response says what happened: `copied_messages`, `copied_memories`, `context_from` (`checkpoint` or `thread_start`) and `copied_from_message_id`.
Lineage carries `earlier_messages_summarized`, true when the branch left out the parent's earliest messages, so a client can say that earlier messages are summarized.

### 5. Checkpoint cadence in the branch

The agent decides a checkpoint from replies since the last one: the chat's live reply count minus `checkpoint_user_message_count` (`decideCheckpoint`).
The branch's counter is the number of copied replies at or before the newest eligible checkpoint.
Its count since the last checkpoint is then the parent's at the branch point (the replies after that checkpoint), so its next checkpoint comes on the parent's cadence instead of on the first turn after forking, which a zero counter would cause.
A branch without a summary is held to the first-checkpoint threshold, as any thread without one is.

### 6. Threads without two logged checkpoints

Any thread with messages can be branched at any of them, apart from a sandboxed one.

- **History summarized before the checkpoint log.** Imported and rehydrated threads, threads from before the compaction log, and branches themselves, can have a summary the log does not explain.
  Once such a thread has two logged checkpoints before the branch point it branches by the normal rule, since those summaries already include the older history.
  Until then `planPreLogFork` uses the first of these summaries that covers only history the branch shares:
  1. The summary the thread itself started from, when it is a branch: it covers only what came before the thread's first message, so every message up to the branch point is copied on top of it.
  2. The newest eligible checkpoint's. There is no extra segment, since where that segment starts was never recorded.
  3. The thread's current summary, when the branch point is in its live window.

  If none fits (an import never opened, or a branch point inside the part that was summarized as a whole), the branch copies every message from the start.
  When that is more than a reply reads (50 messages), the branch is flagged `rehydration_state = stale` and summarized on its first use, by the same job that summarizes an import, which a first turn waits for.
  That job does not mine the branch for memories, as it does an import: the thread it came from already was.
  An earlier version of this ADR refused these threads (HTTP 409); that also refused a branch of any long thread's branch, which people ran into at once.
- **Sandboxed threads.** A sandbox holds one thread today, and a branch of a sandboxed thread should end up in the same sandbox, not in a copy of it.
  So branching a sandboxed thread is refused (`ErrForkSandboxed`, HTTP 409) until sandboxes can hold more than one thread; then the branch joins its parent's sandbox.

### 7. What a branch copies

Thread settings: model (if still usable), personality, mood, disabled tools, tags, MCP servers, context depth, reasoning effort, agent loop and voice autoplay.
Messages: text, origin, `sent_at`, generation metadata, reasoning and run records, the memory-save flag, and each message's tool calls, re-pointed at the copies, so history tool-call replay works.
Superseded messages are never copied, and a superseded message is not a branch point.

Not copied: file attachments (their stored objects would be shared between threads), context items and snapshots, bookmarks and provider response ids.

### 8. Thread memories

The branch gets its own copies of the parent's thread memories from before the branch point, not shared rows.
A memory keeps changing after it is written (merges, edits, archiving, re-confirmation, deletes), and a branch is a "what if": sharing a row would let one thread change the other's memory, and a branch could not drop a memory without dropping it from the parent.
Sharing would also mean a memory-to-thread join that every thread-memory read (recall, listings, deletes, export, merging) would have to learn; a copy needs no schema change, and deleting the branch deletes its copies.

Only live thread-scoped memories are copied.
User-scoped and personality-pinned memories already reach the branch, the thread's summary memory belongs to the parent's checkpoint log (the branch's context comes from section 3), and inactive memories (merged away or archived) stay with the parent.

Memories do not record the message they came from, so the cut is by time against the last message the branch shares:

- a memory a checkpoint created (listed in its compaction event's `created_memories`) is copied when that checkpoint's boundary message is at or before it, because checkpoints run after their boundary and stamp their memories later;
- any other memory (saved by an agent in a turn, or by the user) is copied when it was created at or before it.

So a branch does not remember turns it does not have.
Copies keep `created_at` and `updated_at`, get the parent rows' stored embeddings (nothing is re-embedded), and get a fresh link group per parent group, so they stay linked to each other but not to the parent's memories.
Known limits: a memory created before the branch point but merged or edited later carries its later wording, and a memory an agent saved in the branch-point turn itself can fall either side of the cut.

## Consequences

- A branch of a long thread is small and is ready at once: no background summary, no wait on its first turn.
- The branch's first checkpoint re-reads the extra segment, which the parent already mined for memories at its own checkpoint; with the parent's thread memories copied, extraction finds those facts already saved and merges rather than duplicating them.
- The rule depends on the compaction log; pruning old events would make more branches fall back to section 6, and would need `forkStartingSummary` to know that the oldest event is no longer the first.
- Follow-ups: the app UI (branch actions, lineage banner, branch markers, scrolling back from a branch into its parent, and the delete warning in section 2), branching sandboxed threads into the same sandbox once sandboxes hold several threads, copy attachments without sharing objects, copy context items, keep lineage through export and import, a branch tree view, and comparing branches.
