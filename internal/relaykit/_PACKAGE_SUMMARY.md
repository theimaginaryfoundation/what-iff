# Package: `internal/relaykit`

## Role

The machinery the chat relays share: the Discord relay (ADR 0x025), the Buzz relay (ADR 0x028) and the Slack relay (ADR 0x032).
How they pace turns (batching, the agent loop guard) is ADR 0x031.
Each relay keeps its own storage, wire format and trigger rules; what is the same for both lives here, so it is written and fixed once.

## Responsibilities

- **`TurnQueue`:** one inbound turn at a time per relay thread, batching what arrives meanwhile.
  An idle thread's first message runs at once, alone.
  Messages that arrive while a turn runs wait in one batch per place (`Place`: where the reply goes), held for a short gather window, and each batch runs as one turn.
  At most `Max` messages wait per thread (`DefaultBatchMax`, 8); `Enqueue` refuses the rest.
  `EnqueueTogether` adds several messages of one place as one group (run together on an idle thread), for a relay that answers a whole conversation in one turn (Discord's listening).
  `Counts` marks the items that take room under `Max` (overheard context never crowds out a real tag), and `Busy` tells whether a turn for a place is waiting or running.
  `Close` refuses further messages and gives back the ones still waiting.
  A thread's worker starts on first use and retires once idle; `Active` tells whether a relay turn is running in a thread.
- **`LoopGuard`, `Policy`, `BatchPrompt`:** the agent-to-agent loop guard and the batch prompt.
  `Depth` gives a message its agent depth from the binding's previous one (0 for a person, 1 for an agent that was answering a person: `AgentForPerson`), `Allows` caps it (`DefaultAgentMaxDepth`, 3), `Hint` is the wrap-up note near the cap, and `TakeAgentTurn` rate-limits agent-started turns per binding (`DefaultAgentTurnsPerHour`, 20).
  `Batch` runs all of that over a batch, oldest first, so every relay applies it the same way.
  `PolicyFromEnv` reads `RELAY_BATCH_MAX`, `RELAY_AGENT_MAX_DEPTH` and `RELAY_AGENT_TURNS_PER_HOUR`.
  `BatchPrompt` joins a batch's relayed lines under a note that they get one reply.
- **`Clock`:** the time source of the queue and the guard (`RealClock`), so tests use a fake one.
- **`Replies`:** matches finished replies (the reply hook) with the inbound turns waiting for them.
  It remembers a release that came before its waiter, and keeps a reply whose inbound link is not attached yet (an orphan) until the relay can post it.
  `Answer` and `Leave` settle whether a turn's message gets its reply or the restart notice, never both.
- **`LogUnreadBinding`:** logs a reply that was not posted because its channel's connection could not be read; one the owner removed is not logged.
- **`Recover`, `Go` (`goroutines.go`):** a panic while handling what someone posted is logged and ends that piece of work only, not the server.
  Every goroutine that handles events uses them, and `TurnQueue` does for each turn.
  `Slots` bounds how many run at once and makes the caller wait for a free one.
- **`Throttle`:** at most one action per key per interval (the "busy" notice).
- **`Stopping` (`stopping.go`):** a relay's orderly end when its server stops (ADR 0x025 §2).
  `Begin` counts a turn or post, and `Drain` waits for them: `Cut` tells running turns to end after `Grace`, and what still runs near the deadline has its context cancelled in time to record how it ended (`RecordContext`).
  `Told` gives each person one restart notice per thread, under their newest message there: `TurnQueue.Left` lets a relay name the waiting one (`Expect`) before a running turn is cut off.
  A message given back because its notice was refused is taken once another one arrives.
  One that comes up while a notice is on its way counts as told only once that notice arrives.
  One that a newer message's notice covers is taken when that notice arrives, even if its own turn has ended by then.
- **`Recovery[L]` (`recovery.go`):** what a new leader does about the recent messages an ended server left without an answer: post the reply that was saved, or tell the person to ask again.
  Once anyone in a turn was told, the rest are told too rather than sent the reply.
- **`Supervisor[T]`:** one long-lived connection per target while holding a leader lock; it re-lists targets, reconnects on a changed fingerprint, and closes everything and releases the lock when it stops leading.
  `Kick` makes the leader reconcile now (after the owner bound a channel, say).
  `OnLead` runs beside the connections while it leads, and `Stop` ends it for good.
  `AdvisoryLocker` (the datastore's Postgres advisory lock, a key per relay) and `SingleInstanceLocker`; `LockerFromEnv` picks one from a relay's `<gateway>_LOCK_KEY` and `<gateway>_SINGLE_INSTANCE`.
- **`ThreadOpen`, `Gate`:** the fail-closed check that a bound thread may be driven from outside (sandboxed, or acknowledged by the owner) and that the persona still exists, keeping the binding's record honest (deleted thread or persona, stale acknowledgement, paused warning).
- **`LoadReplyFiles`, `SkippedNote`:** the files a reply produced, within a platform's limits, never the context-only ones, and the note naming those left out.
- **`ReplyText`:** the text of a reply to post: all of it, less vendor-labelled narration that the app folds away as progress notes (the rule matches `foldedNarrationIndex` in the web app).
- **`NeverSent`, `Unconfirmed` (`posting.go`):** whether a failed request ever left, and the mark (`models.ErrPostUnconfirmed`) on a failed post the other service may have taken.
- **`SplitText`, `TablesToCodeBlocks`, `CodeBlock`:** a reply split into messages of a platform's length (Discord 2000, Slack 4000) on paragraphs, then lines, with a split code block closed and reopened (with its backticks and a short language tag only, `fenceOpening`, so a very long opening line cannot leave a part no room and stall the split), and Markdown tables turned into code blocks.
  `CodeBlock` follows a text's fences line by line for everything that must leave code alone: code on one line between fences opens no block, and a fence shorter than the opening one does not close it.
- **`PublicOnlyControl`, `IsPublicIP`:** the `net.Dialer` hook that refuses non-public addresses after DNS on every connection.
  Both are `internal/netguard`'s, which remote sync uses too; the hook here only names the relay in its error.
- **`SpeakerLabel`, `MessageBody`, `Allowed`, `SleepCtx`:** speaker names cleaned so they cannot forge the `name (Platform, #channel):` label, and message text whose further lines are marked `│ ` so a line cannot pose as another speaker's turn (`ContinuationNote` tells the persona); allow and deny lists where deny wins.

## Key types and entry points

- `EnvFlag`, `LockerFromEnv`, `Stopping`, `RecordContext`, `Told`, `Recovery`, `RecoveryTiming`, `SavedReply`.
- `TurnQueue`, `LoopGuard`, `LastInbound`, `Policy`, `PolicyFromEnv`, `BatchPrompt`, `Clock`, `Replies`, `Throttle`, `Supervisor`, `Lock`, `Locker`, `Conn`, `AdvisoryLocker`, `SingleInstanceLocker`, `PublicOnlyControl`, `IsPublicIP`, `SpeakerLabel`, `MessageBody`, `ContinuationNote`, `Allowed`, `SleepCtx`, `ReplyText`, `NeverSent`, `Unconfirmed`, `LoadReplyFiles`, `SkippedNote`, `SplitText`, `TablesToCodeBlocks`, `CodeBlock`.

## Dependencies

- **Inbound:** `internal/discordrelay` (and its `gateway`), `internal/buzzrelay`, `internal/buzzplugin`, `internal/slackrelay`, `internal/slackplugin`.
- **Outbound:** `internal/datastore` (`TryAcquireSchedulerLeaderLock`, `TurnJobStaleAfter`), `internal/netguard`, `internal/replyhook` (`Event`), `zap`.

## Non-obvious decisions

- **Generic, not interface-based.**
  The supervisor and queue take the relay's own types (`Supervisor[gateway.Bot]`, `Supervisor[models.SlackAppCredentials]`, `TurnQueue[inboundWork]`), so each relay keeps its existing structs and tests.
- **Enqueue is race-free:** an item is added under the lock the idle worker takes before retiring, so it can never land in a thread whose worker just exited.
- **Overflow is dropped, not rolled over:** past `Max` the relay posts its throttled busy notice (never to an agent), which keeps memory bounded and the channel quiet.
- **The loop guard keeps no depth of its own:** the relays persist each message's depth on its inbound link and hand the newest back (`LastInbound`), so a restart does not reset a loop.
  In memory are only the hourly rate limit and when each binding last dropped an agent (`effective`), which keeps the chain closed while a dropped agent keeps posting, since dropped messages are not recorded.
  `Closed` lets a relay drop an agent past the cap before queueing it; `Saturated` stands in for a previous message that could not be read, so a failed read drops agents rather than restarting a chain.
- **Stopping cancels nothing at first.**
  `Supervisor.Stop` closes the connections and hands the lock over but leaves the context of what they delivered alone, so running turns and posts end through `Stopping` instead.
- **Recovery leaves a turn alone while it shows life**, since the server that ran it may still be draining; it also ignores messages newer than its own start, which this server is answering.
  A panic over one turn is logged, and the others are still looked at.
- **An agents-only batch counts as its deepest message** (`Batch`'s `turnDepth`), so the wrap-up hint counts from where the chain will stand after the turn.

## Testing

- The relays built on this package run whole messages through a real server in the connector rig (`internal/connectorrig`, `docs/connector-rig.md`).
- `relaykit_test.go` covers serialisation and the queue bound, batching by place and the gather window (fake clock), the loop guard's depths, hints, batches and rate limit, the batch prompt, the env policy, early releases and orphans, the throttle, labels and lists, the address guard, reconciling on fingerprints, and the splitter's limit (Discord's `format_test.go` covers its rules).
- `restart_test.go` covers closing a queue, stopping the supervisor, draining, the restart notice's once-only rule, and what recovery does with each way a turn can end.
