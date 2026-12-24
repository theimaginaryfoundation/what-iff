package slackplugin

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/connectorrig"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/plugins"
	"github.com/theimaginaryfoundation/what-iff/internal/slackrelay"
	"go.uber.org/zap"
)

// These scenarios drive whole messages through the real server: see internal/connectorrig.

// slackRig is a persona, Vix, connected to #general of a workspace where alice and bob talk.
type slackRig struct {
	*connectorrig.World
	t          *testing.T
	slack      *connectorrig.Slack
	app        *connectorrig.SlackApp
	appID      uuid.UUID
	persona    uuid.UUID
	channel    string
	binding    models.SlackBinding
	alice, bob string
	taken      connectorrig.Taken
}

// takenSink notes the messages the relay has dealt with.
type takenSink struct {
	eventSink
	taken *connectorrig.Taken
}

func (c takenSink) HandleEvent(ctx context.Context, app models.SlackAppCredentials, cb slackrelay.EventCallback) {
	c.eventSink.HandleEvent(ctx, app, cb)
	var m slackrelay.Message
	if json.Unmarshal(cb.Event, &m) == nil {
		c.taken.Add(m.TS)
	}
}

func newSlackRig(t *testing.T) *slackRig {
	t.Helper()
	r := &slackRig{t: t, slack: connectorrig.NewSlack(t)}
	r.app = r.slack.InstallApp("Vix", slackrelay.BotScopes, slackrelay.BotEvents)
	r.alice, r.bob = r.slack.AddPerson("Alice"), r.slack.AddPerson("Bob")
	r.channel = r.slack.AddChannel("general", r.app.BotUserID, r.alice, r.bob)

	t.Setenv("SLACK_RELAY_ENABLED", "true")
	lock := &connectorrig.LeaderLock{}
	real := newOutside
	t.Cleanup(func() { newOutside = real })
	newOutside = func(plugins.Deps, *zap.Logger) outside {
		api := slackrelay.NewAPI()
		api.Base, api.FileHosts = r.slack.APIBase(), map[string]bool{r.slack.Host(): true}
		api.HTTP.Transport = r.slack.Transport()
		dialer := slackrelay.NewDialer()
		dialer.NetDialContext, dialer.TLSClientConfig = nil, r.slack.TLS()
		return outside{
			api: api, dialer: dialer, locker: lock, retryLockEvery: 20 * time.Millisecond,
			timing: slackrelay.SocketTiming{PingEvery: 50 * time.Millisecond, ReadTimeout: time.Second, MinBackoff: 10 * time.Millisecond},
			tune: func(s *slackrelay.Service) {
				s.PollEvery, s.RetryBackoff, s.Policy.Gather = 20*time.Millisecond, 10*time.Millisecond, 50*time.Millisecond
			},
			events: func(to eventSink) eventSink { return takenSink{to, &r.taken} },
		}
	}
	r.World = connectorrig.NewWorld(t)
	r.Lock = lock
	r.persona = r.CreatePersona("Vix")

	var app models.SlackApp
	r.Call(http.MethodPost, "/slack/apps", map[string]any{
		"personality_id": r.persona, "bot_token": r.app.BotToken, "app_token": r.app.AppToken}, &app)
	r.appID = app.ID
	r.Call(http.MethodPost, "/slack/bindings", map[string]any{
		"app_id": app.ID, "channel_id": r.channel, "channel_name": "general"}, &r.binding)
	r.connected()
	return r
}

func (r *slackRig) connected() {
	r.t.Helper()
	connectorrig.Eventually(r.t, "the app's socket", func() bool { return r.slack.Connections(r.app) == 1 })
}

// say posts text as someone; {vix} in it is a mention of the persona.
func (r *slackRig) say(p connectorrig.SlackPost) string {
	p.Text = strings.ReplaceAll(p.Text, "{vix}", "<@"+r.app.BotUserID+">")
	ts := r.slack.Say(r.channel, p)
	if r.Up() {
		r.takenIn(ts)
	}
	return ts
}

// takenIn returns once the server has acknowledged a message to Slack and dealt with it.
func (r *slackRig) takenIn(ts string) {
	r.t.Helper()
	r.taken.Wait(r.t, ts, 1)
	r.slack.WaitAcknowledged(r.app, ts)
}

// bind connects the persona to another channel and returns the binding.
func (r *slackRig) bind(channel, name string) models.SlackBinding {
	r.t.Helper()
	var b models.SlackBinding
	r.Call(http.MethodPost, "/slack/bindings", map[string]any{"app_id": r.appID, "channel_id": channel, "channel_name": name}, &b)
	return b
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// relay is the rig as the shared scenarios drive it.
func (r *slackRig) relay() *connectorrig.Relay {
	return &connectorrig.Relay{
		World: r.World, Thread: r.binding.ChatID, Persona: r.persona, Binding: "/slack/bindings/" + r.binding.ID.String(),
		Account: "/slack/apps/" + r.appID.String(),
		Tag:     func(text string) string { return r.say(connectorrig.SlackPost{User: r.alice, Text: "{vix} " + text}) },
		ReplyUnder: func(id, text string) {
			r.say(connectorrig.SlackPost{User: r.alice, Text: text, Thread: id})
		},
		SayAsPersona: func(text string) {
			r.takenIn(r.slack.SayAsApp(r.app, r.channel, "<@"+r.app.BotUserID+"> "+text))
		},
		Redeliver: func(id string) {
			r.taken.WaitAgain(r.t, id, func() { r.slack.Redeliver(r.channel, id) })
			r.slack.WaitAcknowledged(r.app, id)
		},
		Posts: func() []connectorrig.Post {
			var out []connectorrig.Post
			for _, m := range r.slack.Posts(r.app, r.channel) {
				out = append(out, connectorrig.Post{Text: m.Text, Under: m.ThreadTS})
			}
			return out
		},
		Connected: func() bool { return r.slack.Connections(r.app) == 1 },
		Recycle:   func() { r.slack.AskToReconnect(r.app) },
		Silence:   func() { r.slack.GoQuiet(r.app) },
		Break:     func(f connectorrig.Fault) { r.slack.Fail("chat.postMessage", f) },
		PostCalls: func() int { return r.slack.Calls("chat.postMessage") },
		// Without Slack's own word of it: the refused post must be enough.
		Revoke: func() { r.slack.Uninstall(r.app) },
		Problem: func() string {
			var apps []models.SlackApp
			var bindings []models.SlackBinding
			r.Call(http.MethodGet, "/slack/apps", nil, &apps)
			r.Call(http.MethodGet, "/slack/bindings", nil, &bindings)
			return deref(apps[0].LastError) + deref(bindings[0].LastError)
		},
		PostTool: "post_to_slack", PostToolArgs: `{"channel":"#general"}`,
		Longest: slackrelay.MaxMessageRunes, Notice: slackrelay.NoticeFailed,
		Skip: map[string]string{
			"a turn cut off by a restart is not lost silently":           "the restart ends the turn and nothing tells the person",
			"tags waiting for a turn at a restart are not lost silently": "waiting mentions are held in memory only, and Slack was told they arrived",
			"a reply being posted at a restart still arrives":            "a post ends with the server and nothing takes it up again",
		},
	}
}

func TestSlackRelayScenarios(t *testing.T) {
	connectorrig.TestRelay(t, func(t *testing.T) *connectorrig.Relay { return newSlackRig(t).relay() })
}

func TestSlackFileIsReadWithTheMention(t *testing.T) {
	r := newSlackRig(t)
	relay := r.relay()
	r.Model.On("read this").Say("It says hello.")

	r.say(connectorrig.SlackPost{User: r.alice, Text: "{vix} read this", Files: map[string][]byte{"note.txt": []byte("hello from the file")}})

	assert.Equal(t, []string{"It says hello."}, connectorrig.Texts(relay.Settle()))
	saved, err := r.DB.FileAttachment.Query().All(t.Context())
	require.NoError(t, err)
	require.Len(t, saved, 1)
	assert.Equal(t, "note.txt", saved[0].Name)
	assert.Contains(t, r.Model.Asked()[0].Text(), "hello from the file")
}

// The persona's app also holds its owner's token when the owner connected Slack as a tool. What it
// posts that way ends with a footer that tags the persona.
func TestSlackPostThroughThePersonasOwnAppIsNotAnswered(t *testing.T) {
	r := newSlackRig(t)
	relay := r.relay()

	r.say(connectorrig.SlackPost{User: r.alice, Text: "Posted by an agent for Alice.", Through: r.app})

	assert.Empty(t, relay.Settle())
	assert.Len(t, r.Model.Prompts(), 1)
}

func TestSlackPersonWhoWritesLikeAnAppsFooterIsAnswered(t *testing.T) {
	r := newSlackRig(t)
	r.Model.On("the report").Say("Got it.")

	r.say(connectorrig.SlackPost{User: r.alice, Text: "here is the report I _sent using {vix}_"})

	assert.Equal(t, []string{"Got it."}, connectorrig.Texts(r.relay().Settle()))
}

// Slack takes about one message a second per channel, so a long reply is still going out when
// people start to answer it.
func TestSlackReplyToALongAnswerStillBeingPostedIsHeard(t *testing.T) {
	r := newSlackRig(t)
	relay := r.relay()
	everything := strings.TrimSpace(strings.Repeat("Everything there is to know. ", 200))
	r.Model.On("tell me everything").Say(everything)
	r.Model.On("go on").Say("There is no more.")
	r.slack.Fail("chat.postMessage", connectorrig.NoFault, connectorrig.RateLimited)
	id := relay.Tag("tell me everything")
	connectorrig.Eventually(t, "Slack to slow the second part down", func() bool { return r.slack.Calls("chat.postMessage") == 2 })

	relay.ReplyUnder(id, "go on")

	relay.WaitForPost("There is no more.")
	r.WaitForReplies()
	parts := connectorrig.Texts(relay.Posts())
	parts = slices.DeleteFunc(parts, func(p string) bool { return p == "There is no more." })
	assert.Equal(t, strings.Fields(everything), strings.Fields(strings.Join(parts, " ")), "the slowed part went out when Slack said it may")
}

// A mention inside a conversation brings the message the thread is about.
func TestSlackMentionInAThreadQuotesItsFirstMessage(t *testing.T) {
	r := newSlackRig(t)
	relay := r.relay()
	r.Model.On("what do you think").Say("Ship it.")
	root := r.say(connectorrig.SlackPost{User: r.bob, Text: "Should we ship on Friday?"})

	r.say(connectorrig.SlackPost{User: r.alice, Text: "{vix} what do you think?", Thread: root})

	assert.Equal(t, []connectorrig.Post{{Text: "Ship it.", Under: root}}, relay.Settle())
	assert.Contains(t, r.Model.Prompts()[0], "Should we ship on Friday?")
}

// Slack has separate scopes and events for private channels.
func TestSlackPrivateChannelIsAnswered(t *testing.T) {
	r := newSlackRig(t)
	private := r.slack.AddPrivateChannel("leads", r.app.BotUserID, r.alice, r.bob)
	r.bind(private, "leads")
	r.channel = private
	relay := r.relay()
	r.Model.On("what do you think").Say("Ship it.")
	root := r.say(connectorrig.SlackPost{User: r.bob, Text: "Should we ship on Friday?"})

	r.say(connectorrig.SlackPost{User: r.alice, Text: "{vix} what do you think?", Thread: root})

	assert.Equal(t, []connectorrig.Post{{Text: "Ship it.", Under: root}}, relay.Settle())
	assert.Contains(t, r.Model.Prompts()[0], "Should we ship on Friday?")
}

func TestSlackOwnerPicksFromTheChannelsTheAppCanUse(t *testing.T) {
	r := newSlackRig(t)
	random := r.slack.AddChannel("random", r.alice)
	r.slack.AddPrivateChannel("leads", r.app.BotUserID, r.alice)
	r.slack.AddPrivateChannel("secret", r.alice)
	r.slack.Archive(r.slack.AddChannel("old", r.alice))
	channels := "/slack/apps/" + r.appID.String() + "/channels"

	var listed []slackrelay.Channel
	r.Call(http.MethodGet, channels, nil, &listed)

	var names []string
	for _, ch := range listed {
		names = append(names, ch.Name)
	}
	assert.ElementsMatch(t, []string{"general", "random", "leads"}, names)

	// A public one it is not in yet can be joined from the app.
	r.Call(http.MethodPost, channels+"/"+random+"/join", nil, nil)
	r.bind(random, "random")
	r.channel = random
	r.Model.On("hello").Say("Hello, random.")
	r.relay().Tag("hello")
	assert.Equal(t, []string{"Hello, random."}, connectorrig.Texts(r.relay().Settle()))
}

func TestSlackMessageBeingAnsweredCarriesTheWorkingReaction(t *testing.T) {
	r := newSlackRig(t)
	turn := r.Model.On("think").Wait("Done.")
	reactions := func(ts string) []string { return r.slack.Reactions(r.channel, ts) }

	ts := r.say(connectorrig.SlackPost{User: r.alice, Text: "{vix} think"})

	connectorrig.Eventually(t, "the working reaction", func() bool { return slices.Equal(reactions(ts), []string{slackrelay.WorkingReaction}) })
	turn.Release()
	connectorrig.Eventually(t, "the reaction to go", func() bool { return len(reactions(ts)) == 0 })
}

// channelKinds runs a scenario in the public #general and in a private channel.
func channelKinds(t *testing.T, scenario func(t *testing.T, r *slackRig)) {
	t.Run("public", func(t *testing.T) { scenario(t, newSlackRig(t)) })
	t.Run("private", func(t *testing.T) {
		r := newSlackRig(t)
		r.channel = r.slack.AddPrivateChannel("leads", r.app.BotUserID, r.alice, r.bob)
		r.binding = r.bind(r.channel, "leads")
		scenario(t, r)
	})
}

// connection is the channel's connection as the owner's app shows it.
func (r *slackRig) connection() models.SlackBinding {
	r.t.Helper()
	var all []models.SlackBinding
	r.Call(http.MethodGet, "/slack/bindings", nil, &all)
	i := slices.IndexFunc(all, func(b models.SlackBinding) bool { return b.ID == r.binding.ID })
	require.GreaterOrEqual(r.t, i, 0)
	return all[i]
}

func TestSlackRemovalFromTheChannelIsShownToTheOwner(t *testing.T) {
	channelKinds(t, func(t *testing.T, r *slackRig) {
		r.slack.Remove(r.app, r.channel)

		connectorrig.Eventually(t, "the problem on the connection", func() bool { return deref(r.connection().LastError) == slackrelay.RemovedFromChannel })
	})
}

func TestSlackRenamedChannelIsShownByItsNewName(t *testing.T) {
	channelKinds(t, func(t *testing.T, r *slackRig) {
		r.slack.Rename(r.channel, "launch")

		connectorrig.Eventually(t, "the new name", func() bool { return r.connection().ChannelName == "launch" })
	})
}

// Slack says so in two events; either is enough.
func TestSlackUninstalledAppIsShownToTheOwner(t *testing.T) {
	for _, event := range []string{"app_uninstalled", "tokens_revoked"} {
		t.Run(event, func(t *testing.T) {
			r := newSlackRig(t)

			r.slack.Uninstall(r.app, event)

			connectorrig.Eventually(t, "the problem on the app", func() bool { return r.relay().Problem() == slackrelay.AppUninstalledError })
		})
	}
}

func TestSlackRevokedAppTokenIsShownToTheOwner(t *testing.T) {
	r := newSlackRig(t)
	r.slack.RevokeAppToken(r.app)

	r.slack.AskToReconnect(r.app)

	connectorrig.Eventually(t, "the problem on the connection", func() bool { return strings.Contains(r.relay().Problem(), "token_revoked") })
}
