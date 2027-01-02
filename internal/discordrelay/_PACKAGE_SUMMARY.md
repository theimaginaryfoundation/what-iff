# Package: `internal/discordrelay`

## Role

The Discord relay's logic: turns tags in a bound Discord channel into turns in its relay thread, and posts finished replies back out (ADR 0x025).
It talks to Discord through a small `Discord` interface (REST via discordgo), and to storage through `Store`, so it is tested without either.

## Responsibilities

- **Inbound (`Service.HandleInbound`):** decides whether a message tags the bot (`Triggered`: an @mention, a reply to one of its messages, or any message in a DM; webhooks and the bot itself never), or is a person's message naming it where the binding has `answer_name` (`NamedBy`: the bot's username, server nickname, or persona's name or synced username as a whole word, case-folded, in the author's own words: not in a custom emoji, web address, code or quoted line; a message that is neither is dropped before the binding is looked up, and the stored names are cached for five minutes by `storedNames`, so at most one read per bot every five minutes), answers other bots only when the binding has `answer_agents`, applies the binding's allow and deny lists (`Allowed`), and re-checks the bound thread before every tag (`threadOpen`).
  The first tag of an idle relay thread starts a turn at once; tags that arrive while it runs wait as one batch per Discord channel or thread (`relaykit.TurnQueue`, `Policy.BatchMax`) and are answered in one turn (ADR 0x031).
  Each tag is recorded once (`RecordInboundDiscordMessage`, the dedupe key) with its agent depth, and the turn starts through `plugins.TurnStarter` with the text `name (Discord, #channel): text` (`PromptText`: the bot's mention removed, line breaks kept, further lines marked by `relaykit.MessageBody`), a batch under a relay note (`relaykit.BatchPrompt`).
- **Listening (`listen.go`):** where a binding has `listen`, an untagged message from someone the binding answers is heard (`hear`): the bot's listening channels are cached for a minute (`botCache`, shared with the names), so messages elsewhere cost no read.
  Heard messages are kept in memory per place (at most 20, none older than `ListenTiming.Keep`), saved to the relay thread only when answered (a JOIN, or a tag or name that takes them along).
  After a lull (`ListenTiming`: shorter when the bot posted there recently), `checkListen` re-checks the binding and thread, takes one of the day's checks (`UseDiscordListenCheck`) and asks the owner's simple background model (`plugins.BackgroundCaller`) JOIN or WAIT.
  `ListenDecisionCall` builds that request, for the live check and for `cmd/prompt-evals`.
  On JOIN the conversation runs as one batch (`TurnQueue.EnqueueTogether`, `TriggerListen`); on WAIT it stays as the next check's context.
  A tag or name in the place takes its conversation along into the tag's turn as context (`heardIn`, `TriggerContext`, `listenTagNote`), people's messages only, dropped with it if the addressing message no longer qualifies, is not recorded when the turn runs, or is withdrawn in Discord while it waits (even behind an earlier tag, so the reply never answers an overheard message).
  A turn's files (`MaxInboundAttachments`) go to messages that addressed the persona first, then to the overheard ones, the newest first in each (`runInbound`); a file posted without text is heard, but starts no check of its own.
  No check is spent unless this instance still holds the bot's connection (`Service.Connected`).
  A queued turn removes what it answers (`answeredIn`) and drops a check running there (a per-place generation), no check runs while the place's turn is queued or running (`TurnQueue.Busy`, re-armed by `placeDone` when it ends), and a place with nothing kept is removed once its messages expire.
  Overheard messages take no room under the queue's cap (`TurnQueue.Counts`).
  A listening turn opens with `listenNote`, above any note of an edit or delete, its reply is posted as an ordinary message rather than a Discord reply (read from the saved turn, so regenerations keep it), and it never gets a notice.
- **Batched turns (`inbound.go`):** `runInbound` re-checks the binding, records each tag, builds the prompt and waits for the reply.
- **Loop guard (`guardBatch`):** gives each tag its agent depth from the binding's newest inbound link (`LastInboundDiscordLink`) and who sent it (`InboundMessage.sender`: a bot replying to a person starts a new exchange), drops bot tags past the cap, adds the wrap-up note near it, and rate-limits bot-started turns (`relaykit.LoopGuard`).
  A bot tag past the cap is dropped before it is queued (`LoopGuard.Closed`), and a failed read of the previous link counts as the chain at its cap (`lastInbound`).
- **Channel renames (`channel_names.go`, what-iff#353):** bindings are keyed by channel ID; the stored name is only what the app shows and `post_to_discord` offers.
  A tag carries the bound channel's current name from the gateway's cache (`InboundMessage.BindingChannelName`), and `ChannelRenamed` (called by the gateway on `CHANNEL_UPDATE`, too) records it on the binding (`RenameDiscordChannel`).
  `ChannelsSeen` (the gateway's `GUILD_CREATE` at every connect) and `SyncChannelNames` (the app's channel listing) record the names of every bound channel from a server's full channel list, writing only those that changed, so a rename missed while disconnected does not wait for the next tag.
- **The owner's DMs (`direct_messages.go`):** a DM in a channel with no binding goes to `linkDirectMessage`, which redeems the bot's pending link code (`RedeemDiscordDMLink`).
  The right code binds that DM channel (a `dm` binding) to a new relay thread (`DMThreadName`) with the sender as its only allowed user, recording the code message in the same transaction (`LinkDiscordDM`), and posts `NoticeDMLinked`; anything else is dropped without a reply, and a store error other than a wrong code is logged.
  The DM thread is not sandboxed (only the owner can write there), and a `dm` binding needs no acknowledgement for it (`threadOpen`).
  A bound DM is an ordinary binding from then on, its messages saved as `name (Discord DM): text`.
- **Edits and deletes (`edits.go`):** `HandleEdit` and `HandleDelete` (the gateway's `MESSAGE_UPDATE`, `MESSAGE_DELETE` and `MESSAGE_DELETE_BULK`) never rewrite the relay thread.
  An edit or delete of a message the relay took (`FindInboundDiscordLinkByMessage`), or a deleted part of a posted reply (`FindOutboundDiscordLinkByPosted`), becomes a relay note at the top of the relay chat's next turn (`withNotes`).
  Notes are kept by chat, and name the bound channel; a link whose message is in another chat (the binding was pointed elsewhere, `ChatMessageInChat`) gives none.
  An edit is noted only when the binding would still answer its author (allow and deny lists, Answer other bots), and nothing is noted while inbound is off.
  When Discord leaves the author out of an update, the message's stored author (`DiscordMessageLink`) is checked; an edit adding a tag to a message never taken is then not answered.
  A newer note about the same message replaces the older one, and the parts of a split reply give one note.
  An update that repeats a message's edit time (a pin, say) or comes behind a newer edit is no edit (`editState.newEdit`, per bot, kept for 24 hours), and an edit handled after the message's delete is not told.
  A tag still waiting in the queue is answered as it now reads (`editState.seal`), or dropped when deleted or when an edit took the bot's tag out (a reply whose author the update leaves out still counts as tagged, since Discord can't change what a message replies to), and an edit that adds the bot's tag to a message sent in the last 10 minutes, never answered, goes through `HandleInbound`.
  A message only overheard while listening never had a tag to lose: one kept in its place's conversation is changed there (`changeHeard`), and one waiting in the queue is marked (`markOverheard`), so an edit without a tag never drops it.
  A tag added by an edit goes without the copy overheard before it, which would be recorded in its place.
  Where the binding has `answer_name`, naming the bot counts as tagging it in both (`Service.trigger`, which `HandleInbound` uses too).
- **Attachments in (`attachments_in.go`):** fetches files posted with a tag (a batched turn shares one per-message budget) from Discord's CDN only (`CDNFetcher`: HTTPS, an allow-listed host, public addresses checked after DNS on every connection) and saves them through `plugins.AttachmentIngester`.
  The budget counts downloads tried, so failures cannot hold a thread's queue.
- **Outbound (`Service.OnReply`, the reply hook):** posts a reply back to where the tag came from, and to any binding a composer toggle or `post_to_discord` armed (`ConsumeDiscordPendingPosts`); at most once per message and binding, with retries for transient errors.
  Whoever creates the outbound link sends the reply (`StartOutboundDiscordLink` is the claim), and every part carries the same `nonce` on each attempt with `enforce_nonce` (`postNonce`), so a part whose answer was lost is not posted twice.
  A failed post that certainly left nothing in Discord (`notTaken`) can be claimed by a later hook, which sends the missing parts; one that may have been taken stays claimed (`relaykit.Unconfirmed`).
  Narration the app folds away is left out (`relaykit.ReplyText`).
  Nothing is answered or posted while the bot is paused or the binding broken: `HandleInbound`, `runInbound`, `post`, the failure notices and the typing indicator check `DiscordBindingTarget.Live`, so a pause also stops queued tags, a running turn's reply and an armed post.
- **Restarts (`restart.go`, ADR 0x025 §2):** `Drain` ends the relay's work when the server stops: posts in progress finish, and whoever's turn was cut off or whose tag was waiting gets `NoticeRestarted` once per thread, never a bot.
  `Recover` runs when an instance starts leading: it posts the replies an ended server saved but did not post, and gives the notice for turns that ended without one.
  `sendMessage` waits out Discord's rate limits itself, since discordgo's wait does not end with its context and would outlast the drain.
  Someone whose message was only overheard is not told: the saved turn's note says whether the persona joined by itself or was tagged (`askersOfTurn`).
- **Formatting (`SplitForDiscord`):** 2000-character parts on paragraph and line boundaries, never splitting a code block without closing and reopening it; Markdown tables become code blocks.
  The splitter is `relaykit.SplitText`, shared with the Slack relay.
- **Tagging (`mentions.go`):** turns `@name` in a reply from the binding's own relay thread into a Discord mention (`resolveMentions`), for the people who spoke to the persona there in the last 7 days (`RecentDiscordSpeakers`) and, where the binding answers bots, the other personas' bots that would answer it (`DiscordPeerBots`).
  It runs on the parts after `SplitForDiscord`, so who may be tagged never moves a cut: a later claim finishes a half-sent reply by counting its parts.
  `roster` marks who must stay plain text: the author being replied to, anyone the binding's lists exclude, and bots in the last reply the loop guard allows.
- **New relay thread defaults:** a server-created channel relay thread is a sandbox (`models.ContextScopeSandbox`), and the sandbox brings its own defaults (`models.SandboxDefaultDisabledTools`, applied by `datastore.CreateChat`); the relay keeps no list of its own.
  `RegisterRelayThreadDisabledTool` forwards to `models.RegisterSandboxDefaultDisabledTool` for builds that already call it from an `init()`.
- **Metering:** the relay's turns carry `Source: "discord"` (`TurnSource`, `plugins.UserTurn.Source`), so a metering implementation can keep them out of the owner's own chat allowance.

## Key types and entry points

- `Service` (`HandleInbound`, `HandleEdit`, `HandleDelete`, `OnReply`; with `Background` and `Listening`), `ListenTiming`, `InboundMessage` (with `DirectMessage` and `BotNames`), `DeletedMessages`, `Triggered`, `NamedBy`, `TriggerListen`, `Allowed`, `PromptText`, `SplitForDiscord`.
- `Discord` and `REST` (`NewREST`; `Client` sends its requests through another HTTP client, for tests), `InviteURL`, `ErrInvalidToken`, `ErrNoAccess`.
- `RegisterRelayThreadDisabledTool` (forwarding), `TurnSource`, `ThreadDeletedError`.
- Subpackage `gateway`: the Gateway connections (see its summary).

## Dependencies

- **Inbound:** `internal/discordplugin` builds the `Service` and wires it to the gateway and the reply hook.
- **Outbound:** `internal/models`, `internal/plugins` (turn starter, attachment ingester, background caller), `internal/replyhook` (`Event`), `internal/relaykit` (turn queue, reply bookkeeping, busy throttle, speaker labels, allow lists, public-address guard), `internal/agent/tools` (tool names for the defaults), `github.com/bwmarrin/discordgo`, `zap`.

## Non-obvious decisions

- **Fail closed on the thread.**
  The bound thread's current sandbox flag is read on every tag and again when a queued tag is run (then against the binding as it is now: a tag for a binding repointed meanwhile is dropped).
  A thread that is not sandboxed and has no owner acknowledgement (`RelayThreadOpenWithoutAcknowledgement`) drops tags and records `UnrestrictedWarning` on the binding (nothing is posted to Discord); a sandboxed thread withdraws a stale acknowledgement.
- **No owner details in relay turns:** turns start without the owner's time zone, and display names are cleaned (`speakerLabel`) so a nickname cannot forge the `name (Discord, #channel):` label.
- **A reply can beat its inbound link.**
  The turn starter returns after the turn starts, so the link is attached late; a reply that finds no link while a relay turn runs in its thread is kept (`keepOrphan`) and posted once the link is attached.
  A waiting tag also stops waiting when its job completes, so the queue never stalls on a lost hook.
- **One reply per batch.**
  Every tag of a batch gets its own inbound link, all attached to the turn's one saved message (newest first, so a reply finishing mid-attach finds the newest); the reply goes to the newest tag (`FindInboundDiscordLink` returns it) and pings only its author.
- **Nothing is posted to a bot:** no busy or failure notice, and nothing past the loop guard's cap, since a bot would answer it.
- **Queues are race-free:** a tag is enqueued under the lock the idle worker takes before retiring (`relaykit.TurnQueue`), and tuning defaults are set once.
  The queue, the reply bookkeeping (`relaykit.Replies`) and the busy throttle are shared with the Buzz relay; the thin unexported wrappers (`enqueue`, `setWaiter`, `release`, `keepOrphan`, `takeOrphan`) keep this package's tests and call sites unchanged.
- **Pings are an allow-list.**
  Every post sets `allowed_mentions` to parse nothing: only the replied-to user and the ids `resolveMentions` returned (at most `models.DiscordMaxMentions`) are notified.
  A bot is never replied to, as a reply always tags it: it hears the answer only when the persona tags it back, so two personas can stop.
  Each is mentioned once, so a reply split into parts does not tag a bot twice, and a reply posted from another thread notifies nobody but keeps its text.
- **Neutral notices.** A failed turn or a full queue posts `NoticeFailed` or `NoticeBusy`, which reveal nothing about the owner's account.
- **Edits become notes, not rewrites.**
  The relay thread's history must read the same on every turn (the prompt cache), and the persona's later replies must still match what they answered, so a change is told, not applied.
  One lock orders a change against the moment a turn fixes its prompt, after its files are downloaded (`editState.remember` and `seal`, which also takes the chat's notes), so an edit or delete reaches either that turn or a note, never neither and never both.
  A note is checked again under the lock when added, after the lookups that found it (`addNote`): an edit is dropped when the message was deleted or edited again since, and any note when a turn read the change itself or did not start.
  A turn that fails to start marks its tags failed and drops notes about them (`unseal`), and tags dropped before a turn fixes its prompt are forgotten, so an edit or redelivery can queue them again.
  A tag deleted before its files are downloaded has them skipped; one deleted during the download leaves the files saved in the owner's account, unused.
  Queued tags and changes are remembered per bot, so two bots bound in one channel each answer a tag moved from one to the other, and a bot without the Message Content intent (which sees an edit that does not mention it as empty) cannot blank the other bot's text.
  A tag is marked as queued in the same step that checks it was not, so a create and an edit handled at once do not queue it twice.
  Notes and pending changes are in memory on the gateway's instance (at most 20 notes per relay chat, changes for 30 minutes, or for as long as their tag waits in the queue): a restart loses only notes not yet delivered.
- **A reply can finish before its waiter registers** (the turn starter returns after the job starts), so `release` remembers early replies for the turn timeout.

## Testing

- `post_once_test.go` posts through the real `REST` client to a stand-in for Discord that takes a message and loses the answer (what-iff#694), and races two sends of one reply.
- `post_again_test.go` fails posts in ways that did and did not leave a message, then runs the hook again.
- `restart_test.go` covers who is told when the server stops and by the next leader, among tags, bots and overheard talk, and what a stopping server does with a tag, a turn or a post at each point.
- `service_test.go` drives the whole flow against fake `Store`, `Discord` and turn starter; `edits_test.go` covers edits and deletes, and `mentions_test.go` tagging (two personas tagging each other until the guard stops them, too), through the same fakes; `format_test.go`, `trigger_test.go`, `attachments_in_test.go` (including the address checks) and `thread_defaults_test.go` cover the pure parts.
  The DM tests in `service_test.go` cover linking, strangers and unlinked DMs, and a link that cannot be saved.
