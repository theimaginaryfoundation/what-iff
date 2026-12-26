# Package: `internal/discordrelay/gateway`

## Role

Holds one Discord Gateway (websocket) connection per active bot, on exactly one process at a time.

## Responsibilities

- **`Supervisor.Run`:** the Discord face of `relaykit.Supervisor` (shared with the Buzz and Slack gateways): while it holds the leader lock, reconciles the open connections with `BotSource.ActiveBots` about every 30 s (open new bots, reopen on a new token or intents, close removed ones); followers retry the lock about every 5 s.
  `Kick` makes the leader do so now, after the owner changed a bot.
  On shutdown (`Stop`) or a lost lock it closes every connection and releases the lock; `OnLead` runs while it leads.
- **Refused connections:** a Gateway close Discord repeats on every retry is recorded on the bot through `Supervisor.Status` (`SetDiscordBotStatus`).
  Close 4004 (authentication failed) marks it `invalid_token` and 4014 (disallowed intents: Message Content switched off in the Developer Portal) marks it `intent_disabled`, each with the reason the owner is shown.
  Either takes the bot off the active list, so it is not redialled every reconcile; other dial errors leave it active for the next one.
- **`DiscordgoDialer`:** opens a discordgo session with the guild, guild-message and direct-message intents (plus Message Content when the application has it) and converts each `MESSAGE_CREATE` with `ToInbound`, resolving a Discord thread to its parent channel, marking a message with no server as a DM (`DirectMessage`), and carrying the bound channel's current name and the bot's own names (username, server nickname; `BotNames`) from the state cache.
  Its optional `setup` functions adjust each session before it opens (tests point it at a stand-in for Discord).
  A closed session stays closed (`closableSession`): discordgo's own reconnect, which a late heartbeat or an outage can leave running, is refused, so a paused or removed bot does not come back.
  A renamed bot (`USER_UPDATE`) replaces the user in the state cache (`recordBotUser`), which discordgo does not do itself, so its old username stops matching the name trigger without a reconnect.
  A renamed channel (`CHANNEL_UPDATE`, not threads) goes to `Sink.ChannelRenamed` (ADR 0x031), and each server's channels at connect (`GUILD_CREATE`, mapped by `GuildChannelNames`) to `Sink.ChannelsSeen`, so renames made while no connection was open are picked up (what-iff#353).
  An edit (`MESSAGE_UPDATE` with an edit time; updates that only add a link preview have none) goes to `Sink.HandleEdit`, and deletes (`MESSAGE_DELETE`, `MESSAGE_DELETE_BULK`, mapped by `ToDeleted` with the thread's parent) to `Sink.HandleDelete`.
- **`Handlers`:** a connection's callbacks (`Message`, `Edited`, `Deleted`, `ChannelRenamed`, `ChannelsSeen`), which the `Dialer` receives.
  `Bot` carries its `OwnerID` so the sink can read the owner's bindings.
- **Lockers:** `AdvisoryLocker` (the datastore's Postgres advisory lock, key `DefaultLockKey` = 80920032) and `SingleInstanceLocker` (always leads; one process only), both aliases of `relaykit`'s.

## Dependencies

- **Inbound:** `internal/discordplugin`.
- **Outbound:** `internal/discordrelay` (`InboundMessage`, the refusal sentinels and reasons), `internal/models` (bot statuses), `internal/relaykit` (supervisor, lockers), `github.com/bwmarrin/discordgo`, `zap`.

## Non-obvious decisions

- **Nothing here depends on running in the API server.**
  `Run` takes a locker, a bot source and a sink, so the gateway can move to its own process without changes.
- **Handover overlap is harmless** because inbound messages are deduplicated on the Discord message id in storage.
- **A token revoked mid-session is not caught here.**
  discordgo reconnects a dropped session itself (`ShouldReconnectOnError`, needed for Discord's routine reconnect requests) and does not report why its retries fail.
  The bot is marked on its next dial (a restart or a leader change), or when a reply gets a 401.

## Testing

- `supervisor_test.go` uses fake lockers, sources and dialers to cover leading, reconciling, reconnecting on a changed fingerprint, stepping down, events reaching the sink, and `ToInbound` (including the channel name from a state cache).
- `refusal_test.go` covers classifying the Gateway close codes and recording refused bots while leaving transient failures alone.
