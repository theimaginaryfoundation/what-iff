# Package: `internal/buzzplugin`

## Role

Wires the Buzz relay into the API server through the plugin seam: the `/api/buzz` routes, the reply hook, and the gateway that holds each persona's connection to each of its communities (ADR 0x028).
Linked by a blank import in `cmd/api-server/plugins.go`.

## Responsibilities

- **`init`:** registers the reply hook (which does nothing until the plugin is applied) and the plugin.
- **`apply`:** returns at once unless `buzzrelay.Enabled()` (`BUZZ_RELAY_ENABLED=true`), reads `BUZZ_ALLOW_PRIVATE_RELAYS`, mounts the routes, builds the `buzzrelay.Service` with the turn policy from the environment (`relaykit.PolicyFromEnv`, ADR 0x031), and starts a `relaykit.Supervisor` over `ListActiveBuzzConnections` (lock key `DefaultLockKey` = 80920034, `BUZZ_GATEWAY_LOCK_KEY`, `BUZZ_GATEWAY_SINGLE_INSTANCE`).
  The supervisor runs the service's `Recover` when it starts leading, and the server's shutdown runs its `Drain` (`plugins.Deps.OnShutdown`), which stops the supervisor.
- **Gateway (`plugin.go`):** one `buzzrelay.Session` per community row, a subscription per bound channel (`b:<binding id>`); connection states are recorded on the community, and a subscription the relay closes for access marks its binding broken.
  At most eight events of one connection are looked at at once (`maxEventsAtOnce`); while they are, the connection reads no more, which slows down a relay that sends too many.
  Events that cannot concern the persona (`buzzrelay.MayConcern`) are dropped on the read loop, before a goroutine or a binding lookup.
  Each channel's subscription starts from its binding's resume point (`resumeMarks`: the newest event seen in it, in memory across re-dials and on the binding row as `last_event_at` across restarts, at most `maxResume` back), so a re-dial after another binding changes, or a deploy, does not lose mentions.
  The datastore clears a binding's mark in the write that pauses or breaks it; the work list is also wrapped (`gateway.list`) so a binding that drops out of it loses its mark in memory (and on its row, retried until it succeeds), and `note` ignores bindings not being listened to, so a closing session cannot bring a mark back.
- **`Handler` (`handlers.go`):** identities (generate the persona's key, pause, remove, publish the profile), communities (join by open relay, invite with join terms, or an admin adding the npub; optional owner attestation; check again; pause), channels (list, join a public one), bindings (create with a sandboxed relay thread or an acknowledged existing one), a thread's Buzz state and the composer toggle.
  After a change it kicks the supervisor so the gateway reconciles at once.
  A community is saved before it is checked (`recheck`); the check finishes and is recorded when the owner leaves the page, and never resumes a community paused meanwhile.
  The owner waits at most ten seconds for it, less than the server's write timeout; a profile that takes longer to publish goes on after the answer.
  Moving a binding whose thread was deleted (`buzzrelay.ThreadDeletedError`) to another thread (`chat_id` on update) also reactivates it (#492); one broken for another reason stays broken.

## Key types and entry points

- `Handler`, `Store`, `Relay`, `AgentResponse`, `ChatState`, `DefaultLockKey`.

## Dependencies

- **Inbound:** `internal/plugins.Apply` during server setup.
- **Outbound:** `internal/buzzrelay` (and `nostr`), `internal/relaykit`, `internal/datastore`, `internal/plugins`, `internal/replyhook`, `internal/handlers/handlerutils`, `internal/middleware`, `internal/storage`, `internal/models`.

## Non-obvious decisions

- **One switch, for every user.**
  With `BUZZ_RELAY_ENABLED` off, `apply` mounts nothing, so `/api/buzz` is a 404 and the web app reads that as off.
  With it on, the relay is on for everyone; there is no per-user gate.

- **The server holds the persona's key, never the person's.**
  The secret is generated here, stored encrypted, and never returned; an owner attestation is pasted (verified for the persona's key) and stored encrypted too.
- **Join terms are the owner's to accept**, in the version shown and with their own age confirmation; until then a claim answers 409 `buzz_terms_required` with the terms in the envelope's details.
- **A relay URL is user input**, so routes accept only https/wss and the client dials only public addresses unless `BUZZ_ALLOW_PRIVATE_RELAYS` (local development).
- **Ownership is the datastore's job**: every store call is owner-scoped, and another account's rows are a 404.

## Testing

- `plugin_test.go` covers the resume marks.
- `rig_test.go` drives whole messages through `internal/connectorrig`: the scenarios every relay shares, plus files, who a reply mentions, talk that is not for the persona, and removal from a channel.
  The `newOutside` variable is where it sets a quicker pace; the community on loopback needs only `BUZZ_ALLOW_PRIVATE_RELAYS`.
- `handlers_test.go` uses a fake store and relay: terms and age flow, re-adding a community without spending the invite, attestation checks, access states, sandboxed relay threads and the unrestricted acknowledgement, a binding whose thread was deleted reconnected by moving it, and one broken for another reason left broken, key normalisation, the post-without-asking switch kept by a move, ownership, and the gateway kick.
