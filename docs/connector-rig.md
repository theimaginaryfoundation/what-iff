# The connector rig

`internal/connectorrig` tests the chat connectors (Slack, Discord, Buzz) as people use them: someone writes in a channel, and the persona posts one reply back.
A real API server sits between a stand-in for the platform and a scripted language model, so a test covers the plugin wiring, the socket, the queue, the turn, the saved reply and the post.
It runs in the normal `go test ./...`: no network, Docker or credentials.

```sh
go test ./internal/slackplugin/ -run TestSlackRelayScenarios            # one platform
CONNECTOR_RIG_ALL=1 go test ./internal/slackplugin/ -run TestSlack      # with the skipped scenarios
```

## A scenario

```go
{"a tag delivered twice is answered once", func(t *testing.T, r *Relay) {
	r.Model.On("only once").Say("Once.")
	id := r.Tag("only once")
	r.WaitForPost("Once.")

	r.Redeliver(id)

	assert.Equal(t, []string{"Once."}, Texts(r.Settle()))
}},
```

- `Model.On(words)` scripts the turns whose message contains the words: `Say`, `Use` (a tool call), `Fail`, or `Wait` to hold the turn until the test releases it.
- `Settle` has the persona answer one more tag, waits until every reply has been posted or given up, and returns its other posts. Use it to show that nothing more was posted.
- `WaitForReplies` is that wait alone. A turn counts as over before its reply is posted, so `Posts` read straight after a turn may miss one.
- `WaitForTurns` waits for the running turns to end first, for when `Settle`'s tag cannot be answered (a paused persona).
- `Eventually` waits for a condition. Never sleep.
- `Redeploy`, `RollingRedeploy`, `Stop` and `Start` replace the server as a deployment does. `RedeployWithin` cuts its shutdown short, and `Kill` ends it without one.

Scenarios every platform must pass are in `relay.go`. What only one platform has (Discord's listening, Slack's app footer) is a plain test in that plugin's `rig_test.go`.

## When a connector breaks

Write the scenario first, in the words of the report, and see it fail. If a fix has to wait, add the scenario's name to `Relay.Skip` with the reason, so that it shows in the test output.

## Adding a connector

1. **Write the stand-in** in `internal/connectorrig/<platform>.go`: an `httptest` server that speaks the platform's documented protocol.
   Make it as strict as the platform. It answers with the platform's own errors for what the platform refuses, and fails the test on a call, field or length the platform does not document. A lenient stand-in lets a broken connector pass.
   Easy to forget: an event or a call the app has no permission for, private channels, a rate limit that lasts until it is over, and whom a post notifies.
   `buzz.go` is the shortest example.
2. **Give the plugin a `newOutside` variable** holding what it talks to (client, dialer, leader lock) and its waits. The public-address guard refuses loopback, so the test replaces the client; the guard itself stays as it is.
3. **Write `rig_test.go` in the plugin's package.** Connect a persona through the plugin's own API routes, wrap the event handler so that `Taken` counts what the relay has dealt with, and fill in a `connectorrig.Relay`.
   If the platform wants events acknowledged, have the ways to say something wait for that too (`Slack.WaitAcknowledged`): the relay ignores a message it already has, so a missing acknowledgement shows nowhere else.
4. **Call `connectorrig.TestRelay`**, then add the platform's own scenarios.
5. **Break it on purpose** once: comment out the acknowledgement, or the check for the persona's own messages, and see the rig fail.
