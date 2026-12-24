# ADR 0x025: Discord relay — your persona as its own Discord bot

- **Status:** Accepted (expected to change once it is in use)
- **Date:** 2026-10-05
- **Deciders:** What Iff maintainers
- **Builds on:** sandboxed threads (`Chat.context_scope`, `Chat.IsSandboxed()`), the plugin seam (`internal/plugins`) and the reply hook (`internal/replyhook`)

## Context

People want to talk to a persona from Discord: tag `@Vix` in a channel and get an answer from Vix, and ask Vix in the app to post something to a channel.

Discord has no MCP server and no outgoing webhooks: nothing calls us when a keyword or mention appears.
Hearing a channel needs a bot holding a Gateway (websocket) connection.

A Discord channel is also a public surface.
Whoever is allowed to tag the bot drives a conversation that runs on the owner's account, can draw on whatever that conversation is allowed to read, and has its replies posted where other people can read them.
So the relay must not, by default, hand strangers the owner's memories, other threads, scratchpad or tools, and what the persona learns from strangers must not be mistaken for what the owner said.

## Decision

### 1. Bring your own bot: the bot *is* the persona

- The user creates a Discord application, adds a bot, and pastes the bot token into the Integrations → Discord tab, attaching it to a persona. One bot per persona; a bot can be connected by one account only.
- On paste, the server validates the token with Discord (`GET /users/@me` for the bot user, `GET /oauth2/applications/@me` for the application id and whether the Message Content intent is on).
- The token is stored encrypted with the same AES-GCM helper as MCP tokens (`TOKEN_ENCRYPTION_SECRET`); without that secret no bot can be added. The token is never returned by the API.
- The invite link is built from the application id with View Channel, Send Messages (and in threads), Embed Links, Attach Files, Read Message History and Add Reactions.
- "Use persona's name and portrait" sets the bot's username and avatar from the persona (`PATCH /users/@me`). Discord allows about two username changes an hour, so it is an explicit action.
- Real @mentions need no privileged intent: Discord sends a bot the content of any message that mentions it. Message Content is optional and only needed for answering to the bot's name and for listening (§5).

### 2. Gateway connections run in the API server, behind a leader lock

There is one Gateway connection per bot, and with more than one API instance exactly one must hold each bot's connection, or every instance would answer every mention.

- The supervisor (`internal/discordrelay/gateway`) leads through a Postgres advisory lock on its own key, `80920032` (the agent-job scheduler uses `80920031`), overridable with `DISCORD_GATEWAY_LOCK_KEY`. Followers retry about every 5 s; the leader re-reads the active bots about every 30 s and opens, reopens (new token or intents) or closes connections to match.
- A connection Discord refuses for good is recorded on the bot instead of being redialled every 30 s: close 4004 (authentication failed) marks it `invalid_token`, and 4014 (disallowed intents, when the owner switched Message Content off in the Developer Portal after adding the bot) marks it `intent_disabled`. Both show the owner what to fix, and a new token or a refresh puts the bot back to active.
- On shutdown the leader closes its connections and releases the lock before it ends the rest of its work, so another instance takes over within one retry. A brief overlap is harmless: inbound messages are deduplicated on the Discord message id (§3).
- `DISCORD_GATEWAY_SINGLE_INSTANCE=true` skips the lock for one-process local runs (and databases without advisory locks).
- `Run(ctx, locker, source, sink)` does not depend on running inside the API server, so moving the gateway into its own process later is a deploy change, not a rewrite.

#### When the server stops, and when the next one takes over

Every deploy stops a server that may be running turns, holding tags that wait for one, and posting replies.
The three relays share what happens then (`relaykit.Stopping`, `relaykit.Recovery`).

- **A stopping server drains** (`plugins.Deps.OnShutdown`), for at most 10 s and beside the HTTP server's own shutdown, before the context its work runs on is cancelled.
  The reply of a turn that ends meanwhile is posted by this server. Turns that are still running are marked as interrupted only once the drain is over.
  - It takes no new messages, closes its connections and hands the lock over at once.
  - Posts in progress finish. A post that is given up on (Discord's rate limit outlasts the drain, say) is recorded as failed when Discord certainly has nothing, so that it can be claimed again (§4). The relay waits out Discord's rate limits itself for this: discordgo's own wait does not end when the drain does.
  - A running turn has 5 s to end. After that, the person who asked gets a notice under their message asking them to ask again. Whoever's tag was waiting behind it gets the same notice at once.
- **A new leader looks back 30 minutes** when it starts, for inbound links whose reply is neither posted nor claimed for posting, and whose author was not told.
  - If the turn's job saved its whole reply, it posts it, through the usual claim.
    The part of a reply that a failed or stopped turn keeps in the app is not an answer, and is not posted.
  - If the turn failed, or its job has shown no life for the time after which a turn counts as dead (`datastore.TurnJobStaleAfter`), it gives the notice.
    It looks again until that time has passed once, since a killed server's turn still looks alive at first.
  - A turn the owner stopped is left alone.
  - A turn that answers several tags is looked at whole. When some of its authors got the notice and others did not (it was refused, say), the others get it too, even if a reply was saved since: nobody gets both.
  - This covers a server that was killed as well as one that ran out of time.
- **One notice per person per thread**, however many of their messages went unanswered; a channel's own messages count as one thread.
  None goes to a bot, or to someone whose message was only overheard (§5).
  Taking the inbound link from `received` to `failed` is the claim to give it, so two servers never both do.
  The notice for a turn that failed by itself (§5) takes all of the turn's links, so a restart soon after is not blamed for it.
- **A turn is never run again.** Its tools may already have acted, and it would cost the owner twice. Asking again is the person's choice.
- What is still lost: after a hard kill, tags that were waiting were only in memory, so nobody is told; and a post the kill interrupted stays claimed, because Discord may have it (§4).
  A post the owner asked for (the composer toggle or the post tool) is lost when its reply finishes after the drain is over, while the HTTP server still shuts down. Its request is dropped, so that no later reply goes out in its place.
  Discord also sends nothing that was written while no server was connected. Reading the channels' history for it would need a stored mark per channel, and would find messages the relay chose to leave alone.

### 3. Data

- **`discord_bot`**: owner, persona (`personality_id`), `application_id`, `bot_user_id`, `bot_username`, encrypted `token`, `message_content`, `status` (active, invalid_token, intent_disabled, disabled), `last_error`, and a pending owner DM link (`dm_link_code_hash`, `dm_link_expires_at`, §5).
- **`discord_binding`**: a channel bound to a relay thread: bot, `chat_id`, `kind` (channel, or dm for the owner's DMs, which has no guild; at most one per bot), guild and channel ids and cached names, `inbound_enabled`, `allow_user_ids`, `deny_user_ids`, `answer_agents`, `answer_name`, `listen` with `listen_daily_checks` and the day's count (`listen_checks`, `listen_checks_day`) (§5), `allow_unrestricted` (§6), `post_without_asking` (§4), `status` (active, broken), `last_error`, `last_activity_at`. Unique on (bot, channel). A thread can have several bindings.
- **`discord_message_link`**: one row per message that crossed the boundary: the What Iff message, the binding, `direction`, the Discord message ids, and for inbound messages the author id and display name. Unique on (binding, inbound Discord message id): the dedupe key for retries and leader handover. It is also the inbound message's provenance (who said it), and the outbound delivery record.
- **`discord_pending_post`**: "post the next reply in this thread to this binding", set by the composer toggle or the `post_to_discord` tool and consumed by the reply hook. It expires after 30 minutes.

Persona and thread are plain UUID columns, so the `Personality` and `Chat` schemas stay unaware of the relay.
Deleting a persona pauses its bot and marks the bot's bindings broken, with the reason: its relay threads would otherwise be answered by the owner's default persona, under the deleted one's name.
The owner can resume the bot, so the relay also checks before every turn that the persona exists, and marks the binding broken again if it does not.
The Slack and Buzz relays do the same.
A deleted thread shows up as a broken binding at the next tag.

### 4. Output mirroring

The agent writes one reply, saved as the What Iff message as usual; the relay then also delivers it to Discord.
Nothing writes a separate "Discord version" of a reply.

| Turn | Goes to Discord |
|---|---|
| Triggered from Discord | Always, back to the channel (or Discord thread) it came from, as a reply to the triggering message |
| Typed in the app, in a relay thread | Only when the composer toggle "Post the next reply to #channel" is on (off by default, not sticky) |
| Any thread of a persona with a bot | Only when the agent calls `post_to_discord` |

- `post_to_discord(channel)` takes no text: it marks the reply being written, and the finished reply is posted as written. It is offered only when the persona's bot has an active binding, and its channels are listed in the agent's instructions, so the model cannot invent a destination. A sandboxed thread may post only to its own channel and never learns the owner's other channels.
- **Approval before a post (#618).** A post from one of the owner's other threads into a channel whose relay thread is sandboxed carries what that thread knows into a room other people read, so `post_to_discord` runs through the approval gate of ADR 0x042 there: the card names the channel (there is no text yet, the reply is written after the answer), and nothing is marked for posting until the owner approves.
  Everything else runs unasked: a thread's own channel, and a channel whose thread left the sandbox. A bound thread that cannot be read counts as sandboxed.
  A turn nobody can answer (a job, a webhook or relay run) is still offered the tool, and a call that would need approval is refused with the reason and the channel's name.
  The binding's `post_without_asking` ("Agents may post here without asking", off by default) lifts the rule for that channel, attended or not; it is about the channel, so unlike `allow_unrestricted` a move to another thread keeps it.
  An approval is for the channel as it was shown. If the channel is disconnected, broken or moved to another thread while the card waits, the tool refuses. If that happens after the answer, while the reply is still being written, the reply is not posted: a move withdraws the posts the tool marked, except for a channel with `post_without_asking` on.
  The composer toggle is the owner's own action and is never gated. Slack and Buzz share the rule and the code (`internal/agent/relay_post_approval.go`).
- The thread's Tools tab lists `post_to_discord` where the persona has a channel to post to (`GET /tools?chat_id=`), so it can be switched off per thread like any other tool.
- Posts go out as the bot through the REST API with `allowed_mentions: {"parse": [], "replied_user": true, "users": [...]}`: model output can never ping `@everyone` or roles, and pings a user only as follows.
- **Tagging by name.** The persona writes `@name`; the relay turns it into a mention when it names exactly one person whose message in that channel the persona was given in the last 7 days (a tag, or one it overheard while listening), or, where the binding has `answer_agents`, another persona's bot that would answer it there (whoever owns that bot; only its Discord username and id are used).
  At most 3 are notified per reply, the lists of §6 apply, and a name two users share tags nobody, so copying a name cannot take someone's tags.
  Only a reply written in the binding's own relay thread can tag; one posted from another thread with `post_to_discord` notifies nobody.
  The last reply the loop guard allows in an exchange tags no bot.
  The persona is told the rule and the channel's other bots, not who is there: a changing list would break the prompt cache.
- Replies are split at 2000 characters on paragraph, then line boundaries, never inside a code block; Markdown tables become code blocks. Files saved with the reply are uploaded within Discord's limits, and anything left out is named in a note.
- Only files the reply produced are posted with it. A file a tool merely fetched for the model to look at (`find_context`'s fetch mode) is marked context-only: the reply shows it in the app as a reference row sharing the original's stored object (`file_attachments.context_only`), but the relay skips those rows, so the owner's existing files are never re-published to a channel.
- Delivery is asynchronous through the reply hook, never delays or fails the turn, retries transient errors, and posts a reply to a binding at most once. A rejected token marks the bot `invalid_token`; a channel the bot can no longer post to marks the binding `broken`.
- Nothing is answered or posted while the persona's bot is paused or the binding is broken.
  This is checked again just before each post, so a pause also stops a reply already armed (composer, `post_to_discord`) or a turn already running; arming a post on such a binding is refused (409).
  A reply kept back this way stays in the app: its turn is settled, so a restart does not bring it out once the bot is resumed.
- At most once has two halves (what-iff#694). The outbound link's id is derived from the binding and the reply, so creating it is the claim: of two sends at once, only one posts. A process that is killed between the claim and the post loses that post; one that is stopped finishes or records it (§2).
  Every message carries a `nonce` with `enforce_nonce`, the same on each attempt, so when Discord took a message but its answer was lost (a timeout, a 502), sending it again returns the message already there. Discord remembers a nonce for a few minutes, longer than the retries last.
  A post that still fails gives its claim up only when Discord certainly has nothing: it answered no (a 4xx), or no connection could be opened. The link is then `failed`, and the next reply hook for that reply takes the claim in one conditional update and sends the parts not yet in `posted_message_ids`.
  After any other failure the message may be there and the nonce may be forgotten by the next hook, so the link stays `pending` with its error and nobody posts it again: here a lost reply is better than a repeat. Slack and Buzz follow the same rule.
  Nothing schedules that next hook. A new leader takes the claim too, once, for the replies its predecessor could not post (§2).
- Narration the app folds into collapsed progress notes (`preamble_commentary`: OpenAI models only) is left out, since the answer restates it and the channel would show the same reply twice (`relaykit.ReplyText`).

### 5. Inbound

- In a bound channel with `inbound_enabled`, the persona answers an @mention of the bot, or a Discord reply to one of its messages. Bots and webhooks are always ignored, including the bot itself (since [ADR 0x031](0x031-relay-turn-batching-and-loop-guard.md), other bots are answered when the binding has `answer_agents`, behind a loop guard).
- The message is saved as a user message in the relay thread as `alice (Discord, #general): text`. A reply to someone other than the bot quotes the replied-to message first. Files posted with it are fetched from Discord's CDN only (HTTPS, public addresses only, at most 5 files of 20 MB) and attached through the app's own upload path.
- The turn runs through the plugin turn starter (`plugins.Deps.Turns`, the same path as the app and the webhook user mode), metered against the bot's owner with source `discord` (`metering.TurnSource`), so a metering implementation can keep relay turns out of the owner's own chat allowance.
- One turn at a time per relay thread; up to 5 tags queue behind it (since [ADR 0x031](0x031-relay-turn-batching-and-loop-guard.md): tags that wait are answered together in one turn, up to 8), and an overflow is told so in the channel (at most once a minute per binding). While a turn runs the bot shows "typing…". A failed turn posts a neutral notice that reveals nothing about the owner's account.
- **Answering to its name** (`answer_name` on the binding, off by default, offered only for bots with Message Content): a message that names the bot as a whole word (`NamedBy`: case-folded and NFC-normalised, custom emoji ignored) starts a turn like a tag. The names are the bot's username and its nickname in that server, from the gateway's state cache, and its persona's name and last-synced username from the store, cached by the relay for five minutes, so they cost at most one database read per bot every five minutes. Only a person can start a turn by name: another bot has to tag it, so an `@name` the relay left as text (the last reply of an exchange) does not start another one. A message that is neither a tag nor names the bot is dropped before any binding lookup; one that names it looks up its binding, is answered only where `answer_name` is on (re-checked when a queued message's turn comes), and goes through every usual check. A name trigger never gets the busy notice: its author may have been talking about the bot, not to it.
- **Listening** (`listen` on the binding, off by default, offered only for bots with Message Content; added after this ADR, at Gori's request for a pre-hook "asking agents if they want to respond, so it isnt too spammy"): the persona joins a conversation without being tagged when the owner's simple background model says it has something to add.
  - An untagged message is heard only where the bot listens: each bot's listening channels are cached for a minute (`DiscordListeningChannels`), so messages elsewhere cost no read. Messages from people the binding answers (allow and deny lists, other bots only with `answer_agents`) are kept in memory per place (bound channel or Discord thread), at most 20 and none older than 30 minutes. They are saved to the relay thread (with their authors, as tags are) only when they are answered: when the persona joins, or when a tag or name in the place takes them along.
  - After a lull, one check runs: 10 s after the last message (at most 30 s after the first unchecked one) when the bot posted there in the last 10 minutes, otherwise 30 s (at most 3 minutes), with at least 2 minutes between checks. While the persona is part of the conversation there is no such gap, so it can follow up at the pace of a live chat; the daily checks are what bounds the cost. It re-reads the binding and the thread (`threadOpen`), skips a conversation a bot spoke last once the loop guard is closed, and takes one of the binding's daily checks (`listen_daily_checks`, 100 by default, at most 500, counted per UTC day by `UseDiscordListenCheck` in one conditional update).
  - The check is one call on the model chosen for the `simple` background role, the owner's or else the server's, with the role's reasoning effort (`plugins.Deps.Background`, `agent.CallSimple`). `CallSimple` refuses an account scheduled for deletion and meters the call as a plugin completion: checked against the quota and recorded with source `discord`, so each decision counts toward the owner's usage. It is given the persona's names and the conversation as `name (Discord, #channel): text`, and asked to answer JOIN or WAIT. Anything but JOIN is WAIT, and a failed call is too.
  - No check is spent, and no JOIN queued, unless this instance still holds the bot's gateway connection (`Service.Connected`): timers outlive a connection, so a paused bot, or one another instance now leads, stays quiet.
  - On JOIN the conversation is queued as one batch (`TurnQueue.EnqueueTogether`, reason `TriggerListen`; overheard messages take no room under the queue's cap, `TurnQueue.Counts`, so they never crowd out a real tag), recorded and answered like tags, with `listen` re-checked when its turn comes. On WAIT it stays as the next check's context, and it is forgotten once its messages expire, whether or not anyone speaks again. A tag (or name) in a place takes its conversation along into the tag's turn as context (`TriggerContext`), under a note saying which message addressed the persona, so the persona knows what the tag is about. A turn's files (at most 5) are those posted with messages that addressed the persona first, then those of the overheard ones, the newest first in each, so a picture posted before the tag can be asked about but older chatter never takes the room of the tag's own. A file posted without text is heard too, but starts no check of its own. Context holds only people's messages (other bots' would count toward the loop guard), and it is answered only beside a message that still addresses the persona: if that one is dropped before or during its turn (its name trigger switched off, the loop guard, a redelivered tag already answered, deleted or its tag edited out), the context goes with it, even when an earlier tag still waits: the reply answers the last message, which must be one that addressed the persona. What a queued turn answers leaves the conversation, and a check running at that moment is dropped (a per-place generation; the tag and the check take the queue under the same lock). No check runs while a turn for the place is queued or running (`TurnQueue.Busy`): its reply may answer the conversation, and a JOIN would land behind it. When that turn ends, whatever was said meanwhile gets its check, so a follow-up asked while the persona was typing is not lost.
  - The persona is told nobody tagged it (`listenNote`), and its reply is posted as an ordinary message, not a Discord reply, so it pings nobody it does not tag by name (section 4). The relay knows from the saved turn itself, which opens with that note (above any note of an edit or delete), so a regenerated or retried reply, on any instance, is posted the same way.
  - A listening turn never posts a notice, busy or failed: nobody asked the bot. The messages are the channel's, so they can try to talk the check into JOIN; the daily cap bounds what that costs.
- **The owner's DMs.** The gateway also asks for direct messages (not a privileged intent, and Discord sends a DM's content without Message Content). A DM is linked by the owner, not by a stranger: the app starts a link (`POST /api/discord/bots/{id}/dm-link`), which returns a one-time code good for ten minutes and stores only its hash; the owner sends that code to the bot in a Discord DM. A DM in a channel that is not bound is checked against the pending code, and the code is cleared by the same statement that matches it. The right code binds that DM channel (a `dm` binding) to a new relay thread, with the sender's Discord user id as its only allowed user, and the bot says it is linked. That thread is an ordinary one, not a sandbox: a channel's thread is sandboxed because other people write in it, and only the owner can write in this one, so it reads the account like any of their chats, and a `dm` binding needs no `allow_unrestricted`. What guards it is the owner's Discord account: whoever signs in there can ask the persona what the owner could. Anything else in an unbound DM is dropped without a reply, so a stranger learns nothing. In a bound DM every message is a tag, saved as `alice (Discord DM): text`; from there it is the channel path (the rest of this section, and §6), so a DM binding can break like a channel's, and the app shows that with the same remedies. Removing the binding unlinks it. A bot has at most one dm binding (a partial unique index), and no code is issued while it has one. A DM thread is never shared: no channel of any relay (Discord, Buzz or Slack) can be bound or moved to it, since it holds the owner's private conversation and owner-only instructions. The code message itself is recorded as handled in the same transaction that makes the link (`LinkDiscordDM`), so a redelivery of it starts no turn, and in a DM only what a person wrote (a message or a reply) is a tag, never Discord's system notices such as a pin. In the DM thread the persona is told it is a private DM with its owner, and memory extraction is told the speaker is the owner (`RelayPlatformForChat` names the thread "Discord DM"); what is learned there is still external (§7), as in every relay thread.
- Edits and deletes in Discord (MESSAGE_UPDATE with an edit time, MESSAGE_DELETE, MESSAGE_DELETE_BULK) never rewrite the relay thread, whose history must read the same on every turn for the prompt cache. A change to a message the relay already took (found by its inbound link), or the removal of one of the persona's posted replies (found in the outbound link's posted ids), becomes a relay note at the top of the relay chat's next turn, if the binding would still answer the edit's author. An update that repeats a message's edit time (a pin, say) is not taken for a new edit. A tag still waiting in the queue, or whose files are still downloading for its turn, is answered as it reads when that turn's prompt is fixed, or dropped when deleted or when an edit took the bot's tag out; an edit that adds the bot's tag to a message sent in the last 10 minutes, never answered, is answered like a fresh tag. Where the binding answers to its name, the name counts as the tag does in both. A message the persona only overheard (Listening) never had a tag to lose: kept for a check or waiting beside a tag, it is read as edited, and goes only when deleted. When an edit adds a tag to one still kept, the tag takes its place in the conversation. The notes and pending changes are held in memory on the gateway's instance, so a restart loses only notes not yet delivered.
- Relay turns run without the owner's time zone, so their timestamps do not reveal it. Display names are cleaned of the characters that make up the `name (Discord, #channel):` label, so a nickname cannot pose as another speaker.

### 6. Who may tag, and what a relay thread can reach

- Each binding has an allow list and a deny list of Discord user ids. An empty allow list means anyone in the channel; deny always wins.
- **A new channel relay thread is sandboxed and quiet by default** (the owner's DM thread is not, §5). When a binding is made without an existing thread, the server creates one with:
  - `context_scope` = `sandbox`: it reads only itself. It sees no memory but those created in it (and its own checkpoint summary), no other conversation, no scratchpad, no owner name, no account-wide files, jobs, skills or personas, and only the files uploaded to it; and everything it learns is saved Chat-scoped, so it never reaches the owner's account;
  - the sandbox's own defaults: `disabled_tools` holds the catalog's default-off tools (`run_subagent`, `web_search`, `fetch_page`, `generate_image`, plus any a build registers with `models.RegisterSandboxDefaultDisabledTool`), while `create_agent_job` and `move_files` are refused whatever the list says (`update_scratchpad` was refused too until sandboxes got their own scratchpad, which it now writes);
  - no MCP connectors (the app's create route attaches the user's default connectors; neither the relay nor a sandbox does).
  The owner can switch tools on, attach a connector (a public GitHub MCP for filing issues from Discord, say), or leave the sandbox, in the thread's settings. A thread cannot be sandboxed later, so a relay thread that left the sandbox stays an acknowledged binding.
- **Binding an existing thread leaves its settings alone.** A thread that is not sandboxed is refused unless the request carries `allow_unrestricted`, because anyone allowed to tag the bot would then act on the owner's whole account; the acknowledgement is stored only while the thread is not sandboxed.
- **The relay re-checks on every tag.** It reads the bound thread's current scope each time, including when a queued tag's turn comes. An unacknowledged thread that is not sandboxed drops tags, except in the owner's DMs (silently in Discord, with a warning on the binding); a thread that no longer exists marks the binding broken (`ThreadDeletedError`). Moving the binding to another thread (an update with `chat_id`, the app's **Move to another thread**) also reactivates it, as **Try again** would, since that is what the error asks for; a binding broken for any other reason (lost access to the channel) stays broken with that reason, which a new thread does not fix. Slack and Buzz bindings move the same way (#492). A tag queued for a binding that was repointed meanwhile is dropped. (A stale acknowledgement on a sandboxed thread is withdrawn too, which can only happen through repointing, since a thread cannot enter a sandbox later.)
- **Relay threads are walled off from each other by the sandbox itself.** A sandboxed chat reads only itself, so one server's channel is not readable from another server's relay thread, and a relay thread's external memories (§7) are not retrievable from any other chat's sandbox. The relay adds no separate rule for this.
- **`post_to_discord` in a relay thread** (any bound thread, sandboxed or not) or in any sandboxed chat reaches only that thread's own channel(s), and never learns the names of the owner's other channels. The channel list is given to the model only when the tool is available in the thread.

### 7. What is learned in a relay thread is external

A memory written from a relay thread (any thread bound to a channel, sandboxed or not: the sandbox decides what the thread reads, not who talks in it) records **provenance** `external` and, where known, the **speaker** and the relay **platform** (Discord, Buzz or Slack) it came from (`Memory.provenance`, `Memory.source_speaker`, `Memory.source_platform`).

- Every write path does it: `create_memory` (an optional `speaker` argument, defaulting to the author of the message being answered), checkpoint extraction (in such threads extraction uses a schema variant with a `speaker` per memory and is told that the speakers are people on that platform labelled by name, not the account owner), merges and links, and the thread's checkpoint summary.
- Scope is chosen as in any chat; in a sandboxed relay thread it is always Chat, so what the persona learns stays in that thread. Provenance does not gate reads (the sandbox does); it records trust, and matters wherever an external memory can still be read: the memory manager, and the owner's chats when an unsandboxed thread was bound.
- Wherever an external memory is shown to the model (prefetch, `find_context`, summaries), it carries `source=external(unverified; said by <name> on <platform>, not by the user)`. A memory saved before the platform was recorded (#491) says "in a connected channel" instead, and so does one from a thread bound on more than one platform, where a memory can't be pinned to the right one. A summary records the platform when it first becomes external, and loses it once the thread is bound on another. Display names are cleaned, and the platform kept to the known names, so neither can break out of that note.
- A fold is external when any member is, and keeps a speaker, or a platform, only when every member names the same one. Undo restores the survivor's provenance unless the owner relabelled it since.
- The memory manager shows an **External** badge with the speaker and filters by source; the owner can set a memory back to `user` to confirm it. Export and import carry these fields.

### 8. Configuration and surfaces

- On by default; `DISCORD_RELAY_ENABLED=false` (or `0`, `off`) switches it off, and then `/api/discord` is not routed. The web app asks once whether the relay is available and hides the Integrations tab, the Jobs-tab relay threads and the composer toggle when it is not.
- Routes (authenticated): `/api/discord/bots`, `/bots/{id}` (update, remove), `/bots/{id}/sync-profile`, `/bots/{id}/guilds`, `/bots/{id}/guilds/{guildId}/channels`, `/bindings`, `/bindings/{id}`, `/chats/{chatId}`, `/chats/{chatId}/pending/{bindingId}`. Everything is owner-scoped; another account's bot, binding or thread is a 404.
- Web app: the Integrations → Discord tab; relay threads next to agent-job threads in the Thread Manager's Jobs tab (through `ThreadAutomationSource`); the composer toggle above the composer in a relay thread.

## Consequences

- A persona can live in Discord without the owner wiring anything beyond a bot token, and a stranger's tag reaches only the thread's own conversation.
- The relay adds a websocket per bot to one API instance. At larger scale, per-bot lock keys would spread bots across instances without changing the supervisor's interface.
- A sandboxed relay thread does not teach the persona anything outside itself: what it learns is Chat-scoped to that thread. That is the safe default, and it also means a persona gets no cross-thread memory of Discord. The owner can switch the sandbox off for a thread (and acknowledge the binding), after which its memories follow the ordinary rules: User-scoped external memories reach the owner's other chats with the provenance note and the External filter as the mitigation, not a wall.
- The relay thread cannot read its persona's documents or the owner's files; only what is uploaded to it. Giving a relay thread chosen reference material needs a way to bring data into a sandbox on purpose, which does not exist yet.
- `post_to_discord` is offered in the owner's ordinary chats of a persona with a bot. A prompt injection there (a fetched page, a tool result, an external memory) could ask the model to post a reply publicly. Posting is limited to the persona's bound channels, posts nothing but the reply and the files it produced, and pings nobody. A post into a sandboxed channel also needs the owner's approval unless they turned that off for the channel (§4).

## Not done yet

- A way to move data into or out of a sandbox on purpose: reference documents or chosen memories in, vetted learnings out. The sandbox is deliberately all-or-nothing today, so a persona has no scratchpad or cross-thread memory in a relay thread; how compartmentalization should work beyond that is an open design question.
- Slash commands, channel-history context, DMs from anyone but the owner (each with its own sandboxed thread), an hourly trigger cap per binding, a shared "quick start" bot, and running the gateway as its own service.
- A message-footer outlet showing "via Discord · alice" and "Posted to #general" (the data is in `discord_message_link` and `GET /api/discord/chats/{chatId}`).
