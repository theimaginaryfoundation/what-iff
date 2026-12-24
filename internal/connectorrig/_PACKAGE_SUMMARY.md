# Package: `internal/connectorrig`

## Role

The test rig for the chat connectors: a real API server between a fake chat platform and a scripted language model.
A scenario posts a message on the platform and looks at what the persona posts back; everything in between (plugin wiring, gateway, relay service, turn loop, reply hook, datastore) is the production code.
Only tests import it.

## Responsibilities

- **`World` (`server.go`):** a deployment.
  A SQLite database that outlives any one server, a server from `server.NewServer`, a signed-up owner, and API calls as that owner.
  `Redeploy`, `RollingRedeploy`, `Stop` and `Start` replace the server the way a deployment does: a graceful shutdown, then its database connection is closed, so nothing it still had in hand is saved.
  `RedeployWithin` gives the shutdown less time than it needs, and `Kill` gives it none; `SaveReply` and `LoseTurn` then set how far the killed server's turn had got.
- **`Model` (`model.go`):** an OpenAI-compatible server the scenario scripts by words of the message a turn answers (`On(...).Say`, `Use`, `Fail`, `Wait`).
  It fails the scenario when it is sent a conversation a provider would refuse, or when the script calls a tool the turn does not offer.
- **`Relay`, `TestRelay` (`relay.go`):** the scenarios every chat relay must pass, written against a small description of a platform.
- **`Slack` (`slack.go`):** a Slack workspace: the Web API, Socket Mode and the file host.
- **`Discord` (`discord.go`):** a Discord server: the REST API, the Gateway (sessions that resume, intents, heartbeats) and the CDN.
- **`Buzz` (`buzz.go`):** a Buzz community: a Nostr relay that checks every signature, its HTTP bridge and its media store.
- **`LeaderLock` (`lock.go`):** stands in for the Postgres advisory lock, which SQLite does not have.
  It counts how often a server was refused, which is how a scenario knows that a second server is up and waiting.

## Key types and entry points

- `NewWorld`, `World`, `Eventually`, `Model`, `Turn`, `Hold`, `Relay`, `TestRelay`, `Post`, `Fault`, `Taken`, `LeaderLock`, `NewSlack`, `Slack`, `SlackApp`, `SlackPost`, `NewDiscord`, `Discord`, `DiscordBot`, `DiscordPost`, `NewBuzz`, `Buzz`, `BuzzPerson`, `BuzzPost`.

## Dependencies

- **Inbound:** the rig tests of `internal/slackplugin`, `internal/discordplugin` and `internal/buzzplugin` (`rig_test.go`).
- **Outbound:** `internal/server`, `internal/database`, `internal/telemetry`, `internal/models`, `internal/relaykit`, `internal/buzzrelay/nostr`, `ent`.

## Non-obvious decisions

- **The fakes are strict.**
  They answer with the platform's error codes for what the platform refuses (a missing scope, a revoked token, a channel the bot is not in) and fail the scenario on a method, field or length the platform does not document, so a change that only works against a lenient double is caught.
- **The public-address guard stays in place.**
  Each plugin takes the outside it talks to from one package variable (`newOutside`), and only its tests replace it with the fake on loopback.
- **The Buzz community signs and checks events with the product's own `nostr` package.**
  That package is held to the standard's published vectors in its own tests, so the rig need not carry a second implementation.
- **Nothing sleeps to synchronise.**
  Scenarios wait on conditions with a deadline (`Eventually`), and `Taken` says when the relay has dealt with a message.
  A turn's job is complete before its reply is posted, so `Settle` also waits until the reply hooks have returned for every completed job (`World.WaitForReplies`); only then is "nothing more was posted" true.
- **Slack's retries are an assumption.**
  Slack documents four tries for an event: the first, one about at once, one after a minute and one after five.
  The rig gives each event that many tries but skips the waits: an event nobody acknowledged is sent again on the app's next connection.
  So "a tag sent while the server restarts is answered" shows that the relay copes with a retry that comes after the restart, not that Slack always sends one: after a longer outage the message is lost.
- **Scopes and events are checked per channel type.**
  Slack sends an app nothing its token may not read, and names the scopes and events of private channels differently, so the persona's manifest is under test too.
- **Two servers in one process are only close to two processes.**
  A plugin's reply hook reaches the newest server, so `RollingRedeploy` checks who holds the connection and does not run turns while both are up.
- **Scenarios do not run in parallel**, because plugins are configured from the environment and package variables.

## Testing

- `server_test.go` runs a turn typed in the app.
- The scenarios themselves run in each plugin's package.
  One that a platform does not pass is listed in `Relay.Skip` with the reason; `CONNECTOR_RIG_ALL=1` runs those too.
- `docs/connector-rig.md` says how to add a connector.
