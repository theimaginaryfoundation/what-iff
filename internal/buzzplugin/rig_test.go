package buzzplugin

import (
	"context"
	"net/http"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/buzzrelay"
	"github.com/theimaginaryfoundation/what-iff/internal/buzzrelay/nostr"
	"github.com/theimaginaryfoundation/what-iff/internal/connectorrig"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/plugins"
	"go.uber.org/zap"
)

// These scenarios drive whole messages through the real server: see internal/connectorrig.

// buzzRig is a persona, Vix, connected to #general of a community where Alice and Bob talk.
type buzzRig struct {
	*connectorrig.World
	t          *testing.T
	buzz       *connectorrig.Buzz
	persona    uuid.UUID
	agentID    uuid.UUID
	vix        string // the persona's public key
	channel    string
	binding    models.BuzzBinding
	alice, bob *connectorrig.BuzzPerson
	taken      connectorrig.Taken
	// look, when set, runs first for each event the relay looks at.
	look atomic.Pointer[func()]
}

// takenSink notes the messages the relay has dealt with.
type takenSink struct {
	eventSink
	taken *connectorrig.Taken
	look  *atomic.Pointer[func()]
}

func (s takenSink) HandleEvent(ctx context.Context, bindingID uuid.UUID, ev nostr.Event) {
	if look := s.look.Load(); look != nil {
		(*look)()
	}
	s.eventSink.HandleEvent(ctx, bindingID, ev)
	s.taken.Add(ev.ID)
}

func newBuzzRig(t *testing.T) *buzzRig {
	t.Helper()
	r := &buzzRig{t: t, buzz: connectorrig.NewBuzz(t)}
	r.alice, r.bob = r.buzz.AddPerson("Alice"), r.buzz.AddPerson("Bob")

	t.Setenv("BUZZ_RELAY_ENABLED", "true")
	t.Setenv("BUZZ_ALLOW_PRIVATE_RELAYS", "true")
	lock := &connectorrig.LeaderLock{}
	real := newOutside
	t.Cleanup(func() { newOutside = real })
	newOutside = func(_ plugins.Deps, _ *zap.Logger, allowPrivate bool) outside {
		return outside{
			client: buzzrelay.NewClient(allowPrivate), locker: lock, retryLockEvery: 20 * time.Millisecond,
			timing: buzzrelay.SessionTiming{PingEvery: 50 * time.Millisecond, ReadTimeout: time.Second, MinBackoff: 10 * time.Millisecond},
			tune: func(s *buzzrelay.Service) {
				s.PollEvery, s.RetryBackoff, s.Policy.Gather = 20*time.Millisecond, 10*time.Millisecond, 50*time.Millisecond
				s.Stopping.Grace, s.Recovery.Every = 50*time.Millisecond, 50*time.Millisecond
			},
			events: func(to eventSink) eventSink { return takenSink{to, &r.taken, &r.look} },
		}
	}
	r.World = connectorrig.NewWorld(t)
	r.Lock = lock

	var agent AgentResponse
	r.persona = r.CreatePersona("Vix")
	r.Call(http.MethodPost, "/buzz/agents", map[string]any{"personality_id": r.persona}, &agent)
	r.agentID, r.vix = agent.ID, agent.PubKey
	r.buzz.AddMember(r.vix)
	r.channel = r.buzz.AddChannel("general", r.vix, r.alice.PubKey(), r.bob.PubKey())
	var community models.BuzzCommunity
	r.Call(http.MethodPost, "/buzz/agents/"+agent.ID.String()+"/communities", map[string]any{"relay_url": r.buzz.URL()}, &community)
	require.Equal(t, models.BuzzCommunityActive, community.Status)
	r.Call(http.MethodPost, "/buzz/bindings", map[string]any{
		"community_id": community.ID, "channel_id": r.channel, "channel_name": "general"}, &r.binding)
	connectorrig.Eventually(t, "the persona's connection", r.connected)
	return r
}

func (r *buzzRig) connected() bool { return r.buzz.Connections(r.vix) == 1 }

// say posts a message; one the relay has to look at is waited for while a server is connected.
func (r *buzzRig) say(from *connectorrig.BuzzPerson, p connectorrig.BuzzPost) string {
	wait := r.Up() && r.connected() && (len(p.Mentions) > 0 || p.Parent != "")
	id := r.buzz.Say(from, r.channel, p)
	if wait {
		r.taken.Wait(r.t, id, 1)
	}
	return id
}

// tag posts text mentioning the persona, as Buzz's composer writes it.
func (r *buzzRig) tag(from *connectorrig.BuzzPerson, text string) string {
	return r.say(from, connectorrig.BuzzPost{Text: "@Vix " + text, Mentions: []string{r.vix}})
}

// replyUnder answers the persona's reply to message id.
func (r *buzzRig) replyUnder(from *connectorrig.BuzzPerson, id, text string) string {
	for _, m := range r.buzz.Posts(r.vix, r.channel) {
		if m.Parent == id {
			return r.say(from, connectorrig.BuzzPost{Text: text, Root: id, Parent: m.ID})
		}
	}
	require.Fail(r.t, "the persona did not reply to "+id)
	return ""
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// relay is the rig as the shared scenarios drive it.
func (r *buzzRig) relay() *connectorrig.Relay {
	return &connectorrig.Relay{
		World: r.World, Thread: r.binding.ChatID, Persona: r.persona, Binding: "/buzz/bindings/" + r.binding.ID.String(),
		Account:    "/buzz/agents/" + r.agentID.String(),
		Tag:        func(text string) string { return r.tag(r.alice, text) },
		BobTags:    func(text string) string { return r.tag(r.bob, text) },
		ReplyUnder: func(id, text string) { r.replyUnder(r.alice, id, text) },
		SayAsPersona: func(text string) {
			target, err := active.Load().Store.GetBuzzBindingTarget(r.t.Context(), r.binding.ID)
			require.NoError(r.t, err)
			keys, err := nostr.KeysFromHex(target.Agent.SecretKey)
			require.NoError(r.t, err)
			r.buzz.SayAs(keys, r.channel, connectorrig.BuzzPost{Text: "@Vix " + text, Mentions: []string{r.vix}})
		},
		Redeliver: func(id string) {
			r.taken.WaitAgain(r.t, id, func() { r.buzz.Redeliver(id) })
		},
		Posts: func() []connectorrig.Post {
			var out []connectorrig.Post
			for _, m := range r.buzz.Posts(r.vix, r.channel) {
				out = append(out, connectorrig.Post{Text: m.Text, Under: m.Parent})
			}
			return out
		},
		Connected: r.connected,
		Recycle:   r.buzz.Hangup,
		Silence:   r.buzz.GoQuiet,
		Break:     r.buzz.Fail,
		PostCalls: r.buzz.PostCalls,
		Revoke:    func() { r.buzz.RemoveMember(r.vix) },
		Problem: func() string {
			var agents []AgentResponse
			var bindings []models.BuzzBinding
			r.Call(http.MethodGet, "/buzz/agents", nil, &agents)
			r.Call(http.MethodGet, "/buzz/bindings", nil, &bindings)
			return deref(agents[0].Communities[0].LastError) + deref(bindings[0].LastError)
		},
		PostTool: "post_to_buzz", PostToolArgs: `{"channel":"#general"}`,
		Longest: buzzrelay.MaxMessageBytes, Notice: buzzrelay.NoticeFailed, RestartNotice: buzzrelay.NoticeRestarted,
	}
}

func TestBuzzRelayScenarios(t *testing.T) {
	connectorrig.TestRelay(t, func(t *testing.T) *connectorrig.Relay { return newBuzzRig(t).relay() })
}

func TestBuzzFileIsReadWithTheMention(t *testing.T) {
	r := newBuzzRig(t)
	r.Model.On("read this").Say("It says hello.")

	r.say(r.alice, connectorrig.BuzzPost{Text: "@Vix read this", Mentions: []string{r.vix}, Files: map[string][]byte{"note.txt": []byte("hello from the file")}})

	assert.Equal(t, []string{"It says hello."}, connectorrig.Texts(r.relay().Settle()))
	assert.Contains(t, r.Model.Asked()[0].Text(), "hello from the file")
}

// The asker is notified, and nobody else: a reply that tagged another agent could start it.
func TestBuzzReplyMentionsWhoAsked(t *testing.T) {
	r := newBuzzRig(t)
	r.Model.On("who are you").Say("Vix.")

	r.tag(r.bob, "who are you?")

	r.relay().WaitForPost("Vix.")
	assert.Equal(t, []string{r.bob.PubKey()}, r.buzz.Posts(r.vix, r.channel)[0].Mentions)
}

func TestBuzzTalkThatIsNotForThePersonaIsLeftAlone(t *testing.T) {
	r := newBuzzRig(t)
	r.Model.On("pick a number").Say("Seven.")
	id := r.tag(r.alice, "pick a number")
	r.relay().WaitForPost("Seven.")

	r.say(r.bob, connectorrig.BuzzPost{Text: "Lunch, anyone?"})
	r.say(r.bob, connectorrig.BuzzPost{Text: "I had eight.", Root: id, Parent: id})

	assert.Equal(t, []string{"Seven."}, connectorrig.Texts(r.relay().Settle()))
	assert.Len(t, r.Model.Prompts(), 2, "the question and the settling tag")
}

// A community's relay is an address its user chose: it cannot have more than a few events looked at
// at once, and the rest are not lost.
func TestBuzzLooksAtAFewEventsAtOnce(t *testing.T) {
	r := newBuzzRig(t)
	var looking, most atomic.Int32
	release := make(chan struct{})
	look := func() {
		n := looking.Add(1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		<-release
		looking.Add(-1)
	}
	r.look.Store(&look)

	var ids []string
	for i := range maxEventsAtOnce + 4 {
		ids = append(ids, r.buzz.Say(r.bob, r.channel, connectorrig.BuzzPost{Text: "@Vix " + strconv.Itoa(i), Mentions: []string{r.vix}}))
	}
	connectorrig.Eventually(t, "a full set of events", func() bool { return looking.Load() == maxEventsAtOnce })
	assert.Never(t, func() bool { return looking.Load() > maxEventsAtOnce }, 100*time.Millisecond, 5*time.Millisecond)
	close(release)
	for _, id := range ids {
		r.taken.Wait(t, id, 1)
	}
	assert.EqualValues(t, maxEventsAtOnce, most.Load())
}

// Closing a connection must not wait for the events it is still looking at: a pause, a redeploy and
// every other persona's connection would wait along.
func TestBuzzConnectionClosesWhileAnEventWaits(t *testing.T) {
	r := newBuzzRig(t)
	var looking atomic.Int32
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	look := func() { looking.Add(1); <-release }
	r.look.Store(&look)
	for i := range maxEventsAtOnce + 1 {
		r.buzz.Say(r.bob, r.channel, connectorrig.BuzzPost{Text: "@Vix " + strconv.Itoa(i), Mentions: []string{r.vix}})
	}
	connectorrig.Eventually(t, "a full set of events", func() bool { return looking.Load() == maxEventsAtOnce })
	time.Sleep(50 * time.Millisecond) // the last one reaches its wait

	account := "/buzz/agents/" + r.agentID.String()
	r.Call(http.MethodPatch, account, map[string]any{"enabled": false}, nil)
	connectorrig.Eventually(t, "the connection to close", func() bool { return r.buzz.Connections(r.vix) == 0 })
	r.Call(http.MethodPatch, account, map[string]any{"enabled": true}, nil)
	connectorrig.Eventually(t, "the next connection", r.connected)
}

func TestBuzzRemovalFromTheChannelIsShownToTheOwner(t *testing.T) {
	r := newBuzzRig(t)

	r.buzz.RemoveFromChannel(r.vix, r.channel)

	connectorrig.Eventually(t, "the problem on the connection", func() bool { return r.relay().Problem() != "" })
}
