package connectorrig

import (
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Relay is a persona connected to one channel of a chat platform, with one person, Alice, talking
// to it. A platform's test fills it in over its fake, and TestRelay runs the scenarios every relay
// must pass.
type Relay struct {
	*World
	// Thread is the relay thread bound to the channel, and Persona who answers in it.
	Thread, Persona uuid.UUID
	// Binding is the API path of the channel's connection, and Account that of the persona's bot,
	// app or identity, which the owner can pause.
	Binding, Account string

	// Tag has Alice post text tagging the persona in the channel, and returns the message's id
	// once the server, when one is connected, has taken it in: answered it, queued it or dropped it.
	// The other ways to say something wait the same way.
	Tag func(text string) string
	// BobTags is Tag for another person.
	BobTags func(text string) string
	// ReplyUnder has Alice answer the persona's reply to message id, the way people do on the
	// platform without typing the persona's name.
	ReplyUnder func(id, text string)
	// SayAsPersona posts text tagging the persona from the persona's own account, as another
	// program holding its credentials might.
	SayAsPersona func(text string)
	// Redeliver delivers message id once more.
	Redeliver func(id string)
	// Posts are the persona's posts in the channel, oldest first.
	Posts func() []Post

	// Connected reports whether the platform holds exactly one live connection for the persona.
	Connected func() bool
	// Recycle has the platform close the connection and ask for a new one.
	Recycle func()
	// Silence cuts the connection's network path without closing it.
	Silence func()
	// Break makes the persona's next posts go wrong, one for each fault.
	Break func(...Fault)
	// PostCalls is how often the server tried to post.
	PostCalls func() int
	// Revoke ends the persona's access to the platform.
	Revoke func()
	// Problem is what the owner's app shows about the connection ("" when all is well).
	Problem func() string

	// PostTool is the agent tool that posts to the channel, with its arguments.
	PostTool, PostToolArgs string
	// Longest is the platform's longest message, in characters.
	Longest int
	// Notice is posted when a turn fails, and RestartNotice when a restart left a tag without an
	// answer.
	Notice, RestartNotice string

	// Skip are scenarios (by name) this platform does not pass yet, with the reason. Set
	// CONNECTOR_RIG_ALL=1 to run them anyway.
	Skip map[string]string
}

// Taken counts how often the server has dealt with each message (answered it, queued it or dropped
// it), so a scenario can go on once it has, without waiting for a time. A plugin's test counts in a
// wrapper around the relay's event handler.
type Taken struct {
	mu sync.Mutex
	n  map[string]int
}

// Add counts message id once more.
func (c *Taken) Add(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.n == nil {
		c.n = map[string]int{}
	}
	c.n[id]++
}

func (c *Taken) count(id string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n[id]
}

// Wait returns message id once the server has dealt with it times times.
func (c *Taken) Wait(t testing.TB, id string, times int) string {
	t.Helper()
	Eventually(t, "the server to take message "+id+" in", func() bool { return c.count(id) >= times })
	return id
}

// WaitAgain does what deliver does and returns once the server has dealt with message id again.
func (c *Taken) WaitAgain(t testing.TB, id string, deliver func()) {
	t.Helper()
	before := c.count(id)
	deliver()
	c.Wait(t, id, before+1)
}

// Post is one of the persona's posts: its text, and the id of the message it answers.
type Post struct{ Text, Under string }

// Fault is something going wrong with one call.
type Fault int

const (
	// NoFault: this call goes through, and a later one does not.
	NoFault Fault = iota
	// AnswerLost: the platform does what was asked and the connection drops before the answer.
	AnswerLost
	// ServerError: the platform answers 503 and does nothing.
	ServerError
	// RateLimited: the platform answers 429 and asks to wait for rateLimit. Slack and Discord refuse
	// every post until then.
	RateLimited
)

// rateLimit is how long a rate limit lasts, in whole seconds as the platforms say it. It is longer
// than shortShutdown, so a server that stops in that time cannot wait it out.
const (
	rateLimit     = 2 * time.Second
	shortShutdown = 1200 * time.Millisecond
)

// TestRelay runs the shared scenarios, each against a fresh world from connect.
func TestRelay(t *testing.T, connect func(t *testing.T) *Relay) {
	for _, s := range relayScenarios {
		t.Run(s.name, func(t *testing.T) {
			r := connect(t)
			r.T = t
			if why, ok := r.Skip[s.name]; ok && os.Getenv("CONNECTOR_RIG_ALL") != "1" {
				t.Skip(why)
			}
			s.run(t, r)
		})
	}
}

var relayScenarios = []struct {
	name string
	run  func(t *testing.T, r *Relay)
}{
	{"a tag is answered once, under it", func(t *testing.T, r *Relay) {
		r.Model.On("how are you").Say("I am well.")

		id := r.Tag("how are you?")

		assert.Equal(t, []Post{{Text: "I am well.", Under: id}}, r.Settle())
		assert.Equal(t, "I am well.", r.Replies(r.Thread)[0])
		assert.Contains(t, strings.ToLower(r.Model.Prompts()[0]), "alice (", "the persona is told who spoke")
	}},
	{"a reply to the persona's reply needs no tag", func(t *testing.T, r *Relay) {
		r.Model.On("pick a number").Say("Seven.")
		r.Model.On("why seven").Say("It is lucky.")
		id := r.Tag("pick a number")
		r.WaitForPost("Seven.")
		r.WaitForReplies()

		r.ReplyUnder(id, "why seven?")

		r.WaitForPost("It is lucky.")
		assert.Equal(t, []string{"Seven.", "It is lucky."}, Texts(r.Settle()))
	}},
	{"a long reply arrives whole, in parts", func(t *testing.T, r *Relay) {
		long := strings.TrimSpace(strings.Repeat("All work and no play makes a dull persona.\n", 5*r.Longest/2/43))
		r.Model.On("tell me a story").Say(long)

		r.Tag("tell me a story")

		parts := r.Settle()
		require.GreaterOrEqual(t, len(parts), 3)
		for _, p := range parts {
			assert.LessOrEqual(t, len([]rune(p.Text)), r.Longest)
		}
		assert.Equal(t, strings.Fields(long), strings.Fields(strings.Join(Texts(parts), " ")))
	}},
	{"a tag delivered twice is answered once", func(t *testing.T, r *Relay) {
		r.Model.On("only once").Say("Once.")
		id := r.Tag("only once")
		r.WaitForPost("Once.")

		r.Redeliver(id)

		assert.Equal(t, []string{"Once."}, Texts(r.Settle()))
	}},
	{"the persona does not answer itself", func(t *testing.T, r *Relay) {
		r.SayAsPersona("talking to myself")

		r.Settle()
		if assert.Len(t, r.Model.Prompts(), 1, "only the settling tag started a turn") {
			assert.NotContains(t, r.Model.Prompts()[0], "talking to myself")
		}
	}},
	{"tags that arrive during a turn are answered together after it", func(t *testing.T, r *Relay) {
		first := r.Model.On("first question").Wait("First answer.")
		r.Model.On("second question").Say("Both answered.")
		r.Tag("first question")
		first.WaitReached(t)
		r.Tag("second question")
		r.Tag("third question")

		first.Release()

		r.WaitForPost("Both answered.")
		assert.Equal(t, []string{"First answer.", "Both answered."}, Texts(r.Settle()))
		assert.Contains(t, r.Model.Prompts()[1], "third question")
	}},
	{"a turn that uses a tool posts its one reply", func(t *testing.T, r *Relay) {
		r.Model.On("remind yourself").Use("update_scratchpad", `{"content":"Alice likes tea."}`).Say("Noted.")

		r.Tag("remind yourself I like tea")

		assert.Equal(t, []string{"Noted."}, Texts(r.Settle()))
	}},
	{"a turn that also posts to its own channel posts one reply", func(t *testing.T, r *Relay) {
		r.Model.On("post it here").Use(r.PostTool, r.PostToolArgs).Say("Here it is.")

		r.Tag("post it here")

		assert.Equal(t, []string{"Here it is."}, Texts(r.Settle()))
	}},
	{"a failed turn tells the person", func(t *testing.T, r *Relay) {
		r.Model.On("break please").Fail()

		id := r.Tag("break please")

		assert.Equal(t, []Post{{Text: r.Notice, Under: id}}, r.Settle())
	}},
	{"a post whose answer was lost is not posted twice", func(t *testing.T, r *Relay) {
		r.Model.On("say it once").Say("Said.")
		r.Break(AnswerLost)

		r.Tag("say it once")

		assert.Equal(t, []string{"Said."}, Texts(r.Settle()))
	}},
	{"a post the platform could not take is tried again", func(t *testing.T, r *Relay) {
		r.Model.On("try hard").Say("Got through.")
		r.Break(ServerError)

		r.Tag("try hard")

		assert.Equal(t, []string{"Got through."}, Texts(r.Settle()))
	}},
	{"a recycled connection is replaced", func(t *testing.T, r *Relay) {
		r.Recycle()
		r.Model.On("still there").Say("Still here.")

		Eventually(t, "a new connection", r.Connected)
		r.Tag("still there?")

		assert.Equal(t, []string{"Still here."}, Texts(r.Settle()))
	}},
	{"a connection gone quiet is replaced", func(t *testing.T, r *Relay) {
		r.Silence()
		r.Model.On("can you hear me").Say("Loud and clear.")

		Eventually(t, "a new connection", r.Connected)
		r.Tag("can you hear me?")

		assert.Equal(t, []string{"Loud and clear."}, Texts(r.Settle()))
	}},
	{"revoked access is shown to the owner", func(t *testing.T, r *Relay) {
		r.Model.On("anyone home").Say("Nobody can read this.")
		r.Revoke()

		r.Tag("anyone home?")

		Eventually(t, "the problem on the connection", func() bool { return r.Problem() != "" })
		assert.Empty(t, r.Posts())
	}},
	{"a persona paused during a turn posts nothing", func(t *testing.T, r *Relay) {
		turn := r.Model.On("long thought").Wait("Too late.")
		r.Tag("a long thought, please")
		turn.WaitReached(t)

		r.Call("PATCH", r.Account, map[string]any{"enabled": false}, nil)
		turn.Release()

		r.WaitForTurns()
		assert.Contains(t, r.Replies(r.Thread), "Too late.")
		assert.Empty(t, r.Posts())
		Eventually(t, "the connection to close", func() bool { return !r.Connected() })
		r.Call("PATCH", r.Account, map[string]any{"enabled": true}, nil)
		Eventually(t, "a new connection", r.Connected)
		assert.Empty(t, r.Settle(), "what it wrote while paused stays in the app")
	}},
	{"a deleted persona does not answer", func(t *testing.T, r *Relay) {
		r.Call("DELETE", "/personality/"+r.Persona.String(), nil, nil)

		r.Tag("are you still there?")

		assert.Contains(t, r.Problem(), "persona was deleted")

		r.Call("PATCH", r.Account, map[string]any{"enabled": true}, nil)
		r.Call("PATCH", r.Binding, map[string]any{"reactivate": true}, nil)
		Eventually(t, "the resumed connection", r.Connected)
		r.Tag("and now?")

		Eventually(t, "the channel to be marked broken again", func() bool {
			var bindings []struct{ Status string }
			r.Call("GET", path.Dir(r.Binding), nil, &bindings)
			return bindings[0].Status == "broken"
		})
		assert.Contains(t, r.Problem(), "persona was deleted")
		assert.Empty(t, r.Posts())
		assert.Empty(t, r.Model.Asked(), "no other persona answers in its name")
	}},
	{"a thread that is no longer sandboxed is not answered from", func(t *testing.T, r *Relay) {
		r.Call("PATCH", "/chat/"+r.Thread.String(), map[string]any{"context_scope": "account"}, nil)

		r.Tag("what do you remember about the owner?")

		Eventually(t, "the problem on the connection", func() bool { return r.Problem() != "" })
		assert.Empty(t, r.Posts())
		assert.Empty(t, r.Model.Asked())
	}},
	{"a channel whose thread was deleted works again once it is moved", func(t *testing.T, r *Relay) {
		r.Model.On("anyone there").Say("Moved in.")
		r.Call("DELETE", "/chat/"+r.Thread.String(), nil, nil)
		r.Tag("anyone there?")
		Eventually(t, "the problem on the connection", func() bool { return r.Problem() != "" })
		moved := r.CreateThread(r.Persona)

		r.Call("PATCH", r.Binding, map[string]any{"chat_id": moved, "allow_unrestricted": true}, nil)
		r.Tag("anyone there now?")

		assert.Equal(t, []string{"Moved in."}, Texts(r.Settle()))
		assert.Empty(t, r.Problem())
		assert.Contains(t, r.Replies(moved), "Moved in.")
	}},
	{"a post asked for in the owner's own thread reaches the channel once", func(t *testing.T, r *Relay) {
		r.Call("PATCH", r.Binding, map[string]any{"post_without_asking": true}, nil)
		own := r.CreateThread(r.Persona)
		r.Model.On("tell the channel").Use(r.PostTool, r.PostToolArgs).Say("Dinner is at six.")

		r.Type(own, "tell the channel about dinner")

		r.WaitForPost("Dinner is at six.")
		assert.Equal(t, []Post{{Text: "Dinner is at six."}}, r.Settle())
	}},
	{"a tag sent while the server restarts is answered", func(t *testing.T, r *Relay) {
		r.Model.On("during the restart").Say("Back now.")
		r.Stop()

		r.Tag("sent during the restart")
		r.Start()

		r.WaitForPost("Back now.")
		assert.Equal(t, []string{"Back now."}, Texts(r.Settle()))
	}},
	{"during a rolling deployment one server holds the connection", func(t *testing.T, r *Relay) {
		r.Model.On("who is it now").Say("Still me.")

		r.RollingRedeploy(func() {
			// Refused twice, the new server has asked, been told no, and gone on waiting.
			before := r.Lock.Refused()
			Eventually(t, "the new server to wait its turn", func() bool {
				require.True(t, r.Connected(), "two servers hold the persona's connection")
				return r.Lock.Refused() >= before+2
			})
		})
		Eventually(t, "the new server's connection", r.Connected)
		r.Tag("who is it now?")

		assert.Equal(t, []string{"Still me."}, Texts(r.Settle()))
	}},
	{"a turn cut off by a restart is not lost silently", func(t *testing.T, r *Relay) {
		turn := r.Model.On("long thought").Wait("Finished.")
		r.Tag("a long thought, please")
		turn.WaitReached(t)

		r.Redeploy()
		turn.Release()
		Eventually(t, "the new server's connection", r.Connected)

		assert.Len(t, r.Settle(), 1, "the person gets the reply or is told to ask again")
	}},
	{"tags waiting for a turn at a restart are not lost silently", func(t *testing.T, r *Relay) {
		turn := r.Model.On("long thought").Wait("Finished.")
		r.Tag("a long thought, please")
		turn.WaitReached(t)
		waiting := r.Tag("and another thing")

		r.Redeploy()
		turn.Release()
		Eventually(t, "the waiting tag to be answered, or its author told to ask again", func() bool {
			return slices.ContainsFunc(r.Posts(), func(p Post) bool { return p.Under == waiting })
		})
	}},
	{"a turn that ends while the server stops is answered before it is gone", func(t *testing.T, r *Relay) {
		turn := r.Model.On("long thought").Wait("Finished.")
		id := r.Tag("a long thought, please")
		turn.WaitReached(t)
		go func() {
			for r.Connected() { // the relay closes its connections once it has begun to drain
				time.Sleep(5 * time.Millisecond)
			}
			turn.Release()
		}()

		r.Stop()

		assert.Equal(t, []Post{{Text: "Finished.", Under: id}}, r.Posts())
		r.Start()
		Eventually(t, "the new server's connection", r.Connected)
		assert.Equal(t, []Post{{Text: "Finished.", Under: id}}, r.Settle())
	}},
	{"a turn the owner stopped is not answered after a restart either", func(t *testing.T, r *Relay) {
		turn := r.Model.On("long thought").Wait("Never said.")
		id := r.Tag("a long thought, please")
		turn.WaitReached(t)
		r.StopTurn()
		r.WaitForPost(r.Notice)

		r.Redeploy()
		Eventually(t, "the new server's connection", r.Connected)

		assert.Equal(t, []Post{{Text: r.Notice, Under: id}}, r.Settle())
	}},
	{"a reply being posted at a restart still arrives", func(t *testing.T, r *Relay) {
		r.Model.On("slow post").Say("Worth the wait.")
		r.Break(RateLimited)
		r.Tag("slow post")
		Eventually(t, "the refused post", func() bool { return r.PostCalls() == 1 })

		r.Redeploy()
		Eventually(t, "the new server's connection", r.Connected)

		assert.Equal(t, []string{"Worth the wait."}, Texts(r.Settle()))
	}},
	{"a person is told about a restart once however many tags it cost", func(t *testing.T, r *Relay) {
		turn := r.Model.On("long thought").Wait("Finished.")
		r.Tag("a long thought, please")
		turn.WaitReached(t)
		r.Tag("and another thing")
		newest := r.Tag("and one more")

		r.Redeploy()
		turn.Release()
		Eventually(t, "the new server's connection", r.Connected)

		assert.Equal(t, []Post{{Text: r.RestartNotice, Under: newest}}, r.Settle())
	}},
	{"a reply the old server had no time to post is posted by the next", func(t *testing.T, r *Relay) {
		r.Model.On("slow post").Say("Worth the wait.")
		r.Break(RateLimited)
		id := r.Tag("slow post")
		Eventually(t, "the refused post", func() bool { return r.PostCalls() == 1 })

		r.RedeployWithin(shortShutdown)
		r.WaitForPost("Worth the wait.")

		assert.Equal(t, []Post{{Text: "Worth the wait.", Under: id}}, r.Settle())
	}},
	{"everyone in a turn cut off by a restart is told, though one notice was refused", func(t *testing.T, r *Relay) {
		alice, bob := r.holdBoth(t)
		r.Break(NoFault, RateLimited)

		r.RedeployWithin(shortShutdown)
		Eventually(t, "both notices", func() bool { return len(r.Posts()) >= 3 })

		assert.ElementsMatch(t, []Post{{Text: "First answer.", Under: alice.first}, {Text: r.RestartNotice, Under: alice.second}, {Text: r.RestartNotice, Under: bob}}, r.Settle())
	}},
	{"a reply saved while the server stops is posted, with no notice", func(t *testing.T, r *Relay) {
		turn := r.Model.On("long thought").Wait("Never said.")
		id := r.Tag("a long thought, please")
		turn.WaitReached(t)
		r.SaveReply(r.Thread, "Finished.")

		r.Redeploy()
		r.WaitForPost("Finished.")
		Eventually(t, "the new server's connection", r.Connected)

		assert.Equal(t, []Post{{Text: "Finished.", Under: id}}, r.Settle())
	}},
	{"a turn that failed before a restart is not blamed on it", func(t *testing.T, r *Relay) {
		r.Model.On("break please").Fail()
		failed := r.Tag("break please")
		r.WaitForPost(r.Notice)
		turn := r.Model.On("long thought").Wait("Never said.")
		lost := r.Tag("a long thought, please")
		turn.WaitReached(t)

		r.Kill()
		r.LoseTurn()
		r.Start()
		// The next server looks at the older turn first, so once this one's notice is out it has
		// left the failed one alone.
		r.WaitForPost(r.RestartNotice)

		assert.Equal(t, []Post{{Text: r.Notice, Under: failed}, {Text: r.RestartNotice, Under: lost}}, r.Settle())
	}},
	{"a reply kept back by a pause is not posted after a restart", func(t *testing.T, r *Relay) {
		alice, _ := r.holdBoth(t)
		r.Call("PATCH", r.Account, map[string]any{"enabled": false}, nil)
		alice.shared.Release()
		r.WaitForTurns()
		Eventually(t, "the connection to close", func() bool { return !r.Connected() })
		r.Call("PATCH", r.Account, map[string]any{"enabled": true}, nil)
		Eventually(t, "a new connection", r.Connected)
		turn := r.Model.On("long thought").Wait("Never said.")
		lost := r.Tag("a long thought, please")
		turn.WaitReached(t)

		r.Kill()
		r.LoseTurn()
		r.Start()
		// The next server looks at the older turn first, so once this one's notice is out it has
		// left the kept back one alone.
		r.WaitForPost(r.RestartNotice)

		assert.Equal(t, []Post{{Text: "First answer.", Under: alice.first}, {Text: r.RestartNotice, Under: lost}}, r.Settle())
	}},
	{"a killed server's saved reply to several tags is posted under the newest", func(t *testing.T, r *Relay) {
		alice, bob := r.holdBoth(t)

		r.Kill()
		r.SaveReply(r.Thread, "Both answered.")
		r.Start()
		r.WaitForPost("Both answered.")

		assert.Equal(t, []Post{{Text: "First answer.", Under: alice.first}, {Text: "Both answered.", Under: bob}}, r.Settle())
	}},
	{"a killed server's saved reply is posted by the next", func(t *testing.T, r *Relay) {
		turn := r.Model.On("long thought").Wait("Never said.")
		id := r.Tag("a long thought, please")
		turn.WaitReached(t)

		r.Kill()
		r.SaveReply(r.Thread, "Finished.")
		r.Start()
		r.WaitForPost("Finished.")

		assert.Equal(t, []Post{{Text: "Finished.", Under: id}}, r.Settle())
	}},
	{"a killed server's turn is not lost silently", func(t *testing.T, r *Relay) {
		turn := r.Model.On("long thought").Wait("Never said.")
		id := r.Tag("a long thought, please")
		turn.WaitReached(t)

		r.Kill()
		r.LoseTurn()
		r.Start()
		r.WaitForPost(r.RestartNotice)

		assert.Equal(t, []Post{{Text: r.RestartNotice, Under: id}}, r.Settle())
	}},
}

// asked are the ids of Alice's messages in holdBoth, and the turn that answers her second and Bob's.
type asked struct {
	first, second string
	shared        *Hold
}

// holdBoth has the persona answer Alice once, and then think about one turn that answers a message of
// Alice's and, the newest, one of Bob's.
func (r *Relay) holdBoth(t *testing.T) (alice asked, bob string) {
	t.Helper()
	first := r.Model.On("first question").Wait("First answer.")
	both := r.Model.On("second question").Wait("Never said.")
	alice.first = r.Tag("first question")
	first.WaitReached(t)
	alice.second = r.Tag("second question")
	bob = r.BobTags("third question")
	first.Release()
	both.WaitReached(t)
	alice.shared = both
	r.WaitForPost("First answer.")
	return alice, bob
}

const settled = "All settled."

// Settle has the persona answer one more tag and returns its other posts. The thread's turns run one
// after another, so by then every turn before has ended; its reply may still be going out, which
// Settle waits for too.
func (r *Relay) Settle() []Post {
	r.T.Helper()
	r.Model.On("settle up").Say(settled)
	r.Tag("settle up")
	r.WaitForPost(settled)
	r.WaitForReplies()
	return slices.DeleteFunc(r.Posts(), func(p Post) bool { return p.Text == settled })
}

// WaitForPost returns once the persona has posted text.
func (r *Relay) WaitForPost(text string) {
	r.T.Helper()
	Eventually(r.T, "the post "+text, func() bool { return slices.Contains(Texts(r.Posts()), text) })
}

// Texts are the posts' texts.
func Texts(posts []Post) []string {
	out := make([]string, 0, len(posts))
	for _, p := range posts {
		out = append(out, p.Text)
	}
	return out
}

// WaitReached returns once a turn waits at the hold.
func (h *Hold) WaitReached(t testing.TB) {
	t.Helper()
	select {
	case <-h.Reached:
	case <-time.After(waitFor):
		require.FailNow(t, "the model was not asked")
	}
}
