# Package: `internal/discordplugin`

## Role

Wires the Discord relay into the API server through the plugin seam: the `/api/discord` routes, the reply hook, and the gateway supervisor (ADR 0x025).
Linked by a blank import in `cmd/api-server/plugins.go`.

## Responsibilities

- **`init`:** registers the reply hook (which does nothing until the plugin is applied) and the plugin.
- **`apply`:** reads `DISCORD_RELAY_ENABLED` (off for `false`, `0` or `off`; read here rather than at init so a value from `.env` counts), mounts the routes on the authenticated router, builds the `discordrelay.Service` with the turn policy from the environment (`relaykit.PolicyFromEnv`, ADR 0x031), and starts the gateway supervisor on the server's lifecycle context.
  The supervisor runs the service's `Recover` when it starts leading, and the server's shutdown runs its `Drain` (`plugins.Deps.OnShutdown`), which stops the supervisor.
  The gateway sink forwards messages, channel renames (`ChannelRenamed`) and each server's channels at connect (`ChannelsSeen`) to the service, the last two run off the event goroutine.
  Listing a server's channels (`listChannels`) also records the current names of the bot's bound channels among them (`discordrelay.SyncChannelNames`, what-iff#353).
- **`Handler` (`handlers.go`):** bots (add with token validation, update, pause, remove, sync profile, start an owner DM link with `/bots/{id}/dm-link` (409 while the DMs are linked), list servers and channels), bindings (create, update with `answer_agents`, `answer_name`, `listen` and `listen_daily_checks` (1 to 500), and `post_without_asking`, remove), a thread's Discord state, and the composer toggle (`/chats/{chatId}/pending/{bindingId}`, 409 while the bot is paused or the binding broken).
  After a bot changes it kicks the supervisor so the gateway reconciles at once.

## Key types and entry points

- `Handler`, `Store` (the storage the routes need), `BotResponse`, `ChatState`.

## Dependencies

- **Inbound:** `internal/plugins.Apply` during server setup.
- **Outbound:** `internal/discordrelay` and its `gateway`, `internal/datastore`, `internal/plugins`, `internal/replyhook`, `internal/handlers/handlerutils`, `internal/middleware`, `internal/storage`.

## Non-obvious decisions

- **A relay thread the server creates for a channel is sandboxed and quiet:** `ContextScope` sandbox, so `CreateChat` gives it the sandbox's default-off tools (`models.SandboxDefaultDisabledTools`), and no MCP connectors (it uses `CreateChat`, which attaches none).
  A refresh or a new token clears `invalid_token` and `intent_disabled` (the gateway's refusals, recorded through the datastore it is given as `Status`) but never resumes a bot the owner paused.
  Binding an existing thread leaves its settings alone.
- **Threads that are not sandboxed need an acknowledgement** (`allow_unrestricted`) to be bound or repointed to, and it is stored only while the thread is not sandboxed (`bindableChat`, `discordrelay.RelayThreadOpenWithoutAcknowledgement`).
  Bindings report whether their thread is sandboxed right now (`chat_sandboxed`, computed on read).
  Repointing a binding (`chat_id` on update) whose thread was deleted (`discordrelay.ThreadDeletedError`) also reactivates it (#492); one broken for another reason stays broken.
- **An allow or deny list with an entry that is no user id is refused** with a 400 naming it: an empty allow list means anyone, so dropping entries could open the persona to the channel.
- **A failed binding leaves nothing behind:** the relay thread created for it is deleted again, and a replaced or removed token's cached REST session is forgotten.
- **Tokens never leave the server.** Responses carry the bot without its token; `cleanToken` accepts a pasted `Bot ` prefix.
- **Ownership is the datastore's job.** Every store call is owner-scoped, and another account's bot, binding, thread or persona is a 404.

## Testing

- `handlers_test.go` and `handlers_unsandboxed_test.go` use a stub store and a stub Discord client.
- `rig_test.go` drives whole messages through `internal/connectorrig`: the scenarios every relay shares, plus files, edits, deleted messages, listening, DMs and personas tagging each other.
  The `newOutside` variable is where it swaps in the stand-in for Discord and a quicker pace.
