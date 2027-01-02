# Package: `internal/datastore`

## Role

Application **repository layer** over Ent: CRUD, ownership checks, pagination, vector search, quotas, and encrypted token storage for MCP and other secrets.
A write that links a row to an id from a request checks first that the id is the user's (`ensureUserOwnsPersonality`, `ensureUserOwnsFiles`, `ensureUserOwnsImage`, `validateUserOwnsRitualIDs`, `validateUserOwnsMCPServerIDs`); `owner_links_test.go` covers them.

## Responsibilities

- **`Datastore`** (`datastore.go`): holds `*ent.Client`, `*sql.DB` for raw queries, logger, optional **`telemetry.Metrics`** (for datastore counters such as context-item persist failures), and **`tokenCrypto`** for encrypting OAuth/API tokens at rest (`token_crypto.go`).
- **Per-domain files** (each adds methods on `Datastore`):
  - `accountdeletion.go` (`internal/accountdeletion`): the `account_deletions` row (code request, scheduled deletion, then tombstone) and the `users.deletion_scheduled_for` lock.
    `ScheduleAccountDeletion` and `RestoreAccountDeletion` change the row and the lock in one transaction; restore is refused once the purge is due or claimed.
    `ClaimDueAccountDeletion` claims a due row with a conditional update, so of several instances exactly one purges an account.
    `ExecPurgeBatch` runs one batched DELETE the purge builds in the database's dialect, and `RefuseIfAccountPendingDeletion` is the lock check background paths use.
    Times are stored in UTC so the due and claim comparisons also hold on SQLite.
  - `accountaccess.go`: `checkAccountAccess`, unset here, lets a build refuse an existing account.
    `CheckAccountAccess` runs it wherever the deletion lock is checked, and returns an `*AccountRefusedError` (code and message for the owner), or `ErrAccountCheckFailed` when the hook could not find out; callers act on neither kind of account.
  - `agent_prompt.go` (ADR 0x042): agent prompts a running turn waits on; `AnswerAgentPrompt` and `CloseAgentPrompt` are conditional on the prompt still pending, so two answers (or an answer and the expiry) cannot both land.
  - `job_steer.go` (ADR 0x042): `ClaimSteerMessages` takes the follow-ups queued behind a running turn, claiming each steer job with a conditional update (ended cancelled, `delivered_to_running_turn`).
    The claims and the read of their messages share one transaction, so a failed claim leaves every follow-up queued.
  - `toolcall_app.go` (ADR 0x042): `GetChatToolCall` loads a saved tool call of the account's chat (an MCP App's view is served through it); `setToolCallFields` saves `ToolCall.App`; `SetToolCallAppModelContext` replaces the App's `model_context` and `SetToolCallAppCall` sets its `input` and `result` (a view's own call, issue #761) unless a call is already saved, so of two submits sent together the first stays.
    Both change the App in one transaction holding its row (`lockRowForUpdate`), so the two, sent by separate requests, never undo each other.
  - Chat & messages: `chat.go`, `chatmessage.go`, `chat_checkpoint_claim.go` (one checkpoint at a time per chat), `chatexport.go`.
    **`ListChats`** defaults to `archived=false`; set `ChatFilters.Archived` to `true` for the archive view or `IncludeArchived` for agent discovery spanning both states; **`ChatFilters.HasMessages`** excludes empty shells (`last_message_time IS NOT NULL`); **`UpdateChat`** persists `archived` from the loaded model (including PATCH).
  - Thread activity in a time window: `chat_activity.go`, behind `find_context`'s digest.
    **`ListChatActivity`** filters by when messages were sent (`ChatFilters.MinDate`/`MaxDate` filter on when the chat was created) and makes a fixed number of queries whatever the number of threads.
    It narrows to the user's chats by the owner index and by `last_message_time` or `updated_at` (a client can set the first one back), then reads their messages by the `chat_messages` foreign key index.
    **`PreviousMessageTime`** is when a thread was last spoken in before the current turn.
  - Thread branches (ADR 0x063): `chat_fork.go` and `chat_fork_context.go`.
    **`ForkChat`** creates a branch in one transaction with `forked_from_chat_id` / `forked_from_message_id` lineage; it is the one fork implementation, for the thread API and any other caller.
    It works on positions in the parent's live messages in thread order (`forkThreadOrder`), not timestamp comparisons.
    `planForkContext` picks the context: eligible checkpoints are compaction events with a written summary whose boundary reply is live and before the last copied message.
    The base is the second-to-last of them (`forkExtraCheckpointSegments`), so the branch copies from the start of the segment before the one it branches in; it gets the base's summary, and its window starts one microsecond after the base boundary.
    With fewer than two it copies from the thread start with no summary, unless the parent had a summary its log does not explain (an import, a rehydrated or a pre-log thread): that is refused with `ErrForkHistoryNotLogged`.
    A sandboxed thread is refused with `ErrForkSandboxed`.
    `forkCheckpointCount` sets the counter so the branch's next checkpoint comes on the parent's cadence, counted from the newest eligible checkpoint.
    Copies settings (context depth, turn settings, voice autoplay), live messages and their tool calls; never superseded messages, attachments or context items.
    `copyForkThreadMemories` (`chat_fork_memories.go`) gives the branch its own copies of the parent's live thread memories from before the branch point, cut by time (a checkpoint's memories by its boundary), with their embeddings and fresh link groups; `CopiedMemories` counts them.
    The result maps each copied message to its copy (`MessageIDMap`).
    The unexported `forkChat` takes an optional `forkChatHook`, run in the fork's transaction after the copy, for a caller in this package that must add rows of its own for the branch atomically (an error rolls the fork back).
    **`ListChatBranches`**, **`GetChatName`** and **`BranchOmitsParentHistory`** back the lineage API (`GET /chat/{id}/lineage`).
  - Conversation import & rehydration: `chat_import.go` (**`ImportChats`** — one tx per conversation, dedups on `(owner_id, import_hash)`, sets `source`, optional progress callback) and `chat_rehydration.go` (**`GetChatMessagesForSummary`** lean chronological transcript; **`GetChatRehydrationState`**; **`GetChatPersonalityID`** (cheap lookup of the thread's personality for memory seeding); **`SetChatRehydrationState`**; **`SetImportedThreadRehydrated`** — writes checkpoint summary + count + window pointer `last_checkpoint_at` and flips `rehydration_state=ready` in one update; **`GetChatSummary`** — the summary and window start, for the webhook summary route and the catch-up; `ClaimChatRehydration` also claims a thread remote sync flagged `stale`).
    `chat_rehydration_recovery.go` releases a thread whose summary run died, to `failed`, or `stale` when it already has a summary, so it can be claimed again: `ReleaseDeadChatRehydration` (one thread, its job unwritten for the stale bound), `ReleaseDeadRehydrations` (all of them, at startup, including a claimed thread that never got a job) and `InterruptChatRehydration` (at shutdown).
- Account sections: `accountsections.go` exports and imports entity pages, skills, modes and jobs for the user's own account export, and creates its personalities, settings, voice and background model included, in one transaction (`CreateImportedPersonality`).
  Rows get ids derived from the target user and the source id, and links resolve only through `AccountImportRefs`.
- Account backup: `accountbackup.go` imports versioned admin ZIP archives into an existing target user with UUID-based idempotency.
- **Audit trail:** `auditlog.go` appends rows to Ent `AuditLog` for admin model CRUD, account backup import, user account export/import, profile **memory ZIP** export/import, memory scope moves (`memory` / `scope_move`, ids and levels only, never content), and personality changes an agent made with the person's approval (`personality` / `agent_create`, `agent_update`: ids, field names and the approval's prompt id, never the prompt text; `personality_agent_audit.go`) (best-effort writes; failures only log).
  - Memory & embeddings: `memory.go` (CRUD, vector search, **`DeleteMemoriesBatch`** / **`PatchMemoriesBatch`** for bulk UI actions), ZIP export, and UUID-deduped import with embedding regeneration.
    `UpsertChatSummaryMemory` maintains the singleton `Scope=Summary` checkpoint index (including immediately resumable account-imported summaries).
    **`GetMemory`** permits an owner to inspect inactive (archived/merge-retired) rows for Memory Manager detail/history, while `GetMemoryByIDPrefix` resolves only active rows by an 8–32 digit hex UUID prefix (used by `find_context` `related`/`origin` short `memory:df3e519d` hops), translating it into an indexed UUID range rather than formatting every row.
    `GetRelatedMemories` excludes `Scope=Summary` rows (checkpoint state, not facts); `GetRelatedSummaryMemories` is the Summary-only counterpart used by `find_context`'s `source_type=summaries`.
    Both take a `models.RelatedMemoryFilter` (created between, made in one chat), applied in the `WHERE` clause and so before their limit; the zero value changes nothing.
    **`ListMemories`** also excludes `Scope=Summary` unless `level=summary` is requested (Memory Manager Summaries tab).
    `memory_embedding.go` keeps API-written memories recallable: `UpdateMemory` drops a non-Summary memory's embedding in the same transaction when a content patch changes its (trimmed) text, `OwnedMemoriesMissingEmbedding` finds what a save left unembedded, and `SetMemoryEmbedding` writes one row keyed by the memory ID (upsert, so racing writers cannot duplicate it) only while the memory still holds the embedded text, checked under a `FOR UPDATE` row lock (`lockRowForUpdate`; omitted on SQLite, which has no row locks).
      `BackfillMemoryEmbeddings` walks `ListMemoriesMissingEmbedding` (active, non-Summary, no Embedding row; keyset-paged) and is idempotent; Summary embeddings stay owned by `UpsertChatSummaryMemory`.
      Each page is embedded one account at a time, as that account (`apicontext.WithUserID`), so account keys apply; an account with no key for the embedding provider is counted in `NoKey` and passed over instead of stopping the run.
      A row with no owner (the schema requires one, so the owner edge was not loaded) is counted in `Failed` and never run as an account.
      Rows that fail to embed are logged by ID and passed over, so they cannot stall the rows behind them; when a whole page fails, a probe input decides between bad input (skip) and an unavailable provider (stop).
    `memory_merge.go`'s `ListMemoryMergeEvents` takes a `models.MemoryMergeEventFilters` (query/survivor-memory/date-range/exclude-reverted) for both the merge-audit HTTP endpoint and `find_context`'s `mode=lifecycle_events`.
  - `DeleteChat` deletes the rows that name the chat without a foreign key itself (`deleteUnlinkedChatRows`: loaded skills and tools, agent prompts).
    The compaction log is kept.
  - Files: `fileattachment.go`, `fileattachment_folders.go`, `filechunk.go` (chunk storage + search).
    `filecomments.go` (ADR 0x045): `GetFileCommentSet` and `PutFileCommentSet` keep a text file's comment set (threads as JSON, the baseline text and the `s3_key` it was), owner-scoped, with a revision check (`ErrFileCommentsRevision`).
      A file and its chat copies share one set, kept on the original: `CommentFileID` resolves a row to its `original_id`, or, for a row made before that link existed, to the earliest non-context-only row on the same object, and stores the link it inferred.
      `DeleteFileAttachment` of an original hands the set and the link to its earliest remaining copy (`handOverCopies`); a file with no copies takes its set with it.
      `DeleteChat`, `DeletePersonality` and `DeleteRitualWithFiles` do the same for the files the cascade is about to remove (`handOverCopiesOf`: every original, with or without a set yet), choosing no heir that goes with them.
      A copy holding a set whose original is already gone hands it to its siblings; an heir that already holds a set gets the other's threads joined on the whole file (`moveCommentSet`).
      `CommentFileID` follows an original that is itself a copy (bounded), so a copy made from an unlinked copy shares the set.
    `fileeditgrant.go` (ADR 0x046): `GrantFileEdit` and `HasFileEditGrant` record and check that a chat's agent may change one of the user's files, on the file's original (so its chat copies are covered), deleted with the file or the chat.
      A grant records the chat's personality when it was made and holds only while the chat still has it; `ListFileEditGrants` and `RevokeFileEdit` list and take back a chat's grants; `GrantFileEdit` returns what it changed (`models.FileEditGrantChange`) and `UndoFileEditGrant` puts that back.
      `FolderFileIDs` lists the user's gallery files in a folder and those inside it (originals, no skill files), the project a comment on a page's element grants (ADR 0x050 §5).
    `sharelink.go` (ADR 0x051): share links on a file's original, deleted with it; `CreateShareLink` (idempotent), `UpdateShareLink` (a new passcode bumps `passcode_generation`), `DeleteShareLink`, `ListShareLinks`, `ShareLinkForFile`.
      The key is 128 random bits (base64url); the passcode (`NewSharePasscode`, 12 unbiased alphanumerics) is encrypted with the token key; one that cannot be decrypted is returned as `PasscodeUnreadable` rather than failing the list.
      `ShareScope` is what sharing a file shares, from its original.
      `SharedItemByKey` is the public lookup; `SharedProjectFiles` and `SharedProjectFile` read a shared web app's folder and nothing outside it; `RecordShareUnlockAttempt` (recorded failed; prunes tries and ended bans older than a day), `ClearShareUnlockFailure`, `DiscardShareUnlockAttempt`, `ShareUnlockAttempts`, `ShareBan` and `SetShareBan` keep the unlock limits; visitor reads select only the columns they need (`sharedFileFields`), never a file's extracted text.
    `job_steer.go`'s `ClaimSteerMessages` returns each follow-up's document comment context (`FileComments`) with its text, so a comment sent mid-run keeps what it is about.
    `agentfile.go` backs the agent file tools (ADR 0x034): `FindFileAttachmentsAtPath` (folder + case-insensitive name, gallery rows only), `SwapAgentFileObject` (compare-and-swap of an agent-authored row's `s3_key`) and `CountAgentFiles`.
    `fileattachment_content.go` backs the file workspace (ADR 0x043 §3): `SwapFileObject` (compare-and-swap of a row's `s3_key`, optionally guarded by `content_version` as If-Match, bumping the version and storing `size_bytes` and `content_sha256`; with `MoveSharedRows` every non-context-only row of the owner on the old key moves too, so a gallery file and its chat copies stay one file).
    It returns the rows it moved, read in the same transaction, for what is stored per row (thumbnails, search chunks).
    `ClearFileChunks` and `ReplaceFileChunks` (`filechunk.go`) re-index a save: each works only while the row is still at the object key it was called for, so a slow run for an older version cannot overwrite a newer one's chunks.
    `SwapAgentFileObject` is `SwapFileObject` with `AgentOnly` and `MoveSharedRows`, so an agent's edit reaches the chat copies of its file too; context-only rows keep the version a reply showed.
    `ListAgentFilesCreatedInChat` lists the agent files written in a conversation by `created_by_chat_id`, which the agent file tools now always set (ADR 0x043 §4).
    `UpdateFileAttachmentName` normalizes the name (`models.NormalizeFileName`), refuses a clash in the folder (`ErrFileAttachmentPathTaken`) and skill bundle files (`ErrSkillFileImmutable`), follows a changed extension with `file_type` when the allowlist knows it and the file stays an image or stays a non-image, and renames the chat copies sharing the object; it never sets `updated_at`, which records content changes only.
    `file_attachments.origin` is a string enum (`user`, `agent`, `skill`); `FileAttachmentFilters.Origin` narrows listings to one origin, and `toFileAttachmentModel` carries `chunk_status` as `FileAttachment.ChunkStatus`.
  - Entity wiki: `agententity.go` (ADR 0x034) — `GetAgentEntity`, `CreateAgentEntity`, `UpdateAgentEntity` (compare-and-swap on the body, retried), `ListAgentEntities`, `ResolveAgentEntities` (live entities by exact keys, any scope, for `[[Name]]` links in the UI), `SetAgentEntityBody`, `DeleteAgentEntity`.
    Visibility follows memories: global entities plus those pinned to the active personality, the pinned one winning; a new entity is pinned when the writing personality has `auto_pin_memories` on.
    `ListVisibleAgentEntities` lists what a conversation sees by key prefix (one row per key, the pinned one), without bodies.
    `ArchiveAgentEntity` is the agent's delete: it sets `archived_at` and the writer, and every live query skips archived rows (`liveAgentEntities`); the unique indexes ignore them.
    `HasArchivedAgentEntity` tells a checkpoint that a page was deleted that way, so it does not make it again.
    `ListAgentEntities` with `Archived` lists them for the Memories panel, `RestoreAgentEntity` brings one back (`ErrAgentEntityExists` when a live page has taken the name), and the UI's `DeleteAgentEntity` removes a row for good.
    `GetVisibleAgentEntitiesByKeys` (`context_retrieval.go`, ADR 0x056) loads the visible pages (with bodies) for a list of keys, the pinned one winning, in the order asked (at most 50 keys); it is the read pre-turn retrieval uses and any name-matching caller can reuse.
    `ListChatRetrievedRefs` lists the distinct refs of context items on a chat's newest N live (non-superseded) messages since a time (the checkpoint), so retrieval skips what the window already replays.
    `GetRelatedPersonalitySummaries` finds the closest checkpoint summaries of the same personality's other chats (active, user provenance, account-scoped chats, the current chat excluded) under a distance floor; `ListPersonalityAgentFiles` lists the agent's own files for that personality, newest change first.
    **Gallery folders** are a normalized path string on `file_attachments.folder` (a label; the `s3_key` never changes), indexed with the owner.
    `FileAttachmentFilters.Folder` matches one folder exactly and `FolderPrefix` matches a folder and everything beneath it (the trailing `/` keeps `charts` from matching `charts-old`).
    `fileattachment_folders.go` holds `ListGalleryFolders` (files of one `models.GalleryKind` directly in each folder), `MoveFileAttachmentsToFolder` and `MoveGalleryFolder` (a rename that carries every folder beneath it, and the root folder of a web app shared from any of them unless its new place already holds other files, ADR 0x051).
    Images and every other file (chat uploads, code-interpreter output, personality documents) share one folder tree; moves act on any kind.
    Those act only on the owner's gallery files, so reference copies are excluded, and an id naming a copy moves the original it shares an object with.
    `FileAttachmentFilters.Kind` narrows a list to images (`image/*`) or to every other file; empty or `all` does not narrow.
    `toFileAttachmentModel` derives **`Source`** (`generated`/`imported`, empty when the chat-message edge was not loaded): linked message origin decides (Assistant ⇒ generated, User ⇒ imported); unlinked rows are generated only for the pipelines' fixed names (`expression-*.png`, `personality-portrait.png`).
    `fileattachment_objects.go` backs object-store cleanup: `List{Chat,Personality,User}FileAttachmentObjectRefs` read the rows a cascade is about to delete, `ReferencedFileAttachmentKeys` reports which keys any remaining row (of any owner) still uses, since reference copies share one.
    `ImagesInUse` (`fileattachment_uses.go`) reports which images something shows (an expression, a cover, a mode, a personality draft, a share link, a chat copy); those references are cleared when a file is deleted, so an automatic clean-up asks first.
    **`FileAttachmentFilters.ExcludeReferenceCopies`** (image gallery) drops `CreateFileAttachmentReference` clones in SQL — keeps the earliest row per `(owner, s3_key)` that is not context-only, backed by an `(s3_key, owner)` index — so counts/pagination and classification follow the original row.
  - "Your year": `year_review.go` answers `GetYearInReview` from one aggregate of messages by thread, 15-minute slot and replying personality, so a long year is never read into memory; 15 minutes is the finest any timezone is offset by.
    `yearConversation` is what counts as conversation: it leaves out superseded and job replies, system and webhook turns, other people's channel messages, branch copies, and imported conversations that came without dates.
    `year_review_summary.go` turns the counts into days, streaks, hours and people in Go, so Postgres and SQLite share it.
    Replies are credited by the personality name they carry; one no personality has now is looked up through the expressions its replies showed (`yearFormerNames`), and otherwise credited to nobody.
    A sandboxed thread counts, but its name, id and text never leave this file.
  - Personalities & rituals: `personality.go`, `personality_gen_flow.go`, `ritual.go`.
    A personality update replaces the prompt and scratchpad unless `KeepSystemPrompt` / `KeepScratchpad` is set.
    A personality save, a scratchpad save, a prompt revert and an agent's append or rewrite read the row under a lock first (`lockOwnedPersonalityTx`), so a note an agent appends at the same moment is kept in the history.
    Reverting a checkpoint's scratchpad snapshot (`RevertCheckpointSnapshot`) overwrites it without the lock or a history entry.
    A ritual's mode and job links are many-to-many (`mood_rituals`, `agent_job_rituals` join tables, ADR 0x035 §11), so one skill can sit on any number of modes and jobs; before that the edges were FK columns on `rituals` and a second attach silently detached the first.
    Rituals carry the Agent Skills fields (ADR 0x035 §1): `slug` (unique per owner through a partial index that lets pre-migration rows share `""` until `database.BackfillRitualSlugs` names them), `license`, `compatibility`, `metadata`, `allowed_tools`, `disable_model_invocation`, `user_invocable`.
    `CreateRitual` derives a missing slug and returns `ErrRitualSlugTaken` on a clash; `UpdateRitual` keeps the stored slug and pointer fields when the request omits them.
    `GetRitualBySlug` and `RitualSlugTaken` back `load_skill` and import; `GetAvailableRituals` (the /skill picker and hotkeys) leaves out `user_invocable = false` skills, while `ListRituals` shows them and filters by `Slug`.
    `skillfiles.go` holds a skill's bundle files (ADR 0x035 §3): `file_attachments` rows with `origin = skill` and a `skill_id` (cascades with the skill), filed under `skills/<slug>/<subdir>` (`SkillFileFolder` builds the folder without `path.Join` so a `..` is refused rather than resolved); `ListSkillFiles`, `CountSkillFiles`, `FindSkillFile`, `PutSkillFile` (with `CreateSkillFile` and `ReplaceSkillFileObject` over it), `ReplaceSkillFiles` (a whole bundle in one transaction), `DeleteSkillFiles`, `DeleteRitualWithFiles`, and `UpdateRitual` refiles them when the slug changes.
    Every bundle write locks the skill's row (`lockSkillForFiles`), checks the 200-file and 30 MB limits against `size_bytes`, and relies on the unique index on (`skill_id`, `folder`, `name`) for one file per path; `SkillFileFolder` refuses the bundle root's `SKILL.md`, which is rendered, not stored.
    `CreateFileAttachment`, `MoveFileAttachmentsToFolder` and `MoveGalleryFolder` refuse the reserved `skills/` folder (`models.ErrReservedFolder`) for anything but a skill's own files, so every writer is covered.
    Skill files are read-only to the gallery: `galleryMutableFiles` keeps them out of folder listings, moves and renames, and `ListFileAttachments` leaves them out unless the listing asks for `Origin = skill` or looks under the reserved `skills/` folder; `FindFileAttachmentsAtPath` still finds them, so `agent_file_read` can read them.
    `database.BackfillFileOrigins` carries the legacy `agent_authored` flag into `origin` on deployments that had it.
    `ListFileAttachments` selects only a list's columns (never the file's bytes), including `content_version` and `updated_at`, which diagram tiles and page previews key by (ADR 0x050 §6), and `origin`, which decides whether a file with no message counts as generated.
    `FileAttachmentVersions` reads many of a user's files' id, name, folder and `content_version` in one query, for checking a page picture's sources (ADR 0x050 §8).
    `chat_skill_state.go` holds the skills the agent loaded in a chat (`chat_skill_states`, ADR 0x035 §4): `ListChatLoadedSkillIDs`, `AddChatLoadedSkills`, `RemoveChatLoadedSkills`, `RetainChatLoadedSkills` (the checkpoint sweep), `ListChatSkillIDsEverLoaded` (unloading stamps `unloaded_at` and keeps the row, so this is the index's "used earlier" read), plus `ListRitualsInChatScope` (a personality's skills and the global ones, by slug) and `ListChatMessageRitualIDs` (skills a message of the chat invoked) for the skills index; `ChatToolInputsSince` (`toolcall.go`) reads a segment's `load_skill` calls.
    `personality_card.go` holds the imported SillyTavern card blob in its own `PersonalityCard` table (`GetPersonalityCard`); it is deliberately not loaded by `GetPersonality`/`ListPersonalities`, which sit on hot paths, and `CreatePersonality` writes it in the same transaction from `models.Personality.CharacterCard`.
  - Jobs: `job.go` (CRUD + **`UpdateJobProgress`** — a single scoped UPDATE for the opaque `progress` JSON, safe to call frequently from long-running jobs; **`FindActiveTurnJobForChat`** finds the turn job a client should follow in a chat, of either turn type (the oldest live one still before its reply, else the newest in post-inference phases; ADR 0x039), and **`FindLatestActiveChatMessageJob`** uses `First` so a stranded duplicate job never makes the lookup fail), `agentjob.go`, `scheduler_lock.go` (distributed scheduler lock).
  - Usage: `usagestats.go`.
    There are no quota or billing tables or types here; `internal/metering` is the seam a build with usage limits plugs into.
  - Users & access: `user.go`, `userpreferences.go`, `role.go`.
  - Writes that need a transaction go through `inTx`, or `inTxResult` when they return what they saved (`tx.go`); a new write should not open one by hand.
  - Ownership checks for ids from a request: `ownership.go`.
  - MCP: `mcpserver.go`; changing an `invalid` connector's address, sign-in, key or headers makes it `active` again, so the next turn tries it (`connectionChanged`).
    Custom header values are encrypted one by one like the auth token, and one that cannot be decrypted is dropped with an `ErrorMessage` (`mcpserver_headers.go`, ADR 0x061).
  - MCP step-up: `MarkMCPServerNeedsMoreAccess` saves the scopes to ask for with the `needs_more_access` status (and, the first time, the sign-in baseline); `SaveMCPServerOAuthTokens` clears it on a sign-in (`AuthenticatedAt` set), records the scopes that sign-in asked for (`oauth_signin_scopes`), and keeps the status through a token refresh, which carries the old scopes.
    A save or failure that names the sign-in it worked with (`MCPOAuthSignIn`) changes nothing (`ErrMCPOAuthTokensReplaced`) once the connector holds another one, and `ListOAuthMCPServersDueForRefresh` leaves out connectors that wait for a later retry (`oauth_refresh_retry_at`).
    `MarkMCPServerOAuthExpiring` and a transient `MarkMCPServerOAuthRefreshFailure` leave `needs_more_access` alone (a terminal failure still sets `invalid`), so the refresh sweep can't clear it.
  - MCP sign-in sessions (`mcp_oauth.go`): `ConsumeMCPOAuthSession` hands a session out once, by a conditional update, and only to the user who started it; another user's try leaves it usable.
    `UpdateMCPServer` ends a connector's open sessions when it moves to another server or OAuth client.
    Per-chat loaded tools live in `chat_mcp_tool_states`: one row per connector, plus the built-in tools' row under the nil connector ID (`ListChatLoadedBuiltinTools` / `SetChatLoadedBuiltinTools`), which `ListChatMCPLoadedTools` leaves out.
    `DeleteChat` removes them itself, since the table has no foreign key to cascade.
    `RetainChatLoadedTools` prunes every row of a chat to a kept set in one transaction (the checkpoint's unload step), and `ChatToolNamesUsedSince` (`toolcall.go`) lists the tools a chat's messages called since a time.
  - Models: `model.go`.
    `ListModels` is the deployment's own catalog (models with no `connection_id`); `ListModelsForUser` adds the models the user enabled on their own provider connections (ADR 0x027), each with its connection's name (`connection_name`).
    An account may enable a model with a catalog model's name, so lookups by name that mean the catalog (`GetModelByName`, a new account's default, the admin create and rename checks, and boot's seeding) look only at models with no connection.
    Every list, name lookup, default and usage check that feeds chat sees only chat models (`kind = chat`, ADR 0x052); `GetModel` by id sees every kind, for speech code.
    `ListAudioModelsForUser` lists the speech or transcription models an account can use, the catalog's first; admin create takes a kind and voices (`models.ResolveSpeechModel`) and update can replace a speech model's voices, never its kind.
  - Speech tracks (`speech.go`, ADR 0x052 §7): `FindOrCreateSpeechTrack` (one per message per voice), and the worker lease: `AcquireSpeechWorker` returns a token that `RenewSpeechWorker`, `AddSpeechSegment`, `WithdrawSpeechSegments` and `FinishSpeechTrack` all name, so they match no row once the lease went to another worker (`ErrSpeechLeaseLost`); a segment already there is `ErrSpeechSegmentExists`, so it isn't billed twice.
    `ReleaseSpeechWorker` gives the lease up and leaves the track open, for a worker interrupted rather than finished.
    The sweeper lists tracks unplayed for 30 days, whose message is gone (`NOT EXISTS`), or that a turn never tied to a reply within `UnlinkedSpeechTrackTTL` (a day), so each sweep reaches further, and `SweepSpeechTrack` deletes one only while it still is, returning its files.
    `SpeechTrackTurn` says whether a turn's track's run is still at work (`unfinishedTurnRun`) and the reply it saved.
    `GetDisabledConnectionModel` and `ModelRowExists` let a chat or job tell a model turned off, or gone with its connection, from a retired catalog model.
    An account's default model (`user_preferences.default_model`) is optional: a new account gets the catalog's default (`resolveDefaultModelTx`: the admin-marked one, then `DEFAULT_MODEL_NAME`, then any catalog model, never a connection's), and none on an install without a catalog, until it enables a model.
    `CreateChat` without a model and with no default stores none; the chat's turns use the account's default once it has one.
    Background notices (`background_notices.go`) record background work on a chat that failed or fell back, one per chat and step: `SettleBackgroundNotices` applies a checkpoint's outcome step by step, so one write that fails doesn't undo the others (a failed step's notice created or counted in its own transaction, a succeeded step's deleted), `ListBackgroundNotices` returns the undismissed ones, and `DismissBackgroundNotice` hides one until its cause (the code, provider or model) changes.
    Utility model settings (`utilitymodels.go`, ADR 0x027 section 6) choose the model for a utility role at a scope, or switch it off (no `model_id`): the deployment's (no `user_id`) or an account's.
    `ListUtilityModelSettings` returns the deployment's with the account's, `SetUtilityModel` replaces a role's choice (a nil model switches it off) and `ClearUtilityModel` removes it, leaving the role to the next scope or not set.
    `SetPersonalityBackgroundModel` sets or clears a personality's one background model, which a personality update never touches; `GetChat` carries it as `PersonalityBackgroundModelID`.
    An account may choose only a model it can use (`assertUserCanUseModelTx`), and the deployment, whose choice applies to every account, only a catalog model; deleting the model or the account deletes the setting.
    A choice of a model may carry a reasoning effort and a service tier; Off carries neither, which a second CHECK constraint holds in the database too.
    A setting that can't exist (an unknown role, scope, effort or tier, a scope with the wrong owner, or Off with an effort or tier) is refused with `ErrInvalidUtilitySetting` before anything is written or cleared.
    The table's CHECK constraint holds the scope-owner rule in the database too.
    `assertUserCanUseModelTx` treats a connection's model as nonexistent to anyone but the connection's owner, so it can't be set on another account's chat, job or preference.
    `CheckUserCanUseModel` runs the same check outside a write (read-only transaction), for a caller that names a model without storing it (a turn's `TurnOptions.ModelID`).
  - Safety violations: `safety_violation_event.go`.
  - Tool call persistence: `toolcall.go`.
    Tools return whatever text they like, so `setToolCallFields` cleans it for Postgres (`utils.StorableText`, `utils.StorableJSON`: NUL characters, invalid UTF-8) on every save.
    A message's calls get increasing `created_at` values, so that column gives the order they were made in.
    When a message's tool calls cannot be saved, `CreateChatMessage` saves the message without them.
- **Sign-in matches a whole username or email, ignoring case** (`userByPassword`), and the password decides when more than one account matches, so no account's name can keep another from signing in.
  Registration and email changes refuse a username or email that already signs in to another account, in either field (`signsInAs`), so only older accounts, or two registered at the same moment, can share one.
  Registration and email changes refuse a username or email another account has in any case; the database's unique indexes are still case-sensitive, because installs may already hold such rows.
- **A local session is one stored refresh token id** (`newSession`): sign-in and refresh return a token pair only once its id is saved, and only while the account still has the password it was read with.
  `RefreshUserToken` answers `ErrInvalidCredentials` for any token that cannot be used, including one from before the account moved to an identity provider.
  `UpdateUserPassword` clears the stored id with the hash, so a password change ends the session; `StartUserSession` gives the client that made the change a new one.
- **`CheckUserPassword`** reports whether a password is the account's current one (false for identity-provider accounts); it backs `reauth`'s default confirmation.
- **`errors.go`:** Sentinel errors for handlers and agent.
- **DB metrics** (`dbmetrics.go`): **`InstrumentEntClient`** adds an ent interceptor and hook that record `db.client.operation.duration` for every query and mutation, with `db.collection.name` = snake_case entity (`chat_message`) and `db.operation.name` = `query`/`create`/`update`/`delete`.
  `internal/server` calls it once at startup; calling it twice double-counts.
  Raw SQL statements are timed on the same histogram with a fixed statement name (`file_chunks`/`vector_search`, `scheduler_lock`/`advisory_lock`, `advisory_lock_check`, `advisory_unlock`).

## Key types and entry points

| Symbol | Notes |
|--------|--------|
| `NewDatastore` | Requires Ent client, `sql.DB`, logger, token encryption secret, and optional metrics (`nil` in tests). |
| Methods on `Datastore` | Domain-specific; handlers depend on narrow interfaces where possible (`handlers/*/provider.go`). |
| `AdminImportAccountBackup` | Admin-only restore of an account packet containing chats, personalities, memories, moods, and agent jobs. |
| `OnUserProvisioned` / `RunUserProvisionedHooks` | Post-commit hooks for a just-created account (`user_provisioned.go`). `CreateUser` runs them; an external-provider creation path a build links must call `RunUserProvisionedHooks` itself. `internal/onboarding` registers one. |

## Dependencies

- **Inbound:** `internal/server` (constructs datastore), all `internal/handlers/*`, `internal/agent`, `internal/agentjobs/scheduler`.
- **Outbound:** `ent` generated code, PostgreSQL/pgvector, `zap`, optional `internal/telemetry` for metrics.

## Non-obvious decisions

- **Memory import metrics:** `importMemories` (behind `ImportMemories` and `ImportMemoriesWithBatchEmbeddings`, used by `/memory/import` and account import) records `parse`, `embed` and `store` times on `whatiff.file.operation.duration` (operation `memory_import`), with embed and store summed across batches so each import records one value per phase.
  It also records per-import memory counts (imported, skipped, failed) on `whatiff.file.operation.items`, including on partial failures.
- **Chat message context items:** `createContextItemsBulk` returns errors to callers; failed inserts **roll back** the surrounding transaction and increment `telemetry.ChatContextItemsPersistFailures` when metrics are configured.
- **Account provisioning hooks:** `userCreatedTxHook` runs inside the creation transaction (an error rolls the signup back); `OnUserProvisioned` hooks run after commit, synchronously, and cannot fail it (a panicking hook is logged and skipped).
  `userCreatedTxHook` can return a `SignupRefusedError` (code and message) to refuse an account, which handlers answer with 403; the request is on the context (`internal/signuprequest`, ADR 0x062).
  Use the latter for setup that must not fail a signup, such as marking the account for onboarding.
- **Sign-up policy** (`signup_policy.go`): `GetOrCreateExternalUser` marks its context, and a hook on user creation refuses a new account outside `SIGNUP_ALLOWED_DOMAINS` with `ErrSignupRestricted`.
  The linked implementation doesn't call anything; it returns the error.
- **Onboarding state** (`onboarding.go`, ADR 0x057): `user_preferences.onboarding_status` moves from `pending` to `chosen` or `skipped` only through conditional updates (`MarkOnboardingPending`, `ClaimOnboardingChoice`, `SkipOnboarding`), so each happens at most once per account.
  `ReleaseOnboardingChoice` puts a claim back to `pending` only while it has no starter recorded; `RecordOnboardingChoice` stores the starter and audits the outcome (category `onboarding`).
  A claim with no starter after `onboardingClaimTimeout` is `Abandoned`, and `RestartOnboarding` accepts it.
- **Lesson completions** (`lesson_completions.go`, ADR 0x068): one row per account and learning center lesson.
  `AddLessonCompletion` is a single insert that leaves an existing row alone (the unique index decides), so two calls at once record the lesson once; `ListLessonCompletions` returns the ids oldest first.
- **Mark all read:** `MarkAllChatMessagesRead` flips every unread assistant message in the user's own chats (archived included) to read in one scoped UPDATE, so it either clears everything or nothing.
  Other users' chats are excluded by the owner predicate, not by a pre-check.
- **Message pagination:** `ListChatMessages` is newest-first and offset-paginated for the chat UI's initial page.
  `ListChatMessagesBefore` is the newest-first keyset path for scroll-back and jump-to-bookmark: it filters `(sent_at, id) <` the cursor so the UI can request large batches (e.g. a far-back bookmark jump) without the offset math that couples page number to page size, and its response's `NextCursor` continues the walk.
  Because it is user-facing via the `limit` query param, it clamps the batch size to `[1, maxMessagePageSize]` (500, matching the OpenAPI max) rather than erroring on an oversized request.
  `ListChatMessagesAfter` is the forward-only retrieval path for agent thread walks; it orders by `(sent_at, id)` ascending and accepts that same keyset cursor to avoid unstable ties and offset drift.
  The opaque cursor token is minted/parsed by `models.EncodeMessageCursor`/`DecodeMessageCursor` (URL-safe base64 of `sent_at|id`), so the datastore and the HTTP handler share one contract.
  The descending views fetch one row past the page so `NextCursor` is set only when older rows remain (an empty cursor means the end).
  The exact `TotalCount` costs a pass over every message in the chat, so callers that only need the page set `ChatMessageFilters.SkipTotal` (the agent's context build, mood and recall scans, and the web UI via `include_total=false`).
  `ChatHasMessages` is the `EXISTS` form of `GetChatMessageCount` for "is there any?" checks.
- **Imported timestamps:** `ImportChats` treats an archive time JSON can't encode (a year outside [0, 9999]) as missing.
  A bad chat creation time becomes the import time, a bad first message time takes the chat's creation time, and a later one follows its predecessor.
  One such stored `sent_at` would otherwise fail every response that includes it, such as the admin user list's last-message column.
- **FK-first indexes:** ent orders an index's plain fields before its edge columns, so `index.Edges("chat").Fields("sent_at")` is `(sent_at, chat_messages)` and cannot seek by chat.
  `chat_messages`, `chats` and `memories` therefore also carry a single-column index on their parent FK (`index.Edges(...)` alone); add one wherever queries filter by an edge without its leading field.
- **Context X-ray column:** `chat_message.context_breakdown` is a typed **`jsonb`** column (`field.JSON` over `*models.ContextBreakdown`); ent handles (un)marshalling, so `toChatMessageModel` just surfaces it (guarding empty snapshots) and `SetChatMessageContextBreakdown` sets the pointer (assistant rows only; best-effort).
  It is a scalar column rather than a `ChatMessageContextItem` row on purpose — context items are re-fed into the model context, and this snapshot must not be.
  It's a value object (write-once, read-with-parent, never queried by field), so no child table; `jsonb` (not text) keeps DB-side JSON queries open and the embedded `version` guards shape evolution.
- **Memory-save flag:** `chat_message.exclude_from_memory` (nullable bool) marks the messages of a turn sent with memory saving off (`models.TurnOptions.MemorySave`).
  `CreateChatMessage` writes it only when true, so every ordinary message keeps NULL, and `toChatMessageModel` reads NULL as false.
  Copies keep it: the remote-sync fork (`copyMessagesInto`) carries the column as-is, and the account-backup restore sets it from the optional `exclude_from_memory` field (absent in older backups, so unflagged).
  The hand-written SQLite test schemas list it, or get it from `ensureChatMessageTestColumns`.
- **Superseded messages** (`chatmessage_supersede.go`): `chat_message.superseded_at` (nullable time) marks a message taken back, `superseded_by` (nullable uuid) the reply that replaced it on a regenerate.
  Every chat-message read filters `superseded_at IS NULL`: `listChatMessages` (unless `ChatMessageFilters.IncludeSuperseded`, which nothing sets yet), the counts behind `ChatHasMessages` / `GetChatMessageCount`, `FirstChatMessageSentAtSince`, the unread counts, `GetLatestMessagesForChats`, the rehydration transcript, the chat and account exports and the checkpoint's tool-call reads.
  `GetChatMessage` by id still returns a superseded message.
  `SupersedeTurn` and `RegenerateTurn` act on the latest turn only (`ErrTurnNotLatest`), and settle by run: a turn's runs are its turn jobs (`chat_message`, and `agent_job_run` on the sync path) whose reference is the user message, and its replies are the `result_id`s those runs recorded (only a turn with no run, imported history, falls back to the assistant messages after it, except a scheduled run's).
  Both, and `SettleTurnReply`, lock the user message row first (`lockRowForUpdate`; no clause on SQLite), so per turn they run one at a time: `RegenerateTurn` re-checks there that no run is unfinished (`ErrTurnRunning`) and creates the new run's job in the same transaction; `SupersedeTurn` returns the turn's unfinished runs for the caller to stop.
  `RetryTurn` creates a retry's run the same way, but returns the unfinished run when there is one.
  `SettleTurnReply` (and `finalizeChatJobWithPartial`, which takes the lock before it writes the chat row) supersedes a reply whose turn was taken back or whose run is no longer the turn's newest, records it on its run otherwise, and links `superseded_by` from the replies a regenerate replaced.
  Both clear `chat.response_id`.
  The bookmark lists (`ListChatMessageBookmarks`, `ListChatMessageBookmarksPage`) leave superseded messages out too.
  The hand-written SQLite test schemas get both columns from `ensureChatMessageTestColumns` or list them.
- **DB metric semantics:** one sample per logical ent call as the caller sees it (scanning included).
  Eager-loaded edges are folded into their parent query, and a `CreateBulk` is one `create` sample: ent re-enters every builder's hooks with the caller's own context, so nested creates on the same context are skipped (two concurrent creates sharing one context can fold into one sample, a deliberate undercount).
  ent NotFound from `First`/`Only` is produced after the query returns, so an empty result is a successful `query`; NotFound from `UpdateOne`/`DeleteOne` is `error.type=not_found`, and constraint violations are `client_error`.
- **Job metrics:** `CreateJob` counts `whatiff.jobs.enqueued` by `job_type`.
  Status writers (`UpdateJob`, `UpdateJobStatus`, `SetJobResult`, the partial-response finalizers and `MarkChatJobCancelled`) record `whatiff.job.age_at_status` (time since creation) by `job_type` and `status`, only when the status actually changes, so a repeated write of the same status never counts twice.
  To tell, the writers read the prior status in place of the old existence check (no extra round trip); `MarkChatJobCancelled` does one extra read (type and `created_at`) only when it cancelled something.
  The bulk `FailInterruptedJobs` is not recorded.
- **Job backlog gauges:** `job_backlog.go`'s `JobBacklog` groups unfinished jobs by type and status (one grouped count on the indexed `status` column, plus one oldest-row read per group), and `RegisterJobBacklogGauges` samples it into `whatiff.jobs.backlog` and `whatiff.jobs.oldest_age` once per metrics export.
  Every API instance reports the same database-wide values, so dashboards take the max across instances, not the sum.
- **Scheduler lock:** `scheduler_lock.go` supports single active scheduler instance in multi-replica deployments (see `internal/server` config flags).
  `ErrNoAdvisoryLocks` tells a database without such locks from a try that failed, after which someone else may hold the lock.
- **Chat list search/favorites/tags:** `chat.go` persists chat `tags` and `is_favorite`; tags are normalized/validated via shared model helpers.
  `ListChats` search matches chat **name**, **checkpoint_summary**, and individual **tags** (JSON array) with case-insensitive substring predicates.
  Favorite-count checks are a **best-effort UI guard** (non-locking count check, not a strict datastore invariant under races).
- **Job parameters (ADR 0x044):** `agent_jobs.parameters` and `parameter_values` are JSON columns (`modeltypes.JobParameter`, `modeltypes.JobParameterValues`).
  `CreateAgentJob` and `UpdateAgentJobParameters` (prompt, definitions and values together, in one transaction) run `params.Prepare` and return its `*params.ValidationError` unwrapped, then set the status with `params.StatusAfterSave`: active becomes `needs_values` when a value is missing, and `needs_values` becomes active when none is.
  `UpdateAgentJobSchedule`'s reactivation of a finished job goes to `needs_values` instead of active when a value is missing.
  `UpdateAgentJobStatus` refuses `active` while a value is missing (`ErrAgentJobNeedsValues` wrapping a `*params.MissingError`).
  `toAgentJobModel` derives `missing_parameters`.
  A backup import keeps parameters that still check out and applies the same status rule.
- **Agent jobs:** `UpdateAgentJobSchedule` (`agentjob.go`) sets status back to **active** and clears **last_error** when the job was **complete** or **failed** and the new schedule still has a **next_run_at**, so the in-process scheduler (which only schedules **active** jobs) picks it up again.
- **Agent job run log (`agentjob_runlog.go`, [ADR 0x064](../../docs/adr/0x064-agent-job-run-limit.md)):** `agent_job_runs` has one row per run that started, and is all the per-user run limit counts.
  `ReserveAgentJobRun` checks the limit and logs the run in one transaction, under a per-user advisory lock on Postgres, so concurrent runs cannot share the last slot.
  `LogAgentJobRun` logs a run the limit does not hold back (webhooks), `DiscardAgentJobRun` takes out one the plan refused, and `AgentJobRunsSince` reads a window, oldest first and split by source.
  Rows older than a day are deleted as runs are logged, at most every 10 minutes per instance.
  `CountActiveAgentJobs` is a different number: jobs with a live run claim right now.
- **Agent job run claim (`agentjob_claim.go`, ADR 0x053):** `ClaimAgentJobRun` takes or renews `agent_jobs.run_claim_id` / `run_claimed_until` with one conditional update (free, lapsed, or already the caller's), so one job runs on one instance at a time; `ReleaseAgentJobRun` clears it only for the same claim id.
- **Live reasoning draft:** `Job.draft_reasoning` mirrors `draft_deltas` for model reasoning (`AppendJobDraftReasoning`).
  Unlike the text draft it can be emptied mid-turn (`ResetJobDraftReasoning`) when a truncated attempt is retried, so clients render it wholesale per poll.
  `ClearJobDraftDeltas` and the terminal-finalize paths clear both drafts.
- **Streamed chat failures:** `FinalizeCancelledChatJobWithPartial` and `FinalizeFailedChatJobWithPartial` atomically consume `draft_deltas` into an assistant message when text was streamed before termination, set the terminal job status/result, and clear the draft buffer.
  Any `draft_reasoning` streamed alongside is carried onto that partial message's `model_reasoning`.
  A failed (rather than cancelled) chat job retains its error for the user-turn failure banner.
- **Stopping a thread:** `ListActiveChatJobIDsForChat`, `ChatIDForChatJob`, `MarkChatJobCancelled`, and `JobStatus` back the agent's thread-wide Stop.
- **The turn to follow:** `FindActiveTurnJobForChat` returns the oldest pending or processing turn job in the chat rather than the newest, because the turn gate runs a chat's turns in job order, so that is the one generating and a newer one is queued behind it (ADR 0x039).
  It scans those the way `ListPendingTurnJobsForChat` does (oldest first, same limit) and skips any without a write for `TurnJobStaleAfter` (2m, the gate's stale bound), so it agrees with the gate and a dead worker's ticket cannot pin the thread.
  Only when none is found does it scan post-inference turns, newest first, so ones a dead worker left behind age out of the scan rather than crowding out the turn that just replied.
  `job_test.go` (`TestFindActiveTurnJobForChat`, `TestFindActiveTurnJobForChat_StaleRepliedTurnsAgeOut`, `TestFindActiveTurnJobForChat_SkipsStaleGeneratingTurn`) covers a scheduled run ahead of a queued user turn, the post-inference fallback, stale post-inference turns, a stale generating turn ahead of a live one, other threads and other users.
  They cover every turn job type (`turnJobTypes`: `chat_message` and `agent_job_run`, whose reference is the chat id or a user message id).
  `MarkChatJobCancelled` only moves a non-terminal turn job to cancelled; a terminal job is left alone.
  It keeps the drafts, so a worker on another instance still saves its partial reply as it winds down (the finalizers take a draft off an already-terminal job that has no result yet).
  Only a job without a write for `TurnJobStaleAfter`, whose worker is taken as dead, loses its streamed text with the cancel.
  `FailInterruptedJobs` also runs for `chat_message` and `agent_job_run` (30m staleness bound), so a turn orphaned by a crash is failed instead of resumed forever.
- **Running personality jobs:** `FindActivePersonalityMediaJob`, `FindActivePersonalityGenerationJob` and `ResetFlow` count a job as running only while it is unfinished and written within `PersonalityMediaJobStaleAfter` (2m, `livePersonalityJob`), so one whose server stopped does not hold the user's slot.
  `CreatePersonalityMediaJob` checks the slot and creates the job in one transaction under a per-user lock (`lockUserScopeTx`), and returns the running job instead when there is one.
- **Per-chat turn order:** `ListPendingTurnJobsForChat` lists a chat's pending and processing turn jobs, oldest first, leaving out the asking job; the agent's turn gate polls it (read-only, no lock).
  The cutoff is the gate's stale bound: crash orphans past `inference_complete` are never reaped, and without it they could fill the row limit and hide a live turn.
  It filters on the status index (`StatusIn`), the owner foreign key column directly, and selects only the gate's fields, so the common case (no other live turn for the user) is one cheap query; the chat-message lookup runs only for message-keyed candidates.
  `TouchJob` is the turn heartbeat (refreshes `updated_at`).
  `FinishTurnJobIfActive` finishes a turn job its worker left non-terminal, deciding from the row (complete when the caller saw its reply, the row has a `result_id`, or its status is past `inference_complete`; failed otherwise) with writes conditional on the job still being non-terminal, so it never overwrites a status another instance wrote.
- **Checkpoint window:** `UpdateChatCheckpointStateAndClearResponseID` takes the `last_checkpoint_at` to store (the agent passes just after the checkpointed reply, #268; zero means now).
  `ClaimChatCheckpoint` / `ReleaseChatCheckpoint` (`chat_checkpoint_claim.go`) take and drop `chats.checkpoint_started_at` with one conditional update each, so only one checkpoint runs per chat at a time across instances; a claim older than the stale bound is taken over, and a claim fails when the chat's checkpoint count has moved since the caller read it.
  `FirstChatMessageSentAtSince` finds the earliest message in a chat since a time, leaving out given ids, so the agent can tell whether a message arrived mid-turn.
- **Jobs that follow the user:** `toAgentJobModel` sets `EffectiveTimezone` to the owner's `current_timezone` for a job with `follow_user_timezone`, else the job's `timezone`.
  Every agent-job query loads the owner edge for this.
  `SetUserCurrentTimezone` writes only when the zone changes, conditional on the zone it read so concurrent reports cannot both apply.
  `SetUserCurrentTimezoneAt` applies reports in the order the browser made them: one older than `current_timezone_reported_at` is ignored, and a future time counts as now.
  It keeps a day of changes (`current_timezone_changes`); when they look like devices disagreeing (`modeltypes.TimezoneFlapping`) and the user has a following job, it pauses following (`timezone_following_paused_at`, `current_timezone` cleared) until `ResumeTimezoneFollowing`.
  `RecordAgentJobRun` also stores the run's timezone (`last_run_timezone`) for the scheduler's no-rerun guard.
  It always stores the run itself, but the next run and status only while the job still has the schedule the run had (`AgentJob.SameSchedule`), so a schedule saved during a run wins.
  `RecordAgentJobSkip` guards the next run of a skipped run the same way.
- **`CheckAgentJobUpdate`:** finds what the writes of a job update would refuse (thread, personality, model, a repeat series that has had its runs) without writing, because an update is saved one field at a time.
- **`SetAgentJobOverrides`:** `personality_id` must belong to the job owner; `model_id` must be a model the owner can use (the catalog, or one of its own connections' models).
  Partial updates use `models.SetAgentJobOverridesPatch` so omitted JSON fields are not overwritten.
  Invalid IDs return `ErrInvalidRequestBody`.
- **Model soft-delete query contract:** model reads should default to active rows (`deleted=false`).
  Include deleted models only for explicit admin/audit use cases.
  Validation paths that accept `model_id` from user-facing writes must treat soft-deleted models as invalid.
- **Account backup import:** preserves source UUIDs for idempotency, imports only into an existing user, clears provider response IDs, requires a target default model for chat restore fallback, and rebuilds memory embeddings.
  It is **not one transaction**; partial restores are intentional, and operators can rerun the same archive after fixing the failure.
  JSONL sections are loaded one at a time under the admin upload cap; broader/non-internal use should switch this to streaming batch processing.
  **Audit:** one `account_backup` / `import` row summarizes all sections (including memory counts); the inner memory ZIP import does **not** also write `memory_pack` rows (avoids duplicate audit entries).
- **Files export:** `ForEachExportFile` pages the user's file rows by id (a primary-key keyset), one row per stored object (`excludeReferenceCopies`), without `file_content` or message text, with `Source` and `ChatID` filled.
  `HasActiveJobOfType` and `HasRecentJobOfType` back its one-at-a-time and cooldown checks; the account export's cooldown uses the latter too.
- **User account export:** `ForEachExportConversation` hands chats to a callback one at a time, paging chats by the ordered `(created_at, id)` cursor and each chat's messages in `transcriptOrder` (time, then the user's message before the reply, then id), rather than `OFFSET`, so very long conversations preserve stable ordering without progressively slower page scans.
  Only one page of chat rows and one conversation's messages are in memory at once; `ExportConversationInputs` collects the same walk into a slice.
- **Batched embedding imports:** imported embeddings use the deterministic memory UUID as their primary key and conflict on that primary key.
  This preserves retry safety for legacy PostgreSQL databases that lack the Ent-declared unique constraint on `embedding_memory`.
- **Personality auto-pin:** `autoPinPersonalityIDTx` (`memory.go`) is the one rule for every memory created while a personality is active: `CreateMemory` (the `create_memory` tool), `PersistMemoryMergeGroup` new-only folds and `PersistMemoryLinkGroup` new members.
  A new User-scoped memory is pinned to the active personality when that personality has `auto_pin_memories` on.
  Chat-scoped memories, no active personality (rehydration passes the thread's personality, read with `GetChatPersonalityID`, so imported-thread memories follow the same rule), auto-pin off, or a failed personality lookup leave it unpinned.
  An explicit `PinnedPersonalityID` on `CreateMemory` wins; folds and links never repin existing memories, and toggling the setting never repins old ones.
- **Memory links (`memory_merge.go`):** `PersistMemoryLinkGroup` relates only members that are still active when it writes; when fewer than two are left it saves a new one as an ordinary memory and records no event.
- **Memory folds (`memory_merge.go`):** a `fold_live` into an existing survivor adopts the merger's canonical content and re-embeds the survivor in the same transaction, using the embedding the caller passes to `PersistMemoryMergeGroup` (the datastore never calls the embedding API).
  The survivor row is locked for the transaction (`lockRowsForUpdate`: `FOR UPDATE` on Postgres only, since SQLite rejects it) so a concurrent edit or star is not overwritten.
  `lockFoldGroupTx` first locks the survivor and the members to absorb in ID order, for folds and their undo, so two of them over the same memories cannot deadlock.
  A survivor that had no embedding gets one keyed by its memory ID with an on-conflict upsert, so a racing writer cannot leave two rows.
  A survivor that already has more than one embedding row (a data bug) fails the fold or undo with `errDuplicateMemoryEmbedding` and rolls back, rather than snapshotting one row while overwriting all of them.
  `decideSurvivorRewrite` is the rule: no rewrite when the content only differs in case/whitespace, when the survivor is **starred** (the user's "keep this" signal), or when no embedding was supplied.
  The survivor takes the highest confidence in its group (its own, the absorbed rows' and the group's), because repetition is corroboration; `ConfidenceLowered` on the group is the one exception, set when the merge pass found its members disagreeing.
  An empty group confidence is unknown and changes nothing.
  Undo restores the survivor's prior confidence, except a 0 recorded while saves left it unset, which becomes the default.
  Absorbed memories are set inactive but keep their embeddings; recall only searches `status=active`, so they are invisible until an undo reactivates them.
  A starred memory is never absorbed: `lockAbsorbableMemoriesTx` locks the members to absorb and leaves the starred ones active and out of the fold's count, origin and event, so a star added after the merge was planned counts.
  When only starred members were left to absorb and there is no new one, nothing is written.
  The undo snapshot records the survivor's prior content and embedding plus each absorbed memory's prior status, so `UndoMemoryMergeEvent` restores every row exactly.
  Undo restores the survivor's content and embedding only while it still holds the fold's text (`event.Content`); a later edit or fold wins, and the rest of the fold is still undone.
  Undo never retires a starred memory, even one the snapshot recorded as inactive.
  Legacy events (snapshot `Version` 0) take the absorbed set from `source_members` in the survivor's scope (the old fold never absorbed cross-scope members), reactivating only rows still inactive.
  Their embeddings were hard-deleted by the old fold, so undo logs that they need a re-embed backfill.
- **Memory confidence is never 0:** requests take low, medium or high (0.3, 0.6, 0.9), so `CreateMemory` reads 0 as "not set" and stores the default.
  `UpdateMemory` leaves the stored value alone unless the patch names one.
- **Agent memory archive (`memory_archive.go`, ADR 0x036):** `ArchiveMemory` is the `archive_memory` tool's write, and it archives exactly as a merge retires a memory: the row, content and embedding stay and the status becomes inactive; nothing is deleted.
  Under a row lock it also sets `archived_at` and the archiving personality and conversation, and writes an `archive` merge event carrying them and the reason in the snapshot (`MemoryMergeEvent.Archival`).
  It refuses (`ErrMemoryNotArchivable`, text meant for the model) a memory already inactive (archived by an agent, the user or a merge), a checkpoint summary, a starred memory, or a reason over 500 characters; which memories a conversation may see is the tool's check.
  `UndoMemoryMergeEvent` on an `archive` event restores the memory (`ErrMemoryNotFound` when the user deleted it since).
  `MemoryPatch.UnlessStarred` gives `update_memory` the same star check (`ErrMemoryStarred`); the user's own edits, batch edits and deletes ignore stars on purpose.
  `UpdateMemory` writes every column from the row it read, so it locks that row first and a concurrent edit or merge is not undone.
  `UpdateMemory` setting it active (the Archived view's Unarchive) also restores it: it clears the archive columns and closes the open archive event, so that event cannot be undone over a later archive.
  `ActiveMemoryIDs` backs the agent's re-check of memory lines replayed from earlier turns, and `MemoryIDsCreatedInChat` (the sandbox re-check) requires an active memory too, so an archived memory is not replayed.
  `ActiveMemories` returns the memories themselves, for the checkpoint's merge step.
  No agent path deletes a memory; the user's own `DeleteMemory` is unchanged.
- **Memory scope versus source chat:** `Memory.Scope` controls retrieval scope (`User`, `Chat`, or `Summary`); the optional `chat` edge records a memory's source conversation and is valid for User-scoped Global and Personality memories too.
  Moves preserve that provenance edge.
  **`MoveMemoryScope`** (`memory_scope_move.go`) moves one memory to global, any of the user's personalities, or any of their threads, from any level (thread to thread included).
  The record moves (same id, content, embedding), so nothing is duplicated or re-embedded; `relatedMemoryReadable` is the scope filter `GetRelatedMemories` retrieves through, so retrieval follows the new scope.
  A promoted memory keeps its chat edge as its source thread; the destination thread is always named by the caller (never defaulted).
  Personalities may be crossed; a personality move without an id pins a thread memory to its thread's personality.
  The one refused destination is a sandboxed thread the memory was not made in (moving in would expose it to that thread's people); refusals wrap `ErrMemoryScopeMove`.
  `PatchMemoriesBatch` rejects changes to actual Chat-scoped Thread memories before individual updates begin, preventing a mixed bulk Move from partially moving User memories.
  With `all_or_none` the patches share one transaction and a failure changes nothing.
  In partial (`all_or_none=false`) mode, only `ErrMemoryNotFound` is skipped; other errors abort the batch so operators are not told a row was merely "missing" when the datastore failed.
- **Account-activity audit projection:** audit rows use distinct `account_export`, `account_import`, and `chat_import` categories.
  Metadata remains encoded with its human-readable message for historical storage compatibility, but `ListAccountActivity` splits valid metadata into `AccountActivityEntry.Metadata`; an uninitialized datastore returns an error rather than appearing as an empty activity log.
- **Actor on audit rows:** `actor_user_id` is filled from request context via `internal/apicontext` (middleware dual-writes the authenticated user id next to `middleware.UserIDKey` so datastore avoids an import cycle).
  Background jobs that propagate user id should use the same dual-write when building exec contexts.
- **`UpdateUserPreferences` writes per field, not wholesale:** the DTO has few pointers, so each field picks its own rule and they are not consistent — `default_model` is validated and written only when it differs from the stored one (absent or unchanged leaves it alone, so a retired default does not block other saves), `default_personality` is **cleared** when the incoming value is `uuid.Nil` and otherwise follows the default model's rule (only a change is written, and only to a personality the user owns, else `ErrPersonalityNotFound`), `theme` is skipped when empty, and `image_generation_provider` is skipped when empty and left unset (NULL) when the incoming value is the default vendor and the column is unset, since reads report NULL as that default and callers echo it back.
  `experimental_memory_extraction_loop` (ADR 0x058) is the one pointer field: nil leaves it alone, so an older client writing the record back cannot switch the opt-in off.
  `SetDefaultPersonality` is the targeted write for the first-personality auto-default; it touches nothing else.
  Adding a scalar field means choosing one of those and living with the ambiguity that a zero value cannot be distinguished from an omitted one.
  **`favorite_model_ids` sidesteps it**: a nil slice means "field omitted, leave the stored list alone" and an empty non-nil slice means "clear it", a distinction JSON gives slices for free.
  Prefer slice/map-shaped fields here when the semantics allow.
  `toUserPreferencesModel` normalises the column to a non-nil slice so the response always carries an array rather than `null`.

### Model Query Checklist

- Add `model.Deleted(false)` to new runtime model queries unless the use case explicitly needs deleted rows.
- For "exists" checks used by writes (chat/job/preferences/overrides), validate against active models only.
- Do not hard-delete models in normal flows; use soft delete.
- Seed code should insert missing defaults but must not overwrite metadata on existing active models.
- **Sandboxed chats:** the SQL side of the sandbox.
  `GetRelatedMemories` scopes a sandboxed chat to its own Chat-scoped memories in the `WHERE` clause (so it still gets a full set of matches), and `GetRelatedSummaryMemories` takes the one chat whose summary may be searched (`RelatedMemoryFilter.OnlyChatID`).
  `ListMemoryMergeEvents` takes `OnlyChatID` (fold events whose survivor memory was created in that chat; link events are excluded).
  `CreateCompactionEvent` also stores the segment's non-memory loaded context (`loaded_context`: entities, summaries, files, conversation chunks, by type); events from before it read back with none.
  `ListCompactionEvents` filters by chat, personality and `assistant_message_id` (the reply a checkpoint ran after, which is how the chat's checkpoint marker finds its record), always within the caller's own events.
  `SetCompactionEventExtractionLog` replaces a compaction event's `extraction_log` (ADR 0x058); the extraction loop saves it before its first call and after every round, and the one-shot extraction once, when it filed memories under entity pages.
  `MemoryIDsCreatedInChat` re-checks persisted memory ids against the chat's own memories.
  `toChatModel` leaves out the personality scratchpad for a sandboxed chat; `GetChat` fills `Chat.Scratchpad` with the chat's own sandbox scratchpad for its current personality instead (`sandbox_scratchpad.go`: `SandboxScratchpad` rows keyed by chat and personality, FK-cascaded from the chat, the personality and the user), so a turn and `GetChatContext` see only that.
  `AppendSandboxScratchpad` and `RewriteChatScratchpad` are the sandbox counterparts of `AppendPersonalityScratchpad` and `RewritePersonalityScratchpad`: same bounds, notes appended mid-rewrite kept, and writes serialized by locking the chat row.
  `UpdateSandboxScratchpad` refuses a chat that is no longer sandboxed (`ErrChatNotSandboxed`), `UpdateChat` deletes a chat's sandbox scratchpads when it leaves the sandbox, and a scratchpad snapshot that names a chat reverts into that sandbox.
  `CreateChat` and `UpdateChat` write `context_scope` (validated; `ErrInvalidRequestBody` for an unknown scope); `UpdateChat` writes it only when `SetContextScope` is true, so a stale copy saved by a turn cannot un-sandbox a chat.
- **Turn settings (ADR 0x026, `turnsettings.go`):** user preferences, personalities, moods, chats and agent jobs each carry nullable `reasoning_effort` / `agent_loop` enums (one Ent enum type per entity; the generic helpers convert).
  A chat stores only its own explicit values (nothing is copied at creation); `InheritedTurnSettings` reads the personality's and account default for a turn, selecting only the two columns.
  `UpdateChat` writes the chat's values only when `SetReasoningEffort` / `SetAgentLoop` is true, like the scope.
  `UpdateUserPreferences` leaves an omitted value alone and clears on `""`; personality and mood updates replace both (their handlers fill an omitted value from the stored one).
  `ChatMessage.agent_run` holds a saved Advanced run; an Advanced run in progress keeps its steps on `Job.draft_agent_run` (`UpdateJobDraftAgentRun`, `job_agent_run.go`) and its finished tool calls as ToolCall rows linked to the job (`CreateJobDraftToolCall`, `ToolCall.draft_job`).
  Saving the reply moves those rows onto it (`createToolCallsBulk`, `models.ToolCall.JobDraft`); the partial-finalize paths turn the draft into the partial message with them (`consumeDraftAgentRunToMessageTx`), including the idempotent path after another instance cancelled the job (`MarkChatJobCancelled` keeps the draft), `FinalizeAdvancedDraft` (shutdown, agent-job runs) and the interrupted-job check's `FailInterruptedAdvancedJobs`; rows no message took are dropped with the draft.
  `FinalizeAdvancedDraft` decides from the job row it holds locked: a reply saved meanwhile gets no partial beside it, and a job a Stop ended meanwhile stays cancelled and keeps its partial.
  `GetJob` reads every column except `draft_agent_run` (`jobReadColumns`): the client polls it.
  `ChatMessage.job_run` and `Job.job_run` record the agent job a scheduled run is for, with its prompt (ADR 0x040): `CreateJob` and `CreateChatMessage` save it, and a partial reply from an Advanced draft takes the ticket's (`consumeDraftAgentRunToMessageTx`).
  `CreateChat` honours `Chat.DisabledTools`, and gives a chat created sandboxed with no list of its own the registered sandbox defaults (`models.SandboxDefaultDisabledTools`), so every creation path starts a sandbox the same way.
  `memoryOfChat` (`memory_chat_scope.go`) is the one predicate for "the chat's own memories": created in it AND Chat- or Summary-scoped; `MemoryIDsCreatedInChat`, `ensureMemoriesCreatedInChatTx` and the `OnlyChatID` merge-event filter all use it, so a User-scoped memory that merely came from the chat is outside the sandbox.
  `ListFileAttachmentsInChatScope` returns a conversation's uploads (plus a personality's documents when a personality id is given); a sandboxed chat passes none, so it sees only its own uploads.
  The account export (`whatiff_context_scope`, omitted for `account`), account backup and conversation import carry the chat's `context_scope`; absent reads as `account`.
  `ChatMemoriesOnly` (on `MemoryMergeInput` and `MemoryLinkInput`) confines `PersistMemoryMergeGroup` and `PersistMemoryLinkGroup` to memories the asking chat created (`ErrMemoryOutsideChat`, nothing written) and makes anything they create Chat-scoped.
  `ErrMemoryIDPrefixAmbiguous` lets a sandboxed chat treat an ambiguous id prefix like a missing memory.
- **Memory provenance:** every memory row has `provenance` (`user` or `external`) and an optional `source_speaker` and `source_platform` (Discord, Buzz or Slack).
  `CreateMemory`, `PersistMemoryLinkGroup` (`LinkGroupNewMember.Origin`) and `PersistMemoryMergeGroup` (`MemoryMergeInput.NewMemberOrigin`) write it.
  A fold's survivor is external when any member is and keeps a speaker, or a platform, only when all agree (`models.MergeOrigins`); the undo snapshot records `PriorProvenance` / `PriorSourceSpeaker` / `PriorSourcePlatform` and undo restores them unless the user relabelled the memory since.
  `UpsertChatSummaryMemory` marks a relay thread's summary (Discord, Buzz or Slack) external, and it stays so; it records the chat's platform (`relayPlatformsForChat`, `models.SoleRelayPlatform`) when it first becomes external, keeps it while the chat is bound on that one alone or unbound, and clears it for good once the chat is bound on another.
  `ListMemories` filters by `MemoryFilters.Provenance`, `UpdateMemory` accepts a provenance patch (the owner confirming a memory), and memory export/import carry the provenance, speaker and platform (the `user` default is not written).
- **Discord relay (`discord.go`):** bots (token encrypted with the MCP token helper), bindings, message links and pending posts.
  A binding's `post_without_asking` (also on Slack and Buzz bindings) lets the persona's other threads post to the channel without the owner's approval.
  A binding's `answer_name` lets naming the bot start a turn; `DiscordBotNames` gives the relay the persona's name and the last-synced username for it.
  A binding's `listen` lets the bot join conversations: `DiscordListeningChannels` lists a bot's listening channels, and `UseDiscordListenCheck` takes one of the binding's daily checks (`listen_daily_checks`) in one conditional update, starting the count again each UTC day.
  A bot has at most one `dm` binding (its owner's DMs, no guild; a partial unique index), linked with a one-time code: `StartDiscordDMLink` stores only the code's hash and refuses while the DMs are linked (`ErrDiscordDMAlreadyLinked`), and `RedeemDiscordDMLink` refuses anything that cannot be a code, then matches and clears it in one statement.
  `RelayPlatformForChat` names a DM thread "Discord DM", so its memory note speaks of the owner.
  A DM thread is never shared, across every relay (`requireThreadFreeFor`, `ErrDiscordDMThreadExclusive`): no Discord, Buzz or Slack binding is created on it or moved to it, and a DM binding needs a thread with no other binding of any relay.
  `LinkDiscordDM` saves a DM binding and the inbound record of the code message in one transaction, so a redelivered code starts no turn.
  `SetDiscordBotStatus` never resumes a bot the owner paused, and `SetDiscordPendingPost` refuses a binding that is broken or whose bot is paused (`ErrDiscordBindingPaused`).
  Methods taking a userID are owner-scoped; the relay's own (`FindDiscordBindingTarget`, `GetDiscordBindingTarget`, `ListActiveDiscordBotCredentials`, link and pending-post bookkeeping) act for the owner recorded on the bot.
  `StartOutboundDiscordLink` (and its Slack and Buzz twins) claims the posting of a reply: the link id is derived from the binding and the reply (`outboundLinkID`), so only one caller creates it.
  `UnansweredDiscordLinks` (and its twins) lists the recent inbound messages whose reply is neither posted nor being posted and whose author was not told, with the other messages of their turn (a reply answers a whole turn, but each author is told apart); `ClaimDiscordNotice` and `ReleaseDiscordNotice` take a message for the restart notice and give it back.
  `SettleDiscordTurn` (and its twins) marks a whole turn's messages as dealt with when its reply is kept back because the bot is paused, so a new leader does not post it.
  `LatestTurnJob` returns the newest job of a saved user message, whatever its status.
  A `failed` link can be claimed again by one caller (a conditional update); one finished with `models.ErrPostUnconfirmed` stays `pending`, since the message may have been posted.
  `RecentDiscordSpeakers` and `DiscordPeerBots` list who a reply may tag; the latter crosses accounts, and returns only another bot's Discord id and username.
  `FindInboundDiscordLinkByMessage` and `FindOutboundDiscordLinkByPosted` find what an edited or deleted Discord message was to the relay: a message it took, or part of a reply it posted (a JSON-contains match on `posted_message_ids`, as Buzz does).
  `ChatMessageInChat` tells whether such a message is in the relay chat a binding points at now.
  `IsExternalRelayChat` (any chat bound by one of the user's Discord bots, Buzz identities or Slack apps) and `ExternalSpeakerForMessage` (the Discord, Buzz or Slack authors of a saved message, "alice, bob" for a batched turn) back memory provenance in the agent; `RelayPlatformsForChat` names every platform the chat is bound on (the first words the extraction note; memories record one only when there is just one), and `RelayPlatformForChat` the first.
  For every relay (ADR 0x031): inbound links record an `agent_depth`, `LastInbound…Link` returns a binding's newest one within the loop guard's window, `FindInbound…Link` returns the newest link of a batched turn's message, and `RenameDiscordChannel` / `RenameBuzzChannel` / `RenameSlackChannel` record a channel's new name when it changed.
  `DeletePersonality` pauses the persona's bot, apps and Buzz identity and marks their bindings broken, with the reason (`stopRelaysOf`): a relay thread without a persona would be answered by the owner's default one, under the deleted persona's name.
  The owner can resume them, so the relays also ask `CheckRelayPersona` before every turn.
- **Buzz relay (`buzz.go`, ADR 0x028):** personas' Buzz identities (secret key encrypted with the token helper), communities (attestation encrypted too), bindings, message links and pending posts, mirroring `discord.go`.
  `ListActiveBuzzConnections` is the gateway's work list; `SetBuzzCommunityState` never resumes a community the owner paused; `MarkBuzzBindingEvent` moves a binding's resume point forward only while it is listened to, the writes that pause a persona or community, turn inbound off or break a binding clear it (`forgetBuzzResume`), and `ClearBuzzBindingEvents` forgets it for the gateway; `BuzzThreadContinues` decides thread continuations from the links.
  `IsBuzzAgentPubKey` (any owner's persona) backs the relay's loop guard, and `SetBuzzPendingPost` refuses a binding that is broken or whose persona or community is paused (`ErrBuzzBindingPaused`).
- **Slack relay (`slack.go`, ADR 0x032):** personas' Slack apps (bot and app-level tokens encrypted with the token helper; one per `app_id`, one per persona per workspace), bindings, message links and pending posts, mirroring `buzz.go`.
  `ListActiveSlackAppCredentials` is the gateway's work list; `SetSlackAppState` never resumes an app the owner paused nor clears `invalid_token` (only new tokens or a refresh do), and records a connection time only for a clean connect; `SlackThreadContinues` is true when the persona posted in that Slack thread and answered the same author there, and `RecordSlackPartsPosted` lets the first part of a long reply count while the rest goes out; `ConsumeSlackPendingPosts` (and Buzz's) claims each request by deleting its row, so two reply hooks for one reply cannot both post it; `BreakSlackChannel` marks an app's bindings of a channel it was removed from.
- **Remote sync (`remotesync.go`, `remotesync_apply.go`, ADR 0x033):** each user's sync settings (token encrypted with the MCP token helper) and lease, and the links from remote threads and messages to local ones.
  `ApplyRemoteSyncThread` brings one remote thread in under one transaction: it creates a mirror (an imported thread with `source` `remote_sync` and the remote id's import hash), adopts a thread an account import already holds (aligning the shared prefix), appends, or forks when the tracking thread has a message with no remote link (decided by link, not by `sent_at`, which comes from two clocks).
  A fork copies the tracking thread's linked messages and takes the remote id's import hash with the link, so a sync set up again re-adopts the fork rather than forking the old thread twice.
  It records the old thread and the last shared message as its `forked_from_*` lineage (ADR 0x063), so lineage reports it.
  A deleted mirror detaches its link instead of being recreated.
  `ReleaseRemoteSync` drops the lease without recording a run.
  Each claim writes a new `lease_id`; extending, finishing and releasing are conditional on it, so a run overtaken after its lease expired cannot extend or clear the lease of the run that took over (`ExtendRemoteSyncLease` reports false instead).
  `RematchRemoteSyncPersonas` gives copies without a persona the local persona named like their remote one, once it exists; `GetRemoteSyncSettings` lists the names still waiting (`UnmatchedPersonas`).
  Tests auto-migrate the generated schema on SQLite (`createGeneratedTestSchema`), minus the vector tables.
  `CreateChat` honours `Chat.DisabledTools`, so a server-created relay thread never exists with its default-off tools on (the app's create route drops the field).
  After messages land in a thread nobody continued here, `settleRemoteSummary` gives it the remote's summary when that reaches further than its own, then flags it `rehydration_state = stale` if more than `remoteSyncCatchUpAfter` (50, the agent's history page) messages sit past its summary, so its next use catches it up.
- **Failure codes:** a job's `error_code` and a chat message's `last_error_code` carry a stable code beside the failure text.
  `SetChatMessageLastError` takes the code and clears it with the message; `FinalizeFailedChatJobWithPartial` and `UpdateJob` record it on the job; `SetJobErrorCode` adds it after `UpdateJobStatus` has marked a job failed.
- **`EncryptToken` / `DecryptToken`** expose the token helper to packages that keep their own tables but share the one key (`internal/accountkeys`).

## Testing

- `postgres_test.go` — what SQLite cannot run: thread search and tag filters over JSON tags (including null and non-array values), nearest-first memory ranking, and the locks that keep parallel job runs and memory folds from overwriting each other.
  Its `TestPostgres_*` tests are skipped unless `TEST_POSTGRES_DSN` is set; `make test-postgres` starts a database for them.
- `chat_checkpoint_test.go`, `chatmessage_test.go`, `chatmessage_mark_read_test.go` — message and checkpoint behavior.
- `background_notices_test.go` — a notice's life: counted, invisible to another account, dismissed and staying so for the same cause, shown again for a new code or for the same code from another provider or model, one failed write not undoing the rest, cleared by success, and gone with its chat.
- `utilitymodels_test.go` — the deployment's and an account's settings side by side (never another account's), replacing and clearing a choice, Off replacing a model and a model replacing Off, an effort and tier kept and refused when unknown or on Off, what each scope may choose, the cascades from a deleted model or account, and a personality's background model set, kept through an update, cleared, and refused for another account's personality or a retired model.
- `model_connection_test.go` — the catalog excludes connection models, a user sees only their own, and the usage check refuses another account's.
- `turnsettings_test.go` — threads store only explicit values, `InheritedTurnSettings` reads the personality and account default, explicit-only chat writes, and preference update semantics for the turn settings.
- `memory_test.go`, `memory2_test.go`, `filechunk_test.go` — retrieval (including **`ListMemories`** excluding Summary unless `level=summary`), ZIP export/import helpers, full import count/persist coverage, and chunks.
- `memory_embedding_test.go` — stale-embedding drop on content edits (not for Summary), missing-embedding queries, the `SetMemoryEmbedding` content guard and replace, non-content patches on untrimmed legacy rows, the dialect-gated row lock, and backfill batching, per-item retry, skipping a page of bad input, and early stop.
- `memory_import_metrics_test.go` — memory import stage timings and item counts, including a failed embed stage.
- `compaction_event_test.go`, `memory_merge_test.go`, `memory_merge_fold_test.go` — SQLite harness mirrors ent FK semantics (`memory_merge_events.compaction_event_id` → `compaction_events` ON DELETE SET NULL); compaction tests cover content-addressed snapshots, merge grouping, page-size cap, and FK null-on-delete.
  `memory_merge_fold_test.go` covers the fold rewrite rule (same content, rewrite, starred) and exact fold undo, including legacy events.
  `memory_starred_test.go` covers what a merge, an undo and an agent's correction may not do to a starred memory.
  `memory_archive_test.go` covers the agent archive: the archive and its event, the Archived listing, each refusal, undo, Unarchive closing the event, undo after a user delete, and the replay lookups skipping archived memories.
  `TestAutoPin_AppliesToEveryMemoryCreationPath` covers the auto-pin rule on each creation path.
- `memory_scope_move_test.go` — scope moves: record moved not copied, source thread and embedding kept, audit row, moves across personalities and threads, the sandbox rule, ownership, and that `relatedMemoryReadable` follows each move.
- `accountbackup_test.go` — backup JSONL parsing edge cases such as large records and optional sections.
- `accountexport_test.go` — an imported memory's confidence falls back to the default when out of range; conversation export’s timestamp/ID cursor covers a batch boundary where all messages share a timestamp.
- `chat_fork_hook_test.go` — `MessageIDMap` and the `forkChatHook` (runs in the transaction, its error rolls the fork back).
- `chat_fork_test.go` — the n-1 base rule with 0/1/2/4 checkpoints and the include/exclude pivot, skipped events (no summary, superseded boundary, re-run, missing snapshot), superseded messages, tool-call copies, refusing sandboxed and pre-log threads, cross-user/cross-thread isolation, branch listing and `BranchOmitsParentHistory`.
  The fork suite adds the compaction tables (`createCompactionEventTestSchema`).
  Hand-written `chats` fixtures get the lineage columns from `ensureChatForkTestColumns` (`chat_fork_testschema_test.go`), applied by `newTestDatastore` for every suite.
- `token_crypto_test.go` — round-trip encryption.
- `user_test.go`, `scheduler_lock_test.go` — user accounts and the scheduler's advisory lock.
- `job_telemetry_test.go` — job enqueue and age-at-status labels (no double count on a repeated status), cancel-without-worker, and the backlog query feeding its gauges.
- `dbmetrics_test.go` — ent instrumentation on the sqlite harness: collections, operation names, bulk create as one sample, eager loads folded, NotFound handling, transactions.
- `agentjob_schedule_reactivate_test.go` — terminal-state → active when rescheduling with a next run.
- `year_review_test.go` — a whole year, midnight and New Year across timezones, streaks, what is left out, another account, imports, branches, sandbox privacy, and the Postgres SQL.
- `lesson_completions_test.go` — a repeated or concurrent completion keeps the first row, order, and per-account scope.
- `userpreferences_test.go` — favorites mapping plus the nil-vs-empty write rule.
  The write assertions capture the SQL Ent emits and filter to `UPDATE` statements, because "was this column written at all" is the behaviour under test and the re-read that follows names every column regardless.

## Related documentation

- [Architecture summary](../../docs/ARCHITECTURE_SUMMARY.md) — **Data layer**, **Data Access & Ent**.
- [ADR 0x036](../../docs/adr/0x036-agent-memory-archive.md) — agents archive memories (inactive, kept, restorable) with an undoable `archive` event.
